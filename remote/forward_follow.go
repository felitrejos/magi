package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

type rexEvent struct {
	Type    string `json:"type"`
	Payload struct {
		SessionID string `json:"session_id"`
		Event     struct {
			Type    string `json:"type"`
			Payload struct {
				BlockID  string   `json:"block_id"`
				WindowID string   `json:"window_id"`
				Name     string   `json:"name"`
				Ports    sh.Ports `json:"payload"`
			} `json:"payload"`
		} `json:"event"`
	} `json:"payload"`
}

func readEvents(r io.Reader, each func(rexEvent)) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var e rexEvent
		if json.Unmarshal(scanner.Bytes(), &e) == nil {
			each(e)
		}
	}
	return scanner.Err()
}

type portForward struct {
	cmd  *exec.Cmd
	done chan struct{}
}

type forwardEnded struct {
	port    int
	forward *portForward
	err     error
}

type follower struct {
	record   forwardRecord
	rex      sh.Rex
	detected map[string]map[int]string
	forwards map[int]*portForward
	busy     []int
	ended    chan forwardEnded
	said     string
}

var errSessionEnded = errors.New("the moved session's tab or Rex session ended")

var (
	forwardSubscribing = 3 * time.Second
	forwardRecheck     = 30 * time.Second
)

func followForwards(session string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	path, err := forwardPath(session)
	if err != nil {
		return err
	}
	record, err := readForward(path)
	if err != nil {
		return err
	}
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return err
	}
	w := &follower{record: record, rex: sh.Rex{Machine: local}, detected: map[string]map[int]string{}, forwards: map[int]*portForward{}, ended: make(chan forwardEnded, 64)}
	defer w.stopAll()
	var ended error
	retrying(ctx, func() error { return w.follow(ctx) }, func(err error, wait time.Duration) bool {
		if errors.Is(err, errSessionEnded) {
			w.stopAll()
			fmt.Printf("%s on %s ended there, so its ports aren't forwarded any more\n", record.Project, record.Host)
			ended = w.forget(ctx, local)
			return false
		}
		fmt.Printf("lost touch with %s (%v); trying again in %s\n", record.Host, err, wait)
		return true
	})
	return ended
}

func (w *follower) forget(stopped context.Context, local sh.Machine) error {
	return store.Hold(stopped, "forwards.lock", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), forwardsBudget)
		defer cancel()
		current, err := readForward(w.record.path)
		if errors.Is(err, os.ErrNotExist) || err == nil && !current.Started.Equal(w.record.Started) {
			return nil
		}
		if err != nil {
			return err
		}
		state, err := forwardStatePath(w.record.Session)
		if err != nil {
			return err
		}
		return errors.Join(ignoreMissing(os.Remove(w.record.path)), ignoreMissing(os.Remove(state)), unshareAgent(local.With(ctx), w.record.Session))
	})
}

func (w *follower) rexInThisTab(ctx context.Context, args ...string) *exec.Cmd {
	rex := sh.RexOn(w.record.Host, args...)
	return exec.CommandContext(ctx, rex[0], rex[1:]...)
}

func (w *follower) follow(ctx context.Context) error {
	events := w.rexInThisTab(ctx, "events", "-s", w.record.RexSession, "--json")
	out, err := events.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr strings.Builder
	events.Stderr = &stderr
	if err := events.Start(); err != nil {
		return err
	}
	lines := make(chan rexEvent)
	var unreadable error
	go func() {
		defer close(lines)
		unreadable = readEvents(out, func(e rexEvent) { lines <- e })
	}()
	defer func() {
		events.Process.Kill()
		for range lines {
		}
		events.Wait()
	}()
	if err := w.look(); err != nil {
		return err
	}
	w.apply()
	recheck := time.NewTimer(forwardSubscribing)
	defer recheck.Stop()
	pending := true
	recheckSoon := func() {
		if !pending {
			pending = true
			recheck.Reset(forwardRecheck)
		}
	}
	for {
		select {
		case e, open := <-lines:
			if !open && unreadable != nil {
				return fmt.Errorf("reading rex events: %w", unreadable)
			}
			if !open {
				err := events.Wait()
				if sh.ExitCode(err) == sh.RexNotFound {
					return errSessionEnded
				}
				if err != nil && stderr.Len() > 0 {
					err = &sh.Error{What: "rex events", Stderr: strings.TrimSpace(stderr.String()), Err: err}
				}
				return cmp.Or(err, errors.New("rex events stopped"))
			}
			if err := w.heard(e); err != nil {
				return err
			}
			if len(w.busy) > 0 {
				recheckSoon()
			}
		case ended := <-w.ended:
			if w.forwards[ended.port] != ended.forward {
				continue
			}
			delete(w.forwards, ended.port)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if sh.ExitCode(ended.err) == sh.RexNotFound {
				return errSessionEnded
			}
			fmt.Printf("the forward of localhost:%d stopped (%v); trying it again within %s\n", ended.port, ended.err, forwardRecheck)
			w.write()
			recheckSoon()
		case <-recheck.C:
			pending = false
			if err := w.look(); err != nil {
				return err
			}
			w.apply()
			if len(w.busy) > 0 {
				recheckSoon()
			}
		}
	}
}

