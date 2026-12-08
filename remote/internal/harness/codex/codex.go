// Package codex is the [harness.Delegator] for Codex CLI.
//
// Codex keeps each thread's history in a rollout file under
// $CODEX_HOME/sessions, which defaults to ~/.codex. A thread is running
// while a process, usually Codex's shared app-server daemon, holds the
// thread's lock under $CODEX_HOME/thread-writer-locks.
package codex

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var (
	// ThreadFunctions defines codex_watch, which a loop calls with its tick
	// count to keep $codex up to date: one "codex " line for each running
	// thread, for [Harness.Decode] to read. It finds running threads every
	// 15 ticks and reads only what changed in between. It also defines
	// codex_holders, which prints the processes that hold the thread it is
	// given, and codex_daemon, which succeeds when the process it is given
	// is Codex's shared background server. codex_watch also keeps
	// $codex_known, a line for each running thread with its id, what holds
	// it (daemon, app, other, tui, or tui-outside-rex for a TUI outside a
	// Rex pane), that holder's pid or 0, its Rex block or "-", and its
	// rollout; and $codex_own, the pids of the Codex TUIs that run their
	// thread themselves, as codex --no-daemon does, each after a space.
	// The functions need [sh.ProcScript].
	//
	//go:embed scripts/threads.sh
	ThreadFunctions string
	script          = sh.ProcScript + ThreadFunctions + `case $1 in
live) codex_live ;;
find) codex_one "$2" ;;
esac`
)

const name = "codex"

func program(m sh.Machine) string { return m.Program(name) }

// H is the Codex CLI harness.
var H Harness

// Harness is the type of [H].
type Harness struct{}

// Name returns "codex".
func (Harness) Name() string { return name }

// Product returns "Codex".
func (Harness) Product() string { return "Codex" }

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+`)

// AsksToTrustHooks is true: Codex asks before it runs a hook it hasn't
// seen, and again when the hook changes.
func (Harness) AsksToTrustHooks() bool { return true }

// SessionEnv is false: by default Codex runs a TUI's thread, and magi's
// MCP server for it, in a background server shared with other threads.
// Only a codex --no-daemon runs them in its own terminal's environment.
func (Harness) SessionEnv() bool { return false }

// UntestedFailsSetup is false: setup only warns about a Codex version magi
// wasn't tested with, since magi still shows its threads and delegates to
// it. Moving a thread with that version is refused all the same.
func (Harness) UntestedFailsSetup() bool { return false }

// Version reads the version codex --version prints on m.
func (h Harness) Version(m sh.Machine) (string, error) {
	return harness.ProgramVersion(h, m, versionPattern)
}

var programPattern = regexp.MustCompile(`^codex(-(x86_64|aarch64)-.*)?$`)

// IsAgent reports whether the process is Codex: its native program, under
// its own name or its release's, or the script the npm package runs it
// with.
func (Harness) IsAgent(argv0, script string) bool {
	return programPattern.MatchString(path.Base(argv0)) || strings.Contains(script, "/@openai/codex/")
}

type thread struct {
	ID           string `json:"id"`
	Cwd          string `json:"cwd"`
	Status       string `json:"status"`
	Interrupted  bool   `json:"interrupted"`
	At           string `json:"at"`
	TurnAt       string `json:"turnAt"`
	Holder       string `json:"holder"`
	PID          int    `json:"pid"`
	Name         string `json:"name"`
	Originator   string `json:"originator"`
	Source       string `json:"source"`
	ThreadSource string `json:"thread_source"`
	Forked       bool   `json:"forked"`
	Files        int    `json:"files"`
	Compressed   bool   `json:"compressed"`
}

func (t thread) session() harness.Session {
	s := harness.Session{Harness: name, ID: t.ID, Name: t.Name, Cwd: t.Cwd, Status: t.Status, Interrupted: t.Interrupted, Refusal: t.refusal()}
	if t.fromUser() {
		s.PID = t.PID
	}
	s.StatusAt, s.TurnAt = unixMilli(t.At), unixMilli(t.TurnAt)
	if t.Holder == "app" {
		s.HostSession = t.ID
	}
	return s
}

func (t thread) fromUser() bool {
	return t.ThreadSource == "" || t.ThreadSource == "user"
}

func unixMilli(timestamp string) int64 {
	at, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		return 0
	}
	return at.UnixMilli()
}

func (t thread) refusal() string {
	switch {
	case t.Compressed:
		return "Codex compressed its history"
	case !t.fromUser():
		return "Codex started it itself"
	case !t.terminal():
		return "it isn't a terminal Codex session"
	case t.Holder == "app":
		return "the ChatGPT app has it open; quit the app to move it"
	case t.Holder == "other":
		return "another Codex program has it open, such as an editor or codex exec; close it there first"
	case t.Holder == "tui-outside-rex":
		return "it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first"
	case t.Forked:
		return "it continues another session's history, as a fork or a rewind does"
	case t.Files > 1:
		return "Codex keeps its history in more than one file"
	}
	return ""
}

func (t thread) terminal() bool {
	return t.Originator == "codex-tui" || t.Source == "cli" && (t.Originator == "codex_cli_rs" || t.Originator == "")
}

// Decode reads one line codex_live printed.
func (Harness) Decode(line []byte) (harness.Session, error) {
	var t thread
	err := json.Unmarshal(line, &t)
	return t.session(), err
}

// Live lists the threads that a process holds on m, and an error naming
// any it couldn't read.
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
			unreadable = append(unreadable, fmt.Errorf("unreadable thread %q: %w", bytes.TrimSpace(line), err))
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions, errors.Join(unreadable...)
}

// Find finds thread id's rollout on m, and the folder of its latest turn.
func (h Harness) Find(m sh.Machine, id string) (harness.Found, error) {
	f := harness.Found{Harness: name, ID: id}
	rollout, s, held, err := h.thread(m, id)
	if err != nil {
		return f, err
	}
	f.History, f.Cwd, f.Name, f.Recorded = rollout, s.Cwd, s.Name, s
	if held {
		f.Live = &s
	}
	return f, nil
}

func (h Harness) thread(m sh.Machine, id string) (rollout string, s harness.Session, held bool, err error) {
	out, err := sh.Run(m, script, "find", id)
	if err != nil {
		return "", s, false, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return "", s, false, fmt.Errorf("%w %s on %s", harness.ErrNoSession, id, m.Name())
	}
	if s, err = h.Decode([]byte(lines[1])); err != nil {
		return "", s, false, fmt.Errorf("unreadable Codex thread %s on %s: %w", id, m.Name(), err)
	}
	return lines[0], s, len(lines) == 3, nil
}

// Refusal says why f can't move, or returns "" when it may: magi moves
// only a thread a person started in Codex's terminal app, whose whole
// history is in one plain rollout file. For a thread nothing holds, it
// reads that from the thread's rollout on m.
func (h Harness) Refusal(m sh.Machine, f harness.Found) (string, error) {
	if f.Live != nil {
		return f.Live.Refusal, nil
	}
	_, s, _, err := h.thread(m, f.ID)
	if err != nil {
		return "", err
	}
	return s.Refusal, nil
}
