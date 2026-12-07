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

func stopAtTurnEnd(mover harness.Mover, r sh.Machine, s harness.Found, out io.Writer) (stopped bool, err error) {
	if s.Live == nil {
		return false, nil
	}
	told := false
	for {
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
