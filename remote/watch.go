package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	watcherFresh = 15 * time.Second
	historyKept  = time.Hour
	watchRetry   = time.Minute
	watchBackoff = time.Minute
	hostsEvery   = time.Minute
)

type wanted struct {
	To      string `json:"to"`
	PID     int    `json:"pid"`
	Harness string `json:"harness,omitempty"`
	Note    string `json:"note"`
	Digest  string `json:"digest,omitempty"`
	Since   int64  `json:"since,omitempty"`
}

func readWanted(m sh.Machine, sessionID string) (wanted, error) {
	var w wanted
	out, err := sh.Run(m, `f="$HOME/.magi/wanted/$1.json"; [ ! -f "$f" ] || cat "$f"`, sessionID)
	if err != nil || len(out) == 0 {
		return w, err
	}
	if err := json.Unmarshal(out, &w); err != nil {
		return w, fmt.Errorf("the request to take session %s back is unreadable on %s: %w", store.ShortID(sessionID), m.Name(), err)
	}
	return w, nil
}

func writeWanted(sessionID string, w wanted) error {
	path, err := store.SessionPath("wanted", sessionID, ".json")
	if err != nil {
		return err
	}
	return store.WriteJSON(path, w)
}

type copies struct {
	Secrets []string `json:"secrets"`
	Exclude []string `json:"exclude"`
}

func takerCopies(name string) (Host, error) {
	path, err := store.Dir(filepath.Join("watchers", name))
	if err != nil {
		return Host{}, err
	}
	var c copies
	if err := store.ReadJSON(path, &c); err != nil {
		return Host{}, fmt.Errorf("%s doesn't say which files it copies when it takes a session back (%v); update magi there", name, err)
	}
	return Host{Secrets: c.Secrets, Exclude: c.Exclude}, nil
}

func watchers() ([]string, error) {
	dir, err := store.Dir("watchers")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var fresh []string
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && time.Since(info.ModTime()) < watcherFresh {
			fresh = append(fresh, e.Name())
		}
	}
	return fresh, nil
}

func waitForPull(input hookInput, out io.Writer) error {
	path, err := store.SessionPath("wanted", input.SessionID, ".json")
	if err != nil {
		return err
	}
	var w wanted
	err = store.ReadJSON(path, &w)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	list, err := handBackList(input.SessionID, w.To)
	if err != nil {
		return err
	}
	if yes, ok := errors.AsType[needsYes](list.agreedTo(w.Digest)); ok {
		if err := os.Remove(path); err != nil {
			return err
		}
		return block(out, askAgain(w.To, yes))
	}
	w.Note = stillRunning(w.Note, input.BackgroundTasks)
	if err := writeWanted(input.SessionID, w); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]string{
		"systemMessage": fmt.Sprintf("Waiting for %s to take this session back.", w.To),
	})
}

func handBackList(sessionID, to string) (Copy, error) {
	host, err := takerCopies(to)
	if err != nil {
		return Copy{}, err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return Copy{}, err
	}
	return describeSession(local, to, host, sessionID)
}

func reportWanted(w io.Writer) error {
	dir, err := store.Dir("wanted")
	if err != nil {
		return err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	for _, kind := range []struct{ ext, heading, then string }{
		{".json", "Waiting to be taken back:", ""},
		{".refused", "Not taken back, since what goes needs the user's yes:", ". In that session, call the handoff tool again with to %s to see what goes, and ask the user"},
	} {
		paths, _ := filepath.Glob(filepath.Join(dir, "*"+kind.ext))
		var lines []string
		for _, path := range paths {
			id := strings.TrimSuffix(filepath.Base(path), kind.ext)
			if kind.ext == ".refused" {
				if f, err := findSession(local, id); errors.Is(err, harness.ErrNoSession) || err == nil && f.Live == nil {
					if err := ignoreMissing(os.Remove(path)); err != nil {
						return err
					}
					continue
				}
			}
			var request wanted
			if err := store.ReadJSON(path, &request); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			line := fmt.Sprintf("  %s  by %s", store.ShortID(id), request.To)
			if kind.then != "" {
				line += fmt.Sprintf(kind.then, request.To)
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			fmt.Fprintf(w, "%s\n%s\n\n", kind.heading, strings.Join(lines, "\n"))
		}
	}
	return nil
}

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
	mu      sync.Mutex
	busy    int
	closing bool
}

func (d *drain) enter() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closing {
		return false
	}
	d.busy++
	return true
}

