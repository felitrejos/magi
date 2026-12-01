package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

func busyError(session string) error {
	id := store.ShortID(session)
	return fmt.Errorf("session %s is in the middle of a turn or waiting on the user, so it wasn't moved; run magi wait %s as a background shell command, then move it if that says it's idle, or ask the user to answer it first if that says it's waiting on them", id, id)
}

func pushHere(m Move) (Result, error) {
	if !store.SessionIDPattern.MatchString(m.Session.ID) {
		return Result{}, fmt.Errorf("%q is not a session id", m.Session.ID)
	}
	host, err := loadHost(m.HostName)
	if err != nil {
		return Result{}, err
	}
	unlock, err := lockMove(m.Session.ID)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := recoverBefore(m.Session.ID, true); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return Result{}, err
	}
	s, err := findLocalSession(local, m.Session.ID)
	if err != nil {
		return Result{}, err
	}
	m.Kind, m.Host, m.Session = "push", host, s
	m.Retire = func() (int, error) {
		finish, cancel := context.WithTimeout(context.Background(), finishBudget)
		defer cancel()
		return retire(local.With(finish), m.HostName, s.ID, s.Transcript, 0)
	}
	return m.Run(context.Background())
}

func lockMove(sessionID string) (func(), error) {
	path, err := store.SessionPath("armed", sessionID, ".lock")
	if err != nil {
		return nil, err
	}
	return store.Lock(path, fmt.Errorf("session %s is already being moved", store.ShortID(sessionID)))
}

func findLocalSession(local *sh.Local, id string) (remoteSession, error) {
	s, err := findSession(local, id)
	if !errors.Is(err, errNoSession) {
		return s, err
	}
	if live, _ := liveSessions(local); slices.ContainsFunc(live, func(l liveSession) bool { return l.SessionID == id }) {
		return s, fmt.Errorf("session %s hasn't started a conversation yet, so there's nothing to move", store.ShortID(id))
	}
	return s, fmt.Errorf("no Claude Code session %s on %s", id, local.Name())
}
