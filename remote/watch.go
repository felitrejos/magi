package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	watchRetry   = time.Minute
	watchBackoff = time.Minute
	hostsEvery   = time.Minute
)

func watch() error {
	path, err := store.Dir("watch.lock")
	if err != nil {
		return err
	}
	unlock, err := store.Lock(path, errors.New("magi watch is already running on this machine"))
	if err != nil {
		return err
	}
	defer unlock()
	cfg, _, err := loadMachines()
	if err != nil {
		return err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	logger := log.New(os.Stderr, "", log.LstdFlags)
	machines := append([]string{local.Name()}, cfg.Order...)
	if err := forgetOtherMachines(machines); err != nil {
		logger.Printf("removing machines that are no longer set up failed: %v", err)
	}
	forwards, stopForwarding := context.WithCancel(context.Background())
	quit := func() {
		stopForwarding()
		stopWatching(machines, logger)
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-signals
		quit()
	}()
	app := &requests{here: local.Name(), machines: machines, logger: logger, claims: map[string]*claim{}}
	go heartbeat(logger, cfg.seen(), quit, app.settle)
	go keepForwards(forwards, logger)
	go followRequests(app)
	go followHosts(cfg.Order, logger)
	var wg sync.WaitGroup
	wg.Go(func() {
		watchHost(newWatcher(local.Name(), "", nil, logger, ""), "", func() (sh.Machine, error) { return local, nil })
	})
	for _, name := range cfg.Order {
		host := cfg.Hosts[name]
		said, err := json.Marshal(copies{Secrets: host.Secrets, Exclude: host.Exclude})
		if err != nil {
			return err
		}
		wg.Go(func() {
			watchHost(newWatcher(name, host.SSH, nil, logger, string(said)), local.Name(), func() (sh.Machine, error) {
				return newRemote(context.Background(), host)
			})
		})
	}
	wg.Wait()
	return nil
}

var heartbeatEvery = time.Minute

var taking drain

type drain struct {
	mu   sync.Mutex
	busy int
	idle chan struct{}
}

func (d *drain) enter() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.idle != nil {
		return false
	}
	d.busy++
	return true
}

func (d *drain) leave() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.busy--
	if d.idle != nil && d.busy == 0 {
		close(d.idle)
	}
}

func (d *drain) pending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.idle != nil
}

func (d *drain) close() (idle <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.idle == nil {
		d.idle = make(chan struct{})
		if d.busy == 0 {
			close(d.idle)
		}
	}
	return d.idle
}

func heartbeat(logger *log.Logger, machines string, restart func(), settled func([]recovered)) {
	link, err := magiLink()
	if err != nil {
		logger.Print(err)
		return
	}
	self, _ := filepath.EvalSymlinks(link)
	var appTried time.Time
	var appCurrent, appUpdating atomic.Bool
	changed := ""
	for range time.Tick(heartbeatEvery) {
		moves, err := sweepMoves()
		if err != nil {
			logger.Printf("checking interrupted moves failed: %v", err)
		}
		for _, r := range moves {
			if r.settled {
				logger.Print(r.report)
			}
		}
		settled(moves)
		if changed == "" {
			if now, err := filepath.EvalSymlinks(link); err == nil && now != self {
				changed = "magi was updated to " + now
			}
			if now, _, err := loadMachines(); err == nil && now.seen() != machines {
				changed = "magi's machines changed"
			}
			if changed != "" {
				logger.Printf("%s; restarting once no session is being taken back", changed)
				idle := taking.close()
				go func() {
					<-idle
					restart()
				}()
			}
		}
		if changed == "" && !appCurrent.Load() && !appUpdating.Load() && time.Since(appTried) >= time.Hour {
			appTried = time.Now()
			appUpdating.Store(true)
			go func() {
				appCurrent.Store(updateApp(logger))
				appUpdating.Store(false)
			}()
		}
	}
}

func watchHost(w *watcher, me string, connect func() (sh.Machine, error)) {
	wait, logged := time.Second, ""
	for {
		started := time.Now()
		m, err := connect()
		if err == nil {
			w.m = m
			err = w.follow(me)
		} else {
			w.live.Answering, w.live.Unreachable, w.live.Tried = false, err.Error(), time.Now()
			err = errors.Join(err, w.save())
		}
		if time.Since(started) > watchBackoff {
			wait, logged = time.Second, ""
		}
		if fmt.Sprint(err) != logged {
			logged = fmt.Sprint(err)
			w.logger.Printf("%s: watching stopped (%v); trying again at least once a minute", w.name, err)
		}
		time.Sleep(wait)
		wait = min(wait*2, watchBackoff)
	}
}

type watcher struct {
	name     string
	m        sh.Machine
	copies   string
	logger   *log.Logger
	live     liveMachine
	block    []string
	measured bool
	usage    map[int]use
	cpu      map[string][]cpuReading
	ticks    ticks
	traffic  traffic
	nics     map[string]traffic
	sampled  time.Time
}

