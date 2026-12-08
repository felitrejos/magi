// Package claude is the [harness.Mover] and [harness.Delegator] for Claude
// Code.
//
// Claude Code lists its running sessions with "claude agents --json" and
// keeps a registry file for each one under ~/.claude/sessions. It keeps each
// conversation in a transcript under ~/.claude/projects.
package claude

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var (
	// TranscriptFunctions defines newest_transcript, which prints the
	// newest transcript of the session id it is given, and claude_holders,
	// which prints the process of a session given its id and that pid if
	// the process still runs. The functions need [sh.ProcScript].
	//
	//go:embed scripts/transcripts.sh
	TranscriptFunctions string
	//go:embed scripts/session.sh
	session string

	script = sh.ProcScript + TranscriptFunctions + session
)

func program(m sh.Machine) string { return m.Program(H.Name()) }

// H is the Claude Code harness.
var H Harness

// Harness is the type of [H].
type Harness struct{}

const name = "claude"

// Name returns "claude".
func (Harness) Name() string { return name }

// Product returns "Claude Code".
func (Harness) Product() string { return "Claude Code" }

const remoteControlLink = "https://claude.ai/code/"

type record struct {
	PID             int     `json:"pid"`
	SessionID       string  `json:"sessionId"`
	Cwd             string  `json:"cwd"`
	StartedAt       int64   `json:"startedAt"`
	Status          string  `json:"status"`
	WaitingFor      string  `json:"waitingFor"`
	Name            string  `json:"name"`
	StatusAt        int64   `json:"statusUpdatedAt"`
	HostSessionID   string  `json:"hostSessionId"`
	Entrypoint      string  `json:"entrypoint"`
	BridgeSessionID *string `json:"bridgeSessionId"`
	ProcStart       any     `json:"procStart"`
}

func (r record) session() harness.Session {
	s := harness.Session{
		Harness:    name,
		ID:         r.SessionID,
		Name:       r.Name,
		Cwd:        r.Cwd,
		Status:     r.Status,
		WaitingFor: r.WaitingFor,
		StatusAt:   r.StatusAt,
		StartedAt:  r.StartedAt,
		Entrypoint: r.Entrypoint,
		Refusal:    refusal(r.Entrypoint),
		PID:        r.PID,
	}
	if r.BridgeSessionID != nil && *r.BridgeSessionID != "" {
		s.Link = remoteControlLink + *r.BridgeSessionID
	}
	if r.Entrypoint == "claude-desktop" {
		s.HostSession = r.HostSessionID
	}
	switch v := r.ProcStart.(type) {
	case string:
		s.Started = v
	case float64:
		s.Started = strconv.FormatFloat(v, 'f', -1, 64)
	}
	return s
}

func refusal(entrypoint string) string {
	if entrypoint != "cli" {
		return "it isn't a terminal claude session"
	}
	return ""
}

// Decode reads one session from a registry file under ~/.claude/sessions.
func (Harness) Decode(data []byte) (harness.Session, error) {
	var r record
	err := json.Unmarshal(data, &r)
	return r.session(), err
}

// DecodeList reads the sessions "claude agents --json" lists. When a
// field has an unexpected type, it still returns the sessions it read.
func DecodeList(data []byte) ([]harness.Session, error) {
	var records []record
	err := json.Unmarshal(data, &records)
	sessions := make([]harness.Session, len(records))
	for i, r := range records {
		sessions[i] = r.session()
	}
	return sessions, err
}

// Live lists the sessions "claude agents --json" reports on m, completed
// with what their registry files add, or none when m has no claude.
func (Harness) Live(m sh.Machine) ([]harness.Session, error) {
	if program(m) == "" {
		return nil, nil
	}
	out, err := sh.Run(m, script, "live", program(m))
	if err != nil {
		return nil, err
	}
	listed, registry, _ := bytes.Cut(out, []byte{0})
	var records []record
	if err := json.Unmarshal(listed, &records); err != nil {
		return nil, fmt.Errorf("unreadable claude agents --json on %s: %w", m.Name(), err)
	}
	entries := map[int]record{}
	for _, file := range sh.SplitNull(registry) {
		var entry record
		if json.Unmarshal([]byte(file), &entry) == nil {
			entries[entry.PID] = entry
		}
	}
	sessions := make([]harness.Session, len(records))
	for i, r := range records {
		e := entries[r.PID]
		r.Entrypoint, r.BridgeSessionID, r.ProcStart = e.Entrypoint, e.BridgeSessionID, e.ProcStart
		sessions[i] = r.session()
	}
	return sessions, nil
}

