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
	m.HostName, m.Target = from, to
	return relayHere(m)
}

func pushHere(m Move) (Result, error) {
	host, err := loadHost(m.HostName)
	if err != nil {
		return Result{}, err
	}
	unlock, err := lockMove(m.Session.ID)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := recoverBefore(m.Session.ID, ""); err != nil {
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

func relayHere(m Move) (Result, error) {
	host, err := loadHost(m.HostName)
	if err != nil {
		return Result{}, err
	}
	target, err := loadHost(m.Target)
	if err != nil {
		return Result{}, err
	}
	unlock, err := lockMove(m.Session.ID)
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	if err := recoverBefore(m.Session.ID, m.HostName); err != nil {
		return Result{}, err
	}
	host.Secrets = slices.DeleteFunc(host.Secrets, func(pattern string) bool { return !slices.Contains(target.Secrets, pattern) })
	m.Kind, m.Host, m.TargetHost = "relay", host, target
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
