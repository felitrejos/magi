package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (f *fixture) armedToMove(id string) (sessionProc, string) {
	f.t.Helper()
	f.serverHome()
	f.moveHost(fakeClaudeThatAnswers)
	proc, transcript := f.localSession(id, "idle")
	pid := strconv.Itoa(proc.pid)
	f.t.Setenv("CLAUDE_PID", pid)
	path, _ := store.SessionPath("armed", id, ".json")
	f.write(filepath.Dir(path), filepath.Base(path), `{"host":"server","pid":`+pid+`}`)
	return proc, `{"session_id":"` + id + `","transcript_path":"` + transcript + `","cwd":"` + f.local + `"}`
}

func (f *fixture) cutOff(id, step, stdin string, args ...string) {
	f.t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "MAGI_TEST_RUN="+strings.Join(args, " "))
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	path, _ := movePath(id)
	for deadline := time.Now().Add(time.Minute); ; {
		select {
		case <-exited:
			f.t.Fatalf("magi %s ended before %s:\n%s", strings.Join(args, " "), step, out.String())
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("magi %s never reached %s", strings.Join(args, " "), step)
		}
		var j moveJournal
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &j) == nil && j.Step == step {
			break
		}
	}
	cmd.Process.Signal(syscall.SIGSTOP)
	orphans := descendants(cmd.Process.Pid)
	cmd.Process.Kill()
	<-exited
	eventually(15*time.Second, func() bool {
		return !slices.ContainsFunc(orphans, func(pid int) bool { return syscall.Kill(pid, 0) == nil })
	})
}

func descendants(pid int) []int {
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(pid)).Output()
	var all []int
	for _, field := range strings.Fields(string(out)) {
		child, _ := strconv.Atoi(field)
		all = append(append(all, child), descendants(child)...)
	}
	return all
}

func (f *fixture) appendTurn(path string) {
	f.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(`{"type":"user","message":{"content":"keep going"}}` + "\n"); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) answered(id string) {
	f.t.Helper()
	path := f.transcript(filepath.Join(f.home, "server"), f.remote, id)
	if !eventually(10*time.Second, func() bool { data, _ := os.ReadFile(path); return bytes.Contains(data, []byte(`"type":"assistant"`)) }) {
		f.t.Fatal("the copy on the server never answered")
	}
}

func (f *fixture) status() string {
	f.t.Helper()
	text, failed := f.call("status", nil)
	if failed {
		f.t.Fatal(text)
	}
	return text
}

func (f *fixture) runsOnServer(id string) bool {
	f.t.Helper()
	sessions, err := liveSessions(f.remoteHost())
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.ContainsFunc(sessions, func(s liveSession) bool { return s.SessionID == id })
}

func TestStatusLeavesOneCopyWhereverTheStopHookWasKilled(t *testing.T) {
	for i, step := range []string{"finish", "retire"} {
		t.Run(step, func(t *testing.T) {
			f := newFixture(t)
			id := "0f0f0f0f-1111-2222-3333-12345678900" + strconv.Itoa(i)
			proc, hook := f.armedToMove(id)
			f.cutOff(id, step, hook, "hook", "stop")
			if step == "finish" {
				f.answered(id)
				if !stillOpen(proc.exited) || !f.runsOnServer(id) {
					t.Fatal("killing the hook after launch should leave a copy on each machine")
				}
			}
			recorded := journaled(id)
			out := f.status()
			there := step == "retire"
			if here, server := stillOpen(proc.exited), f.runsOnServer(id); here == there || server != there || journaled(id) {
				t.Fatalf("running here %v, on the server %v, still recorded %v\n%s", here, server, journaled(id), out)
			}
			moved := f.read(filepath.Join(f.home, ".magi", "moved"), id)
			if there {
				if moved != "server\n" || recorded && !strings.Contains(out, "The copy on server is the live one") {
					t.Errorf("moved marker %q\n%s", moved, out)
				}
				return
			}
			if moved != "<missing>" || !strings.Contains(out, "The copy here is the live one") {
				t.Errorf("moved marker %q\n%s", moved, out)
			}
		})
	}
}

