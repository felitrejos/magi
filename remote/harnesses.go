package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/antigravity"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var harnesses = []harness.Agent{claude.H, codex.H, antigravity.H}

func harnessNamed(name string) (harness.Agent, error) {
	for _, h := range harnesses {
		if h.Name() == name {
			return h, nil
		}
	}
	return nil, fmt.Errorf("magi doesn't know the agent %q; use %s", name, agentList(harness.Agent.Name, "or"))
}

func agentList(name func(harness.Agent) string, conj string) string {
	var names []string
	for _, h := range harnesses {
		names = append(names, name(h))
	}
	return list(names, conj)
}

func agentsOn(m sh.Machine) []harness.Agent {
	var on []harness.Agent
	for _, h := range harnesses {
		if m.Program(h.Name()) != "" {
			on = append(on, h)
		}
	}
	return on
}

func isAgent(argv0, script string) bool {
	return slices.ContainsFunc(harnesses, func(h harness.Agent) bool { return h.IsAgent(argv0, script) })
}

func liveSessions(m sh.Machine) (all []harness.Session, unread map[string]error) {
	unread = map[string]error{}
	for _, h := range harnesses {
		sessions, err := h.Live(m)
		if err != nil {
			unread[h.Name()] = err
		}
		all = append(all, sessions...)
	}
	return all, unread
}

func busySessions(m sh.Machine) (int, error) {
	sessions, unread := liveSessions(m)
	n := 0
	for _, s := range sessions {
		if s.Status == "busy" && !strings.Contains(s.Cwd, "/.magi/tasks/") {
			n++
		}
	}
	return n, unreadable(unread)
}

func unreadable(unread map[string]error) error {
	var errs []error
	for _, h := range harnesses {
		if err := unread[h.Name()]; err != nil {
			errs = append(errs, fmt.Errorf("%s sessions couldn't be read: %w", h.Product(), err))
		}
	}
	return errors.Join(errs...)
}

func findSession(m sh.Machine, id string) (harness.Found, error) {
	if !store.SessionIDPattern.MatchString(id) {
		return harness.Found{}, fmt.Errorf("%q is not a session id", id)
	}
	for _, h := range harnesses {
		if f, err := h.Find(m, id); !errors.Is(err, harness.ErrNoSession) {
			return f, err
		}
	}
	return harness.Found{ID: id}, fmt.Errorf("%w %s on %s", harness.ErrNoSession, id, m.Name())
}
