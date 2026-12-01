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

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) moveHost(fake string) {
	f.t.Helper()
	f.isolatedTmux()
	claude := f.tool("claude", fake)
	f.config(`local_roots = ["~/laptop"]

[hosts.server]
ssh = "fakehost"
claude = "` + claude + `"
roots = ["~/developer"]
secrets = [".env"]
`)
}

type sessionProc struct {
	pid    int
	exited <-chan struct{}
}

func (f *fixture) localSession(id, status string) (sessionProc, string) {
	f.t.Helper()
	slug, err := projectSlug(f.local)
	if err != nil {
		f.t.Fatal(err)
	}
	transcript := filepath.Join(f.home, ".claude", "projects", slug, id+".jsonl")
	f.write(filepath.Dir(transcript), id+".jsonl", `{"cwd":"`+f.local+`"}`+"\n")
	proc := exec.Command(f.tool("claude-session-"+id[:8], "#!/bin/sh\nsleep 60\n"))
	if err := proc.Start(); err != nil {
		f.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { proc.Wait(); close(exited) }()
	f.t.Cleanup(func() { proc.Process.Kill(); <-exited })
	pid := strconv.Itoa(proc.Process.Pid)
	f.write(filepath.Join(f.home, ".claude", "sessions"), pid+".json",
		`{"pid":`+pid+`,"sessionId":"`+id+`","cwd":"`+f.local+`","startedAt":1,"status":"`+status+`"}`)
	return sessionProc{proc.Process.Pid, exited}, transcript
}

func (f *fixture) yes(session, to string) string {
	f.t.Helper()
	text, _ := f.call("move_session", map[string]any{"session": session, "to": to})
	return digestIn(f.t, text)
}

func TestMoveRefusesUnknownSessions(t *testing.T) {
	f := newFixture(t)
	f.moveHost(fakeClaudeThatStarts)
	fresh := "0f0f0f0f-1111-2222-3333-eeeeeeeeeeee"
	pid := strconv.Itoa(startFakeClaude(t, "60").Process.Pid)
	f.write(filepath.Join(f.home, ".claude", "sessions"), pid+".json", `{"pid":`+pid+`,"sessionId":"`+fresh+`","status":"idle"}`)
	for id, want := range map[string]string{
		fresh:                                  "session 0f0f0f0f hasn't started a conversation yet, so there's nothing to move",
		"0f0f0f0f-1111-2222-3333-777777777777": "no Claude Code session 0f0f0f0f-1111-2222-3333-777777777777",
		"not-an-id":                            "is not a Claude session id",
	} {
		if _, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", id, err, want)
		}
	}
}

func TestASecondMoveOfTheSameSessionIsRefused(t *testing.T) {
	f := newFixture(t)
	f.moveHost(fakeClaudeThatStarts)
	id := "0f0f0f0f-1111-2222-3333-cccccccccccc"
	f.localSession(id, "busy")
	unlock, err := lockMove(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "already being moved") {
		t.Errorf("err = %v", err)
	}
}

func TestAReusedPidIsNotStopped(t *testing.T) {
	f := newFixture(t)
	proc, _ := f.localSession("0f0f0f0f-1111-2222-3333-dddddddddddd", "idle")
	s := liveSession{PID: proc.pid, fromRegistry: fromRegistry{ProcStart: "Mon Jan  1 00:00:00 2001"}}
	if _, err := sh.Run(f.machine(), sessionScript, "stop", strconv.Itoa(s.PID), "0f0f0f0f-1111-2222-3333-dddddddddddd", s.since(), "claude"); err != nil {
		t.Fatal(err)
	}
	if !stillOpen(proc.exited) {
		t.Error("stop killed a process that only had the session's pid")
	}
}