func TestACutOffMoveIsSettledWhenTheToolServerStarts(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789013"
	proc, hook := f.armedToMove(id)
	f.cutOff(id, "sync", hook, "hook", "stop")
	t.Cleanup(func() { callerPID = 0 })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverSide, _ := mcp.NewInMemoryTransports()
	go serveMCP(ctx, serverSide)
	settled := func() bool {
		return !journaled(id) && strings.Contains(f.read(filepath.Join(f.home, ".magi"), "handoffs.jsonl"), `"kind":"settled"`)
	}
	if !eventually(20*time.Second, settled) {
		t.Fatal("starting the tool server didn't settle the move")
	}
	if !stillOpen(proc.exited) || f.runsOnServer(id) || f.read(filepath.Join(f.home, ".magi", "moved"), id) != "<missing>" {
		t.Error("the copy here should be the live one")
	}
	if out := f.status(); !strings.Contains(out, "The copy here is the live one") {
		t.Errorf("status doesn't say how the move was settled:\n%s", out)
	}
}

func TestAMoveWhoseUndoCantReachTheHostIsSettledOnceItAnswers(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	id := "0f0f0f0f-1111-2222-3333-123456789010"
	h := f.handoffToServer(id)
	f.rexHost("other", "ssh://otherhost")
	f.config("[hosts.server]\nclaude = \"" + h.Host.Claude + "\"\nroots = [\"~/developer\"]\n[hosts.other]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	down := filepath.Join(f.home, "ssh-down")
	h.Progress = func(step string) {
		if step == "start" {
			f.write(f.home, "ssh-down", "")
		}
	}
	if _, err := h.Run(context.Background()); err == nil {
		t.Fatal("the move succeeded with the network down")
	}
	if out := f.status(); !strings.Contains(out, "magi can't reach server") || !journaled(id) || !strings.Contains(f.rexWindows(), "claude") {
		t.Fatalf("with the network down:\n%s", out)
	}
	if _, err := pushHere(Move{HostName: "other", Session: remoteSession{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "magi can't reach server") || !journaled(id) {
		t.Fatalf("a move to another host went ahead: %v", err)
	}
	if err := os.Remove(down); err != nil {
		t.Fatal(err)
	}
	out := f.status()
	if journaled(id) || strings.Contains(f.rexWindows(), "claude") || !strings.Contains(out, "the user can resume it in "+f.local) {
		t.Errorf("once the network is back, Rex has %q:\n%s", f.rexWindows(), out)
	}
}

func TestAMoveCutOffAtTheStopIsSettledHere(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "0f0f0f0f-1111-2222-3333-123456789014"
	f.localSession(id, "idle")
	f.cutOff(id, "stop", "", "move", id, "server")
	out := f.status()
	if journaled(id) || !strings.Contains(out, "The copy here is the live one") || strings.Contains(out, "it created on") {
		t.Errorf("status:\n%s", out)
	}
}

func TestAPullCutOffAfterTheTranscriptArrivedIsFinishedByStatus(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789011"
	there := f.sessionToTakeBack(fakeClaude, id)
	yes := agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}})
	f.cutOff(id, "retire", "", "pull", "server", id, yes.Digest)
	os.Remove(filepath.Join(f.home, ".magi", "handoffs.jsonl"))
	out := f.status()
	if journaled(id) || !strings.Contains(out, "The copy here is the live one") || !strings.Contains(out, "pull   0f0f0f0f") {
		t.Errorf("status:\n%s", out)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" || f.read(filepath.Join(f.home, "server", ".magi", "moved"), id) != f.machine().Name()+"\n" {
		t.Error("the copy on the server still takes prompts")
	}
	here := f.transcript(f.home, f.local, id)
	if f.read(filepath.Dir(here), filepath.Base(here)) == "<missing>" {
		t.Error("the transcript here is gone")
	}
	entries, _ := readLog()
	if pulls := slices.DeleteFunc(entries, func(e logEntry) bool { return e.Kind != "pull" }); len(pulls) != 1 {
		t.Errorf("pull log entries = %+v", pulls)
	}
}

