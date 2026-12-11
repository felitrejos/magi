// Package antigravity is the [harness.Agent] for Antigravity: its CLI, agy,
// and its desktop app.
//
// agy keeps each conversation in a SQLite database at
// ~/.gemini/antigravity-cli/conversations/<id>.db, and a summary of every
// conversation, with whether it is running and its folders, in
// conversation_summaries.db there. A conversation is open while a process
// holds a lock on presence/<id>.lock there: the agy process that runs it.
// The desktop app keeps its own conversations the same way in
// ~/.gemini/antigravity, where one app process holds every open
// conversation's lock. Neither format is documented, so magi reads only
// these few fields, read-only, with sqlite3 or else Python's sqlite3
// module.
package antigravity

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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

// H is the Antigravity agent.
var H Harness

// Harness is the type of [H].
type Harness struct{}

// Name returns "agy".
func (Harness) Name() string { return name }

// Product returns "Antigravity".
func (Harness) Product() string { return "Antigravity" }

// WatchScript defines the watcher's functions for Antigravity. agy_watch
// looks up which conversations agy or the desktop app holds open every 15
// ticks and whenever a file is added to or removed from either presence
// folder, and reads their state again whenever the size or exact
// modification time of a summary database, a held conversation's database
// or their write-ahead logs changes. It adds the pid of each agy process
// that has a conversation open to $roots. agy_places places each
// conversation the desktop app has open in that app.
func (Harness) WatchScript() string { return functions }

// Traits returns agy's traits, none of which magi works around yet.
func (Harness) Traits() harness.Traits { return harness.Traits{} }

// IsAgent reports whether the process is agy.
func (Harness) IsAgent(argv0, _ string) bool {
	return path.Base(argv0) == name
}

// Decode reads one line agy_live printed: the conversation id, the pid of
// the agy process that has it open, its state, when that last changed,
// that process's start time and folder, the folders the desktop app
// records for a conversation it has open, a JSON list of URLs, and the
// conversation's title, separated by tabs. The pid is 0, and the start
// time and process folder empty, for the desktop app's conversations,
// whose one app process serves them all, and such a conversation is in
// the first folder the app records when that's a local one. The state is empty on a
// machine with neither sqlite3 nor Python to read it with, and the time is
// unset while agy records none, as during a headless turn.
func (Harness) Decode(line []byte) (harness.Session, error) {
	fields := strings.SplitN(strings.TrimSuffix(string(line), "\n"), "\t", 8)
	if len(fields) != 8 {
		return harness.Session{}, fmt.Errorf("want 8 fields, got %d", len(fields))
	}
	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return harness.Session{}, err
	}
	s := harness.Session{Harness: name, ID: fields[0], Name: fields[7], PID: pid, Status: fields[2], Started: fields[4], Cwd: fields[5]}
	if at, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", fields[3]); err == nil && at.Unix() > 0 {
		s.StatusAt = at.UnixMilli()
	}
	if fields[6] != "" {
		var folders []string
		if err := json.Unmarshal([]byte(fields[6]), &folders); err != nil {
			return harness.Session{}, fmt.Errorf("folders %q: %w", fields[6], err)
		}
		if len(folders) > 0 {
			if u, err := url.Parse(folders[0]); err == nil && u.Scheme == "file" {
				s.Cwd = u.Path
			}
		}
	}
	return s, nil
}

// Live lists the conversations agy or the desktop app has open on m, and
// an error naming any it couldn't read.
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

// Find finds conversation id's database on m, the CLI's or the desktop
// app's, and whether agy or the app has it open.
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
