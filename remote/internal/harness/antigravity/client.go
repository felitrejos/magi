package antigravity

import (
	"fmt"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var _ harness.Harness = H

// Caller is the conversation named in the call's
// _meta["antigravity.google/root_conversation_id"], which agy sets on
// every tool call: the conversation the user sees, even for a call one of
// its subagents made.
func (h Harness) Caller(m sh.Machine, c harness.Call) (harness.Session, error) {
	id, _ := c.Meta["antigravity.google/root_conversation_id"].(string)
	if !store.SessionIDPattern.MatchString(id) {
		return harness.Session{}, fmt.Errorf("%w: the call names no Antigravity conversation", harness.ErrNoSession)
	}
	return harness.LiveCaller(m, h, func(s harness.Session) bool { return s.ID == id }, "the Antigravity conversation "+id)
}

// Folder is the folder agy records for the conversation that made the
// call c: the desktop app may run one MCP server for every conversation
// it has open.
func (h Harness) Folder(m sh.Machine, c harness.Call) (string, error) {
	s, err := h.Caller(m, c)
	if err != nil {
		return "", err
	}
	if s.Cwd == "" {
		return "", fmt.Errorf("the Antigravity conversation %s has no folder, so pass dir", s.ID)
	}
	return s.Cwd, nil
}

// Start opens agy, which can't name a conversation when it starts.
func (Harness) Start(m sh.Machine, _, prompt string) []string {
	command := []string{program(m)}
	if prompt != "" {
		command = append(command, "--prompt-interactive="+prompt)
	}
	return command
}

// TrustNote says agy asks to trust the copy: it trusts only the folder the
// user answered for, so every fresh copy asks once.
func (Harness) TrustNote(sh.Machine, string) (string, error) {
	return "Antigravity there first asks whether to trust the copy's folder; the user answers in that tab. It asks for every new copy", nil
}

// ForgetCopy leaves agy's trusted folders as they are: agy has no command
// that removes one, and magi doesn't edit agy's settings.
func (Harness) ForgetCopy(sh.Machine, ...string) error { return nil }