func TestAPullCutOffBeforeThisMacWasRenamedIsFinishedUnderItsNewName(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789016"
	there := f.sessionToTakeBack(fakeClaude, id)
	yes := agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}})
	f.cutOff(id, "retire", "", "pull", "server", id, yes.Digest)
	path, _ := movePath(id)
	var j map[string]any
	if err := store.ReadJSON(path, &j); err != nil {
		t.Fatal(err)
	}
	j["to"] = "Old-Name"
	if err := store.WriteJSON(path, j); err != nil {
		t.Fatal(err)
	}
	if out := f.status(); journaled(id) {
		t.Fatalf("status:\n%s", out)
	}
	name := f.machine().Name()
	if got := f.read(filepath.Join(f.home, "server", ".magi", "moved"), id); got != name+"\n" {
		t.Errorf("the server's copy says it moved to %q, want %q", got, name)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)+".handed-off-to-"+name) == "<missing>" {
		t.Errorf("the server's transcript isn't labelled with %s", name)
	}
}

func TestWhenBothCopiesWereUsedStatusWaitsUntilOneIsQuit(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789012"
	proc, hook := f.armedToMove(id)
	f.cutOff(id, "finish", hook, "hook", "stop")
	f.answered(id)
	here := f.transcript(f.home, f.local, id)
	f.appendTurn(here)
	f.appendTurn(f.transcript(filepath.Join(f.home, "server"), f.remote, id))
	if out := f.status(); !journaled(id) || !stillOpen(proc.exited) || !f.runsOnServer(id) || !strings.Contains(out, "Quit the one you don't want") {
		t.Fatalf("with both copies used:\n%s", out)
	}
	syscall.Kill(proc.pid, syscall.SIGKILL)
	<-proc.exited
	out := f.status()
	if journaled(id) || !f.runsOnServer(id) || !strings.Contains(out, "kept in "+here+".handed-off-to-server") {
		t.Errorf("after quitting the copy here:\n%s", out)
	}
	if f.read(filepath.Dir(here), filepath.Base(here)+".handed-off-to-server") == "<missing>" {
		t.Error("the turns taken here were dropped")
	}
}

func TestARecoveredMoveSettlesAndFollowsItsPortsWhenItsSSHAgentCantBeForwarded(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789015"
	_, hook := f.armedToMove(id)
	f.addConfig("forward_ssh_agent = true\n")
	f.write(f.home, "rex-api", "31")
	f.write(f.rexState(), "api-server", "31")
	t.Setenv("SSH_AUTH_SOCK", "")
	f.cutOff(id, "finish", hook, "hook", "stop")
	f.answered(id)
	f.appendTurn(f.transcript(filepath.Join(f.home, "server"), f.remote, id))
	out := f.status()
	if journaled(id) || !strings.Contains(out, "The copy on server is the live one") || !strings.Contains(out, "forwarding this machine's SSH agent to server failed: SSH_AUTH_SOCK isn't set here") {
		t.Errorf("status:\n%s", out)
	}
	if !forwarded(id) || !strings.Contains(f.rexWindows(), "magi ports · ") {
		t.Errorf("the recovered move's ports aren't followed; windows %q", f.rexWindows())
	}
}

func TestAPullCutOffWhileWaitingForTheTurnKeepsTheSessionWhereItWas(t *testing.T) {
	remote := &sessionCopy{name: "server", used: true}
	here := &sessionCopy{here: true, used: true}
	r := recovery{j: &moveJournal{Kind: "pull", Step: "stop"}, from: remote, to: here}
	if got := r.live(); got != remote {
		t.Fatalf("live = %+v, want the copy on the server, since nothing was copied yet", got)
	}
}

func TestStatusSettlesAMoveAfterThisMachineWasRenamed(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-123456789019"
	there := f.sessionToTakeBack(fakeClaude, id)
	yes := agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}})
	f.cutOff(id, "retire", "", "pull", "server", id, yes.Digest)
	path, _ := movePath(id)
	var j map[string]any
	if err := store.ReadJSON(path, &j); err != nil {
		t.Fatal(err)
	}
	j["to"] = "Old-Name-Of-This-Mac"
	if err := store.WriteJSON(path, j); err != nil {
		t.Fatal(err)
	}
	out := f.status()
	if journaled(id) || !strings.Contains(out, "The copy here is the live one") {
		t.Errorf("status:\n%s", out)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" {
		t.Error("the copy on the server still takes prompts")
	}
}
