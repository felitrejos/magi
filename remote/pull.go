package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

const pullBudget = 3 * time.Minute

var (
	turnWait    = 30 * time.Minute
	turnEndPoll = 2 * time.Second
)

func stopAtTurnEnd(mover harness.Harness, r sh.Machine, s harness.Found, since int64, stillWanted func() error, out io.Writer) (stopped bool, err error) {
	told := false
	for {
		if stillWanted != nil {
			if err := stillWanted(); err != nil {
				return false, err
			}
		}
		if since != 0 {
			f, err := findSession(r, s.ID)
			if err != nil {
				return false, err
			}
			if _, err := turnEnded(f, since); err != nil {
				return false, err
			}
			s.Live = f.Live
		}
		if s.Live == nil {
			return false, nil
		}
		stopped, err := mover.StopIfIdle(r, *s.Live)
		if !errors.Is(err, harness.ErrBusy) {
			return stopped, err
		}
		if !told && out != nil {
			fmt.Fprintf(out, "Waiting for the session on %s to finish its turn...\n", r.Name())
			told = true
		}
		select {
		case <-r.Context().Done():
			return false, fmt.Errorf("the session on %s was still busy", r.Name())
		case <-time.After(turnEndPoll):
		}
	}
}
