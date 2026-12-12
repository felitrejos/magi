package main

import (
	"bufio"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	sdk := "0f0f0f0f-1111-2222-3333-555555555558"
	f.quitSession(f.home, f.local, sdk)
	f.register(f.home, sleeping(t), `"entrypoint":"sdk-cli","sessionId":"`+sdk+`","cwd":"`+f.local+`","status":"idle"`)
	headless := "01a24d85-2721-7c92-886e-359cffbaaa4b"
	rollout := f.codexThread(f.home, headless, f.local, false)
	f.write(filepath.Dir(rollout), filepath.Base(rollout), strings.Replace(f.read(filepath.Dir(rollout), filepath.Base(rollout)), `"originator":"codex-tui"`, `"originator":"codex_exec"`, 1))
	own := "01a24d85-2721-7c92-886e-359cffbaaa5d"
	f.codexThread(f.home, own, f.local, false)
	f.codexInItsOwnProcess(f.home, own, "", false)
	f.write(f.home, "ssh-down", "")
	f.agent, f.meta = codex.H, map[string]any{"threadId": own}
	if _, err := f.handoff("server", "", ""); err == nil || !strings.Contains(err.Error(), "this session can't move: it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first") {
		t.Errorf("handing off a thread in a process of its own outside Rex gave %v", err)
	}
	unseen := "01a24d85-2721-7c92-886e-359cffbaaa5c"
	rollout = f.codexThread(f.home, unseen, f.local, true)
	f.write(filepath.Dir(rollout), filepath.Base(rollout), strings.SplitAfter(f.read(filepath.Dir(rollout), filepath.Base(rollout)), "\n")[0])
	f.meta = map[string]any{"threadId": unseen}
	if _, err := f.handoff("server", "", ""); err == nil || !strings.Contains(err.Error(), "magi can't see this session's turn yet, so nothing was armed") {
		t.Errorf("handing off a thread whose turn magi can't see gave %v", err)
	}
	being := "0f0f0f0f-1111-2222-3333-cccccccccccc"
	unlock, err := lockMove(being)
	must(t, err)
	defer unlock()
	for id, want := range map[string]string{
		being:                                  "already being moved",
		sdk:                                    "can't move: it isn't a terminal claude session",
		headless:                               "can't move: it isn't a terminal Codex session",
		own:                                    "can't move: it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first",
		fresh:                                  "session 0f0f0f0f hasn't started a conversation yet, so there's nothing to move",
		"0f0f0f0f-1111-2222-3333-777777777777": "no session 0f0f0f0f-1111-2222-3333-777777777777",
		"not-an-id":                            "is not a session id",
	} {
		if _, err := pushHere(Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), want) || strings.HasPrefix(err.Error(), "inspect") {
			t.Errorf("%s: err = %v, want %q", id, err, want)
		}
	}
}

func TestAReusedPidIsNotStoppedOrTakenForTheSession(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-dddddddddddd"
	proc, _ := f.localSession(id, "idle")
	s := harness.Session{ID: id, PID: proc.pid, Started: "Mon Jan  1 00:00:00 2001"}
	if stopped, err := claude.H.StopIfIdle(f.machine(), s); err != nil || stopped {
		t.Fatalf("stopped = %v, %v", stopped, err)
	}
	if !alive(proc.pid) {
		t.Error("stop killed a process that only had the session's pid")
	}
	f.register(f.home, proc.pid, `"sessionId":"`+id+`","cwd":"`+f.local+`","status":"idle","procStart":"`+s.Started+`"`)
	if running, err := claude.H.RunningThere(f.machine(), id); err != nil || running {
		t.Errorf("a registry file whose pid another process now has counts as running the session: %v, %v", running, err)
	}
	if live, err := claude.H.Live(f.machine()); err != nil || len(live) != 0 {
		t.Errorf("Live = %+v, %v, want no session from a stale registry file", live, err)
	}
}

