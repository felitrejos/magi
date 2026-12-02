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
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

type forwardRecord struct {
	path       string
	Session    string    `json:"session"`
	Project    string    `json:"project"`
	Host       string    `json:"host"`
	RexSession string    `json:"rex_session"`
	Window     string    `json:"window,omitempty"`
	Ports      []int     `json:"ports"`
	Tab        sh.Tab    `json:"tab"`
	Instance   string    `json:"instance"`
	Started    time.Time `json:"started"`
}

type forwardState struct {
	Forwarded []int `json:"forwarded"`
	Busy      []int `json:"busy,omitempty"`
}

func forwarded(session string) bool {
	path, err := store.SessionPath("forwards", session, ".json")
	_, statErr := os.Stat(path)
	return err == nil && statErr == nil
}

func forwardStatePath(session string) (string, error) {
	return store.SessionPath("forwards", session, ".ports")
}

func holdForwards(fn func() error) error {
	path, err := store.Dir("forwards.lock")
	if err != nil {
		return err
	}
	unlock, err := store.Wait(path)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func readForward(path string) (forwardRecord, error) {
	f := forwardRecord{path: path}
	if err := store.ReadJSON(path, &f); err != nil {
		return f, err
	}
	if f.RexSession == "" {
		return f, errors.Join(os.ErrNotExist, os.Remove(path))
	}
	return f, nil
}

func startForwards(m sh.Machine, f forwardRecord) error {
	return holdForwards(func() error {
		if err := stopForwards(m, f.Session); err != nil {
			return err
		}
		path, err := store.SessionPath("forwards", f.Session, ".json")
		if err != nil {
			return err
		}
		f.path, f.Started = path, time.Now()
		if err := openForwards(m, f); err != nil {
			return errors.Join(err, ignoreMissing(os.Remove(path)))
		}
		return nil
	})
}

func openForwards(m sh.Machine, f forwardRecord) error {
	magi, err := magiLink()
	if err != nil {
		return err
	}
	if err := store.WriteJSON(f.path, f); err != nil {
		return err
	}
	rex := sh.Rex{Machine: m}
	if f.Tab, err = rex.Start("magi", "ports · "+f.Project, m.Home(), []string{magi, "forwards", "follow", f.Session}, false); err != nil {
		return err
	}
	status, err := rex.Status()
	if err == nil {
		f.Instance = status.Instance
		err = store.WriteJSON(f.path, f)
	}
	if err != nil {
		return errors.Join(err, rex.Stop(f.Tab))
	}
	return nil
}

func closeForwards(m sh.Machine, session string) error {
	return holdForwards(func() error { return stopForwards(m, session) })
}

func stopForwards(m sh.Machine, session string) error {
	path, err := store.SessionPath("forwards", session, ".json")
	if err != nil {
		return err
	}
	f, err := readForward(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := (sh.Rex{Machine: m}).Stop(f.Tab); err != nil {
		return fmt.Errorf("stopping the forward for session %s: %w", store.ShortID(session), err)
	}
	state, err := forwardStatePath(session)
	if err != nil {
		return err
	}
	if err := errors.Join(ignoreMissing(os.Remove(path)), ignoreMissing(os.Remove(state))); err != nil {
		return err
	}
	if err := (sh.Rex{Machine: m}).CloseOrphanedForwards(f.Host, f.RexSession); err != nil {
		return fmt.Errorf("closing forwards left on %s: %w", f.Host, err)
	}
	return nil
}

func closeLocalForwards(session string) error {
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	return errors.Join(closeForwards(local, session), unshareAgent(local, session))
}

func restoreForwards() error {
	return holdForwards(func() error {
		records, err := listForwards()
		if err != nil || len(records) == 0 {
			return err
		}
		m, err := sh.NewLocal(context.Background())
		if err != nil {
			return err
		}
		rex := sh.Rex{Machine: m}
		if _, err := rex.Status(); sh.ExitCode(err) == 4 {
			return nil
		}
		var errs []error
		for _, f := range records {
			up, err := forwarding(rex, f)
			if err != nil || up {
				errs = append(errs, err)
				continue
			}
			errs = append(errs, rex.Discard(f.Tab), openForwards(m, f))
		}
		return errors.Join(errs...)
	})
}

func keepForwards(ctx context.Context, logger *log.Logger) {
	local, err := sh.NewLocal(ctx)
	if err != nil {
		logger.Print(err)
		return
	}
	said := ""
	for wait := time.Second; ; {
		started := time.Now()
		if err := followClosings(sh.Rex{Machine: local}, logger); err != nil && ctx.Err() == nil && err.Error() != said {
			said = err.Error()
			logger.Printf("following Rex's events for port forwards stopped: %v", err)
		}
		if time.Since(started) > time.Minute {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = min(2*wait, 30*time.Second)
	}
}

func followClosings(rex sh.Rex, logger *log.Logger) error {
	events := rex.Events("--all", "--json")
	out, err := events.StdoutPipe()
	if err != nil {
		return err
	}
	if err := events.Start(); err != nil {
		return err
	}
	defer func() {
		events.Process.Kill()
		events.Wait()
	}()
	restore := func() {
		if err := restoreForwards(); err != nil {
			logger.Printf("restoring port forwards failed: %v", err)
		}
	}
	restore()
	catchUp := time.AfterFunc(forwardSubscribing, restore)
	defer catchUp.Stop()
	scanner := bufio.NewScanner(out)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var e rexEvent
		if json.Unmarshal(scanner.Bytes(), &e) == nil && closesAForward(e) {
			restore()
		}
	}
	return cmp.Or(scanner.Err(), errors.New("rex events stopped"))
}

func closesAForward(e rexEvent) bool {
	event := e.Payload.Event
	closed := e.Type == "session_destroyed" || e.Type == "session_event" && (event.Type == "block_closed" || event.Type == "window_closed")
	if !closed {
		return false
	}
	records, err := listForwards()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(records, func(f forwardRecord) bool {
		return f.Tab.Session == e.Payload.SessionID && (e.Type == "session_destroyed" || event.Payload.BlockID == f.Tab.Block || event.Payload.WindowID == f.Tab.Window)
	})
}

func forwarding(rex sh.Rex, f forwardRecord) (bool, error) {
	running, err := rex.Running(f.Tab)
	if err != nil || !running {
		return false, err
	}
	status, err := rex.Status()
	return status.Instance == f.Instance, err
}

func listForwards() ([]forwardRecord, error) {
	dir, err := store.Dir("forwards")
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var records []forwardRecord
	for _, path := range paths {
		if f, err := readForward(path); err == nil {
			records = append(records, f)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Started.Before(records[j].Started) })
	return records, nil
}

func localhosts(ports []int) []string {
	listed := make([]string, len(ports))
	for i, port := range ports {
		listed[i] = fmt.Sprintf("localhost:%d", port)
	}
	return listed
}

func closeForwardsOn(m sh.Machine, session string) error {
	if _, err := sh.Run(m, closeForwardsScript, session); err != nil {
		return fmt.Errorf("%s was forwarding this session's ports and still is: %w", m.Name(), err)
	}
	return nil
}

func reportForwards(w io.Writer, m sh.Machine) error {
	records, err := listForwards()
	if err != nil || len(records) == 0 {
		return err
	}
	rex := sh.Rex{Machine: m}
	fmt.Fprintln(w, "Ports forwarded to sessions that moved away; each closes when its session moves on:")
	for _, f := range records {
		up, err := forwarding(rex, f)
		if err != nil {
			return err
		}
		var state forwardState
		if path, err := forwardStatePath(f.Session); err == nil {
			store.ReadJSON(path, &state)
		}
		ports := localhosts(state.Forwarded)
		switch {
		case !up:
			fmt.Fprintf(w, "  %s on %s  stopped\n", store.ShortID(f.Session), f.Host)
		case len(ports) > 0:
			fmt.Fprintf(w, "  %s on %s  %s  forwarding\n", store.ShortID(f.Session), f.Host, strings.Join(ports, ", "))
		case len(state.Busy) > 0:
			fmt.Fprintf(w, "  %s on %s  nothing forwarded\n", store.ShortID(f.Session), f.Host)
		default:
			fmt.Fprintf(w, "  %s on %s  waiting for a program there to listen on a port\n", store.ShortID(f.Session), f.Host)
		}
		for _, port := range localhosts(state.Busy) {
			fmt.Fprintf(w, "      %s is busy here, so it isn't forwarded\n", port)
		}
	}
	fmt.Fprintln(w)
	return nil
}
