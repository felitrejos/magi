package main

import (
	"bufio"
	"errors"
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
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) moveHost(fake string) {
	f.t.Helper()
	claude := f.tool("claude", fake)
	f.config(`local_roots = ["~/laptop"]

[hosts.server]
claude = "` + claude + `"
roots = ["~/developer"]
secrets = [".env"]
`)
}

func (f *fixture) localSession(id, status string) (sessionProc, string) {
	f.t.Helper()
	transcript := f.quitSession(f.home, f.local, id)
	return f.runningSession(f.home, f.local, id, status), transcript
}

func (f *fixture) runningSession(home, dir, id, status string) sessionProc {
	f.t.Helper()
	proc := running(f.t, "claude-session-"+id[:8])
	f.register(home, proc.pid, `"entrypoint":"cli","sessionId":"`+id+`","cwd":"`+dir+`","startedAt":1,"status":"`+status+`"`)
	return proc
}

func (f *fixture) commitOnRecheck(repo string) func(string) {
	return func(step string) {
		if step == "recheck" {
			f.write(repo, "there.txt", "committed there meanwhile")
			f.git(repo, "add", "there.txt")
			f.git(repo, "commit", "-qm", "there")
		}
	}
}

func (f *fixture) yes(session, to string) string {
	f.t.Helper()
	text, _ := f.call("move_session", map[string]any{"session": session, "to": to})
	return digestIn(f.t, text)
}

func TestMoveRefusesUnknownAndUnmovableSessionsBeforeReachingTheHost(t *testing.T) {
	f := newFixture(t)
	f.moveHost(fakeClaudeThatStarts)
	fresh := "0f0f0f0f-1111-2222-3333-eeeeeeeeeeee"
	f.register(f.home, sleeping(t), `"entrypoint":"cli","sessionId":"`+fresh+`","status":"idle"`)
	codex := "01a24d85-2721-7c92-886e-359cffbaaa4b"
	f.codexThread(f.home, codex, f.local, true)
	f.write(f.home, "ssh-down", "")
	for id, want := range map[string]string{
		codex:                                  "can't move: moving Codex sessions isn't supported yet",
		fresh:                                  "session 0f0f0f0f hasn't started a conversation yet, so there's nothing to move",
		"0f0f0f0f-1111-2222-3333-777777777777": "no session 0f0f0f0f-1111-2222-3333-777777777777",
		"not-an-id":                            "is not a session id",
	} {
		if _, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), want) || strings.HasPrefix(err.Error(), "inspect") {
			t.Errorf("%s: err = %v, want %q", id, err, want)
		}
	}
}

func TestASessionBeingMovedIsntMovedAgain(t *testing.T) {
	f := newFixture(t)
	f.moveHost(fakeClaudeThatStarts)
	id := "0f0f0f0f-1111-2222-3333-cccccccccccc"
	unlock, err := lockMove(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "already being moved") {
		t.Errorf("err = %v, want the move refused while the session is being moved", err)
	}
}

func TestAReusedPidIsNotStopped(t *testing.T) {
	f := newFixture(t)
	proc, _ := f.localSession("0f0f0f0f-1111-2222-3333-dddddddddddd", "idle")
	s := harness.Session{ID: "0f0f0f0f-1111-2222-3333-dddddddddddd", PID: proc.pid, Started: "Mon Jan  1 00:00:00 2001"}
	if stopped, err := claude.H.StopIfIdle(f.machine(), s); err != nil || stopped {
		t.Fatalf("stopped = %v, %v", stopped, err)
	}
	if !alive(proc.pid) {
		t.Error("stop killed a process that only had the session's pid")
	}
}

func TestASessionLeftUnreapedCountsAsStopped(t *testing.T) {
	f := newFixture(t)
	program := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nwhile :; do sleep 1; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	parent := exec.Command("sh", "-c", `"$1" & echo $!; exec sleep 60`, "sh", program)
	parent.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-parent.Process.Pid, syscall.SIGKILL); parent.Wait() })
	pid, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	pid = strings.TrimSpace(pid)
	n, err := strconv.Atoi(pid)
	if err != nil || !alive(n) {
		t.Fatalf("claude %q isn't running before the stop: %v", pid, err)
	}
	t.Cleanup(func() { syscall.Kill(n, syscall.SIGKILL) })
	if err := claude.H.Stop(f.machine(), []harness.Session{{PID: n}}); err != nil {
		t.Fatal(err)
	}
	if alive(n) {
		t.Errorf("claude %s is still running", pid)
	}
}