func (w *follower) look() error {
	blocks, err := w.rex.Blocks(w.record.Host, w.record.RexSession, w.record.Window)
	if sh.ExitCode(err) == sh.RexNotFound {
		return errSessionEnded
	}
	if err != nil {
		return err
	}
	for b := range w.detected {
		if !slices.Contains(blocks, b) {
			delete(w.detected, b)
		}
	}
	for _, b := range blocks {
		ports, _ := w.rex.Ports(w.record.Host, w.record.RexSession, b)
		w.saw(b, ports)
	}
	return nil
}

func (w *follower) saw(block string, ports sh.Ports) {
	listening := ports.Listening(claude.H.IsAgent)
	if !ports.Complete() {
		maps.Insert(listening, maps.All(w.detected[block]))
	}
	w.detected[block] = listening
}

func (w *follower) heard(e rexEvent) error {
	event := e.Payload.Event
	if e.Type != "session_event" {
		return nil
	}
	_, ours := w.detected[event.Payload.BlockID]
	switch {
	case event.Type == "block_event" && event.Payload.Name == "ports_changed" && ours:
		w.saw(event.Payload.BlockID, event.Payload.Ports)
	case event.Type == "block_closed" && ours:
		delete(w.detected, event.Payload.BlockID)
	case event.Type == "session_view_changed":
		if err := w.look(); err != nil {
			return err
		}
	default:
		return nil
	}
	w.apply()
	return nil
}

func (w *follower) wanted() map[int]string {
	wanted := map[int]string{}
	for _, port := range w.record.Ports {
		wanted[port] = "localhost"
	}
	for _, ports := range w.detected {
		maps.Insert(wanted, maps.All(ports))
	}
	return wanted
}

func (w *follower) apply() {
	wanted := w.wanted()
	for port := range w.forwards {
		if _, ok := wanted[port]; !ok {
			w.stop(port)
		}
	}
	w.busy = nil
	for _, port := range slices.Sorted(maps.Keys(wanted)) {
		switch {
		case w.forwards[port] != nil:
		case listening(port):
			w.busy = append(w.busy, port)
		default:
			w.start(port, wanted[port])
		}
	}
	w.write()
}

func (w *follower) write() {
	state := forwardState{Forwarded: slices.Sorted(maps.Keys(w.forwards)), Busy: w.busy}
	if path, err := forwardStatePath(w.record.Session); err == nil {
		store.WriteJSON(path, state)
	}
	said := fmt.Sprintf("waiting for %s on %s to listen on a port", w.record.Project, w.record.Host)
	if len(state.Forwarded) > 0 {
		said = fmt.Sprintf("forwarding %s to %s on %s", strings.Join(localhosts(state.Forwarded), ", "), w.record.Project, w.record.Host)
	}
	for _, port := range localhosts(state.Busy) {
		said += fmt.Sprintf("\n%s is busy here, so it isn't forwarded", port)
	}
	if said != w.said {
		w.said = said
		fmt.Println(said)
	}
}

func (w *follower) start(port int, address string) {
	p := strconv.Itoa(port)
	cmd := w.rexInThisTab(context.Background(), "forward", "new", "-s", w.record.RexSession, "-L", p+":"+net.JoinHostPort(address, p))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	f := &portForward{cmd: cmd, done: make(chan struct{})}
	w.forwards[port] = f
	err := cmd.Start()
	go func() {
		if err == nil {
			err = cmd.Wait()
		}
		close(f.done)
		w.ended <- forwardEnded{port, f, err}
	}()
}

func (w *follower) stop(port int) {
	f := w.forwards[port]
	delete(w.forwards, port)
	if f.cmd.Process == nil {
		return
	}
	f.cmd.Process.Signal(os.Interrupt)
	select {
	case <-f.done:
	case <-time.After(3 * time.Second):
		f.cmd.Process.Kill()
		<-f.done
	}
}

func (w *follower) stopAll() {
	for port := range w.forwards {
		w.stop(port)
	}
}

func listening(port int) bool {
	for _, host := range []string{"127.0.0.1", "::1"} {
		if conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond); err == nil {
			conn.Close()
			return true
		}
	}
	return false
}