func (d *drain) leave() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.busy--
}

func (d *drain) pending() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closing
}

func (d *drain) close() (idle bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closing = true
	return d.busy == 0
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
			}
		}
		if changed != "" {
			if taking.close() {
				restart()
			}
		} else if !appCurrent.Load() && !appUpdating.Load() && time.Since(appTried) >= time.Hour {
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
	wait := time.Second
	for {
		started := time.Now()
		m, err := connect()
		if err == nil {
			w.m = m
			err = w.follow(me)
		}
		if time.Since(started) > watchBackoff {
			wait = time.Second
		}
		w.logger.Printf("%s: watching stopped (%v); trying again in %s", w.name, err, wait)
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

type ticks struct {
	busy, total int64
}

type traffic struct {
	iface          string
	received, sent int64
	at             time.Time
}

type liveMachine struct {
	Answering bool        `json:"answering"`
	Heard     time.Time   `json:"heard,omitzero"`
	SSH       string      `json:"ssh,omitempty"`
	Agents    []string    `json:"agents"`
	Cores     int         `json:"cores"`
	Load      float64     `json:"load"`
	Memory    space       `json:"memory"`
	Disk      space       `json:"disk"`
	Pressure  string      `json:"pressure,omitempty"`
	Swap      space       `json:"swap,omitzero"`
	BootedAt  time.Time   `json:"bootedAt,omitzero"`
	Battery   *battery    `json:"battery,omitempty"`
	Critical  *float64    `json:"critical,omitempty"`
	History   []reading   `json:"history,omitempty"`
	Sessions  []liveEntry `json:"sessions"`

	Top         *top         `json:"top,omitempty"`
	MemoryParts []memoryPart `json:"memoryParts,omitempty"`
	Volumes     []volume     `json:"volumes,omitempty"`
	Interfaces  []nic        `json:"interfaces,omitempty"`
	Sensors     []sensor     `json:"sensors,omitempty"`
}

type top struct {
	CPU    []busy  `json:"cpu"`
	Memory []large `json:"memory"`
}

type busy struct {
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	CPU     int    `json:"cpu"`
	Session string `json:"session,omitempty"`
}

type large struct {
	PID      int    `json:"pid"`
	Name     string `json:"name"`
	MemoryMB int    `json:"memoryMB"`
	Session  string `json:"session,omitempty"`
}

type process struct {
	pid, memoryMB, root int
	name                string
	seconds             float64
}

type memoryPart struct {
	Kind string `json:"kind"`
	MB   int    `json:"mb"`
}

type volume struct {
	Name    string `json:"name"`
	Mount   string `json:"mount"`
	UsedMB  int    `json:"usedMB"`
	TotalMB int    `json:"totalMB"`
}

type nic struct {
	Name     string `json:"name"`
	Received int64  `json:"rx"`
	Sent     int64  `json:"tx"`
}

type sensor struct {
	Name     string   `json:"name"`
	Temp     float64  `json:"temp"`
	Critical *float64 `json:"critical,omitempty"`
}

type details struct {
	procs []process
	nics  map[string]traffic
}

type reading struct {
	At       int64    `json:"at"`
	CPU      *int     `json:"cpu,omitempty"`
	Temp     *float64 `json:"temp,omitempty"`
	Thermal  *int     `json:"thermal,omitempty"`
	Received *int64   `json:"rx,omitempty"`
	Sent     *int64   `json:"tx,omitempty"`
}

type cpuReading struct {
	At  int64 `json:"at"`
	CPU int   `json:"cpu"`
}

type space struct {
	UsedMB  int `json:"usedMB"`
	TotalMB int `json:"totalMB"`
}

type battery struct {
	Percent   int  `json:"percent"`
	OnBattery bool `json:"onBattery"`
}

type liveEntry struct {
	Harness       string    `json:"harness"`
	Product       string    `json:"product"`
	ID            string    `json:"id"`
	Title         string    `json:"title"`
	Folder        string    `json:"folder"`
	State         string    `json:"state"`
	WaitingOn     string    `json:"waitingOn,omitempty"`
	Since         time.Time `json:"since,omitzero"`
	RemoteControl string    `json:"remoteControl,omitempty"`
	HostSession   string    `json:"hostSession,omitempty"`
	Entrypoint    string    `json:"entrypoint,omitempty"`
	Refusal       string    `json:"refusal,omitempty"`
	location
	Measured   bool         `json:"measured"`
	CPU        int          `json:"cpu"`
	MemoryMB   int          `json:"memoryMB"`
	CPUHistory []cpuReading `json:"cpuHistory,omitempty"`
	pid        int
}

type location struct {
	Rex *rex   `json:"rex,omitempty"`
	App string `json:"app,omitempty"`
	TTY string `json:"tty,omitempty"`
}

type rex struct {
	Block string `json:"block"`
}

type use struct {
	seconds       float64
	at            time.Time
	cpu, memoryMB int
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

func recent[T any](readings []T, at func(T) int64, now time.Time) []T {
	from := now.Add(-historyKept).Unix()
	for len(readings) > 0 && at(readings[0]) < from {
		readings = readings[1:]
	}
	return readings
}

func (w *watcher) follow(me string) error {
	w.block, w.measured = nil, false
	w.live.Agents = []string{}
	for _, h := range agentsOn[harness.Agent](w.m) {
		w.live.Agents = append(w.live.Agents, h.Name())
	}
	cmd := w.m.Command(watchScript, me, w.m.Program(claude.H.Name()), w.copies)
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
	w.live.Answering, w.live.Heard = true, now
	if err := w.save(); err != nil {
		w.logger.Printf("%s: writing what it runs failed: %v", w.name, err)
	}
}

func (w *watcher) sessions() {
	var sessions []harness.Session
	var products []string
	waiting := map[int]string{}
	places := map[string]location{}
	for _, line := range w.block {
		kind, rest, _ := strings.Cut(line, " ")
		if h, err := harnessNamed(kind); err == nil {
			if s, err := h.Decode([]byte(rest)); err == nil {
				sessions = append(sessions, s)
				products = append(products, h.Product())
			}
			continue
		}
		switch kind {
		case "waiting":
			listed, _ := claude.DecodeList([]byte(rest))
			for _, s := range listed {
				if s.PID > 0 {
					waiting[s.PID] = s.WaitingFor
				}
			}
		case "place":
			of, rest, _ := strings.Cut(rest, " ")
			key, value, _ := strings.Cut(rest, " ")
			p := places[of]
			switch key {
			case "rex":
				p.Rex = &rex{Block: value}
			case "app":
				p.App = value
			case "tty":
				p.TTY = value
			}
			places[of] = p
		}
	}
	w.block = nil
	entries := []liveEntry{}
	at := map[string]int{}
	for i, s := range sessions {
		e := liveEntry{Harness: s.Harness, Product: products[i], ID: s.ID, Title: s.Title(), Folder: s.Cwd, State: s.Status, WaitingOn: waiting[s.PID], RemoteControl: s.Link, HostSession: s.HostSession, Entrypoint: s.Entrypoint, Refusal: s.Refusal, location: cmp.Or(places[strconv.Itoa(s.PID)], places[s.ID]), pid: s.PID}
		if s.StatusAt > 0 {
			e.Since = time.UnixMilli(s.StatusAt)
		}
		if i, ok := at[e.ID]; ok {
			if e.Since.After(entries[i].Since) {
				entries[i] = e
			}
			continue
		}
		at[e.ID] = len(entries)
		entries = append(entries, e)
	}
	w.live.Sessions = entries
}

func (w *watcher) stats(line string, now time.Time) error {
	l, t, n := w.live, w.ticks, w.traffic
	var booted int64
	if _, err := fmt.Sscan(line, &l.Cores, &l.Load, &l.Memory.UsedMB, &l.Memory.TotalMB, &l.Disk.UsedMB, &l.Disk.TotalMB, &l.Swap.UsedMB, &l.Swap.TotalMB, &booted); err != nil {
		return err
	}
	l.BootedAt, l.Pressure, l.Battery, l.Critical = time.Unix(booted, 0), "", nil, nil
	l.Top, l.MemoryParts, l.Volumes, l.Interfaces, l.Sensors = nil, nil, nil, nil, nil
	d := details{nics: map[string]traffic{}}
	r := reading{At: now.Unix()}
	ids := map[int]string{}
	cpu := map[string][]cpuReading{}
	for _, s := range l.Sessions {
		if s.pid > 0 {
			ids[s.pid] = s.ID
		}
		cpu[s.ID] = w.cpu[s.ID]
	}
	usage := map[int]use{}
	for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r == ' ' })[9:] {
		if key, value, ok := strings.Cut(field, "="); ok {
			if err := measure(key, value, now, &l, &r, &t, &n, &d); err != nil {
				return err
			}
			continue
		}
		var pid int
		u := use{at: now}
		if _, err := fmt.Sscanf(field, "%d:%g:%d", &pid, &u.seconds, &u.memoryMB); err != nil {
			return err
		}
		if last, ok := w.usage[pid]; ok {
			u.cpu = int(math.Round(max(0, (u.seconds-last.seconds)/now.Sub(last.at).Seconds()*100)))
			if id, ok := ids[pid]; ok {
				cpu[id] = append(cpu[id], cpuReading{At: now.Unix(), CPU: u.cpu})
			}
		}
		usage[pid] = u
	}
	for id, readings := range cpu {
		cpu[id] = recent(readings, func(r cpuReading) int64 { return r.At }, now)
	}
	l.History = recent(append(l.History, r), func(r reading) int64 { return r.At }, now)
	if len(d.procs) > 0 {
		l.Top = &top{}
		for _, p := range largest(d.procs, func(p process) float64 { return p.seconds }) {
			l.Top.CPU = append(l.Top.CPU, busy{PID: p.pid, Name: p.name, CPU: int(math.Round(p.seconds / now.Sub(w.sampled).Seconds() * 100)), Session: ids[p.root]})
		}
		for _, p := range largest(d.procs, func(p process) float64 { return float64(p.memoryMB) }) {
			l.Top.Memory = append(l.Top.Memory, large{PID: p.pid, Name: p.name, MemoryMB: p.memoryMB, Session: ids[p.root]})
		}
	}
	for name, t := range d.nics {
		if received, sent, ok := t.since(w.nics[name]); ok && received+sent > 0 {
			l.Interfaces = append(l.Interfaces, nic{Name: name, Received: received, Sent: sent})
		}
	}
	l.Interfaces = largest(l.Interfaces, func(n nic) float64 { return float64(n.Received + n.Sent) })
	l.Volumes = largest(l.Volumes, func(v volume) float64 { return float64(v.TotalMB) })
	l.Sensors = largest(l.Sensors, func(s sensor) float64 { return s.Temp })
	w.live, w.ticks, w.traffic, w.usage, w.cpu, w.nics = l, t, n, usage, cpu, d.nics
	return nil
}

func largest[T any](items []T, size func(T) float64) []T {
	items = slices.Clone(items)
	slices.SortStableFunc(items, func(a, b T) int { return cmp.Compare(size(b), size(a)) })
	return items[:min(len(items), 8)]
}

func (t traffic) since(was traffic) (received, sent int64, ok bool) {
	if t.iface != was.iface || t.received < was.received || t.sent < was.sent {
		return 0, 0, false
	}
	seconds := t.at.Sub(was.at).Seconds()
	return int64(math.Round(float64(t.received-was.received) / seconds)), int64(math.Round(float64(t.sent-was.sent) / seconds)), true
}

func measure(key, value string, now time.Time, l *liveMachine, r *reading, cpu *ticks, net *traffic, d *details) error {
	switch key {
	case "pressure":
		l.Pressure = value
	case "battery":
		l.Battery = &battery{}
		_, err := fmt.Sscanf(value, "%d:%t", &l.Battery.Percent, &l.Battery.OnBattery)
		return err
	case "cpu":
		r.CPU = new(int)
		_, err := fmt.Sscan(value, r.CPU)
		return err
	case "ticks":
		var t ticks
		if _, err := fmt.Sscanf(value, "%d:%d", &t.busy, &t.total); err != nil {
			return err
		}
		if cpu.total > 0 && t.total > cpu.total {
			r.CPU = new(int(math.Round(float64(t.busy-cpu.busy) / float64(t.total-cpu.total) * 100)))
		}
		*cpu = t
	case "temp":
		r.Temp = new(float64)
		var critical float64
		n, err := fmt.Sscanf(value, "%g:%g", r.Temp, &critical)
		if n == 0 {
			return err
		}
		if n == 2 {
			l.Critical = &critical
		}
	case "thermal":
		r.Thermal = new(int)
		_, err := fmt.Sscan(value, r.Thermal)
		return err
	case "net":
		t := traffic{at: now}
		if _, err := fmt.Sscanf(value, "%d:%d:%s", &t.received, &t.sent, &t.iface); err != nil {
			return err
		}
		if received, sent, ok := t.since(*net); ok {
			r.Received, r.Sent = &received, &sent
		}
		*net = t
	case "nic":
		t := traffic{at: now}
		if _, err := fmt.Sscanf(value, "%d:%d:%s", &t.received, &t.sent, &t.iface); err != nil {
			return err
		}
		d.nics[t.iface] = t
	case "proc":
		f := strings.SplitN(value, ":", 5)
		if len(f) != 5 {
			return fmt.Errorf("process %q lacks a field", value)
		}
		p := process{name: f[4]}
		if _, err := fmt.Sscanf(value, "%d:%g:%d:%d:", &p.pid, &p.seconds, &p.memoryMB, &p.root); err != nil {
			return err
		}
		if err := unescape(&p.name); err != nil {
			return err
		}
		d.procs = append(d.procs, p)
	case "part":
		kind, mb, _ := strings.Cut(value, ":")
		n, err := strconv.Atoi(mb)
		l.MemoryParts = append(l.MemoryParts, memoryPart{Kind: kind, MB: n})
		return err
	case "vol":
		f := strings.SplitN(value, ":", 4)
		if len(f) != 4 {
			return fmt.Errorf("volume %q lacks a field", value)
		}
		v := volume{Mount: f[2], Name: f[3]}
		if _, err := fmt.Sscanf(value, "%d:%d:", &v.UsedMB, &v.TotalMB); err != nil {
			return err
		}
		if err := unescape(&v.Mount, &v.Name); err != nil {
			return err
		}
		l.Volumes = append(l.Volumes, v)
	case "sensor":
		temp, rest, _ := strings.Cut(value, ":")
		critical, name, _ := strings.Cut(rest, ":")
		s := sensor{Name: name}
		if err := unescape(&s.Name); err != nil {
			return err
		}
		var err error
		if s.Temp, err = strconv.ParseFloat(temp, 64); err != nil {
			return err
		}
		if critical != "" {
			s.Critical = new(float64)
			if *s.Critical, err = strconv.ParseFloat(critical, 64); err != nil {
				return err
			}
		}
		l.Sensors = append(l.Sensors, s)
	}
	return nil
}

func unescape(fields ...*string) error {
	for _, f := range fields {
		s, err := url.PathUnescape(*f)
		if err != nil {
			return err
		}
		*f = s
	}
	return nil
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

func (w *watcher) save() error {
	for i := range w.live.Sessions {
		s := &w.live.Sessions[i]
		u := w.usage[s.pid]
		s.Measured, s.CPU, s.MemoryMB, s.CPUHistory = s.pid > 0, u.cpu, u.memoryMB, w.cpu[s.ID]
	}
	path, err := livePath(w.name)
	if err != nil {
		return err
	}
	liveFiles.Lock()
	defer liveFiles.Unlock()
	return store.WriteJSONNoSync(path, w.live)
}

var liveFiles sync.Mutex

func livePath(name string) (string, error) {
	return store.Dir(filepath.Join("live", name+".json"))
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

func take(name string, remote sh.Machine, id string, logger *log.Logger) {
	if !taking.enter() {
		return
	}
	defer taking.leave()
	progress := func(step string) {
		logger.Printf("%s: taking session %s back: %s", name, store.ShortID(id), step)
	}
	w, err := readWanted(remote, id)
	if err != nil {
		logger.Printf("%s: taking session %s back failed: %s", name, store.ShortID(id), flatten(err.Error()))
		return
	}
	if w.To == "" {
		return
	}
	stillWanted := func() error {
		if taking.pending() {
			return errRestarting
		}
		if now, err := readWanted(remote, id); err != nil || now.To != "" && now.Since == w.Since {
			return err
		}
		return fmt.Errorf("the request to take session %s back was withdrawn on %s", store.ShortID(id), name)
	}
	res, err := pullHere(Move{HostName: name, Session: harness.Found{ID: id}, Since: w.Since, Progress: progress, StillWanted: stillWanted})
	if _, asks := errors.AsType[needsYes](err); err == nil || asks || droppedTurn(err) || errors.Is(err, harness.ErrQuitThere) {
		if err := settleRequest(remote, id, w.Since, asks); err != nil {
			logger.Printf("%s: settling the request for session %s failed: %v", name, store.ShortID(id), err)
		}
	}
	if err != nil {
		logger.Printf("%s: taking session %s back failed: %s", name, store.ShortID(id), flatten(err.Error()))
		return
	}
	logger.Print(flatten(res.Report()))
}

func settleRequest(remote sh.Machine, id string, since int64, refused bool) error {
	settle := `rm -f "$f"`
	if refused {
		settle = `mv -f "$f" "$HOME/.magi/wanted/$1.refused"`
	}
	_, err := sh.Run(remote, `f="$HOME/.magi/wanted/$1.json"; if [ "$2" = 0 ] || grep -qE "\"since\":$2[,}]" "$f" 2>/dev/null; then `+settle+`; fi`, id, strconv.FormatInt(since, 10))
	return err
}

func endArchived(name string, m sh.Machine, s harness.Session, logger *log.Logger) {
	if !taking.enter() {
		return
	}
	defer taking.leave()
	stopped, err := claude.H.StopIfIdle(m, s)
	if errors.Is(err, harness.ErrBusy) || err == nil && !stopped {
		return
	}
	if err == nil {
		err = closeRecordedTab(m, s.ID)
	}
	if err != nil {
		logger.Printf("%s: ending session %s, archived in the Claude app, failed: %s", name, store.ShortID(s.ID), flatten(err.Error()))
		return
	}
	logger.Printf("%s: ended session %s: it was archived in the Claude app and idle", name, store.ShortID(s.ID))
}

func flatten(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\n", "; "))
}