// Find finds session id's newest transcript on m. When several processes
// run the session, Live is the one that started last.
func (h Harness) Find(m sh.Machine, id string) (harness.Found, error) {
	f := harness.Found{Harness: name, ID: id}
	out, err := sh.Run(m, script, "find", id)
	if err != nil {
		return f, err
	}
	if f.History = strings.TrimSpace(string(out)); f.History == "" {
		return f, fmt.Errorf("%w %s on %s", harness.ErrNoSession, id, m.Name())
	}
	sessions, err := h.Live(m)
	if err != nil {
		return f, err
	}
	for i := range sessions {
		if sessions[i].ID == id && (f.Live == nil || sessions[i].StartedAt > f.Live.StartedAt) {
			f.Live = &sessions[i]
		}
	}
	if f.Live != nil {
		f.Cwd = f.Live.Cwd
		return f, nil
	}
	out, err = sh.Run(m, script, "cwd", f.History)
	if err != nil {
		return f, err
	}
	for _, line := range slices.Backward(strings.Split(string(out), "\n")) {
		var r record
		if json.Unmarshal([]byte(line), &r) == nil && r.Cwd != "" {
			f.Cwd = r.Cwd
			return f, nil
		}
	}
	return f, fmt.Errorf("couldn't tell which folder session %s on %s ran in", id, m.Name())
}

// Refusal refuses a session that wasn't started with the claude command in
// a terminal. For a session nothing runs, it reads how the session started
// from its transcript.
func (Harness) Refusal(m sh.Machine, f harness.Found) (string, error) {
	if f.Live != nil {
		return f.Live.Refusal, nil
	}
	out, err := sh.Run(m, script, "entrypoint", f.History)
	return refusal(strings.TrimSpace(string(out))), err
}

// RunningThere reports whether a claude process on m resumes session id or
// "claude agents --json" lists it.
func (Harness) RunningThere(m sh.Machine, id string) (bool, error) {
	_, err := sh.Run(m, script, "running", id, program(m))
	if sh.ExitCode(err) == sh.ExitBusy {
		return true, nil
	}
	return false, err
}

// StopIfIdle stops s's process unless "claude agents --json" says it is
// busy or waiting, in which case it returns [harness.ErrBusy]. It reports
// whether it stopped anything: a process that has exited, or that is no
// longer the claude process it was listed as, is left alone.
func (Harness) StopIfIdle(m sh.Machine, s harness.Session) (stopped bool, err error) {
	out, err := sh.Run(m, script, "stop", strconv.Itoa(s.PID), s.ID, s.Started, program(m))
	if sh.ExitCode(err) == sh.ExitBusy {
		return false, harness.ErrBusy
	}
	return string(out) == "stopped\n", err
}

// Stop ends each of sessions whose process is still the claude process it
// was listed as.
func (Harness) Stop(m sh.Machine, sessions []harness.Session) error {
	args := []string{"end"}
	for _, s := range sessions {
		args = append(args, strconv.Itoa(s.PID), s.Started)
	}
	_, err := sh.Run(m, script, args...)
	return err
}

// StopAll sends TERM to every claude process on m that resumes session id.
func (Harness) StopAll(m sh.Machine, id string) error {
	_, err := sh.Run(m, script, "kill", id)
	return err
}

var versionPattern = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)

// AsksToTrustHooks is false: Claude Code runs the hooks in its settings.
func (Harness) AsksToTrustHooks() bool { return false }

// SessionEnv is true: Claude Code runs each session in its own process,
// which starts magi's MCP server.
func (Harness) SessionEnv() bool { return true }

// UntestedFailsSetup is true: a Claude Code version magi wasn't tested with
// fails setup.
func (Harness) UntestedFailsSetup() bool { return true }

// ServerVersions are none: Claude Code runs each session in its own
// process.
func (Harness) ServerVersions(sh.Machine) ([]string, error) { return nil, nil }

// Version reads the version claude --version prints on m.
func (h Harness) Version(m sh.Machine) (string, error) {
	return harness.ProgramVersion(h, m, versionPattern)
}

// IsAgent reports whether a process is Claude Code: the claude binary, or
// node running Claude Code's package.
func (Harness) IsAgent(argv0, script string) bool {
	return path.Base(argv0) == name || strings.Contains(script, "/@anthropic-ai/claude-code/")
}

// Retire renames f's transcript to [Harness.RetiredAs], so claude --resume
// no longer finds it.
func (h Harness) Retire(m sh.Machine, f harness.Found, host string) error {
	_, err := sh.Run(m, `[ ! -e "$1" ] || mv -- "$1" "$2" || [ ! -e "$1" ]`, f.History, h.RetiredAs(f, host))
	return err
}

// Unretire renames f's transcript back from [Harness.RetiredAs] when the
// transcript itself is missing, so a copy set aside on an earlier trip
// never replaces a newer one.
func (h Harness) Unretire(m sh.Machine, f harness.Found, host string) error {
	_, err := sh.Run(m, `[ -e "$1" ] || [ ! -e "$2" ] || mv -- "$2" "$1"`, f.History, h.RetiredAs(f, host))
	return err
}

// RetiredAs is f's transcript with ".handed-off-to-" and host after it.
func (Harness) RetiredAs(f harness.Found, host string) string {
	return f.History + ".handed-off-to-" + host
}

// Turns counts the user's prompts in transcript, leaving out tool results,
// meta messages and magi's own handoff prompt. A missing transcript has
// none.
func (Harness) Turns(m sh.Machine, history string) (int, error) {
	out, err := sh.Run(m, script, "turns", history, harness.HandoffMarker)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected turn count %q from %s", out, m.Name())
	}
	return n, nil
}

var (
	_ harness.Mover     = H
	_ harness.Delegator = H
)
