package claude

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\[\]-]*$`)

var delegateModes = []string{"acceptEdits", "dontAsk", "auto"}

// DelegateArgs checks d and returns the arguments that run claude -p for
// a delegated task, with systemPrompt appended to Claude's own. It refuses
// permission modes that would let the task approve itself, and allowed
// tools that aren't permission rules.
func (Harness) DelegateArgs(d harness.Delegation, systemPrompt string) ([]string, error) {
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
		if !modelPattern.MatchString(d.Model) {
			return nil, fmt.Errorf("model %q isn't a model name", d.Model)
		}
		args = append(args, "--model", d.Model)
	}
	if len(allowed) > 0 {
		args = append(append(args, "--allowedTools"), allowed...)
	}
	return args, nil
}

// Delegate is the command that runs a delegated task headless as session
// id, with args from DelegateArgs. With resume it continues the session.
// addDir is another folder the task may use, or "".
func (Harness) Delegate(program, id, addDir string, resume bool, args []string) []string {
	command := []string{program}
	if addDir != "" {
		command = append(command, "--add-dir", addDir)
	}
	if resume {
		command = append(command, "--resume", id)
	} else {
		command = append(command, "--session-id", id)
	}
	return append(command, args...)
}

// FinalMessage reads the result claude -p wrote last to its stream-json
// log, with the turns and cost it took, or returns "" when there is none.
func (Harness) FinalMessage(log []byte) string {
	lines := strings.Split(string(log), "\n")
	for _, line := range slices.Backward(lines) {
		var m struct {
			Type    string  `json:"type"`
			Subtype string  `json:"subtype"`
			Result  string  `json:"result"`
			IsError bool    `json:"is_error"`
			Turns   int     `json:"num_turns"`
			Cost    float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal([]byte(line), &m) != nil || m.Type != "result" {
			continue
		}
		if m.IsError || m.Subtype != "success" {
			return fmt.Sprintf("Claude stopped with %s after %d turns ($%.2f). %s", m.Subtype, m.Turns, m.Cost, m.Result)
		}
		return fmt.Sprintf("%s\n\n(%d turns, $%.2f)", m.Result, m.Turns, m.Cost)
	}
	return ""
}

// CleanTask removes the transcripts of the tasks Claude Code ran in runDir
// on m. It only touches a project folder of magi's own task copies.
func (Harness) CleanTask(m sh.Machine, runDir string) error {
	slug, err := projectSlug(runDir)
	if err != nil || !strings.Contains(slug, "-magi-tasks-") {
		return err
	}
	_, err = sh.Run(m, `rm -rf -- "$HOME/.claude/projects/$1"`, slug)
	return err
}