func TestASessionLeftUnreapedCountsAsStopped(t *testing.T) {
	f := newFixture(t)
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(sleep, claude); err != nil {
		t.Fatal(err)
	}
	parent := exec.Command("sh", "-c", `"$1" 60 & echo $!; exec sleep 60`, "sh", claude)
	out, err := parent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { parent.Process.Kill(); parent.Wait() })
	pid, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sh.Run(f.machine(), sessionScript, "end", strings.TrimSpace(pid), ""); err != nil {
		t.Fatal(err)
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
	callerPID = selfProc.pid
	t.Cleanup(func() { callerPID = 0 })
	move := func(id string) (string, bool) {
		return f.call("move_session", map[string]any{"session": id[:8], "to": "server"})
	}
	confirmed := func(id, digest string) (string, bool) {
		return f.call("move_session", map[string]any{"session": id[:8], "to": "server", "digest": digest})
	}

	if text, failed := move(busy); !failed || !strings.Contains(text, "magi wait 2b2b2b2b") {
		t.Errorf("a busy session: %q", text)
	}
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
	if !stillOpen(idleProc.exited) {
		t.Fatal("the idle session was stopped before the user's yes")
	}
	if text, failed := confirmed(idle, digestIn(t, asked)); failed || !strings.Contains(text, "What goes to server:") || !strings.Contains(text, "Moved session 1a1a1a1a to server") || !strings.Contains(text, "in the Claude apps at https://claude.ai/code/bridge") || strings.Contains(text, "tmux attach") {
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
	slug, err := projectSlug(f.local)
	if err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.home, ".claude", "projects", slug), id+".jsonl", `{"cwd":"`+f.local+`"}`+"\n")
	callerPID = os.Getpid()
	t.Cleanup(func() { callerPID = 0 })
	if text, failed := f.call("move_session", map[string]any{"session": id, "to": "server"}); failed || !strings.Contains(text, "Moved session 7a7a7a7a to server") {
		t.Fatalf("move_session:\n%s", text)
	}
}

func TestMoveSessionBringsASessionHereFromAHost(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "4d4d4d4d-1111-2222-3333-444444444444"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.sessionLeftOnServer(server, id)
	proc := exec.Command(f.tool("claude-session-"+id[:8], "#!/bin/sh\nsleep 60\n"))
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { proc.Process.Kill(); proc.Wait() })
	exited := make(chan error, 1)
	go func() { exited <- proc.Wait() }()
	pid := strconv.Itoa(proc.Process.Pid)
	f.write(filepath.Join(server, ".claude", "sessions"), pid+".json", `{"pid":`+pid+`,"sessionId":"`+id+`","cwd":"`+f.remote+`","startedAt":1,"status":"idle"}`)

	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": f.machine().Name(), "digest": f.yes(id[:8], f.machine().Name())})
	if failed || !strings.Contains(text, "Brought session 4d4d4d4d back from server to "+f.local) {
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
	if !strings.Contains(tmuxWindows(), "claude") {
		t.Errorf("no tab opened here: %q", tmuxWindows())
	}
}

func TestMoveSessionBringsBackASessionThatWasQuitOnAHost(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "5e5e5e5e-1111-2222-3333-444444444444"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.sessionLeftOnServer(server, id)

	if text, failed := f.call("move_session", map[string]any{"session": id, "to": f.machine().Name(), "digest": f.yes(id, f.machine().Name())}); failed || !strings.Contains(text, "Brought session 5e5e5e5e back from server to "+f.local) || strings.HasSuffix(strings.TrimSpace(text), "..") {
		t.Fatalf("move_session:\n%s", text)
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt here = %q", got)
	}
}

func TestAMoveThatFailsAfterStoppingTheSessionReopensItHere(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-444444444444"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.localSession(id, "idle")
	cutOff := func(step string) {
		if step == "recheck" {
			f.write(f.remote, "there.txt", "committed there meanwhile")
			f.git(f.remote, "add", "there.txt")
			f.git(f.remote, "commit", "-qm", "there")
		}
	}
	if _, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard, Progress: cutOff}); err == nil || !strings.HasPrefix(err.Error(), "sync: ") || !strings.Contains(err.Error(), "magi reopened it here in a tmux window") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(tmuxWindows(), "claude") {
		t.Errorf("no tab opened here: %q", tmuxWindows())
	}
}

