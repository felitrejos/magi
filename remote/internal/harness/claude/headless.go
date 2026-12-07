package claude

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var delegateModes = []string{"acceptEdits", "dontAsk", "auto"}

// DelegateArgs checks d and returns the arguments that run claude -p for
// a delegated task, with systemPrompt appended to Claude's own. It refuses
// permission modes that would let the task approve itself, and allowed
// tools that aren't permission rules.
func (Harness) DelegateArgs(d harness.Delegation, systemPrompt string) ([]string, error) {
	if err := d.CheckModel(); err != nil {
		return nil, err
	}
	mode := d.PermissionMode
	if mode == "" {
		mode = "acceptEdits"
	}
	if !slices.Contains(delegateModes, mode) {
		return nil, fmt.Errorf("permission_mode %q isn't allowed; use one of %s", mode, strings.Join(delegateModes, ", "))
	}
	var allowed []string
	for _, tool := range d.AllowedTools {
		if tool = strings.TrimSpace(tool); tool != "" {
			if strings.HasPrefix(tool, "-") || strings.ContainsFunc(tool, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
				return nil, fmt.Errorf("allowed_tools: %q isn't a permission rule", tool)
			}
			allowed = append(allowed, tool)
		}
	}
	prompt := systemPrompt
	if len(allowed) > 0 {
		prompt += " You may run these without approval: " + strings.Join(allowed, ", ") + ". Run each as its own simple command, not chained with && or ; to anything else, since a chained command needs every part allowed. A denied command doesn't block these: keep going with them."
	}
	args := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", mode, "--permission-prompts", "none", "--append-system-prompt", prompt}
	if d.Model != "" {
		args = append(args, "--model", d.Model)
	}
	if len(allowed) > 0 {
		args = append(append(args, "--allowedTools"), allowed...)
	}
	return args, nil
}

// Delegate is the command that runs claude -p for a delegated task on m,
// with args from DelegateArgs. It starts a new session when session is "",
// and otherwise resumes that session. addDir is another folder the task
// may use, or "".
func (Harness) Delegate(m sh.Machine, session, addDir string, args []string) []string {
	command := []string{program(m)}
	if addDir != "" {
		command = append(command, "--add-dir", addDir)
	}
	if session != "" {
		command = append(command, "--resume", session)
	}
	return append(command, args...)
}

// TaskResult reads the stream-json log of claude -p: the session it ran
// in, and the result it wrote last with the turns and cost it took.
func (Harness) TaskResult(log []byte) (session, message string) {
	for line := range strings.Lines(string(log)) {
		var m struct {
			Type      string  `json:"type"`
			Subtype   string  `json:"subtype"`
			SessionID string  `json:"session_id"`
			Result    string  `json:"result"`
			IsError   bool    `json:"is_error"`
			Turns     int     `json:"num_turns"`
			Cost      float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		if m.Type == "system" && m.Subtype == "init" {
			session = m.SessionID
		}
		if m.Type != "result" {
			continue
		}
		session = cmp.Or(m.SessionID, session)
		if m.IsError || m.Subtype != "success" {
			message = fmt.Sprintf("Claude stopped with %s after %d turns ($%.2f). %s", m.Subtype, m.Turns, m.Cost, m.Result)
		} else {
			message = fmt.Sprintf("%s\n\n(%d turns, $%.2f)", m.Result, m.Turns, m.Cost)
		}
	}
	return session, message
}

// View shows what Claude says, each tool it runs, and when it finishes.
func (Harness) View() string {
	return `if $m.type == "assistant" then
	  ($m.message.content[]?
	    | if .type == "text" then .text
	      elif .type == "tool_use" then "→ \(.name) \((.input.command // .input.file_path // .input.pattern // .input.description // "") | tostring | .[0:160])"
	      else empty end)
	elif $m.type == "result" then "\nmagi: Claude finished (\($m.subtype // "done"))"
	else empty end`
}

// CleanTask removes the project folder of transcripts Claude Code kept on
// m for the tasks run in runDir, session among them.
func (Harness) CleanTask(m sh.Machine, runDir, _ string) error {
	slug, err := projectSlug(runDir)
	if err != nil {
		return err
	}
	_, err = sh.Run(m, `rm -rf -- "$HOME/.claude/projects/$1"`, slug)
	return err
}