func TestASessionLeftUnreapedCountsAsStopped(t *testing.T) {
	f := newFixture(t)
	program := filepath.Join(t.TempDir(), "claude")
	must(t, os.WriteFile(program, []byte("#!/bin/sh\nwhile :; do sleep 1; done\n"), 0o755))
	parent := exec.Command("sh", "-c", `"$1" & echo $!; exec sleep 60`, "sh", program)
	parent.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := parent.StdoutPipe()
	must(t, err)
	must(t, parent.Start())
	t.Cleanup(func() { syscall.Kill(-parent.Process.Pid, syscall.SIGKILL); parent.Wait() })
	pid, err := bufio.NewReader(out).ReadString('\n')
	must(t, err)
	pid = strings.TrimSpace(pid)
	n, err := strconv.Atoi(pid)
	if err != nil || !alive(n) {
		t.Fatalf("claude %q isn't running before the stop: %v", pid, err)
	}
	t.Cleanup(func() { syscall.Kill(n, syscall.SIGKILL) })
	must(t, claude.H.Stop(f.machine(), []harness.Session{{PID: n}}))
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

func (f *fixture) codexServer() string {
	f.t.Helper()
	server := f.serverHome()
	f.codexHost()
	f.clone(f.remote)
	return server
}

func (f *fixture) codexHost() {
	f.t.Helper()
	f.config(`local_roots = ["~/laptop"]

[hosts.server]
claude = "` + f.tool("claude", fakeClaudeThatStarts) + `"
codex = "` + filepath.Join(f.home, "bin", "codex") + `"
roots = ["~/developer"]
secrets = [".env"]
`)
}

func (f *fixture) idleCodexThread(home, id, cwd string) string {
	f.t.Helper()
	rollout := f.codexThread(home, id, cwd, true)
	f.codexTurnEnded(rollout)
	return rollout
}

func (f *fixture) moveSession(id, to string) (string, bool) {
	f.t.Helper()
	text, failed := f.call("move_session", map[string]any{"session": id, "to": to})
	if failed || !strings.Contains(text, "digest ") {
		return text, failed
	}
	return f.call("move_session", map[string]any{"session": id, "to": to, "digest": digestIn(f.t, text)})
}

func processArgs(t *testing.T) map[int][]string {
	t.Helper()
	procs := map[int][]string{}
	dirs, _ := filepath.Glob("/proc/[0-9]*")
	for _, dir := range dirs {
		pid, _ := strconv.Atoi(filepath.Base(dir))
		args, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err == nil && len(args) > 0 {
			procs[pid] = strings.Split(strings.TrimRight(string(args), "\x00"), "\x00")
		}
	}
	if len(dirs) > 0 {
		return procs
	}
	out, err := exec.Command("ps", "-axo", "pid=,args=").Output()
	must(t, err)
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if pid, err := strconv.Atoi(fields[0]); err == nil && pid > 0 {
			procs[pid] = fields[1:]
		}
	}
	return procs
}

func codexTUIs(t *testing.T, id string) []int {
	t.Helper()
	var pids []int
	for pid, args := range processArgs(t) {
		resume := slices.Index(args, "resume")
		if len(args) > 0 && filepath.Base(args[0]) == "codex" && resume > 0 && resume+1 < len(args) && args[resume+1] == id {
			pids = append(pids, pid)
		}
	}
	return pids
}

func (f *fixture) quitCodexTUIs(id string) {
	f.t.Helper()
	for _, pid := range codexTUIs(f.t, id) {
		syscall.Kill(pid, syscall.SIGTERM)
	}
	if !eventually(5*time.Second, func() bool { return len(codexTUIs(f.t, id)) == 0 }) {
		f.t.Fatal("Codex's TUI didn't quit")
	}
}

func archivedRollout(rollout string) string {
	return codex.H.RetiredAs(harness.Found{History: rollout}, "")
}

