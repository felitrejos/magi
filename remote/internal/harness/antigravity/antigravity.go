// Package antigravity is the [harness.Agent] for Antigravity CLI, agy.
//
// agy keeps each conversation in a SQLite database at
// ~/.gemini/antigravity-cli/conversations/<id>.db, and a summary of every
// conversation, with whether it is running, in conversation_summaries.db
// there. A conversation is open while an agy process holds a lock on
// presence/<id>.lock there. Neither format is documented, so magi reads
// only these few fields, read-only, with sqlite3 or else Python's sqlite3
// module.
package antigravity

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var (
	//go:embed scripts/conversations.sh
	functions string
	script    = sh.ProcScript + functions + `case $1 in
live) agy_live ;;
find) agy_one "$2" ;;
esac`
)

const name = "agy"

// H is the Antigravity CLI agent.
var H Harness

// Harness is the type of [H].
type Harness struct{}

// Name returns "agy".
func (Harness) Name() string { return name }

// Product returns "Antigravity".
func (Harness) Product() string { return "Antigravity" }

// WatchScript defines the watcher's functions for agy. agy_watch looks up
// which conversations an agy process holds open every 15 ticks and
// whenever a file is added to or removed from the presence folder, and
// reads their state again whenever the size or exact modification time of
// agy's summary database, a held conversation's database or their
// write-ahead logs changes. It adds the pid of each agy process that has a
// conversation open to $roots.
func (Harness) WatchScript() string { return functions }

// Traits returns agy's traits, none of which magi works around yet.
func (Harness) Traits() harness.Traits { return harness.Traits{} }

// IsAgent reports whether the process is agy.
func (Harness) IsAgent(argv0, _ string) bool {
	return path.Base(argv0) == name
}

// Decode reads one line agy_live printed: the conversation id, the pid of
// the agy process that has it open, its state, when that last changed,
// that process's start time and its folder, separated by tabs. The state
// is empty on a machine with neither sqlite3 nor Python to read it with,
// and the time is unset while agy records none, as during a headless turn.
func (Harness) Decode(line []byte) (harness.Session, error) {
	fields := strings.SplitN(strings.TrimSuffix(string(line), "\n"), "\t", 6)
	if len(fields) != 6 {
		return harness.Session{}, fmt.Errorf("want 6 fields, got %d", len(fields))
	}
	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return harness.Session{}, err
	}
	s := harness.Session{Harness: name, ID: fields[0], PID: pid, Status: fields[2], Started: fields[4], Cwd: fields[5]}
	if at, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", fields[3]); err == nil && at.Unix() > 0 {
		s.StatusAt = at.UnixMilli()
	}
	return s, nil
}

// Live lists the conversations an agy process has open on m, and an error
// naming any it couldn't read.
func (h Harness) Live(m sh.Machine) ([]harness.Session, error) {
	out, err := sh.Run(m, script, "live")
	if err != nil {
		return nil, err
	}
	var sessions []harness.Session
	var unreadable []error
	for line := range bytes.Lines(out) {
		s, err := h.Decode(line)
		if err != nil {
			unreadable = append(unreadable, fmt.Errorf("unreadable conversation %q: %w", bytes.TrimSpace(line), err))
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions, errors.Join(unreadable...)
}

// Find finds conversation id's database on m, and whether an agy process
// has it open.
func (h Harness) Find(m sh.Machine, id string) (harness.Found, error) {
	f := harness.Found{Harness: name, ID: id}
	out, err := sh.Run(m, script, "find", id)
	if err != nil {
		return f, err
	}
	history, live, _ := strings.Cut(string(out), "\n")
	if history == "" {
		return f, fmt.Errorf("%w %s on %s", harness.ErrNoSession, id, m.Name())
	}
	f.History = history
	if live != "" {
		s, err := h.Decode([]byte(live))
		if err != nil {
			return f, fmt.Errorf("unreadable Antigravity conversation %s on %s: %w", id, m.Name(), err)
		}
		f.Live, f.Cwd = &s, s.Cwd
	}
	return f, nil
}
