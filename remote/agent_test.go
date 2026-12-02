package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (f *fixture) agentHost(api string) {
	f.t.Helper()
	f.config(`local_roots = ["~/laptop"]
exclude = ["node_modules"]
[hosts.server]
claude = "~/bin/claude"
roots = ["~/developer"]
secrets = [".env", "secret.txt"]
forward_ssh_agent = true
`)
	f.write(f.home, "rex-api", "31")
	f.write(f.rexState(), "api-server", api)
	f.t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "agent.sock"))
}

func (f *fixture) agentForwards() []string {
	f.t.Helper()
	var agents []string
	for _, fw := range f.rexFake().Forwards {
		if len(fw.Listens) == 1 && strings.HasPrefix(fw.Listens[0], "ssh-agent ") && alive(fw.PID) {
			agents = append(agents, fw.Session+" "+fw.Listens[0])
		}
	}
	return agents
}

func TestTasksOnAHostThatGetsTheSSHAgentShareOneForwardUntilTheLastIsCollected(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	var ids []string
	for range 2 {
		s, err := startTask(context.Background(), TaskSpec{Kind: kindRun, Host: "server", Dir: f.local, Command: `[ -f "$MAGI_TEST_REX/agent-up" ] && touch saw-agent; sleep 30`})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.Task.ID)
		saw := filepath.Join(s.Task.RunDir, "saw-agent")
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if _, err := os.Stat(saw); err == nil {
				break
			}
		}
		if _, err := os.Stat(saw); err != nil {
			t.Errorf("task %s ran before its SSH agent was forwarded: %v", s.Task.ID, err)
		}
	}
	want := f.rexSession("acme") + " ssh-agent " + filepath.Join(f.home, "agent.sock")
	if agents := f.agentForwards(); len(agents) != 1 || agents[0] != want {
		t.Fatalf("agent forwards = %q, want one, %q, shared by both tasks", agents, want)
	}
	if windows := f.rexWindows(); strings.Count(windows, "magi ssh agent · acme") != 1 {
		t.Errorf("Rex has the windows %q, want one ssh agent tab in magi's session", windows)
	}
	if _, err := collectTask(ids[0], true); err != nil {
		t.Fatal(err)
	}
	if agents := f.agentForwards(); len(agents) != 1 {
		t.Errorf("after collecting one task, agent forwards = %q, want it kept for the other", agents)
	}
	if _, err := collectTask(ids[1], true); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); len(f.agentForwards()) > 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	if agents, windows := f.agentForwards(), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("after collecting both tasks, agent forwards = %q and windows %q, want none", agents, windows)
	}
}

func TestAHostOnAnOldRexRunsTheTaskWithoutTheSSHAgentAndSaysWhy(t *testing.T) {
	f := newFixture(t)
	f.agentHost("24")
	s, err := startTask(context.Background(), TaskSpec{Kind: kindRun, Host: "server", Dir: f.local, Command: "true"})
	if err != nil {
		t.Fatal(err)
	}
	if notes := strings.Join(s.Notes, "\n"); !strings.Contains(notes, "this machine's SSH agent can't be forwarded to server: its Rex has API revision 24, and forwarding needs 31") {
		t.Errorf("notes = %q", notes)
	}
	if agents := f.agentForwards(); len(agents) > 0 {
		t.Errorf("agent forwards = %q, want none", agents)
	}
	if r := f.waitForTask(s.Task.ID); r.State.State != "done" {
		t.Errorf("the task ended %+v", r.State)
	}
}

func TestAMovedSessionGetsTheSSHAgentUntilItComesBack(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	id := "0f0f0f0f-1111-2222-3333-999999999990"
	m := f.handoffToServer(id)
	m.Host.ForwardAgent = true
	res, err := agreed(t, runMove, m).Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if agents := f.agentForwards(); len(agents) != 1 {
		t.Fatalf("after the move, agent forwards = %q, want one; notes %q", agents, res.Noted())
	}
	if _, err := agreed(t, runMove, Move{Kind: "pull", HostName: "server", Host: m.Host, Session: remoteSession{ID: id}, NoTab: true, Out: io.Discard}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); len(f.agentForwards()) > 0 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	if agents, windows := f.agentForwards(), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("after the session came back, agent forwards = %q and windows %q, want none", agents, windows)
	}
}

func TestSetupSaysWhetherTheSSHAgentHereHasKeys(t *testing.T) {
	f := newFixture(t)
	for status, want := range map[string]string{"0": "", "1": "this machine's SSH agent has no keys", "2": "magi found no SSH agent here"} {
		f.tool("ssh-add", "#!/bin/sh\nexit "+status+"\n")
		t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "agent.sock"))
		if got := agentKeys(f.machine(), "server"); want == "" && got != "" || want != "" && !strings.Contains(got, want) {
			t.Errorf("with ssh-add -l exiting %s, setup says %q, want %q", status, got, want)
		}
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	if got := agentKeys(f.machine(), "server"); !strings.Contains(got, "magi found no SSH agent here") {
		t.Errorf("with no SSH_AUTH_SOCK, setup says %q", got)
	}
}
