package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) agentHost(api string) {
	f.t.Helper()
	f.taskHost()
	f.addConfig("forward_ssh_agent = true\n")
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

func (f *fixture) agentForwardsSettled(want int) []string {
	f.t.Helper()
	eventually(5*time.Second, func() bool { return len(f.agentForwards()) == want })
	return f.agentForwards()
}

func TestTasksOnAHostThatGetsTheSSHAgentShareOneForwardUntilTheLastIsCollected(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	var ids []string
	for i := range 2 {
		if i == 1 {
			t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "other-login.sock"))
		}
		s := f.task(TaskSpec{Kind: kindRun, Command: `[ -f "$MAGI_TEST_REX/agent-up" ] && touch saw-agent; sleep 30`})
		if len(s.Notes) > 0 {
			t.Errorf("task %d's notes = %q, want none", i+1, s.Notes)
		}
		ids = append(ids, s.Task.ID)
		if !waitForFile(t, filepath.Join(s.Task.RunDir, "saw-agent"), 5*time.Second) {
			t.Errorf("task %s ran before its SSH agent was forwarded", s.Task.ID)
		}
	}
	want := f.rexSession("acme").ID + " ssh-agent " + filepath.Join(f.home, "agent.sock")
	if agents := f.agentForwards(); len(agents) != 1 || agents[0] != want {
		t.Fatalf("agent forwards = %q, want one, %q, shared by both tasks", agents, want)
	}
	if windows := f.rexWindows(); strings.Count(windows, "magi ssh agent · acme") != 1 {
		t.Errorf("Rex has the windows %q, want one ssh agent tab in magi's session", windows)
	}
	if _, err := collectTask(ids[0], true); err != nil {
		t.Fatal(err)
	}
	records, err := listAgents()
	if err != nil || len(records) != 1 || !slices.Equal(records[0].Users, ids[1:]) {
		t.Errorf("after collecting one task, the agent's records are %+v (%v), want it kept for the other task alone", records, err)
	}
	if agents, windows := f.agentForwards(), f.rexWindows(); len(agents) != 1 || !strings.Contains(windows, "magi ssh agent · acme") {
		t.Errorf("after collecting one task, agent forwards = %q and windows %q, want it kept for the other", agents, windows)
	}
	if _, err := collectTask(ids[1], true); err != nil {
		t.Fatal(err)
	}
	if agents, windows := f.agentForwardsSettled(0), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("after collecting both tasks, agent forwards = %q and windows %q, want none", agents, windows)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	asked := strings.Count(f.read(f.rexState(), "calls"), "forward ls")
	s := f.task(TaskSpec{Kind: kindRun, Command: "true"})
	if notes := strings.Join(s.Notes, "\n"); !strings.Contains(notes, "forwarding this machine's SSH agent to server failed: SSH_AUTH_SOCK isn't set here") || strings.Count(f.read(f.rexState(), "calls"), "forward ls") != asked {
		t.Errorf("with no SSH agent here, the task's notes = %q and it waited on Rex for a forward", notes)
	}
}

