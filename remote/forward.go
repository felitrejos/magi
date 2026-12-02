package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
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
	Server     string    `json:"server"`
	RexSession string    `json:"rex_session"`
	Ports      []int     `json:"ports"`
	Tab        sh.Tab    `json:"tab"`
	Instance   string    `json:"instance"`
	Started    time.Time `json:"started"`
}

func rexServer(h Host) string {
	return "ssh://" + h.SSH
}

func (f forwardRecord) command() []string {
	args := []string{"rex", "-S", f.Server, "forward", "new", "-s", f.RexSession}
	for _, port := range f.Ports {
		p := strconv.Itoa(port)
		args = append(args, "-L", p+":localhost:"+p)
	}
	return args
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
	if f.Server == "" {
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
		return openForwards(m, f)
	})
}

func openForwards(m sh.Machine, f forwardRecord) error {
	rex := sh.Rex{Machine: m}
	var err error
	if f.Tab, err = rex.Start("magi", "ports · "+f.Project, m.Home(), f.command(), false); err != nil {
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
	if err := os.Remove(path); err != nil {
		return err
	}
	if err := (sh.Rex{Machine: m, Server: f.Server}).CloseOrphanedForwards(f.RexSession); err != nil {
		return fmt.Errorf("closing forwards left on %s: %w", f.Host, err)
	}
	return nil
}

func closeLocalForwards(session string) error {
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	return closeForwards(local, session)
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
		state := "stopped"
		if up {
			state = "forwarding"
		}
		ports := make([]string, len(f.Ports))
		for i, port := range f.Ports {
			ports[i] = fmt.Sprintf("localhost:%d", port)
		}
		fmt.Fprintf(w, "  %s on %s  %s  %s\n", store.ShortID(f.Session), f.Host, strings.Join(ports, ", "), state)
	}
	fmt.Fprintln(w)
	return nil
}
