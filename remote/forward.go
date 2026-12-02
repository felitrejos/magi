package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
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
	Window     string    `json:"window"`
	Ports      []int     `json:"ports"`
	Started    time.Time `json:"started"`
	sh.KeptTab
}

type forwardState struct {
	Forwarded []int `json:"forwarded"`
	Busy      []int `json:"busy,omitempty"`
}

func forwarded(session string) bool {
	path, err := forwardPath(session)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

func forwardPath(session string) (string, error) {
	return store.SessionPath("forwards", session, ".json")
}

func forwardStatePath(session string) (string, error) {
	return store.SessionPath("forwards", session, ".ports")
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

func currentForward(session string) *forwardRecord {
	path, err := forwardPath(session)
	if err != nil {
		return nil
	}
	f, err := readForward(path)
	if err != nil {
		return nil
	}
	return &f
}

func startForwards(m sh.Machine, f forwardRecord) error {
	return store.Hold(m.Context(), "forwards.lock", func() error {
		if err := stopForwards(m, f.Session); err != nil {
			return err
		}
		path, err := forwardPath(f.Session)
		if err != nil {
			return err
		}
		f.path, f.Started = path, time.Now()
		if err := store.WriteJSON(path, f); err != nil {
			return err
		}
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
	_, err = sh.Rex{Machine: m}.Keep(&f.KeptTab, "magi", "ports · "+f.Project, m.Home(), []string{magi, "forwards", "follow", f.Session}, false, func() error {
		return store.WriteJSON(f.path, f)
	})
	return err
}

func closeForwards(m sh.Machine, session string) error {
	return store.Hold(m.Context(), "forwards.lock", func() error { return stopForwards(m, session) })
}

func stopForwards(m sh.Machine, session string) error {
	path, err := forwardPath(session)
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
	return closeSessionForwards(local, session)
}

func closeSessionForwards(m sh.Machine, session string) error {
	return errors.Join(closeForwards(m, session), unshareAgent(m, session))
}

const forwardsBudget = 30 * time.Second

func restoreForwards() error {
	return store.Hold(context.Background(), "forwards.lock", func() error {
		records, err := listForwards()
		if err != nil || len(records) == 0 {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), forwardsBudget)
		defer cancel()
		m, err := sh.NewLocal(ctx)
		if err != nil {
			return err
		}
		if _, err := (sh.Rex{Machine: m}).Status(); sh.ExitCode(err) == sh.RexUnreachable {
			return nil
		}
		var errs []error
		for _, f := range records {
			errs = append(errs, openForwards(m, f))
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
	rex, said := sh.Rex{Machine: local}, ""
	retrying(ctx, func() error { return followClosings(rex, logger) }, func(err error, _ time.Duration) bool {
		if err != nil && err.Error() != said {
			said = err.Error()
			logger.Printf("following Rex's events for port forwards stopped: %v", err)
		}
		return true
	})
}

func retrying(ctx context.Context, try func() error, again func(err error, wait time.Duration) bool) {
	for wait := time.Second; ; wait = min(2*wait, 30*time.Second) {
		started := time.Now()
		err := try()
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			wait = time.Second
		}
		if !again(err, wait) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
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
	var (
		failing sync.Mutex
		said    string
		stopped bool
		last    time.Time
		retry   *time.Timer
	)
	restore := func() {
		err := restoreForwards()
		failing.Lock()
		defer failing.Unlock()
		if err == nil || stopped {
			said = ""
			return
		}
		if err.Error() != said {
			said = err.Error()
			logger.Printf("restoring port forwards failed, trying again every %s: %v", forwardRecheck, err)
		}
		retry.Reset(forwardRecheck)
	}
	reopen := func() {
		failing.Lock()
		last = time.Now()
		failing.Unlock()
		restore()
	}
	retry = time.AfterFunc(time.Hour, reopen)
	retry.Stop()
	defer func() {
		failing.Lock()
		defer failing.Unlock()
		stopped = true
		retry.Stop()
	}()
	restoreSoon := func() {
		failing.Lock()
		wait := forwardRecheck - time.Since(last)
		if wait > 0 {
			retry.Reset(wait)
		}
		failing.Unlock()
		if wait <= 0 {
			reopen()
		}
	}
	restore()
	catchUp := time.AfterFunc(forwardSubscribing, restore)
	defer catchUp.Stop()
	err = readEvents(out, func(e rexEvent) {
		if closesAForward(e) {
			restoreSoon()
		}
	})
	return cmp.Or(err, errors.New("rex events stopped"))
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
		up, err := rex.Alive(f.KeptTab)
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
