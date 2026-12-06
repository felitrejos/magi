package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

type busySession string

func (s busySession) Error() string {
	id := store.ShortID(string(s))
	return fmt.Sprintf("session %s is in the middle of a turn or waiting on the user, so it wasn't moved; run magi wait %s as a background shell command, then move it if that says it's idle, or ask the user to answer it first if that says it's waiting on them", id, id)
}

func moveBetween(here, from, to string, m Move) (Result, error) {
	switch here {
	case from:
		m.HostName = to
		return pushHere(m)
	case to:
		m.HostName = from
		return pullHere(m)
	}
	m.Kind, m.HostName, m.Target = "relay", from, to
	return moveHere(context.Background(), m)
}

func pushHere(m Move) (Result, error) {
	m.Kind = "push"
	return moveHere(context.Background(), m)
}

func pullHere(m Move) (Result, error) {
	m.Kind = "pull"
	return moveHere(context.Background(), m)
}

func moveHere(ctx context.Context, m Move) (Result, error) {
	var err error
	if m.Host, err = loadHost(m.HostName); err != nil {
		return Result{}, err
	}
	if m.Kind == "relay" {
		if m.TargetHost, err = loadHost(m.Target); err != nil {
			return Result{}, err
		}
	}
	unlock, err := lockMove(m.Session.ID)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	from := m.HostName
	if m.Kind == "push" {
		from = ""
	}
	if err := recoverBefore(m.Session.ID, from); err != nil {
		return Result{}, err
	}
	return m.Run(ctx)
}

func lockMove(sessionID string) (func(), error) {
	path, err := store.SessionPath("armed", sessionID, ".lock")
	if err != nil {
		return nil, err
	}
	return store.Lock(path, fmt.Errorf("session %s is already being moved", store.ShortID(sessionID)))
}

func findLocalSession(local *sh.Local, id string) (harness.Found, error) {
	s, err := findSession(local, id)
	if !errors.Is(err, harness.ErrNoSession) {
		return s, err
	}
	if live, _ := claude.H.Live(local); slices.ContainsFunc(live, func(l harness.Session) bool { return l.ID == id }) {
		return s, fmt.Errorf("session %s hasn't started a conversation yet, so there's nothing to move", store.ShortID(id))
	}
	return s, fmt.Errorf("no Claude Code session %s on %s", id, local.Name())
}
