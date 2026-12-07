package codex

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

// DelegateArgs returns the options of codex exec for a delegated task,
// with systemPrompt as the thread's developer instructions. The task
// runs in Codex's workspace-write sandbox, where it edits its copy and
// runs commands without network access, and is never asked to approve
// anything. Claude Code's permission modes and rules don't apply to it,
// so DelegateArgs refuses them.
func (Harness) DelegateArgs(d harness.Delegation, systemPrompt string) ([]string, error) {
	if d.PermissionMode != "" || len(d.AllowedTools) > 0 {
		return nil, errors.New("permission_mode and allowed_tools are Claude Code's; a delegated Codex runs in its workspace-write sandbox, which lets it edit its copy and run commands there without network access, and never asks for approval")
	}
	if err := d.CheckModel(); err != nil {
		return nil, err
	}
	instructions, err := json.Marshal(systemPrompt)
	if err != nil {
		return nil, err
	}
	args := []string{"--json", "--skip-git-repo-check", "--sandbox", "workspace-write", "-c", "sandbox_workspace_write.network_access=false", "-c", `approval_policy="never"`, "-c", "developer_instructions=" + string(instructions)}
	if d.Model != "" {
		args = append(args, "--model", d.Model)
	}
	return args, nil
}

// Delegate is the command that runs codex exec for a delegated task on
// m, with args from DelegateArgs, reading the task from its standard
// input. It starts a new thread when session is "", and otherwise resumes
// that thread. addDir is another folder the task may write to, or "".
func (Harness) Delegate(m sh.Machine, session, addDir string, args []string) []string {
	command := append([]string{program(m), "exec"}, args...)
	if addDir != "" {
		command = append(command, "--add-dir", addDir)
	}
	if session != "" {
		command = append(command, "resume", session)
	}
	return append(command, "-")
}

// TaskResult reads the JSON events codex exec logged: the thread it ran
// in, and the agent's last message once its turn ended, after why the
// turn failed when it did. The last thread named wins, since output from
// a task's setup comes before Codex's own.
func (Harness) TaskResult(log []byte) (session, message string) {
	var last, failed string
	for line := range strings.Lines(string(log)) {
		var e struct {
			Type   string `json:"type"`
			Thread string `json:"thread_id"`
			Item   struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		switch {
		case e.Type == "thread.started":
			session = e.Thread
		case e.Type == "item.completed" && e.Item.Type == "agent_message":
			last = e.Item.Text
		case e.Type == "turn.completed":
			message = last
		case e.Type == "turn.failed":
			failed = e.Error.Message
		}
	}
	if failed != "" {
		return session, strings.TrimSpace("Codex stopped: " + failed + " " + last)
	}
	return session, message
}

// View shows what Codex says, each command it runs and file it edits, and
// how its turn ends.
func (Harness) View() string {
	return `if $m.type == "item.started" and $m.item.type == "command_execution" then "→ $ \($m.item.command | tostring | .[0:160])"
	elif $m.type == "item.completed" then
	  (if $m.item.type == "agent_message" then $m.item.text
	   elif $m.item.type == "file_change" then ($m.item.changes[]? | "→ edit \(.path)")
	   elif $m.item.type == "mcp_tool_call" then "→ \($m.item.server).\($m.item.tool)"
	   elif $m.item.type == "error" then "magi: Codex says: \($m.item.message)"
	   else empty end)
	elif $m.type == "error" then "magi: Codex says: \($m.message)"
	elif $m.type == "turn.completed" then "\nmagi: Codex finished"
	elif $m.type == "turn.failed" then "\nmagi: Codex stopped (\($m.error.message))"
	else empty end`
}

// CleanTask deletes the thread a delegated task ran in from m, so it
// doesn't stay among the user's Codex threads. It deletes only a thread
// that ran in runDir, and leaves alone one that's gone already.
func (h Harness) CleanTask(m sh.Machine, runDir, session string) error {
	if session == "" {
		return nil
	}
	f, err := h.Find(m, session)
	if errors.Is(err, harness.ErrNoSession) {
		return nil
	} else if err != nil {
		return err
	}
	_, err = sh.Run(m, `dir=$(cd -- "$3" 2>/dev/null && pwd -P || printf '%s' "$3")
case $4 in "$dir"|"$dir"/*) "$1" delete "$2" --force ;; esac`, program(m), session, runDir, f.Cwd)
	return err
}
