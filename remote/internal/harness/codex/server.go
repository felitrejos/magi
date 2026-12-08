package codex

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var _ harness.Harness = H

// envVars are the variables Codex passes on to magi's MCP server. Codex
// starts MCP servers with only a few basic variables, and these come from
// the process that hosts the thread: Codex's daemon for a thread in its
// TUI, the TUI itself under codex --no-daemon, and codex exec for a
// delegated task.
var envVars = []string{
	"SSH_AUTH_SOCK",
	"XDG_RUNTIME_DIR",
	harness.DelegateVar,
	"CODEX_HOME",
	"XDG_CONFIG_HOME",
	"REX_RUNTIME_DIR",
	"XDG_STATE_HOME",
	"XDG_DATA_HOME",
}

// toolTimeout is how long Codex waits for one of magi's tools, in seconds.
// Codex's default of 300 is shorter than setup_machine can take.
const toolTimeout = 900

const serverKey = "mcp_servers.magi"

// handoffSkill is magi's handoff skill, the one in the Claude Code plugin.
// Codex reads a user's skills from ~/.agents/skills, by the name in each
// SKILL.md, and ignores the frontmatter keys it doesn't know.
//
//go:embed handoff.md
var handoffSkill string

const skillDir = `"$HOME/.agents/skills/magi-handoff"`

func skillCurrent(m sh.Machine) (bool, error) {
	out, err := sh.Run(m, `if printf '%s' "$1" | cmp -s - `+skillDir+`/SKILL.md; then echo current; fi`, handoffSkill)
	return strings.TrimSpace(string(out)) == "current", err
}

func installSkill(m sh.Machine) (string, error) {
	current, err := skillCurrent(m)
	if err != nil || current {
		return "", err
	}
	if _, err := sh.Run(m, `dir=`+skillDir+` && mkdir -p "$dir" && printf '%s' "$1" > "$dir/.SKILL.md.$$" && mv -f "$dir/.SKILL.md.$$" "$dir/SKILL.md"`, handoffSkill); err != nil {
		return "", fmt.Errorf("writing magi's handoff skill for Codex on %s failed: %w", m.Name(), err)
	}
	return fmt.Sprintf("Installed magi's handoff skill for Codex on %s in ~/.agents/skills/magi-handoff.\n", m.Name()), nil
}

type server struct {
	Enabled   bool `json:"enabled"`
	Transport struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		EnvVars []json.RawMessage `json:"env_vars"`
	} `json:"transport"`
	ToolTimeoutSec float64 `json:"tool_timeout_sec"`
}

type entry struct {
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	EnvVars        []string `json:"env_vars"`
	ToolTimeoutSec int      `json:"tool_timeout_sec"`
}

func wanted(m sh.Machine) entry {
	return entry{Command: m.Home() + "/.magi/bin/magi", Args: []string{"mcp", "--harness", name}, EnvVars: envVars, ToolTimeoutSec: toolTimeout}
}

func (s server) is(e entry) bool {
	names := make([]string, len(s.Transport.EnvVars))
	for i, v := range s.Transport.EnvVars {
		if json.Unmarshal(v, &names[i]) != nil {
			return false
		}
	}
	return s.Transport.Command == e.Command && slices.Equal(s.Transport.Args, e.Args) && slices.Equal(names, e.EnvVars) && s.ToolTimeoutSec == float64(e.ToolTimeoutSec)
}

func registered(m sh.Machine) (server, bool, error) {
	out, err := sh.Run(m, `"$1" mcp list --json`, program(m))
	if err != nil {
		return server{}, false, err
	}
	var servers []json.RawMessage
	if err := json.Unmarshal(out, &servers); err != nil {
		return server{}, false, fmt.Errorf("read Codex's MCP servers on %s: %w", m.Name(), err)
	}
	for _, raw := range servers {
		var s struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &s); err != nil {
			return server{}, false, fmt.Errorf("read Codex's MCP servers on %s: %w", m.Name(), err)
		}
		if s.Name != "magi" {
			continue
		}
		var magi server
		if err := json.Unmarshal(raw, &magi); err != nil {
			return server{}, false, fmt.Errorf("read magi's entry among Codex's MCP servers on %s: %w", m.Name(), err)
		}
		return magi, true, nil
	}
	return server{}, false, nil
}

