package claude

import (
	"fmt"
	"os"
	"slices"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var _ harness.Client = H

// Caller is the live session on m whose process started magi's MCP
// server, the c.Parent of every call.
func (h Harness) Caller(m sh.Machine, c harness.Call) (harness.Session, error) {
	sessions, err := h.Live(m)
	if i := slices.IndexFunc(sessions, func(s harness.Session) bool { return s.PID == c.Parent }); i >= 0 {
		return sessions[i], nil
	}
	if err != nil {
		return harness.Session{}, err
	}
	return harness.Session{}, fmt.Errorf("%w with process %d on %s", harness.ErrNoSession, c.Parent, m.Name())
}

// Folder is the project folder Claude Code gives its MCP servers in
// CLAUDE_PROJECT_DIR, or else the one it started the server in.
func (Harness) Folder() (string, error) {
	if dir := os.Getenv("CLAUDE_PROJECT_DIR"); dir != "" {
		return dir, nil
	}
	return os.Getwd()
}

// Start opens Claude Code with Remote Control, so the session is also in
// the user's Claude apps.
func (Harness) Start(m sh.Machine, name, prompt string) []string {
	command := []string{program(m), "--remote-control", name}
	if prompt != "" {
		command = append(command, "--", prompt)
	}
	return command
}

// ForgetCopy leaves Claude Code's records alone: the user can trust
// ~/.magi/tasks once, which covers every copy, as TrustNote says.
func (Harness) ForgetCopy(sh.Machine, ...string) error { return nil }

// ShellRunsMagi is true: Claude Code's shell runs magi.
func (Harness) ShellRunsMagi() bool { return true }

// SessionEnv is true: Claude Code starts magi's MCP server from the
// session's own process.
func (Harness) SessionEnv() bool { return true }

// InstallsHere is false: magi runs here through the plugin the user
// installed in Claude Code with /plugin.
func (Harness) InstallsHere() bool { return false }

// StartNote is Remote Control's, which Start turns on.
func (Harness) StartNote() string {
	return "with Remote Control so it's also in every Claude app on their account"
}

// TrustNote says Claude Code asks to trust dir unless its folder is
// trusted already, and how to skip that for later sessions.
func (h Harness) TrustNote(m sh.Machine, dir string) (string, error) {
	if trusted, err := h.Trusted(m, dir); err != nil || trusted {
		return "", err
	}
	return fmt.Sprintf("Claude there first asks whether to trust the copy's folder; the user answers Yes in that tab. To skip that for later sessions, the user can run claude once in %s/.magi/tasks there and trust it", m.Home()), nil
}