func TestMagiUnderCodexNeverForwardsThisMachinesSSHAgent(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.addConfig("codex = \"~/bin/codex\"\nforward_ssh_agent = true\n")
	f.write(f.home, "rex-api", "31")
	f.write(f.rexState(), "api-server", "31")
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "agent.sock"))
	f.agent = codex.H
	want := "magi under Codex doesn't forward this machine's SSH agent to server"
	text, failed := f.call("run_elsewhere", map[string]any{"command": "true", "host": "server", "dir": f.local})
	if failed || !strings.Contains(text, want) {
		t.Errorf("run_elsewhere from Codex:\n%s", text)
	}
	id := "1a1a1a1a-1111-2222-3333-555555555555"
	f.localSession(id, "idle")
	var kept []string
	reachedStep = func(string) {
		path, _ := movePath(id)
		var j moveJournal
		store.ReadJSON(path, &j)
		kept = append(kept, j.KeptAgent)
	}
	t.Cleanup(func() { reachedStep = func(string) {} })
	if text, failed = f.call("move_session", map[string]any{"session": id[:8], "to": "server"}); !failed && strings.Contains(text, "digest ") {
		text, failed = f.call("move_session", map[string]any{"session": id[:8], "to": "server", "digest": digestIn(t, text)})
	}
	if failed || !strings.Contains(text, "Moved session 1a1a1a1a to server") || !strings.Contains(text, want) {
		t.Errorf("move_session from Codex:\n%s", text)
	}
	if len(kept) == 0 || slices.ContainsFunc(kept, func(note string) bool { return note != keptAgentNote(codex.H, "server") }) {
		t.Errorf("the move's journal kept the agent with %q, want magi under Codex's note at every step, so its recovery doesn't forward it", kept)
	}
	if agents, calls := f.agentForwards(), f.read(f.rexState(), "calls"); len(agents) > 0 || strings.Contains(calls, "ssh-agent") {
		t.Errorf("agent forwards = %q; Rex calls:\n%s", agents, calls)
	}
}

func TestAnSSHAgentThatDoesntAnswerIsNamedWhenSSHFails(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.write(f.home, "ssh-down-fakehost", "")
	f.tool("ssh-add", "#!/bin/sh\nexit 2\n")
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "gone.sock"))
	if _, err := newRemote(context.Background(), serverHost("")); err == nil || !strings.Contains(err.Error(), "the SSH agent at "+filepath.Join(f.home, "gone.sock")+" doesn't answer") {
		t.Errorf("with a dead agent: %v", err)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err := newRemote(context.Background(), serverHost("")); err == nil || strings.Contains(err.Error(), "SSH agent") {
		t.Errorf("with no agent: %v", err)
	}
}

func TestATaskThatCantGetTheSSHAgentRunsWithoutItAndSaysWhy(t *testing.T) {
	for _, c := range []struct {
		why, api, knob, note string
	}{
		{"its Rex is too old", "24", "", "this machine's SSH agent can't be forwarded to server: its Rex has API revision 24, and forwarding needs 31"},
		{"Rex here doesn't answer", "31", "rex-status-fails", "forwarding this machine's SSH agent to server failed: "},
	} {
		t.Run(c.why, func(t *testing.T) {
			f := newFixture(t)
			f.agentHost(c.api)
			if c.knob != "" {
				f.write(f.home, c.knob, "")
			}
			s := f.task(TaskSpec{Kind: kindRun, Command: "true"})
			if notes := strings.Join(s.Notes, "\n"); !strings.HasPrefix(notes, c.note) {
				t.Errorf("notes = %q", notes)
			}
			if agents := f.agentForwards(); len(agents) > 0 {
				t.Errorf("agent forwards = %q, want none", agents)
			}
			if r := f.waitForTask(s.Task.ID); r.State.State != "done" {
				t.Errorf("the task ended %+v", r.State)
			}
		})
	}
}

func TestAMovedSessionGetsTheSSHAgentWithoutWaitingForItUntilItComesBack(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	f.write(f.rexState(), "agent-connecting", "")
	id := "0f0f0f0f-1111-2222-3333-999999999990"
	m := f.handoffToServer(id)
	m.Host.ForwardAgent = true
	res := f.moved(m)
	if calls := f.read(f.rexState(), "calls"); strings.Contains(calls, "forward ls") || len(res.Notes) > 0 {
		t.Errorf("the move waited on its SSH agent forward; notes %q, calls:\n%s", res.Noted(), calls)
	}
	if agents := f.agentForwardsSettled(1); len(agents) != 1 {
		t.Fatalf("after the move, agent forwards = %q, want one; notes %q", agents, res.Noted())
	}
	f.moved(takeBack(id, m.Host))
	if agents, windows := f.agentForwardsSettled(0), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("after the session came back, agent forwards = %q and windows %q, want none", agents, windows)
	}
}