func TestMoveSessionAsksAgainWithoutStoppingWhenWhatGoesChangedSinceTheYes(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "6f6f6f6f-1111-2222-3333-888888888888"
	proc, _ := f.localSession(id, "idle")
	callerPID = os.Getpid()
	t.Cleanup(func() { callerPID = 0 })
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
	m := agreed(t, pushHere, Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard, Progress: addFile})
	_, err := pushHere(m)
	if yes, ok := errors.AsType[needsYes](err); !ok || !strings.Contains(err.Error(), "what goes changed since the user's yes") || !strings.Contains(err.Error(), "magi reopened it here in a tmux window") || !slices.Contains(yes.Copy.Untracked, "new-notes.txt") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(tmuxWindows(), "claude") {
		t.Errorf("no tab opened here: %q", tmuxWindows())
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
	slug, _ := projectSlug(f.local)
	f.write(filepath.Join(f.home, ".claude", "projects", slug), quit+".jsonl", `{"cwd":"`+f.local+`"}`+"\n")
	for _, session := range []string{id, quit} {
		_, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: session}, StillWanted: func() error { return errCancelled }})
		if !errors.Is(err, errCancelled) || journaled(session) {
			t.Errorf("%s: err = %v, journaled %v", session, err, journaled(session))
		}
	}
	select {
	case <-proc.exited:
		t.Error("the session was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	if windows := tmuxWindows(); strings.Contains(windows, "claude") {
		t.Errorf("a cancelled move opened a tab: %q", windows)
	}
}

func TestAMoveInspectsOnceAndRecordsTheStopBeforeStoppingTheSession(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-666666666666"
	proc, _ := f.localSession(id, "idle")
	var steps []string
	recorded := false
	progress := func(step string) {
		steps = append(steps, step)
		if step == "stop" {
			recorded = journaled(id) && stillOpen(proc.exited)
		}
	}
	if _, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard, Progress: progress}); err != nil {
		t.Fatal(err)
	}
	if len(steps) < 5 || strings.Join(steps[:5], " ") != "inspect confirm stop recheck sync" || !recorded {
		t.Errorf("steps %v, recorded before stopping %v", steps, recorded)
	}
}

func TestAMoveStopsTheSessionThatRunsWhenItStops(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "6f6f6f6f-1111-2222-3333-777777777777"
	first, _ := f.localSession(id, "idle")
	var second sessionProc
	resume := func(step string) {
		if step != "inspect" {
			return
		}
		syscall.Kill(first.pid, syscall.SIGKILL)
		<-first.exited
		os.Remove(filepath.Join(f.home, ".claude", "sessions", strconv.Itoa(first.pid)+".json"))
		second, _ = f.localSession(id, "idle")
	}
	if _, err := pushHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard, Progress: resume}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-second.exited:
	case <-time.After(5 * time.Second):
		t.Error("the session resumed during the move still runs here")
	}
}

func TestAMoveThatCantGoLeavesTheSessionRunningWhereItIs(t *testing.T) {
	id := "6f6f6f6f-1111-2222-3333-555555555555"
	for want, refuse := range map[string]func(*testing.T, *fixture){
		"has uncommitted changes": func(_ *testing.T, f *fixture) { f.write(f.remote, "kept.txt", "edited there") },
	} {
		t.Run(want, func(t *testing.T) {
			f := newFixture(t)
			f.serverHome()
			f.moveHost(fakeClaudeThatStarts)
			f.git(f.home, "clone", "-q", f.local, f.remote)
			f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
			proc, _ := f.localSession(id, "idle")
			refuse(t, f)
			text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "server"})
			if !failed || !strings.Contains(text, want) || strings.Contains(text, "reopened") {
				t.Errorf("move_session:\n%s", text)
			}
			select {
			case <-proc.exited:
				t.Error("the session was stopped")
			case <-time.After(300 * time.Millisecond):
			}
			if windows := tmuxWindows(); strings.Contains(windows, "claude") {
				t.Errorf("a refused move opened a tab: %q", windows)
			}
		})
	}
}

func TestAMoveReportKeepsTheRemoteControlLinkWhenTheTabIsShown(t *testing.T) {
	res := Result{Session: "0f0f0f0f-1111-2222-3333-444444444444", To: "server", Where: "open in tmux on server (1 attached)", Link: "https://claude.ai/code/cse_1"}
	if report := res.Report(); !strings.Contains(report, "open in tmux on server (1 attached)") || !strings.Contains(report, "https://claude.ai/code/cse_1") {
		t.Errorf("report = %q", report)
	}
}
