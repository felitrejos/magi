//go:build contract

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/antigravity"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func delegateTwice(t *testing.T, d harness.Delegator, model string, check func(*sh.Local, string)) (*sh.Local, string) {
	t.Helper()
	dir := contractDir(t)
	local, err := sh.NewLocal(context.Background())
	must(t, err)
	args, err := d.DelegateArgs(harness.Delegation{Model: model}, "Answer as briefly as you can, and end every reply with the word PLUM.")
	must(t, err)
	turn := func(session, prompt string) (string, string) {
		command := d.Delegate(local, session, "", args)
		cmd := exec.Command(command[0], command[1:]...)
		cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stderr = dir, agentEnv(), strings.NewReader(prompt), os.Stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s failed: %v\n%s", d.Product(), err, out)
		}
		return d.TaskResult(out)
	}
	session, said := turn("", "Remember the word KUMQUAT. Reply with just: ok")
	if session == "" || !strings.Contains(strings.ToUpper(said), "PLUM") {
		t.Fatalf("the first turn's log gave session %q and message %q, which should follow the system prompt", session, said)
	}
	t.Cleanup(func() { d.CleanTask(local, dir, session) })
	again, said := turn(session, "What word did I ask you to remember? Reply with just the word.")
	if again != session || !strings.Contains(strings.ToUpper(said), "KUMQUAT") {
		t.Errorf("the follow-up ran in session %q, want %q, and said %q", again, session, said)
	}
	if check != nil {
		check(local, session)
	}
	if err := d.CleanTask(local, dir, session); err != nil {
		t.Error(err)
	}
	return local, session
}

func TestContractClaudeDelegateNamesItsSessionAndContinuesIt(t *testing.T) {
	needClaude(t)
	delegateTwice(t, claude.H, "haiku", nil)
}

// Not named TestContract…: the nightly fails on a skipped one and has no Codex login.
func TestCodexDelegateNamesItsThreadAndContinuesIt(t *testing.T) {
	if err := exec.Command("codex", "login", "status").Run(); err != nil {
		t.Skip("codex isn't installed or logged in")
	}
	local, thread := delegateTwice(t, codex.H, "", func(local *sh.Local, thread string) {
		f, err := codex.H.Find(local, thread)
		must(t, err)
		rollout, err := os.ReadFile(f.History)
		must(t, err)
		turns := 0
		for line := range strings.Lines(string(rollout)) {
			var item struct {
				Type    string `json:"type"`
				Payload struct {
					Approval   string `json:"approval_policy"`
					Permission struct {
						Type  string `json:"type"`
						Files struct {
							Type string `json:"type"`
						} `json:"file_system"`
						Network string `json:"network"`
					} `json:"permission_profile"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &item) != nil || item.Type != "turn_context" {
				continue
			}
			turns++
			if p := item.Payload; p.Approval != "never" || p.Permission.Type != "managed" || p.Permission.Files.Type != "restricted" || p.Permission.Network != "restricted" {
				t.Errorf("turn %d ran with approvals %q and permissions %+v, want never and a managed, restricted sandbox without network", turns, p.Approval, p.Permission)
			}
		}
		if turns < 2 {
			t.Errorf("the rollout records %d turns, want both", turns)
		}
	})
	if _, err := codex.H.Find(local, thread); !errors.Is(err, harness.ErrNoSession) {
		t.Errorf("after CleanTask, finding thread %s gave %v", thread, err)
	}
}

// Not named TestContract…: the nightly has no Antigravity login.
func TestAntigravityDelegateNamesItsConversationAndContinuesIt(t *testing.T) {
	local, err := sh.NewLocal(context.Background())
	must(t, err)
	if agy := local.Program("agy"); agy == "" || exec.Command(agy, "login", "--status").Run() != nil {
		t.Skip("agy isn't installed or logged in")
	}
	local, conversation := delegateTwice(t, antigravity.H, "", nil)
	if _, err := antigravity.H.Find(local, conversation); !errors.Is(err, harness.ErrNoSession) {
		t.Errorf("after CleanTask, finding conversation %s gave %v", conversation, err)
	}
}