func TestMoveSessionMovesAnIdleSessionButNotABusyOneOrItsCaller(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	idle, busy, self := "1a1a1a1a-1111-2222-3333-444444444444", "2b2b2b2b-1111-2222-3333-444444444444", "3c3c3c3c-1111-2222-3333-444444444444"
	idleProc, transcript := f.localSession(idle, "idle")
	busyProc, _ := f.localSession(busy, "busy")
	selfProc, _ := f.localSession(self, "idle")
	f.parent = selfProc.pid
	move := func(id string) (string, bool) {
		return f.call("move_session", map[string]any{"session": id[:8], "to": "server"})
	}
	confirmed := func(id, digest string) (string, bool) {
		return f.call("move_session", map[string]any{"session": id[:8], "to": "server", "digest": digest})
	}

	if text, failed := move(busy); !failed || !strings.Contains(text, "magi wait 2b2b2b2b") {
		t.Errorf("a busy session: %q", text)
	}
	f.agent = codex.H
	if text, failed := move(busy); !failed || !strings.Contains(text, "check session 2b2b2b2b with sessions now and then") || strings.Contains(text, "magi wait") {
		t.Errorf("a busy session, asked from Codex: %q", text)
	}
	f.agent = nil
	armedPath, _ := store.SessionPath("armed", busy, ".json")
	if _, err := os.Stat(armedPath); !os.IsNotExist(err) || !stillOpen(busyProc.exited) {
		t.Error("the busy session was armed or stopped")
	}
	if text, failed := move(self); !failed || !strings.Contains(text, "is this session; to move it, use the handoff skill") {
		t.Errorf("the caller's own session: %q", text)
	}
	asked, failed := move(idle)
	if failed || !strings.Contains(asked, "secret files, by name only: .env") || !strings.Contains(asked, "Nothing moved: this copy needs the user's yes first.") || !strings.Contains(asked, "call move_session again with the same session and to, plus digest ") || strings.Contains(asked, "Moved") {
		t.Errorf("an idle session with secret files, before the user's yes:\n%s", asked)
	}
	if !alive(idleProc.pid) {
		t.Fatal("the idle session was stopped before the user's yes")
	}
	if text, failed := confirmed(idle, digestIn(t, asked)); failed || !strings.Contains(text, "What goes to server:") || !strings.Contains(text, "Moved session 1a1a1a1a to server") || !strings.Contains(text, "in the Claude apps at https://claude.ai/code/bridge") {
		t.Errorf("an idle session:\n%s", text)
	}
	select {
	case <-idleProc.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the idle session wasn't stopped")
	}
	if _, err := os.Stat(transcript + ".handed-off-to-server"); err != nil {
		t.Errorf("the transcript wasn't retired: %v", err)
	}
	if got, want := f.git(f.remote, "status", "--porcelain"), f.git(f.local, "status", "--porcelain"); got != want {
		t.Errorf("server status:\n%s\nwant:\n%s", got, want)
	}
	if entries, err := readLog(); err != nil || len(entries) != 1 || entries[0].Session != idle || entries[0].To != "server" {
		t.Errorf("log = %+v, %v", entries, err)
	}
}

func TestMoveSessionSendsASessionThatWasQuitHereToAHost(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "7a7a7a7a-1111-2222-3333-444444444444"
	f.quitSession(f.home, f.local, id)
	if text, failed := f.call("move_session", map[string]any{"session": id, "to": "server"}); failed || !strings.Contains(text, "Moved session 7a7a7a7a to server") {
		t.Fatalf("move_session:\n%s", text)
	}
}

func TestMoveSessionBringsASessionHereFromAHost(t *testing.T) {
	f := newFixture(t)
	id := "4d4d4d4d-1111-2222-3333-444444444444"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
	exited := f.runningSession(filepath.Join(f.home, "server"), f.remote, id, "idle").exited

	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": f.machine().Name(), "digest": f.yes(id[:8], f.machine().Name())})
	if failed || !strings.Contains(text, "Brought session 4d4d4d4d back from server to "+f.local) || strings.HasSuffix(strings.TrimSpace(text), "..") {
		t.Fatalf("move_session:\n%s", text)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the session on the server wasn't stopped")
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt here = %q", got)
	}
	if !strings.Contains(f.rexWindows(), "claude") {
		t.Errorf("no tab opened here: %q", f.rexWindows())
	}
}

func TestAMoveThatFailsAfterStoppingTheSessionReopensItHere(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-444444444444"
	f.clone(f.remote)
	f.localSession(id, "idle")
	if _, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard, Progress: f.commitOnRecheck(f.remote)}); err == nil || !strings.HasPrefix(err.Error(), "sync: ") || !strings.Contains(err.Error(), "magi reopened it here in a Rex tab") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(f.rexWindows(), "claude") || journaled(id) {
		t.Errorf("no tab opened here, or the move stayed journaled: %q", f.rexWindows())
	}
}