func TestACodexThreadMovesToAHostAndBackWithItsRolloutOnlyGrowing(t *testing.T) {
	f := newFixture(t)
	server := f.codexServer()
	id := "01a24d85-2721-7c92-886e-359cffbaaa4a"
	here := f.idleCodexThread(f.home, id, f.local)
	sent := f.read(filepath.Dir(here), filepath.Base(here))
	f.write(filepath.Join(f.home, ".codex"), "session_index.jsonl", `{"id":"`+id+`","thread_name":"Fix the \"cart\"","updated_at":"2026-12-06T22:42:00Z"}`+"\n")
	var tui sessionProc
	showing := func(step string) {
		if step == "stop" {
			tui = startProcess(t, exec.Command(filepath.Join(f.home, "bin", "codex"), "resume", id, "-C", f.local, "go on"))
		}
	}
	if res, err := pushHere(agreed(t, pushHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard, Progress: showing})); err != nil {
		t.Fatalf("moving to server after %s: %v", res.Summary(), err)
	}
	select {
	case <-tui.exited:
	case <-time.After(5 * time.Second):
		t.Error("the codex resume here that showed the thread wasn't ended")
	}
	there := strings.Replace(here, f.home, server, 1)
	if f.read(filepath.Dir(here), filepath.Base(here)) != "<missing>" || f.read(filepath.Dir(archivedRollout(here)), filepath.Base(here)) != sent {
		t.Error("the thread here wasn't archived as it was sent")
	}
	if !waitForFile(t, filepath.Join(server, ".codex", "fake-daemons", id), 10*time.Second) {
		t.Fatalf("the thread wasn't resumed on the server; Rex windows %q", f.rexWindows())
	}
	got := f.read(filepath.Dir(there), filepath.Base(there))
	if !strings.HasPrefix(got, sent) || !strings.Contains(got, harness.HandoffMarker) || strings.Contains(got, "project memory") || !strings.Contains(got, `"cwd":"`+f.remote+`"`) {
		t.Errorf("the rollout on the server is\n%s", got)
	}
	if index := f.read(filepath.Join(server, ".codex"), "session_index.jsonl"); index != `{"id":"`+id+`","thread_name":"Fix the \"cart\""}`+"\n" {
		t.Errorf("the server's thread index is %q, want the thread's name", index)
	}
	f.write(filepath.Join(server, ".codex"), "session_index.jsonl", f.read(filepath.Join(server, ".codex"), "session_index.jsonl")+`{"id":"`+id+`","thread_name":"Cart totals"}`+"\n")
	f.quitCodexTUIs(id)
	f.write(filepath.Join(server, ".magi", "wanted"), id+".json", `{"to":"`+f.machine().Name()+`","harness":"codex","since":1}`)
	if text, failed := f.moveSession(id[:8], f.machine().Name()); failed || !strings.Contains(text, "Brought session ffbaaa4a back from server") {
		t.Fatalf("move_session back here:\n%s", text)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" || f.read(filepath.Dir(archivedRollout(there)), filepath.Base(there)) != got {
		t.Error("the thread on the server wasn't archived as it was brought back")
	}
	if !waitForFile(t, filepath.Join(f.home, ".codex", "fake-daemons", id), 10*time.Second) {
		t.Fatal("the thread wasn't resumed here")
	}
	if calls, want := f.codexCalls(f.home), "resume "+id+"\narchive "+id+"\n-c unarchive "+id+"\nresume "+id; calls != want {
		t.Errorf("codex calls here:\n%s\nwant the archived copy here unarchived without telling Codex's daemon:\n%s", calls, want)
	}
	if calls, want := f.codexCalls(server), "resume "+id+"\narchive "+id; calls != want {
		t.Errorf("codex calls on the server:\n%s\nwant:\n%s", calls, want)
	}
	if index := f.read(filepath.Join(f.home, ".codex"), "session_index.jsonl"); !strings.HasSuffix(index, `{"id":"`+id+`","thread_name":"Cart totals"}`+"\n") {
		t.Errorf("the thread index here is %q, want the name it was given on the server last", index)
	}
	if back := f.read(filepath.Dir(here), filepath.Base(here)); !strings.HasPrefix(back, got) || f.read(filepath.Dir(archivedRollout(here)), filepath.Base(here)) != "<missing>" {
		t.Errorf("the rollout here is\n%s", back)
	}
}

