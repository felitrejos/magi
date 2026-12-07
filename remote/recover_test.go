package main

import (
	"bytes"
	"context"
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

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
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
	cmd.Env = append(os.Environ(), "MAGI_TEST_RUN="+strings.Join(args, " "), "MAGI_TEST_HOLD_AT="+step)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	path, _ := movePath(id)
	held := func() bool {
		var j moveJournal
		return !stillOpen(exited) || store.ReadJSON(path, &j) == nil && j.Step == step
	}
	if !eventually(time.Minute, held) {
		f.t.Fatalf("magi %s never reached %s", strings.Join(args, " "), step)
	}
	if !stillOpen(exited) {
		f.t.Fatalf("magi %s ended before %s:\n%s", strings.Join(args, " "), step, out.String())
	}
	cmd.Process.Signal(syscall.SIGSTOP)
	orphans := descendants(cmd.Process.Pid)
	f.t.Cleanup(func() {
		for _, pid := range orphans {
			syscall.Kill(pid, syscall.SIGTERM)
		}
	})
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
	sessions, err := claude.H.Live(f.remoteHost())
	if err != nil {
		f.t.Fatal(err)
	}
	return slices.ContainsFunc(sessions, func(s harness.Session) bool { return s.ID == id })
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
			out := f.status()
			there := step == "retire"
			if here, server := stillOpen(proc.exited), f.runsOnServer(id); here == there || server != there || journaled(id) {
				t.Fatalf("running here %v, on the server %v, still recorded %v\n%s", here, server, journaled(id), out)
			}
			moved := f.read(filepath.Join(f.home, ".magi", "moved"), id)
			if there {
				if moved != "server\n" || !strings.Contains(out, "The copy on server is the live one") {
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverSide, _ := mcp.NewInMemoryTransports()
	go serveMCP(ctx, serverSide, claude.H)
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
	if _, err := pushHere(Move{HostName: "other", Session: harness.Found{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "magi can't reach server") || !journaled(id) {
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

func TestACodexMoveCutOffBeforeItsCopyIsSettledHere(t *testing.T) {
	for i, step := range []string{"stop", "sync"} {
		t.Run(step, func(t *testing.T) {
			f := newFixture(t)
			server := f.serverHome()
			f.codexHost()
			f.clone(f.remote)
			id := "01a24d85-2721-7c92-886e-359cffbaaa6" + strconv.Itoa(i)
			rollout := f.idleCodexThread(f.home, id, f.local)
			f.cutOff(id, step, "", "move", id, "server")
			out := f.status()
			if journaled(id) || !strings.Contains(out, "The copy here is the live one") || f.read(filepath.Dir(rollout), filepath.Base(rollout)) == "<missing>" {
				t.Errorf("the rollout here is live: %v; status:\n%s", f.read(filepath.Dir(rollout), filepath.Base(rollout)) != "<missing>", out)
			}
			if calls := f.read(server, "codex-calls"); calls != "<missing>" {
				t.Errorf("the server never had the thread, yet Codex there was called:\n%s", calls)
			}
		})
	}
}

func TestARecoveredCodexMoveArchivesASourceResumedThereWhenTheOtherCopyRuns(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.codexHost()
	f.clone(f.remote)
	id := "01a24d85-2721-7c92-886e-359cffbaaa62"
	rollout := f.idleCodexThread(f.home, id, f.local)
	f.cutOff(id, "retire", "", "move", id, "server")
	there := strings.Replace(rollout, f.home, server, 1)
	f.write(filepath.Dir(there), filepath.Base(there), f.read(filepath.Dir(there), filepath.Base(there))+`{"timestamp":"2026-12-07T10:00:00.000Z","ordinal":9,"type":"event_msg","payload":{"type":"item_completed","thread_id":"`+id+`","turn_id":"t10","item":{"type":"UserMessage","id":"u10","content":[{"type":"text","text":"one more"}]}}}`+"\n")
	resumed := f.read(filepath.Dir(archivedRollout(rollout)), filepath.Base(rollout)) + `{"timestamp":"2026-12-07T10:00:00.000Z","type":"event_msg","payload":{"type":"user_message","message":"one more"}}` + "\n"
	f.write(filepath.Dir(rollout), filepath.Base(rollout), resumed)
	if err := os.Remove(archivedRollout(rollout)); err != nil {
		t.Fatal(err)
	}
	out := f.status()
	if !strings.Contains(out, "The copy on server is the live one") || !strings.Contains(out, "The turns taken here are kept in "+archivedRollout(rollout)) {
		t.Errorf("status:\n%s", out)
	}
	if f.read(filepath.Dir(archivedRollout(rollout)), filepath.Base(rollout)) != resumed || f.read(filepath.Dir(rollout), filepath.Base(rollout)) != "<missing>" {
		t.Error("the copy resumed here wasn't archived with its turns")
	}
}

func TestARecoveredCopyIsOpenInTheClaudeAppsOnlyWithARemoteControlLink(t *testing.T) {
	f := newFixture(t)
	for link, want := range map[string]bool{"": false, "https://claude.ai/code/cse_1": true} {
		to := &sessionCopy{m: f.remoteHost(), name: "server", procs: []harness.Session{{ID: "a", Link: link}}}
		r := recovery{j: &moveJournal{Session: "a", Tab: &sh.Tab{}, Where: Placement{Group: "acme"}}, to: to}
		if got := r.next(to); strings.Contains(got, "Remote Control") != want || !strings.HasPrefix(got, "it's open in Rex session acme on ") {
			t.Errorf("with link %q: %q", link, got)
		}
	}
}

func TestAnUndoCutOffAfterThePushSetTheTranscriptAsideRestoresIt(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-565656565652"
	h := f.handoffToServer(id)
	f.config("[hosts.server]\nclaude = \"" + h.Host.Claude + "\"\nroots = [\"~/developer\"]\n")
	var j moveJournal
	reachedStep = func(step string) {
		if path, _ := movePath(id); step == "retire" {
			store.ReadJSON(path, &j)
		}
	}
	t.Cleanup(func() { reachedStep = func(string) {} })
	f.moved(h)
	dir, name := filepath.Dir(h.Session.History), filepath.Base(h.Session.History)
	if f.read(dir, name) != "<missing>" {
		t.Fatal("the push didn't set the transcript here aside")
	}
	j.Undone = true
	path, _ := movePath(id)
	if err := store.WriteJSON(path, &j); err != nil {
		t.Fatal(err)
	}
	if out := f.status(); journaled(id) || !strings.Contains(out, "The copy here is the live one") {
		t.Fatalf("status:\n%s", out)
	}
	if f.read(dir, name) == "<missing>" || f.read(dir, name+".handed-off-to-server") != "<missing>" {
		t.Error("the undo left the transcript here set aside, so the session can't resume anywhere")
	}
}

func TestAPullCutOffAfterTheTranscriptArrivedIsFinishedByStatusUnderThisMacsCurrentName(t *testing.T) {
	for _, name := range []string{"same name", "renamed since", "recorded without its agent"} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			id := "0f0f0f0f-1111-2222-3333-123456789011"
			there := f.sessionToTakeBack(fakeClaude, id)
			yes := agreed(t, pullHere, Move{HostName: "server", Session: harness.Found{ID: id}})
			f.cutOff(id, "retire", "", "pull", "server", id, yes.Digest)
			if name != "same name" {
				path, _ := movePath(id)
				var j map[string]any
				if err := store.ReadJSON(path, &j); err != nil {
					t.Fatal(err)
				}
				if j["harness"] != "claude" {
					t.Fatalf("the move record names agent %v, want claude", j["harness"])
				}
				if name == "renamed since" {
					j["to"] = "Old-Name"
				} else {
					delete(j, "harness")
				}
				if err := store.WriteJSON(path, j); err != nil {
					t.Fatal(err)
				}
			}
			os.Remove(filepath.Join(f.home, ".magi", "handoffs.jsonl"))
			out := f.status()
			if journaled(id) || !strings.Contains(out, "The copy here is the live one") || !strings.Contains(out, "pull   0f0f0f0f") {
				t.Errorf("status:\n%s", out)
			}
			here := f.machine().Name()
			if got := f.read(filepath.Join(f.home, "server", ".magi", "moved"), id); got != here+"\n" {
				t.Errorf("the server's copy says it moved to %q, want %q", got, here)
			}
			if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" || f.read(filepath.Dir(there), filepath.Base(there)+".handed-off-to-"+here) == "<missing>" {
				t.Errorf("the server's transcript wasn't set aside for %s", here)
			}
			transcript := f.transcript(f.home, f.local, id)
			if f.read(filepath.Dir(transcript), filepath.Base(transcript)) == "<missing>" {
				t.Error("the transcript here is gone")
			}
			entries, _ := readLog()
			if pulls := slices.DeleteFunc(entries, func(e logEntry) bool { return e.Kind != "pull" }); len(pulls) != 1 {
				t.Errorf("pull log entries = %+v", pulls)
			}
		})
	}
}

func TestStatusLeavesAMoveAloneWhileItsSessionHereIsStillBeingClosed(t *testing.T) {
	f := newFixture(t)
	delay := retireDelay
	retireDelay = time.Second
	t.Cleanup(func() { retireDelay = delay })
	id := "0f0f0f0f-1111-2222-3333-123456789019"
	proc, hook := f.armedToMove(id)
	var out strings.Builder
	if err := stopHook(strings.NewReader(hook), &out); err != nil || !strings.Contains(out.String(), "This copy is closing") {
		t.Fatalf("stop hook: %q, %v", out.String(), err)
	}
	if text := f.status(); !strings.Contains(text, "Session 0f0f0f0f is still being closed here after its move to server") {
		t.Errorf("status while the session here is still being closed:\n%s", text)
	}
	select {
	case <-proc.exited:
	case <-time.After(10 * time.Second):
		t.Error("the session here kept running after it was handed off")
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

func TestARecoveredMoveForwardsTheSSHAgentOnlyWhenItsMoverMay(t *testing.T) {
	for _, tc := range []struct {
		name, keptAgent, want string
	}{
		{"moved from Claude Code", "", "forwarding this machine's SSH agent to server failed: SSH_AUTH_SOCK isn't set here"},
		{"moved from Codex", "Codex", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			id := "0f0f0f0f-1111-2222-3333-123456789015"
			_, hook := f.armedToMove(id)
			f.addConfig("forward_ssh_agent = true\n")
			f.write(f.home, "rex-api", "31")
			f.write(f.rexState(), "api-server", "31")
			t.Setenv("SSH_AUTH_SOCK", "")
			f.cutOff(id, "finish", hook, "hook", "stop")
			if tc.keptAgent != "" {
				path, _ := movePath(id)
				var j moveJournal
				if err := store.ReadJSON(path, &j); err != nil {
					t.Fatal(err)
				}
				j.KeptAgent = tc.keptAgent
				if err := store.WriteJSON(path, j); err != nil {
					t.Fatal(err)
				}
			}
			f.answered(id)
			f.appendTurn(f.transcript(filepath.Join(f.home, "server"), f.remote, id))
			out := f.status()
			if journaled(id) || !strings.Contains(out, "The copy on server is the live one") || tc.want != "" && !strings.Contains(out, tc.want) || tc.want == "" && strings.Contains(out, "SSH agent") {
				t.Errorf("status:\n%s", out)
			}
			if !forwarded(id) || !strings.Contains(f.rexWindows(), "magi ports · ") {
				t.Errorf("the recovered move's ports aren't followed; windows %q", f.rexWindows())
			}
		})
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