// Install installs magi's binary at version on m, registers it in Codex's
// user config as the MCP server magi, unless that entry is there already,
// and writes magi's handoff skill to ~/.agents/skills/magi-handoff. It
// never changes whether the entry is turned on.
func (Harness) Install(m sh.Machine, version string) (string, error) {
	installed, err := sh.InstallMagi(m, version)
	if err != nil {
		return "", err
	}
	skill, err := installSkill(m)
	if err != nil {
		return "", err
	}
	installed += skill
	want := wanted(m)
	s, found, err := registered(m)
	if err != nil {
		return "", err
	}
	if found && s.is(want) {
		return installed, nil
	}
	if err := writeConfig(m, configEdit{KeyPath: serverKey, Value: want, MergeStrategy: "upsert"}); err != nil {
		return "", err
	}
	return installed + fmt.Sprintf("Registered magi as an MCP server in Codex's config on %s; Codex sessions started from now on have its tools.\n", m.Name()), nil
}

// Check says which magi Codex runs on m through its config, and whether
// the user turned it off there. It fails when magi's handoff skill there
// isn't this magi's.
func (Harness) Check(m sh.Machine) (string, error) {
	s, found, err := registered(m)
	switch {
	case err != nil:
		return "", err
	case !found:
		return "", errors.New("magi isn't among Codex's MCP servers there; call setup_machine again")
	case !s.is(wanted(m)):
		return "", errors.New("magi's entry in Codex's config there isn't the one magi writes; call setup_machine again")
	}
	if current, err := skillCurrent(m); err != nil || !current {
		return "", cmp.Or(err, errors.New("magi's handoff skill for Codex there isn't this magi's; call setup_machine again"))
	}
	version := sh.MagiVersion(m)
	if version == "" {
		return "", errors.New("~/.magi/bin/magi doesn't run there; call setup_machine again")
	}
	runs := "magi " + version + " through its config"
	if !s.Enabled {
		runs += ", which is turned off there, so Codex sessions don't get its tools until the user turns it on"
	}
	return runs, nil
}

// Uninstall removes magi's handoff skill and magi's entry among Codex's
// MCP servers on m.
func (Harness) Uninstall(m sh.Machine) (string, error) {
	if _, err := sh.Run(m, `rm -rf `+skillDir); err != nil {
		return "", err
	}
	if _, found, err := registered(m); err != nil || !found {
		return "", err
	}
	if _, err := sh.Run(m, `"$1" mcp remove magi >/dev/null`, program(m)); err != nil {
		return "", err
	}
	return "Removed magi from Codex's MCP servers.", nil
}

// Caller is the thread named in the call's _meta.threadId, which Codex
// sets on every tool call.
func (h Harness) Caller(m sh.Machine, c harness.Call) (harness.Session, error) {
	id, _ := c.Meta["threadId"].(string)
	if !store.SessionIDPattern.MatchString(id) {
		return harness.Session{}, fmt.Errorf("%w: the call names no Codex thread", harness.ErrNoSession)
	}
	sessions, err := h.Live(m)
	if i := slices.IndexFunc(sessions, func(s harness.Session) bool { return s.ID == id }); i >= 0 {
		return sessions[i], nil
	}
	if err != nil {
		return harness.Session{}, err
	}
	return harness.Session{}, fmt.Errorf("%w: thread %s isn't running on %s", harness.ErrNoSession, id, m.Name())
}

// Folder is magi's own folder: Codex starts magi's MCP server in the
// thread's folder.
func (Harness) Folder() (string, error) {
	return os.Getwd()
}

// Start opens Codex hosting its thread in its own process, so closing the
// tab ends the session instead of leaving it running in Codex's daemon.
// Codex can't name a session when it starts.
func (Harness) Start(m sh.Machine, _, prompt string) []string {
	command := []string{program(m), "--no-daemon"}
	if prompt != "" {
		command = append(command, "--", prompt)
	}
	return command
}

// TrustNote says Codex asks to trust the copy: it trusts only a folder or
// its git root, so every fresh copy asks once.
func (Harness) TrustNote(sh.Machine, string) (string, error) {
	return "Codex there first asks whether to trust the copy's folder; the user answers in that tab. It asks for every new copy, and magi removes the answer when it collects the task", nil
}