func TestACodexMoveIsRefusedUnlessCodexsDaemonThereIsTested(t *testing.T) {
	f := newFixture(t)
	server := f.codexServer()
	id := "01a24d85-2721-7c92-886e-359cffbaaa4f"
	f.idleCodexThread(f.home, id, f.local)
	f.codexDaemon(server, "01a24d85-2721-7c92-886e-359cffbaaa50")
	f.write(filepath.Join(server, ".codex"), "fake-daemon-version", "9.9.9")
	if text, failed := f.moveSession(id, "server"); !failed || !strings.Contains(text, "fakehost has Codex's background server 9.9.9, which hasn't passed magi's nightly tests yet") {
		t.Errorf("move_session:\n%s", text)
	}
	if calls := f.codexCalls(f.home); calls != "" {
		t.Errorf("codex calls here:\n%s\nwant none", calls)
	}
}

const (
	codexMoving  = "01a24d85-2721-7c92-886e-359cffbaaa4c"
	codexRefused = "01a24d85-2721-7c92-886e-359cffbaaa4e"
)

type codexMoveCase struct {
	name     string
	setup    func(f *fixture, id, rollout string)
	progress func(f *fixture, rollout string, step string)
	want     string
	calls    string
	reopened bool
}

func idleCodex(f *fixture, id, rollout string) {
	f.codexTurnEnded(rollout)
	f.codexDaemon(f.home, id)
}

func idleCodexWith(knob string) func(f *fixture, id, rollout string) {
	return func(f *fixture, id, rollout string) {
		idleCodex(f, id, rollout)
		f.write(filepath.Join(f.home, ".codex"), knob, "")
	}
}

func TestACodexMoveRefusedBeforeItStopsLeavesTheThreadWhereItIs(t *testing.T) {
	codexMoveFails(t, codexRefused, []codexMoveCase{
		{name: "busy", setup: func(f *fixture, id, rollout string) { f.codexDaemon(f.home, id) }, want: "is in the middle of a turn"},
		{name: "a different copy on the server", setup: func(f *fixture, id, rollout string) {
			idleCodex(f, id, rollout)
			f.codexThread(filepath.Join(f.home, "server"), id, f.remote, false)
		}, want: "the copy of the session on fakehost has turns this one doesn't"},
		{name: "its codex --no-daemon also has another of the user's threads open", setup: func(f *fixture, id, rollout string) {
			f.codexTurnEnded(rollout)
			f.codexTurnEnded(f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa6e", f.local, false))
			f.write(filepath.Join(f.home, ".codex"), "also-holds", "01a24d85-2721-7c92-886e-359cffbaaa6e")
			f.codexInItsOwnProcess(f.home, id, "block:01d7", false)
		}, want: "the Codex process that runs the thread on %s also has another of your threads open"},
		{name: "another program is in front in its codex --no-daemon's Rex pane", setup: func(f *fixture, id, rollout string) {
			f.codexTurnEnded(rollout)
			f.codexInItsOwnProcess(f.home, id, "block:01d7", false)
			f.write(f.rexState("foreground"), "block:01d7", "1")
		}, want: "the thread runs in a Codex process of its own on %s that isn't the program in front of a Rex pane, so magi can't quit it; quit it there first"},
	})
}

func TestACodexMoveThatFailsAfterItStopsPutsTheThreadBack(t *testing.T) {
	codexMoveFails(t, codexMoving, []codexMoveCase{
		{name: "a turn starts as it stops", setup: idleCodexWith("turn-on-archive"), want: "a turn started on %s as magi stopped the thread, and was interrupted; send it again there", calls: "archive " + codexMoving + "\nunarchive " + codexMoving},
		{name: "archiving fails", setup: idleCodexWith("archive-fails"), want: "though Codex closed it there first. The session was stopped for the move, so magi reopened it here in a Rex tab", calls: "archive " + codexMoving + "\nresume " + codexMoving, reopened: true},
		{name: "launching fails", setup: func(f *fixture, id, rollout string) {
			idleCodex(f, id, rollout)
			f.write(f.rexState(), "start-fails", "api · codex")
		}, want: "The session is stopped here, and reopening it failed", calls: "archive " + codexMoving + "\nunarchive " + codexMoving},
		{name: "resumed here during the move", setup: idleCodex, progress: func(f *fixture, rollout string, step string) {
			if step == "ports" {
				f.write(filepath.Dir(rollout), filepath.Base(rollout), f.read(filepath.Dir(archivedRollout(rollout)), filepath.Base(rollout))+`{"type":"event_msg","payload":{"type":"user_message","message":"one more"}}`+"\n")
				os.Remove(archivedRollout(rollout))
			}
		}, want: "the session on %s was resumed during the move, so magi left it as it is", calls: "archive " + codexMoving + "\nresume " + codexMoving, reopened: true},
	})
}

func codexMoveFails(t *testing.T, id string, cases []codexMoveCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			server := f.codexServer()
			rollout := f.codexThread(f.home, id, f.local, false)
			c.setup(f, id, rollout)
			before := f.read(filepath.Dir(rollout), filepath.Base(rollout))
			there := strings.Replace(rollout, f.home, server, 1)
			onServer := f.read(filepath.Dir(there), filepath.Base(there))
			m := Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}
			if c.progress != nil {
				m.Progress = func(step string) { c.progress(f, rollout, step) }
			}
			_, err := pushHere(agreed(t, pushHere, m))
			if want := strings.Replace(c.want, "%s", f.machine().Name(), 1); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("err = %v, want %q", err, want)
			}
			if got := f.read(filepath.Dir(rollout), filepath.Base(rollout)); !strings.HasPrefix(got, before) {
				t.Errorf("the rollout here is\n%s", got)
			}
			if f.read(filepath.Dir(there), filepath.Base(there)) != onServer {
				t.Errorf("the server's live rollout changed to\n%s", f.read(filepath.Dir(there), filepath.Base(there)))
			}
			if c.reopened && !waitForFile(t, filepath.Join(f.home, ".codex", "fake-daemons", id), 10*time.Second) {
				t.Error("the thread reopened here never started")
			}
			if calls := f.codexCalls(f.home); calls != c.calls {
				t.Errorf("codex calls here:\n%s\nwant:\n%s", calls, c.calls)
			}
			if keys := f.read(f.rexState("keys"), "block:01d7"); keys != "<missing>" {
				t.Errorf("keys pressed in the Rex pane of the thread's codex --no-daemon: %q", keys)
			}
			if reopened := strings.Contains(f.rexWindows(), "codex"); reopened != c.reopened {
				t.Errorf("reopened here: %v; Rex windows %q", reopened, f.rexWindows())
			}
			if entries, err := readLog(); err != nil || len(entries) > 0 {
				t.Errorf("the move that didn't happen was logged as a handoff: %+v, %v", entries, err)
			}
		})
	}
}

