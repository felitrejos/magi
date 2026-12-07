package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var harnesses = []harness.Harness{claude.H, codex.H}

func harnessNamed(name string) (harness.Harness, bool) {
	for _, h := range harnesses {
		if h.Name() == name {
			return h, true
		}
	}
	return nil, false
}

func delegatorNamed(name string) (harness.Delegator, error) {
	return named[harness.Delegator](name, "isn't one magi delegates to")
}

func clientNamed(name string) (harness.Client, error) {
	return named[harness.Client](name, "doesn't run magi's tools")
}

func moverNamed(name string) (harness.Mover, error) {
	return named[harness.Mover](name, "isn't one magi moves sessions of")
}

func named[T harness.Harness](name, refusal string) (T, error) {
	var names []string
	for _, h := range harnesses {
		if t, ok := h.(T); ok {
			if h.Name() == name {
				return t, nil
			}
			names = append(names, h.Name())
		}
	}
	var none T
	return none, fmt.Errorf("agent %q %s; use %s", name, refusal, strings.Join(names, " or "))
}

func agentsOn(m sh.Machine) []harness.Harness {
	var on []harness.Harness
	for _, h := range harnesses {
		if m.Program(h.Name()) != "" {
			on = append(on, h)
		}
	}
	return on
}

func clientsOn(m sh.Machine) []harness.Client {
	var on []harness.Client
	for _, h := range agentsOn(m) {
		if c, ok := h.(harness.Client); ok {
			on = append(on, c)
		}
	}
	return on
}

func clientsToSetUp(m sh.Machine) []harness.Client {
	_, here := m.(*sh.Local)
	return slices.DeleteFunc(clientsOn(m), func(c harness.Client) bool { return here && !c.InstallsHere() })
}

func isAgent(argv0, script string) bool {
	return slices.ContainsFunc(harnesses, func(h harness.Harness) bool { return h.IsAgent(argv0, script) })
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
