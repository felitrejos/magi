package main

import (
	"cmp"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/store"
)

const historyKept = time.Hour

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

func recent[T any](readings []T, at func(T) int64, now time.Time) []T {
	from := now.Add(-historyKept).Unix()
	for len(readings) > 0 && at(readings[0]) < from {
		readings = readings[1:]
	}
	return readings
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
				if _, err := agentAs[harness.Mover](kind); err != nil {
					s.Refusal = err.Error()
				}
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
