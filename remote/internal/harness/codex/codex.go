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
	// 15 ticks and reads only what changed in between.
	//
	//go:embed scripts/threads.sh
	ThreadFunctions string
	script          = ThreadFunctions + `case $1 in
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

// SessionEnv is false: Codex runs a TUI's thread, and magi's MCP server
// for it, in a background server shared with other threads.
func (Harness) SessionEnv() bool { return false }

// UntestedFailsSetup is false: setup only warns about a Codex version magi
// wasn't tested with.
func (Harness) UntestedFailsSetup() bool { return false }

// Version reads the version codex --version prints on m.
func (h Harness) Version(m sh.Machine) (string, error) {
	return harness.ProgramVersion(h, m, versionPattern)
}

// IsAgent reports whether the process is Codex: its native program, or
// the script the npm package runs it with.
func (Harness) IsAgent(argv0, script string) bool {
	return path.Base(argv0) == name || strings.Contains(script, "/@openai/codex/")
}

type thread struct {
	ID     string `json:"id"`
	Cwd    string `json:"cwd"`
	Status string `json:"status"`
	At     string `json:"at"`
	Name   string `json:"name"`
}

func (t thread) session() harness.Session {
	s := harness.Session{Harness: name, ID: t.ID, Name: t.Name, Cwd: t.Cwd, Status: t.Status, Refusal: refusal}
	if at, err := time.Parse(time.RFC3339Nano, t.At); err == nil {
		s.StatusAt = at.UnixMilli()
	}
	return s
}

const refusal = "moving Codex sessions isn't supported yet"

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
	out, err := sh.Run(m, script, "find", id)
	if err != nil {
		return f, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 2 {
		return f, fmt.Errorf("%w %s on %s", harness.ErrNoSession, id, m.Name())
	}
	s, err := h.Decode([]byte(lines[1]))
	if err != nil {
		return f, fmt.Errorf("unreadable Codex thread %s on %s: %w", id, m.Name(), err)
	}
	f.History, f.Cwd = lines[0], s.Cwd
	if len(lines) == 3 {
		f.Live = &s
	}
	return f, nil
}

// Refusal refuses every thread: magi can't move Codex sessions yet.
func (Harness) Refusal(sh.Machine, harness.Found) (string, error) {
	return refusal, nil
}

var _ harness.Delegator = H
