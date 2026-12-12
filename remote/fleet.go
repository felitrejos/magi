package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const reachWait = 8 * time.Second

type fleetMachine struct {
	Name        string
	OS          string
	Arch        string
	Tools       []string
	Cores       int
	Load        float64
	MemoryUsed  float64
	MemoryTotal float64
	Working     int
}

func (m fleetMachine) busy() float64 {
	if m.Cores == 0 {
		return 0
	}
	return m.Load / float64(m.Cores)
}

func (m fleetMachine) measured() bool {
	return m.Cores > 0
}

func (m fleetMachine) describe() string {
	if !m.measured() {
		return "its system and tools were read over SSH, but not its load"
	}
	parts := []string{fmt.Sprintf("load %.2f on %d cores", m.Load, m.Cores)}
	if m.MemoryTotal > 0 {
		parts = append(parts, "memory "+formatMemory(m.MemoryUsed)+" of "+formatMemory(m.MemoryTotal))
	}
	parts = append(parts, fmt.Sprintf("%d agent sessions working", m.Working))
	return strings.Join(parts, ", ")
}

type machineInfo struct {
	Name      string
	Host      Host
	Budget    Budget
	Fleet     *fleetMachine
	Reachable error
	NoRoom    string
	Tasks     []*Task
}

type fleetView struct {
	Machines []machineInfo
	Unusable map[string]error
	Here     *fleetMachine
}

func surveyFleet(ctx context.Context, cfg Config, agents bool) fleetView {
	view := fleetView{Unusable: cfg.Unusable}
	tasks, _ := listTasks()
	now := time.Now()
	for _, name := range cfg.Order {
		m := machineInfo{Name: name, Host: cfg.Hosts[name]}
		for _, t := range tasks {
			if t.Host == name && t.Outcome == nil {
				m.Tasks = append(m.Tasks, t)
			}
		}
		view.Machines = append(view.Machines, m)
	}
	var wg sync.WaitGroup
	for i := range view.Machines {
		wg.Go(func() {
			m := &view.Machines[i]
			if m.Reachable = knownDown(m.Name); m.Reachable == nil {
				m.Fleet, m.Reachable = probeMachine(ctx, m.Name, m.Host)
			}
		})
	}
	wg.Go(func() {
		if local, err := sh.NewLocal(ctx); err == nil {
			view.Here, _ = probePlatform(local, local.Name())
		}
	})
	wg.Wait()
	for i := range view.Machines {
		m := &view.Machines[i]
		var err error
		if m.Budget, err = m.Host.budget(); err != nil {
			m.NoRoom = err.Error()
		} else {
			m.NoRoom = m.Budget.noRoom(now, m.Fleet, agents)
		}
	}
	return view
}

func knownDown(name string) error {
	path, err := livePath(name)
	if err != nil {
		return nil
	}
	var live liveMachine
	if store.ReadJSON(path, &live) != nil || live.Unreachable == "" || time.Since(live.Tried) > 2*watchBackoff {
		return nil
	}
	return fmt.Errorf("magi's watcher couldn't reach it %s ago: %s", time.Since(live.Tried).Round(time.Second), live.Unreachable)
}

var probeMachine = func(ctx context.Context, name string, h Host) (*fleetMachine, error) {
	ctx, cancel := context.WithTimeout(ctx, reachWait)
	defer cancel()
	r, err := newRemote(ctx, h)
	if err != nil {
		return nil, err
	}
	return probePlatform(r, name)
}

func probePlatform(m sh.Machine, name string) (*fleetMachine, error) {
	var busy int
	var wg sync.WaitGroup
	wg.Go(func() { busy, _ = busySessions(m) })
	out, err := sh.Run(m, platformScript)
	wg.Wait()
	if err != nil {
		return nil, err
	}
	f := parsePlatform(name, string(out))
	if f.measured() {
		f.Working += busy
	}
	return f, nil
}

func parsePlatform(name, out string) *fleetMachine {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	m := &fleetMachine{Name: name}
	if len(lines) > 0 {
		m.OS = strings.TrimSpace(lines[0])
	}
	if len(lines) > 1 {
		m.Arch = strings.TrimSpace(lines[1])
	}
	if len(lines) > 2 {
		m.Tools = strings.Fields(lines[2])
	}
	if len(lines) < 8 {
		return m
	}
	cores, coresErr := strconv.Atoi(strings.TrimSpace(lines[3]))
	load, loadErr := strconv.ParseFloat(firstField(lines[4]), 64)
	memory := strings.Fields(lines[5])
	working, workingErr := strconv.Atoi(strings.TrimSpace(lines[7]))
	if coresErr != nil || loadErr != nil || workingErr != nil || len(memory) != 2 || cores <= 0 {
		return m
	}
	total, totalErr := strconv.ParseFloat(memory[0], 64)
	available, availableErr := strconv.ParseFloat(memory[1], 64)
	if totalErr != nil || availableErr != nil {
		return m
	}
	m.Cores, m.Load, m.MemoryTotal, m.MemoryUsed = cores, load, total, total-available
	m.Working = working
	return m
}

func firstField(line string) string {
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

type choice struct {
	Host string
	Why  string
}

func (view fleetView) candidates() (picks []choice, skipped []string) {
	for _, m := range view.Machines {
		switch {
		case m.Reachable != nil:
			skipped = append(skipped, fmt.Sprintf("%s isn't reachable (%v)", m.Name, m.Reachable))
		case m.NoRoom != "":
			skipped = append(skipped, fmt.Sprintf("%s has no room: %s", m.Name, m.NoRoom))
		case m.Fleet != nil && m.Fleet.measured():
			why := "the first machine in your list with room (" + m.Fleet.describe() + ")"
			if view.Here != nil && view.Here.busy() < m.Fleet.busy() {
				why += fmt.Sprintf("; this machine is lighter right now (%s)", view.Here.describe())
			}
			picks = append(picks, choice{Host: m.Name, Why: why})
		default:
			picks = append(picks, choice{Host: m.Name, Why: "the first machine in your list that answers; its load is unknown"})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(view.Unusable)) {
		skipped = append(skipped, fmt.Sprintf("%s can't be used (%v)", name, view.Unusable[name]))
	}
	return picks, skipped
}

func chooseHosts(ctx context.Context, requested string, agent harness.Agent) ([]choice, []string, error) {
	cfg, path, err := loadMachines()
	if err != nil {
		return nil, nil, err
	}
	if len(cfg.Hosts) == 0 {
		return nil, nil, fmt.Errorf("no hosts in %s yet; setup_machine adds one", path)
	}
	lacks := func(name string) bool { return agent != nil && cfg.Hosts[name].programs()[agent.Name()] == "" }
	if requested != "" {
		if _, err := cfg.machine(requested, path); err != nil {
			return nil, nil, err
		}
		if lacks(requested) {
			return nil, nil, fmt.Errorf("%s isn't set up on %s; once it's installed there, call setup_machine for %s again", agent.Product(), requested, requested)
		}
		return []choice{{Host: requested, Why: "the machine you asked for"}}, nil, nil
	}
	var skipped []string
	cfg.Order = slices.DeleteFunc(cfg.Order, func(name string) bool {
		if lacks(name) {
			skipped = append(skipped, fmt.Sprintf("%s doesn't have %s set up", name, agent.Product()))
			return true
		}
		return false
	})
	picks, full := surveyFleet(ctx, cfg, agent != nil).candidates()
	return picks, append(skipped, full...), nil
}