func (f *fixture) codexCalls(home string) string {
	f.t.Helper()
	logged := f.read(home, "codex-calls")
	if logged == "<missing>" {
		return ""
	}
	var calls []string
	for line := range strings.Lines(logged) {
		fields := strings.Fields(line)
		n := 2
		if fields[0] == "-c" {
			n = 3
		}
		calls = append(calls, strings.Join(fields[:n], " "))
	}
	return strings.Join(calls, "\n")
}

func TestACodexNoDaemonInARexPaneIsQuitWithCtrlCAndItsThreadMoves(t *testing.T) {
	for _, c := range []struct {
		name       string
		draft      bool
		underShell bool
		keys       string
	}{
		{name: "alone", keys: "ctrl+c\n"},
		{name: "with a draft, under the shell that started it", draft: true, underShell: true, keys: "ctrl+c\nctrl+c\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			server := f.codexServer()
			id := "01a24d85-2721-7c92-886e-359cffbaaa6b"
			here := f.codexThread(f.home, id, f.local, false)
			f.codexTurnEnded(here)
			if c.draft {
				f.write(filepath.Join(f.home, ".codex"), "draft", "")
			}
			tui := f.codexInItsOwnProcess(f.home, id, "block:01d6", c.underShell)
			if _, err := pushHere(agreed(t, pushHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard})); err != nil {
				t.Fatalf("moving to server: %v", err)
			}
			select {
			case <-tui.exited:
			case <-time.After(5 * time.Second):
				t.Fatal("the codex --no-daemon that ran the thread here didn't quit")
			}
			if keys := f.read(f.rexState("keys"), "block:01d6"); keys != c.keys {
				t.Errorf("keys pressed in the codex's Rex pane: %q, want %q", keys, c.keys)
			}
			if f.read(filepath.Dir(archivedRollout(here)), filepath.Base(here)) == "<missing>" || f.codexCalls(f.home) != "archive "+id {
				t.Errorf("the thread here wasn't archived once it moved; codex calls:\n%s", f.read(f.home, "codex-calls"))
			}
			if !waitForFile(t, filepath.Join(server, ".codex", "fake-daemons", id), 10*time.Second) {
				t.Fatalf("the thread wasn't resumed on the server; Rex windows %q", f.rexWindows())
			}
		})
	}
}