func TestMoveSessionAsksAgainWithoutStoppingWhenWhatGoesChangedSinceTheYes(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "6f6f6f6f-1111-2222-3333-888888888888"
	proc, _ := f.localSession(id, "idle")
	yes := f.yes(id[:8], "server")
	f.write(f.local, ".env.local", "NEW=1")
	f.config(strings.Replace(f.read(filepath.Join(f.home, ".config", "magi"), "config.toml"), `secrets = [".env"]`, `secrets = [".env", ".env.local"]`, 1))
	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "server", "digest": yes})
	if failed || !strings.Contains(text, "Moving session 6f6f6f6f to server: confirm\n") || !strings.Contains(text, "Nothing moved: what goes changed since the user's yes.") || !strings.Contains(text, "call move_session again with the same session and to, plus digest ") || !strings.Contains(text, "secret files, by name only: .env and .env.local") || digestIn(t, text) == yes || strings.Contains(text, "reopened") {
		t.Errorf("a yes to an older list:\n%s", text)
	}
	select {
	case <-proc.exited:
		t.Error("the session was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	if f.read(f.remote, ".env") != "<missing>" {
		t.Error("the copy went across")
	}
}

func TestAMoveWhoseListChangesWhileTheSessionStopsIsRefusedBeforeCopyingAndReopensIt(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "6f6f6f6f-1111-2222-3333-999999999999"
	f.localSession(id, "idle")
	addFile := func(step string) {
		if step == "recheck" {
			f.write(f.local, "new-notes.txt", "written as the session stopped")
		}
	}
	m := agreed(t, pushHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard, Progress: addFile})
	_, err := pushHere(m)
	if yes, ok := errors.AsType[needsYes](err); !ok || !strings.Contains(err.Error(), "what goes changed since the user's yes") || !strings.Contains(err.Error(), "magi reopened it here in a Rex tab") || !slices.Contains(yes.Copy.Untracked, "new-notes.txt") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(f.rexWindows(), "claude") {
		t.Errorf("no tab opened here: %q", f.rexWindows())
	}
	if f.read(f.remote, ".env") != "<missing>" || journaled(id) {
		t.Error("the copy went across or the move stayed journaled")
	}
}

func TestAMoveNoLongerWantedStopsNothing(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-aaaaaaaaaaaa"
	proc, _ := f.localSession(id, "idle")
	quit := "6f6f6f6f-1111-2222-3333-bbbbbbbbbbbb"
	f.quitSession(f.home, f.local, quit)
	for _, session := range []string{id, quit} {
		_, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: session}, StillWanted: func() error { return errCancelled }})
		if !errors.Is(err, errCancelled) || journaled(session) {
			t.Errorf("%s: err = %v, journaled %v", session, err, journaled(session))
		}
	}
	select {
	case <-proc.exited:
		t.Error("the session was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	if windows := f.rexWindows(); strings.Contains(windows, "claude") {
		t.Errorf("a cancelled move opened a tab: %q", windows)
	}
}

func TestAMoveInspectsOnceAndStopsTheSessionThatRunsWhenItStops(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-777777777777"
	first, _ := f.localSession(id, "idle")
	var second sessionProc
	var steps []string
	recorded := false
	progress := func(step string) {
		steps = append(steps, step)
		switch step {
		case "inspect":
			syscall.Kill(first.pid, syscall.SIGKILL)
			<-first.exited
			os.Remove(filepath.Join(f.home, ".claude", "sessions", strconv.Itoa(first.pid)+".json"))
			second, _ = f.localSession(id, "idle")
		case "stop":
			recorded = journaled(id) && stillOpen(second.exited)
		}
	}
	if _, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard, Progress: progress}); err != nil {
		t.Fatal(err)
	}
	if len(steps) < 5 || strings.Join(steps[:5], " ") != "inspect confirm stop recheck sync" || !recorded {
		t.Errorf("steps %v, recorded before stopping %v", steps, recorded)
	}
	select {
	case <-second.exited:
	case <-time.After(5 * time.Second):
		t.Error("the session resumed during the move still runs here")
	}
}

func TestAMoveThatCantGoLeavesTheSessionRunningWhereItIs(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.clone(f.remote)
	id := "6f6f6f6f-1111-2222-3333-555555555555"
	proc, _ := f.localSession(id, "idle")
	f.write(f.remote, "kept.txt", "edited there")
	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "server"})
	if !failed || !strings.Contains(text, "has uncommitted changes") || strings.Contains(text, "reopened") {
		t.Errorf("move_session:\n%s", text)
	}
	select {
	case <-proc.exited:
		t.Error("the session was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	if windows := f.rexWindows(); strings.Contains(windows, "claude") {
		t.Errorf("a refused move opened a tab: %q", windows)
	}
}

func TestAMoveReportKeepsTheRemoteControlLinkWhenTheTabIsShown(t *testing.T) {
	res := Result{Session: "0f0f0f0f-1111-2222-3333-444444444444", To: "server", Where: "open in Rex on server (1 connected)", Link: "https://claude.ai/code/cse_1"}
	if report := res.Report(); !strings.Contains(report, "open in Rex on server (1 connected)") || !strings.Contains(report, "https://claude.ai/code/cse_1") {
		t.Errorf("report = %q", report)
	}
}