// ForgetCopy removes each of dirs' entries, the user's answers to Codex's
// trust question, from Codex's config on m. Codex keys an answer by the
// folder's git root, or the folder itself outside git, with symlinks
// resolved, so for a folder that still exists both spellings go.
func (Harness) ForgetCopy(m sh.Machine, dirs ...string) error {
	out, err := sh.Run(m, `for d; do (cd -- "$d" 2>/dev/null && pwd -P) || echo; done`, dirs...)
	if err != nil {
		return err
	}
	physical := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	var edits []configEdit
	for i, dir := range dirs {
		edits = append(edits, forget(dir))
		if i < len(physical) && physical[i] != "" && physical[i] != dir {
			edits = append(edits, forget(physical[i]))
		}
	}
	return writeConfig(m, edits...)
}

var keyQuote = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

func projectKey(dir string) string {
	return `projects."` + keyQuote.Replace(dir) + `"`
}

func forget(dir string) configEdit {
	return configEdit{KeyPath: projectKey(dir), MergeStrategy: "replace"}
}

// ShellRunsMagi is false: Codex's sandboxed shell can't write magi's state
// or reach other machines.
func (Harness) ShellRunsMagi() bool { return false }

// StopHook is false: magi installs no hooks in Codex, since Codex runs a
// hook only after the user trusts it.
func (Harness) StopHook() bool { return false }

// InstallsHere is true: magi registers itself in Codex's config on every
// machine, this one included.
func (Harness) InstallsHere() bool { return true }

// StartNote is "": a Codex session has no link of its own elsewhere.
func (Harness) StartNote() string { return "" }

type configEdit struct {
	KeyPath       string `json:"keyPath"`
	Value         any    `json:"value"`
	MergeStrategy string `json:"mergeStrategy"`
}

const serverTimeout = time.Minute

// writeConfig applies edits to Codex's user config on m through a
// short-lived app server of magi's own, never Codex's shared daemon, so
// Codex checks and writes them itself.
func writeConfig(m sh.Machine, edits ...configEdit) error {
	var written struct {
		Status             string `json:"status"`
		OverriddenMetadata *struct {
			Message string `json:"message"`
		} `json:"overriddenMetadata"`
	}
	err := withAppServer(m, func(rpc *appServer) error {
		return rpc.call("config/batchWrite", map[string]any{"edits": edits, "reloadUserConfig": false}, &written)
	})
	if err != nil {
		return fmt.Errorf("writing Codex's config on %s failed: %w", m.Name(), err)
	}
	if written.Status != "ok" {
		why := written.Status
		if written.OverriddenMetadata != nil {
			why = written.OverriddenMetadata.Message
		}
		return fmt.Errorf("the config Codex keeps on %s took magi's change, but another layer of its config overrides it: %s", m.Name(), why)
	}
	return nil
}

func withAppServer(m sh.Machine, fn func(rpc *appServer) error) error {
	ctx, cancel := context.WithTimeout(m.Context(), serverTimeout)
	defer cancel()
	cmd := m.With(ctx).Command(`exec "$1" -c analytics.enabled=false app-server --listen stdio://`, program(m))
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	rpc := appServer{in: json.NewEncoder(in), out: bufio.NewScanner(out)}
	rpc.out.Buffer(nil, 1<<20)
	err = rpc.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "magi", "version": "magi"}}, nil)
	if err == nil {
		err = fn(&rpc)
	}
	in.Close()
	io.Copy(io.Discard, out)
	if waitErr := cmd.Wait(); err == nil && waitErr != nil {
		err = fmt.Errorf("%w: %s", waitErr, bytes.TrimSpace(stderr.Bytes()))
	}
	return err
}

type rpcError struct {
	method, message string
}

func (e rpcError) Error() string {
	return e.method + ": " + e.message
}

type appServer struct {
	in   *json.Encoder
	out  *bufio.Scanner
	next int
}

func (a *appServer) call(method string, params, result any) error {
	a.next++
	if err := a.in.Encode(map[string]any{"id": a.next, "method": method, "params": params}); err != nil {
		return err
	}
	for a.out.Scan() {
		var r struct {
			ID     int             `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(a.out.Bytes(), &r) != nil || r.Method != "" || r.ID != a.next {
			continue
		}
		if r.Error != nil {
			return rpcError{method, r.Error.Message}
		}
		if result == nil {
			return nil
		}
		return json.Unmarshal(r.Result, result)
	}
	err := a.out.Err()
	if err == nil {
		err = io.EOF
	}
	return fmt.Errorf("%s: Codex's app server ended without answering: %w", method, err)
}