func TestEndingTheCodexResumesOfAThreadLeavesACodexThatNowRunsAnother(t *testing.T) {
	f := newFixture(t)
	f.codexHost()
	shown, running := "01a24d85-2721-7c92-886e-359cffbaaa79", "01a24d85-2721-7c92-886e-359cffbaaa7a"
	f.codexThread(f.home, shown, f.local, false)
	f.codexThread(f.home, running, f.local, false)
	proc := f.codexInItsOwnProcess(f.home, running, "", false, "resume", shown)
	must(t, codex.H.StopAll(f.machine(), shown))
	select {
	case <-proc.exited:
		t.Error("ending the Codex windows that resumed a thread ended one that runs another thread now")
	case <-time.After(time.Second):
	}
}

func TestACodexMoveQuitsOnlyTheCodexThatHoldsTheThreadWhenAnotherHasItsLockFileOpen(t *testing.T) {
	f := newFixture(t)
	f.codexServer()
	id, peeker := "01a24d85-2721-7c92-886e-359cffbaaa7b", "01a24d85-2721-7c92-886e-359cffbaaa7c"
	f.codexTurnEnded(f.codexThread(f.home, id, f.local, false))
	f.codexTurnEnded(f.codexThread(f.home, peeker, f.local, false))
	holder := f.codexInItsOwnProcess(f.home, id, "block:01dc", false)
	f.write(filepath.Join(f.home, ".codex"), "peeks-at", id)
	f.codexInItsOwnProcess(f.home, peeker, "block:01dd", false)
	os.Remove(filepath.Join(f.home, ".codex", "peeks-at"))
	_, err := pushHere(agreed(t, pushHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}))
	if keys := f.read(f.rexState("keys"), "block:01dd"); keys != "<missing>" {
		t.Errorf("magi pressed %q in the Codex that only had the thread's lock file open", keys)
	}
	if runtime.GOOS == "linux" {
		if err != nil || f.read(f.rexState("keys"), "block:01dc") != "ctrl+c\n" {
			t.Errorf("with Linux naming only the lock's holder, the move gave %v and pressed %q", err, f.read(f.rexState("keys"), "block:01dc"))
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "more than one process on") || f.read(f.rexState("keys"), "block:01dc") != "<missing>" {
		t.Errorf("with lsof naming every process that has the lock file open, the move gave %v and pressed %q", err, f.read(f.rexState("keys"), "block:01dc"))
	}
	err = codex.H.Stop(f.machine(), []harness.Session{{ID: id, PID: holder.pid}})
	if err == nil || !strings.Contains(err.Error(), "more than one process on") || f.read(f.rexState("keys"), "block:01dc") != "<missing>" {
		t.Errorf("stopping the thread whatever its turn gave %v and pressed %q", err, f.read(f.rexState("keys"), "block:01dc"))
	}
	daemonHeld, otherPeeker := "01a24d85-2721-7c92-886e-359cffbaaa7d", "01a24d85-2721-7c92-886e-359cffbaaa7e"
	f.codexTurnEnded(f.codexThread(f.home, daemonHeld, f.local, false))
	f.codexTurnEnded(f.codexThread(f.home, otherPeeker, f.local, false))
	f.codexDaemon(f.home, daemonHeld)
	f.write(filepath.Join(f.home, ".codex"), "peeks-at", daemonHeld)
	f.codexInItsOwnProcess(f.home, otherPeeker, "block:01de", false)
	if stopped, err := codex.H.StopIfIdle(f.machine(), harness.Session{ID: daemonHeld}); !stopped || err != nil {
		t.Errorf("a thread Codex's daemon holds, with its lock file open elsewhere too, gave stopped %v, %v", stopped, err)
	}
}

