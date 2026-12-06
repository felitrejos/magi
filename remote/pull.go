package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const pullBudget = 3 * time.Minute

var (
	turnWait    = 30 * time.Minute
	turnEndPoll = 2 * time.Second
)

func findSession(m sh.Machine, id string) (harness.Found, error) {
	if !store.SessionIDPattern.MatchString(id) {
		return harness.Found{}, fmt.Errorf("%q is not a session id", id)
	}
	return claude.H.Find(m, id)
}

func stopAtTurnEnd(r sh.Machine, s harness.Found, out io.Writer) error {
	if s.Live == nil {
		return nil
	}
	told := false
	for {
		_, err := claude.H.StopIfIdle(r, *s.Live)
		if !errors.Is(err, harness.ErrBusy) {
			return err
		}
		if !told && out != nil {
			fmt.Fprintf(out, "Waiting for the session on %s to finish its turn...\n", r.Name())
			told = true
		}
		select {
		case <-r.Context().Done():
			return fmt.Errorf("the session on %s was still busy", r.Name())
		case <-time.After(turnEndPoll):
		}
	}
}

func resumeCommand(program, sessionID, name, prompt string) []string {
	return []string{program, "--resume", sessionID, "--remote-control", name, prompt}
}
