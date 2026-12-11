package antigravity

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

//go:embed scripts/delegate.sh
var delegateScript string

var delegateModes = []string{"accept-edits", "auto"}

// DelegateArgs checks d and returns what Delegate needs to run agy
// headless for a delegated task: systemPrompt first, which agy has no
// option for, so Delegate hands it to agy after the task, then agy's
// options. agy runs in its accept-edits mode, where it edits files in its
// copy, unless d asks for auto, agy's mode that also runs commands in its
// terminal sandbox. A machine without that sandbox runs auto as agy's
// default mode, which edits nothing. d's allowed tools are agy permission
// rules, such as command(go test), which agy allows for this run only.
// agy denies whatever else would need approval, since nobody is there to
// give it.
func (Harness) DelegateArgs(d harness.Delegation, systemPrompt string) ([]string, error) {
	mode := cmp.Or(d.PermissionMode, delegateModes[0])
	if !slices.Contains(delegateModes, mode) {
		return nil, fmt.Errorf("permission_mode %q isn't one of agy's; use accept-edits (the default: it edits files in its copy) or auto (agy's auto mode, which also runs commands in its terminal sandbox, and edits nothing on a machine without that sandbox)", mode)
	}
	var allowed []string
	for _, rule := range d.AllowedTools {
		if rule = strings.TrimSpace(rule); rule != "" {
			allowed = append(allowed, rule)
		}
	}
	args := []string{systemPrompt, "--mode", mode}
	if len(allowed) > 0 {
		args[0] += " You may run these without approval: " + strings.Join(allowed, ", ") + "."
		settings, _ := json.Marshal(map[string]map[string][]string{"permissions": {"allow": allowed}})
		args = append(args, "--settings", string(settings))
	}
	if d.Model != "" {
		args = append(args, "--model", d.Model)
	}
	return args, nil
}

// Delegate is the command that runs agy headless for a delegated task on
// m, with args from DelegateArgs. It hands agy the task it reads from its
// standard input as one stream-json message, followed by the instructions
// from DelegateArgs when it starts a new conversation, which it does when
// session is "". Otherwise it continues that conversation. addDir is
// another folder the task may use, or "".
func (Harness) Delegate(m sh.Machine, session, addDir string, args []string) []string {
	instructions := args[0]
	if session != "" {
		instructions = ""
	}
	command := append([]string{"sh", "-c", delegateScript, "agy", instructions, program(m), "--input-format", "stream-json", "--output-format", "stream-json"}, args[1:]...)
	if addDir != "" {
		command = append(command, "--add-dir", addDir)
	}
	if session != "" {
		command = append(command, "--conversation", session)
	}
	return command
}

// TaskResult reads the stream-json events agy logged: the conversation it
// ran in, and its response once its turn ended, after why it stopped when
// it failed, and followed by what agy denied it for want of approval. The
// last conversation agy started wins, since output from a task's setup
// comes before agy's own.
func (Harness) TaskResult(log []byte) (session, message string) {
	for line := range strings.Lines(string(log)) {
		var e struct {
			Event        string `json:"event"`
			Conversation string `json:"conversation_id"`
			Result       struct {
				Conversation string `json:"conversation_id"`
				Status       string `json:"status"`
				Response     string `json:"response"`
				Error        string `json:"error"`
				Denied       []struct {
					Action string `json:"action"`
				} `json:"denied_actions"`
			} `json:"result"`
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		switch e.Event {
		case "init":
			session, message = e.Conversation, ""
		case "result":
			session = cmp.Or(e.Result.Conversation, session)
			var parts []string
			if e.Result.Status != "SUCCESS" {
				parts = append(parts, "Antigravity stopped: "+cmp.Or(e.Result.Error, e.Result.Status))
			}
			if response := strings.TrimSpace(e.Result.Response); response != "" {
				parts = append(parts, response)
			}
			if len(e.Result.Denied) > 0 {
				var actions []string
				for _, d := range e.Result.Denied {
					actions = append(actions, d.Action)
				}
				parts = append(parts, "agy denied, for want of approval: "+strings.Join(actions, ", ")+".")
			}
			message = strings.Join(parts, "\n\n")
		}
	}
	return session, message
}

// View shows each command agy runs, each file it writes and other tool it
// uses, then its response and how its turn ended.
func (Harness) View() string {
	return `if $m.event == "step_update" and $m.step_update.step_type == "tool" and $m.step_update.state == "ACTIVE" then
	  ($m.step_update.tool_info.parameters // {}) as $p
	  | if $p.CommandLine then "→ $ \($p.CommandLine | tostring | .[0:160])"
	    elif $p.Path then "→ \($m.step_update.tool_name) \($p.Path)"
	    else "→ \($m.step_update.tool_name)" end
	elif $m.event == "result" then
	  "\($m.result.response // "")\nmagi: Antigravity finished (\($m.result.status)\(if $m.result.error then ": \($m.result.error)" else "" end))"
	  + (if ($m.result.denied_actions // []) == [] then "" else ", denied \([$m.result.denied_actions[].action] | join(", "))" end)
	else empty end`
}

// CleanTask deletes the conversation a delegated task ran in from m, with
// the folder and lock file agy leaves beside it, so it doesn't stay among
// the user's conversations. It deletes only a conversation one of whose
// folders agy records is runDir or in it, which it reads with sqlite3 or
// Python.
func (Harness) CleanTask(m sh.Machine, runDir, session string) error {
	if session == "" {
		return nil
	}
	if !store.SessionIDPattern.MatchString(session) {
		return fmt.Errorf("%q isn't an Antigravity conversation id", session)
	}
	out, err := sh.Run(m, script, "folders", session)
	if err != nil {
		return err
	}
	uris := strings.TrimSpace(string(out))
	if uris == "" {
		return nil
	}
	folders, err := localFolders(uris)
	if err != nil {
		return err
	}
	_, err = sh.Run(m, `agy=$1 id=$2 dir=$(cd -- "$3" 2>/dev/null && pwd -P || printf '%s' "$3")
shift 3
for folder; do
  case $folder in
    "$dir" | "$dir"/*)
      "$agy" conversations clean -y "$id" >/dev/null && rm -rf -- "$HOME/.gemini/antigravity-cli/brain/$id" "$HOME/.gemini/antigravity-cli/presence/$id.lock"
      exit
      ;;
  esac
done`, append([]string{program(m), session, runDir}, folders...)...)
	return err
}