func (f *fixture) codexHandsOff(id, to, note string) string {
	f.t.Helper()
	f.agent = codex.H
	f.meta = map[string]any{"threadId": id}
	text, err := f.handoff(to, note, "")
	if err != nil {
		f.t.Fatalf("handoff: %v\n%s", err, text)
	}
	return text
}

func (f *fixture) codexHandsOffToServer(id, note string) {
	f.t.Helper()
	if text := f.codexHandsOff(id, "server", note); !strings.HasPrefix(text, "Armed: this session moves to server as soon as this turn ends") {
		f.t.Fatalf("handoff:\n%s", text)
	}
}

func (f *fixture) handoffSettled(id string) []logEntry {
	f.t.Helper()
	armed, err := store.SessionPath("armed", id, ".json")
	must(f.t, err)
	if !eventually(20*time.Second, func() bool { _, err := os.Stat(armed); return os.IsNotExist(err) }) {
		f.t.Fatal("the armed handoff was never settled")
	}
	entries, err := readLog()
	must(f.t, err)
	var mine []logEntry
	for _, e := range entries {
		if e.Session == id {
			mine = append(mine, e)
		}
	}
	return mine
}

func TestACodexThreadHandsItselfOffOnceTheTurnThatArmedItLastEnds(t *testing.T) {
	f := newFixture(t)
	server := f.codexServer()
	id := "01a24d85-2721-7c92-886e-359cffbaaa50"
	rollout := f.codexThread(f.home, id, f.local, true)
	f.codexHandsOffToServer(id, "first try")
	f.codexHandsOffToServer(id, "the dev server was running")
	if !eventually(10*time.Second, func() bool { return len(handoffWaiters(id)) == 1 }) {
		t.Fatalf("the replaced handoff's waiter didn't quit: %v", handoffWaiters(id))
	}
	if calls := f.codexCalls(f.home); calls != "" {
		t.Fatalf("magi acted on the thread before its turn ended:\n%s", calls)
	}
	if got := f.read(filepath.Join(f.home, ".magi", "armed"), id+".json"); !strings.Contains(got, "the dev server was running") {
		t.Fatalf("the second handoff isn't armed any more while the turn runs: %s", got)
	}
	f.codexTurnEnded(rollout)
	there := strings.Replace(rollout, f.home, server, 1)
	if !eventually(20*time.Second, func() bool {
		return strings.Contains(f.read(filepath.Dir(there), filepath.Base(there)), "the dev server was running")
	}) {
		t.Fatalf("the thread didn't continue on the server with the note; log %s", f.read(filepath.Join(f.home, ".magi"), "handoffs.jsonl"))
	}
	if got := f.read(filepath.Dir(there), filepath.Base(there)); strings.Contains(got, "first try") {
		t.Errorf("the replaced handoff's note reached the server too:\n%s", got)
	}
	if entries := f.handoffSettled(id); len(entries) != 1 || entries[0].Kind != "push" || entries[0].To != "server" {
		t.Errorf("the handoff was logged as %+v, want one push to server", entries)
	}
	if f.codexCalls(f.home) != "archive "+id {
		t.Errorf("codex calls here:\n%s", f.read(f.home, "codex-calls"))
	}
}