func TestAMoveWhosePortsCantBeFollowedDoesntGetTheSSHAgent(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	f.write(f.rexState(), "start-fails", "ports · ")
	m := f.handoffToServer("0f0f0f0f-1111-2222-3333-999999999992")
	m.Host.ForwardAgent = true
	res := f.moved(m)
	if notes := res.Noted(); !strings.Contains(notes, "forwarding its ports failed") || !strings.Contains(notes, "so this machine's SSH agent isn't forwarded to server either") {
		t.Errorf("notes %q", notes)
	}
	if agents, windows := f.agentForwards(), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("with no follower to end it, the SSH agent was forwarded anyway: %q, windows %q", agents, windows)
	}
}

func TestSetupStopsForTheSSHAgentOnlyWhenRexIsTooOld(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.tool("claude", fakeClaudeToSetUp)
	if err := os.MkdirAll(filepath.Join(server, "code"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(f.home, "agent.sock"))
	setup := map[string]any{"host": "server", "ssh": "fakehost", "local_roots": []string{"~/laptop"}, "forward_ssh_agent": true}
	text, failed := f.call("setup_machine", setup)
	if failed || !strings.Contains(text, "Rex here has API revision 24, and forwarding needs 31. Update that Rex") || strings.Contains(text, "Saved server") {
		t.Errorf("with Rex too old here:\n%s", text)
	}
	f.write(f.home, "rex-api", "31")
	text, failed = f.call("setup_machine", setup)
	if failed || !strings.Contains(text, "its Rex has API revision 24, and forwarding needs 31. Update that Rex, or call setup_machine again with forward_ssh_agent false.") || strings.Contains(text, "Saved server") {
		t.Errorf("with Rex too old on the server:\n%s", text)
	}
	f.write(server, "rex-api", "31")
	f.write(f.rexState(), "api-server", "31")
	f.write(f.home, "rex-status-fails", "")
	f.agent = codex.H
	text, failed = f.call("setup_machine", setup)
	if failed || strings.Contains(text, "Update that Rex") || !strings.Contains(text, "Saved server") || !strings.Contains(text, "Fix what failed above") {
		t.Errorf("with Rex here not answering:\n%s", text)
	}
	if !strings.Contains(text, "Not for work Codex sends, though: magi under Codex doesn't forward this machine's SSH agent to server") {
		t.Errorf("setup_machine from Codex doesn't say Codex's work keeps the agent:\n%s", text)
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

func TestATaskThatFailsToStartReleasesTheSSHAgentAfterItsTimeLimit(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	shell := f.rexStart("acme", "shell", "sleep", "60")
	if err := shareAgent(f.machine(), "server", shell.Session, "acme", "task-1"); err != nil {
		t.Fatal(err)
	}
	if agents := f.agentForwardsSettled(1); len(agents) != 1 {
		t.Fatalf("agent forwards = %q, want one", agents)
	}
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	local := f.machine().With(expired)
	if err := abandonTab(local, local, sh.Tab{}, "task-1"); err != nil {
		t.Fatal(err)
	}
	if agents, windows := f.agentForwardsSettled(0), f.rexWindows(); len(agents) > 0 || strings.Contains(windows, "ssh agent") {
		t.Errorf("after the task's time limit ran out, agent forwards = %q and windows %q, want none", agents, windows)
	}
}

func TestAnSSHAgentShareThatCantAskRexDoesntAddItsUser(t *testing.T) {
	f := newFixture(t)
	f.agentHost("31")
	shell := f.rexStart("acme", "shell", "sleep", "60")
	if err := shareAgent(f.machine(), "server", shell.Session, "acme", "task-1"); err != nil {
		t.Fatal(err)
	}
	f.write(f.home, "rex-status-fails", "")
	if err := shareAgent(f.machine(), "server", shell.Session, "acme", "task-2"); err == nil {
		t.Fatal("sharing the agent with Rex here not answering succeeded")
	}
	if records, err := listAgents(); err != nil || len(records) != 1 || !slices.Equal(records[0].Users, []string{"task-1"}) {
		t.Errorf("agent records = %+v, %v, want only task-1's", records, err)
	}
}
