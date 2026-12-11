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
folders) agy_sql "$agy_cli/conversation_summaries.db" "select workspace_uris from conversation_summaries where conversation_id = '$2'" ;;
recorded) agy_sql "$agy_cli/conversation_summaries.db" "select status, last_user_input_time from conversation_summaries where conversation_id = '$2'" ;;
esac`
)

const name = "agy"

func program(m sh.Machine) string { return m.Program(name) }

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
// conversation the desktop app has open in that app, and agy_holders
// prints the processes that have a conversation open in agy.
func (Harness) WatchScript() string { return functions }

// Traits returns agy's traits: setup checks agy's login with agy login
// --status. A conversation in the desktop app runs magi's tools in the
// app's shared server, so magi never forwards the SSH agent it finds
// there.
func (Harness) Traits() harness.Traits { return harness.Traits{LoginCheck: "login --status"} }

// IsAgent reports whether the process is agy.
func (Harness) IsAgent(argv0, _ string) bool {
	return path.Base(argv0) == name
}

// Decode reads one line agy_live printed: the conversation id, the pid of
// the agy process that has it open, its state, when that last changed,
// when the user last sent it a prompt, which starts its latest turn, that
// process's start time and folder, the folders the desktop app
// records for a conversation it has open, a JSON list of URLs, and the
// conversation's title, separated by tabs. The pid is 0, and the start
// time and process folder empty, for the desktop app's conversations,
// whose one app process serves them all, and such a conversation is in
// the first folder the app records when that's a local one. The state is empty on a
// machine with neither sqlite3 nor Python to read it with, and the time is
// unset while agy records none, as during a headless turn.
func (Harness) Decode(line []byte) (harness.Session, error) {
	fields := strings.SplitN(strings.TrimSuffix(string(line), "\n"), "\t", 9)
	if len(fields) != 9 {
		return harness.Session{}, fmt.Errorf("want 9 fields, got %d", len(fields))
	}
	pid, err := strconv.Atoi(fields[1])
	if err != nil {
		return harness.Session{}, err
	}
	s := harness.Session{Harness: name, ID: fields[0], Name: fields[8], PID: pid, Status: fields[2], StatusAt: unixMilli(fields[3]), TurnAt: unixMilli(fields[4]), Started: fields[5], Cwd: fields[6]}
	if pid == 0 {
		s.Refusal = "the Antigravity app has it open, and magi can't quit the app's conversations"
	}
	if fields[7] != "" {
		folders, err := localFolders(fields[7])
		if err != nil {
			return harness.Session{}, err
		}
		if len(folders) > 0 {
			s.Cwd = folders[0]
		}
	}
	return s, nil
}

func timestamp(text string) (time.Time, bool) {
	at, err := time.Parse("2006-01-02 15:04:05.999999999-07:00", strings.TrimSpace(text))
	return at, err == nil && at.Unix() > 0
}

func unixMilli(text string) int64 {
	if at, ok := timestamp(text); ok {
		return at.UnixMilli()
	}
	return 0
}

func localFolders(uris string) ([]string, error) {
	var listed []string
	if err := json.Unmarshal([]byte(uris), &listed); err != nil {
		return nil, fmt.Errorf("folders %q: %w", uris, err)
	}
	folders := make([]string, len(listed))
	for i, folder := range listed {
		if u, err := url.Parse(folder); err == nil && u.Scheme == "file" {
			folders[i] = u.Path
		}
	}
	return folders, nil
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
// app's, and whether agy or the app has it open, which is also the state
// it records.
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
		f.Live, f.Cwd, f.Recorded = &s, s.Cwd, s
		return f, nil
	}
	out, err = sh.Run(m, script, "recorded", id)
	status, turn, _ := strings.Cut(strings.TrimSpace(string(out)), "|")
	f.Recorded = harness.Session{Harness: name, ID: id, Status: map[string]string{"CASCADE_RUN_STATUS_RUNNING": "busy", "CASCADE_RUN_STATUS_IDLE": "idle"}[status], TurnAt: unixMilli(turn)}
	return f, err
}