func TestACodexMoveIsDroppedWhenItsTurnIsInterruptedOrAnotherStarts(t *testing.T) {
	for _, c := range []struct{ name, then, want string }{
		{name: "another turn", then: codexTurnComplete + `{"timestamp":"2026-12-06T22:42:30.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}` + "\n", want: "a new turn started before magi could move it"},
		{name: "interrupted", then: `{"timestamp":"2026-12-06T22:42:10.000Z","type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t1","reason":"interrupted"}}` + "\n", want: "its turn was interrupted before magi could move it"},
	} {
		t.Run("handoff/"+c.name, func(t *testing.T) {
			f := newFixture(t)
			f.codexServer()
			id := "01a24d85-2721-7c92-886e-359cffbaaa51"
			rollout := f.codexThread(f.home, id, f.local, true)
			f.codexHandsOffToServer(id, "")
			f.codexAppends(rollout, c.then)
			if entries := f.handoffSettled(id); len(entries) != 1 || entries[0].Kind != "failed" || !strings.Contains(entries[0].Note, c.want) {
				t.Errorf("the handoff was logged as %+v, want %s", entries, c.want)
			}
			if calls := f.codexCalls(f.home); calls != "" {
				t.Errorf("magi acted on the thread:\n%s", calls)
			}
		})
		t.Run("taking back/"+c.name, func(t *testing.T) {
			f, id, server, rollout := askedToTakeACodexThreadBack(t)
			f.codexAppends(rollout, c.then)
			t.Setenv("HOME", f.home)
			var logged strings.Builder
			take("server", f.remoteHost(), id, log.New(&logged, "", 0))
			if got := logged.String(); !strings.Contains(got, c.want) {
				t.Errorf("taking the thread back logged:\n%s", got)
			}
			wanted := filepath.Join(server, ".magi", "wanted")
			if f.read(wanted, id+".json") != "<missing>" || f.codexCalls(server) != "" {
				t.Errorf("the request is still there (%s) or magi acted on the thread on the server:\n%s", f.read(wanted, id+".json"), f.codexCalls(server))
			}
		})
	}
}

func TestACodexHandoffThatFailsShowsInStatus(t *testing.T) {
	f := newFixture(t)
	f.codexServer()
	id := "01a24d85-2721-7c92-886e-359cffbaaa53"
	rollout := f.codexThread(f.home, id, f.local, true)
	f.write(filepath.Join(f.home, ".codex"), "archive-fails", "")
	f.codexHandsOffToServer(id, "")
	f.codexTurnEnded(rollout)
	if entries := f.handoffSettled(id); len(entries) != 1 || entries[0].Kind != "failed" {
		t.Fatalf("the failed handoff was logged as %+v", entries)
	}
	f.meta = nil
	text, failed := f.call("status", nil)
	if failed || !strings.Contains(text, "magi didn't hand session ffbaaa53 off to server") || !strings.Contains(text, "magi reopened it here") {
		t.Errorf("status:\n%s", text)
	}
}

func TestACodexHandoffMovesAThreadQuitAfterTheTurnThatArmedIt(t *testing.T) {
	f := newFixture(t)
	server := f.codexServer()
	id := "01a24d85-2721-7c92-886e-359cffbaaa57"
	rollout := f.codexThread(f.home, id, f.local, true)
	f.codexHandsOffToServer(id, "")
	unlock, err := lockMove(id)
	must(t, err)
	f.codexTurnEnded(rollout)
	daemons := filepath.Join(f.home, ".codex", "fake-daemons")
	pid, err := strconv.Atoi(f.read(daemons, id))
	must(t, err)
	syscall.Kill(pid, syscall.SIGTERM)
	if !eventually(10*time.Second, func() bool { return f.read(daemons, id) == "<missing>" }) {
		t.Fatalf("Codex's daemon didn't let go of thread %s", id)
	}
	if !eventually(5*time.Second, func() bool { return len(handoffWaiters(id)) == 1 }) || f.read(filepath.Join(f.home, ".magi", "armed"), id+".json") == "<missing>" {
		unlock()
		t.Fatalf("the handoff gave up while another move held the thread; log %s", f.read(filepath.Join(f.home, ".magi"), "handoffs.jsonl"))
	}
	if calls := f.codexCalls(f.home); calls != "" {
		unlock()
		t.Fatalf("magi acted on the thread while another move held it:\n%s", calls)
	}
	unlock()
	if !waitForFile(t, filepath.Join(server, ".codex", "fake-daemons", id), 20*time.Second) {
		t.Fatalf("the quit thread didn't continue on the server; log %s", f.read(filepath.Join(f.home, ".magi"), "handoffs.jsonl"))
	}
	if entries := f.handoffSettled(id); len(entries) != 1 || entries[0].Kind != "push" {
		t.Errorf("the handoff was logged as %+v, want one push", entries)
	}
}
