package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
