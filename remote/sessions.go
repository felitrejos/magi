package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const maxDiff = 60_000

const diffScript = `cd -- "$1" || exit
git diff HEAD -- 2>/dev/null || git diff --
git ls-files --others --exclude-standard | sed 's/^/new file: /'`

type machineSessions struct {
	Name     string
	Machine  sh.Machine
	Sessions []harness.Session
	Err      error
	Unread   map[string]error
}

func everySession(ctx context.Context) ([]machineSessions, error) {
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return nil, err
	}
	all := []machineSessions{{Name: local.Name(), Machine: local}}
	cfg, _, err := loadMachines()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, name := range cfg.Order {
		all = append(all, machineSessions{Name: name})
	}
	var wg sync.WaitGroup
	for i := range all {
		wg.Go(func() {
			m := &all[i]
			if m.Machine == nil {
				probe, cancel := context.WithTimeout(ctx, reachWait)
				defer cancel()
				r, err := newRemote(probe, cfg.Hosts[m.Name])
				if err != nil {
					m.Err = err
					return
				}
				m.Machine = r
			}
			sessions, unread := liveSessions(m.Machine)
			if len(sessions) == 0 && len(unread) == len(harnesses) {
				m.Err = unreadable(unread)
			} else {
				m.Sessions, m.Unread = sessions, unread
			}
			m.Machine = m.Machine.With(ctx)
		})
	}
	wg.Wait()
	for _, name := range slices.Sorted(maps.Keys(cfg.Unusable)) {
		all = append(all, machineSessions{Name: name, Err: cfg.Unusable[name]})
	}
	return all, nil
}

func describeSessions(all []machineSessions) string {
	var b strings.Builder
	var waiting, unchecked []string
	for _, m := range all {
		if m.Err != nil || len(m.Unread) > 0 {
			unchecked = append(unchecked, m.Name)
		}
		for _, s := range m.Sessions {
			if s.Status != "waiting" {
				continue
			}
			waiting = append(waiting, sessionLabel(m.Name, s)+waitingOn(s))
		}
	}
	switch {
	case len(waiting) > 0:
		fmt.Fprintf(&b, "Waiting on you: %s.", strings.Join(waiting, ", "))
	case len(unchecked) == 0:
		fmt.Fprint(&b, "Nothing is waiting on you.")
	default:
		fmt.Fprint(&b, "Nothing that magi could check is waiting on you.")
	}
	if len(unchecked) > 0 {
		fmt.Fprintf(&b, " Not checked: %s.", strings.Join(unchecked, ", "))
	}
	fmt.Fprintln(&b)
	for _, m := range all {
		if m.Err != nil {
			fmt.Fprintf(&b, "%s: not reachable (%v)\n", m.Name, m.Err)
			continue
		}
		if len(m.Unread) > 0 {
			fmt.Fprintf(&b, "%s: %v\n", m.Name, unreadable(m.Unread))
		}
		if len(m.Sessions) == 0 {
			if len(m.Unread) == 0 {
				fmt.Fprintf(&b, "%s: no sessions running\n", m.Name)
			}
			continue
		}
		fmt.Fprintf(&b, "%s:\n", m.Name)
		for _, s := range m.Sessions {
			line := fmt.Sprintf("  %s  %s  %s  %s", store.ShortID(s.ID), s.Title(), s.Status+waitingOn(s), s.Cwd)
			if link := s.Link; link != "" {
				line += "  " + link
			}
			if h, err := harnessNamed(s.Harness); err == nil && s.Harness != claude.H.Name() {
				line += "  " + h.Product()
			}
			if s.Refusal != "" {
				line += "  can't move: " + s.Refusal
			}
			fmt.Fprintln(&b, line)
		}
	}
	return b.String()
}

func sessionLabel(machine string, s harness.Session) string {
	return s.Title() + " (" + store.ShortID(s.ID) + ") on " + machine
}

func waitingOn(s harness.Session) string {
	if s.WaitingFor == "" {
		return ""
	}
	return " (" + s.WaitingFor + ")"
}

func findAnySession(all []machineSessions, query string) (machineSessions, harness.Session, error) {
	var matches []string
	var foundOn machineSessions
	var found harness.Session
	for _, m := range all {
		for _, s := range m.Sessions {
			if strings.HasPrefix(s.ID, query) || strings.HasPrefix(store.ShortID(s.ID), query) || len(query) >= 4 && strings.Contains(strings.ToLower(s.Title()), strings.ToLower(query)) {
				matches = append(matches, sessionLabel(m.Name, s))
				foundOn, found = m, s
			}
		}
	}
	switch len(matches) {
	case 0:
		return foundOn, found, fmt.Errorf("no running session matches %q", query)
	case 1:
		return foundOn, found, nil
	}
	slices.Sort(matches)
	return foundOn, found, fmt.Errorf("%q matches more than one session: %s", query, strings.Join(matches, ", "))
}

func waitSession(query string, every time.Duration) (string, error) {
	all, err := everySession(context.Background())
	if err != nil {
		return "", err
	}
	m, s, err := findAnySession(all, query)
	if err != nil {
		return "", err
	}
	for failures := 0; s.Status == "busy"; {
		time.Sleep(every)
		if all, err = everySession(context.Background()); err != nil {
			return "", err
		}
		found := false
		for _, o := range all {
			if _, now, err := findAnySession([]machineSessions{o}, s.ID); err == nil && (!found || now.Status == "busy") {
				m, s, found = o, now, true
			}
		}
		if found {
			failures = 0
			continue
		}
		i := slices.IndexFunc(all, func(o machineSessions) bool { return o.Name == m.Name })
		if i < 0 {
			return sessionLabel(m.Name, s) + " ended.", nil
		}
		failed := cmp.Or(all[i].Err, all[i].Unread[s.Harness])
		if failed == nil {
			return sessionLabel(m.Name, s) + " ended.", nil
		}
		if failures++; failures >= waitFailures {
			return "", fmt.Errorf("%s couldn't be checked: %w", m.Name, failed)
		}
	}
	if s.Status == "waiting" {
		return sessionLabel(m.Name, s) + " is waiting on you" + waitingOn(s) + ".", nil
	}
	return sessionLabel(m.Name, s) + " is " + s.Status + ".", nil
}

func sessionDiff(m sh.Machine, s harness.Session) (string, error) {
	out, err := sh.Run(m, diffScript, s.Cwd)
	if err != nil {
		return "", err
	}
	text := string(out)
	if strings.TrimSpace(text) == "" {
		return "No uncommitted changes in " + s.Cwd, nil
	}
	if len(text) > maxDiff {
		text = "…(earlier part left out)\n" + strings.ToValidUTF8(text[len(text)-maxDiff:], "")
	}
	return text, nil
}

var errNotRunning = errors.New("isn't running")

func liveIn(machine, id string) (harness.Session, error) {
	path, err := livePath(machine)
	if err != nil {
		return harness.Session{}, err
	}
	var live liveMachine
	if err := store.ReadJSON(path, &live); err != nil {
		return harness.Session{}, err
	}
	if !live.Answering {
		return harness.Session{}, fmt.Errorf("%s isn't answering", machine)
	}
	for _, s := range live.Sessions {
		if s.ID == id {
			return harness.Session{ID: s.ID, Name: s.Title, Cwd: s.Folder, Status: s.State, Refusal: s.Refusal}, nil
		}
	}
	return harness.Session{}, fmt.Errorf("session %s %w on %s", store.ShortID(id), errNotRunning, machine)
}