func newWatcher(name, ssh string, m sh.Machine, logger *log.Logger, copies string) *watcher {
	w := &watcher{name: name, m: m, copies: copies, logger: logger, cpu: map[string][]cpuReading{}}
	if path, err := livePath(name); err == nil {
		store.ReadJSON(path, &w.live)
	}
	for _, s := range w.live.Sessions {
		w.cpu[s.ID] = s.CPUHistory
	}
	w.live.SSH, w.live.Answering, w.live.Sessions = ssh, false, []liveEntry{}
	return w
}

func (w *watcher) follow(me string) error {
	w.block, w.measured = nil, false
	w.live.Agents = []string{}
	for _, h := range agentsOn(w.m) {
		w.live.Agents = append(w.live.Agents, h.Name())
	}
	cmd := w.m.Command(watchScript, watchArgs(me, w.copies, w.m)...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	tried := map[string]time.Time{}
	due := func(key string) bool {
		if time.Since(tried[key]) < watchRetry {
			return false
		}
		tried[key] = time.Now()
		return true
	}
	lines := bufio.NewScanner(stdout)
	lines.Buffer(nil, math.MaxInt)
	for lines.Scan() {
		line := lines.Text()
		kind, rest, _ := strings.Cut(line, " ")
		switch {
		case store.SessionIDPattern.MatchString(line):
			if due(line) {
				go take(w.name, w.m, line, w.logger)
			}
		case kind == "archived":
			if s, err := claude.H.Decode([]byte(rest)); err == nil && due(kind+" "+s.ID) {
				go endArchived(w.name, w.m, s, w.logger)
			}
		default:
			w.hear(line, time.Now())
		}
	}
	err = cmd.Wait()
	w.live.Answering = false
	return errors.Join(err, w.save())
}

func (w *watcher) hear(line string, now time.Time) {
	kind, rest, _ := strings.Cut(line, " ")
	if _, err := harnessNamed(kind); err == nil || kind == "waiting" || kind == "place" {
		w.block = append(w.block, line)
		return
	}
	switch kind {
	case "sessions":
		w.sessions()
	case "stats":
		err := w.stats(rest, now)
		w.sampled = now
		if err != nil {
			w.logger.Printf("%s: unreadable stats %q: %v", w.name, rest, err)
			return
		}
		w.measured = true
	}
	if !w.measured {
		return
	}
	w.live.Answering, w.live.Heard, w.live.Unreachable = true, now, ""
	if err := w.save(); err != nil {
		w.logger.Printf("%s: writing what it runs failed: %v", w.name, err)
	}
}

func (c Config) seen() string {
	return fmt.Sprint(c.Order, c.Hosts, c.Unusable)
}

type appMachines struct {
	Machines []appMachine `json:"machines"`
}

type appMachine struct {
	Label     string `json:"label"`
	Reachable bool   `json:"reachable"`
	SetUp     bool   `json:"setUp"`
	Rex       string `json:"rex,omitempty"`
}

func followHosts(setUp []string, logger *log.Logger) {
	for {
		if err := writeMachines(setUp); err != nil {
			logger.Printf("checking the Rex hosts failed: %v", err)
		}
		time.Sleep(hostsEvery)
	}
}

func writeMachines(setUp []string) error {
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	checked, err := sh.Rex{Machine: local}.CheckHosts()
	if err != nil {
		return err
	}
	file := appMachines{Machines: make([]appMachine, len(checked))}
	var reachable []string
	for i, h := range checked {
		file.Machines[i] = appMachine{Label: h.Label, Reachable: h.Status == "reachable", SetUp: slices.ContainsFunc(setUp, func(name string) bool { return strings.EqualFold(name, h.Label) })}
		if file.Machines[i].Reachable {
			reachable = append(reachable, h.Label)
		}
	}
	if len(reachable) > 0 {
		versions, err := sh.Rex{Machine: local}.Versions(reachable)
		if err != nil {
			return err
		}
		for i := range file.Machines {
			file.Machines[i].Rex = versions[file.Machines[i].Label]
		}
	}
	path, err := store.Dir("machines.json")
	if err != nil {
		return err
	}
	return store.WriteJSONNoSync(path, file)
}

func forgetOtherMachines(machines []string) error {
	dir, err := store.Dir("live")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok && !slices.Contains(machines, name) {
			errs = append(errs, os.Remove(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

func stopWatching(names []string, logger *log.Logger) {
	liveFiles.Lock()
	for _, name := range names {
		var live liveMachine
		path, err := livePath(name)
		if err == nil {
			err = store.ReadJSON(path, &live)
		}
		if err == nil {
			live.Answering = false
			err = store.WriteJSONNoSync(path, live)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Printf("%s: marking it as not watched failed: %v", name, err)
		}
	}
	os.Exit(0)
}

func flatten(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\n", "; "))
}
