package main

import (
	"errors"
	"fmt"
	"slices"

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

func isAgent(argv0, script string) bool {
	return slices.ContainsFunc(harnesses, func(h harness.Harness) bool { return h.IsAgent(argv0, script) })
}

func liveSessions(m sh.Machine) ([]harness.Session, error) {
	var all []harness.Session
	var errs []error
	for _, h := range harnesses {
		sessions, err := h.Live(m)
		all = append(all, sessions...)
		errs = append(errs, err)
	}
	return all, errors.Join(errs...)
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
