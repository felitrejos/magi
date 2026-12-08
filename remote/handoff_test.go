package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func TestAHandoffWorksWhenTheServersLoginShellIsTcsh(t *testing.T) {
	path, err := exec.LookPath("tcsh")
	if err != nil {
		t.Skip("tcsh isn't installed")
	}
	f := newFixture(t)
	t.Setenv("MAGI_TEST_LOGIN_SHELL", path)
	f.messUp(f.local)
	odd := filepath.Join(f.home, "developer", `it's a "repo"`)
	f.git(f.home, "clone", "-q", f.local, odd)
	f.git(odd, "reset", "-q", "--hard", "HEAD~1")
	ws := f.workspace(f.local)
	if err := f.push(f.remoteHost(), ws, Placement{Root: odd}); err != nil {
		t.Fatal(err)
	}
	if got, want := f.git(odd, "status", "--porcelain"), f.git(f.local, "status", "--porcelain"); got != want {
		t.Errorf("status:\n%s\nwant:\n%s", got, want)
	}
}

const rexClients = `{
  "clients": [
    {"client_id": "client:mac", "info": {"kind": "app", "platform": "macos"}, "connection_state": "connected"},
    {"client_id": "client:phone", "info": {"kind": "app", "platform": "ios"}},
    {"client_id": "client:lost", "info": {"kind": "app", "platform": "ios"}, "connection_state": "lost"},
    {"client_id": "client:cli", "info": {"kind": "cli"}, "connection_state": "connected"}
  ]
}
`

func TestTheRexLauncherOpensShowsAndClosesOnlyItsOwnTabs(t *testing.T) {
	f := newFixture(t)
	f.rexStart("Acme", "shell", "sleep", "60")
	rex := sh.Rex{Machine: f.remoteHost()}

	joined, err := rex.Start("acme", "api · claude", f.remote, []string{"sh", "-c", `printf %s "${LC_ALL-}" > "$HOME/lc"; exec sleep 60`}, true)
	if err != nil {
		t.Fatal(err)
	}
	first, err := rex.Start(`my.group "x"`, "web · claude", f.remote, []string{"sleep", "60"}, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := rex.Start(`my.group "x"`, "docs · claude", f.remote, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if joined.SessionCreated || !first.SessionCreated || second.SessionCreated || second.Session != first.Session || !strings.HasPrefix(first.Block, "block:") {
		t.Fatalf("tabs = %+v, %+v, %+v, want the user's Acme session joined and one new session for both my.group tabs", joined, first, second)
	}
	if active := f.rexSession(first.Session).Active; active != first.Window {
		t.Errorf("the active window is %s, want the first one, since the second didn't take focus", active)
	}
	if !waitForFile(t, filepath.Join(f.home, "lc"), 5*time.Second) || f.read(f.home, "lc") == "C" {
		t.Errorf("the tab started with magi's LC_ALL=C")
	}
	if err := rex.Split(first.Session, first.Block, f.remote, [][]string{{"sleep", "60"}, {"sleep", "60"}}); err != nil {
		t.Fatal(err)
	}
	if blocks := f.rexBlocks(first.Session); len(blocks) != 4 {
		t.Errorf("after splitting, the session has the blocks %q, want both tabs' and the two panes", blocks)
	}
	f.rexStart(`my.group "x"`, "notes", "sleep", "60")

	f.write(f.rexState(), "clients.json", rexClients)
	if shown, err := rex.Show(first); err != nil || !slices.Equal(shown, []string{"Rex on fakehost (2 connected)"}) {
		t.Errorf("shown = %q, %v", shown, err)
	}
	f.write(f.rexState(), "remote-control-off", "")
	if _, err := rex.Show(first); err == nil || !strings.Contains(err.Error(), "the Rex app connected to fakehost didn't show it; it needs Remote Control turned on in its settings") {
		t.Errorf("showing it with Remote Control off: %v", err)
	}

	for _, tab := range []sh.Tab{second, first, joined, first} {
		if err := rex.Discard(tab); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.rexWindows(); got != "Acme shell\nmy.group \"x\" notes" {
		t.Errorf("windows = %q, want only the user's own tabs left", got)
	}
}

func TestEndingTheFakeRexWaitsForEveryProcessInATabsGroup(t *testing.T) {
	f := newFixture(t)
	pidFile := filepath.Join(f.home, "child")
	f.rexStart("acme", "shell", "sh", "-c", `trap 'sleep 0.5; exit' HUP; echo $$ > "$0.new"; mv "$0.new" "$0"; while :; do sleep 0.1; done`, pidFile)
	if !waitForFile(t, pidFile, 5*time.Second) {
		t.Fatal("the tab's command never started")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(f.read(f.home, "child")))
	if err != nil {
		t.Fatal(err)
	}
	f.endRex()
	if alive(pid) {
		t.Error("endRex returned while a process in the tab was still running, so it can still write into the test's folder")
	}
}

func TestEndingAFixtureWaitsForMagisRetirerToFinish(t *testing.T) {
	delay := retireDelay
	retireDelay = 500 * time.Millisecond
	t.Cleanup(func() { retireDelay = delay })
	var retirer int
	t.Run("retire", func(t *testing.T) {
		session := sleeping(t)
		f := newFixture(t)
		f.write(f.home, "s.jsonl", "{}")
		var err error
		if retirer, err = retire(claude.H, f.machine(), "server", harness.Found{ID: "0f0f0f0f-1111-2222-3333-999999999992", History: filepath.Join(f.home, "s.jsonl")}, session); err != nil {
			t.Fatal(err)
		}
	})
	if alive(retirer) {
		t.Error("the test's folder went while magi's retirer was still running, so it could still write there")
	}
}

func TestTabsOpenedAtOnceInANewGroupShareOneRexSession(t *testing.T) {
	f := newFixture(t)
	f.write(f.rexState(), "slow-start", "")
	rex := sh.Rex{Machine: f.remoteHost()}
	tabs := make(chan sh.Tab, 2)
	var wg sync.WaitGroup
	for _, label := range []string{"web · claude", "docs · claude"} {
		wg.Go(func() {
			tab, err := rex.Start("acme", label, f.remote, []string{"sleep", "60"}, false)
			if err != nil {
				t.Error(err)
			}
			tabs <- tab
		})
	}
	wg.Wait()
	if first, second := <-tabs, <-tabs; first.Session != second.Session || len(f.rexFake().Sessions) != 1 {
		t.Errorf("two tabs opened at once went into the sessions %s and %s, of %d, want one acme session for both", first.Session, second.Session, len(f.rexFake().Sessions))
	}
}

func TestAHandoffMovesTheSessionAndOpensItInItsOwnTab(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-444444444444"
	h := f.handoffToServer(id)
	f.messUp(f.local)
	f.write(f.rexState(), "clients.json", rexClients)
	res := f.moved(h)
	if res.ToDir != f.remote || res.NewFolder != "" || res.Where != "open in Rex on fakehost (2 connected)" {
		t.Errorf("handed off to %s (new folder %q) and %s, want the existing clone %s open in the connected Rex apps", res.ToDir, res.NewFolder, res.Where, f.remote)
	}
	if got, want := f.git(f.remote, "status", "--porcelain"), f.git(f.local, "status", "--porcelain"); got != want {
		t.Errorf("server status:\n%s\nwant:\n%s", got, want)
	}
	if got := f.read(f.remote, ".env"); got != "SECRET=1" {
		t.Errorf(".env on the server = %q", got)
	}
	if got := f.read(filepath.Dir(f.transcript(filepath.Join(f.home, "server"), f.remote, id)), id+".jsonl"); !strings.Contains(got, f.local) {
		t.Errorf("transcript on the server = %q", got)
	}
	if ref := f.git(f.local, "rev-parse", "-q", "--verify", parkedRef); ref == "" {
		t.Error("the laptop checkout wasn't marked as handed off")
	}
	if windows := f.rexWindows(); windows != "acme api · claude\nmagi ports · api" {
		t.Errorf("Rex windows = %q, want the session's own tab in the acme session and its ports followed in magi's", windows)
	}
	for range 2 {
		if err := closeRecordedTab(f.remoteHost(), id); err != nil {
			t.Fatal(err)
		}
	}
	eventually(5*time.Second, func() bool { return f.rexWindows() == "" })
	if windows := f.rexWindows(); windows != "" {
		t.Errorf("closing the session's tab there left %q, want nothing, since its ports follower ends with it", windows)
	}
	if _, err := f.rexFake().session("acme"); err == nil {
		t.Error("closing the session's tab there left the empty Rex session magi made for it")
	}
}

func TestAFailedHandoffLeavesNoTabAndARetryPicksUpFromIt(t *testing.T) {
	f := newFixture(t)
	h := f.handoffToServer("0f0f0f0f-1111-2222-3333-777777777777")
	f.messUp(f.local)
	h = agreed(t, runMove, h)
	aside := filepath.Join(f.home, "aside.jsonl")
	h.Progress = func(step string) {
		if step == "transcript" {
			if err := os.Rename(h.Session.History, aside); err != nil {
				t.Error(err)
			}
		}
	}
	_, err := h.Run(context.Background())
	h.Progress = nil
	if err == nil || !strings.Contains(err.Error(), "transcript") || !strings.Contains(err.Error(), "trying again updates it") {
		t.Fatalf("err = %v, want a transcript failure that says a retry updates the copy", err)
	}
	if windows := f.rexWindows(); windows != "" {
		t.Errorf("a failed handoff left Rex windows: %s", windows)
	}
	if err := os.Rename(aside, h.Session.History); err != nil {
		t.Fatal(err)
	}
	f.write(f.local, "kept.txt", "edited while the session kept running here")
	if _, err := h.Run(context.Background()); err != nil {
		t.Fatalf("the retry failed: %v", err)
	}
	if got := f.read(f.remote, "kept.txt"); got != "edited while the session kept running here" {
		t.Errorf("kept.txt on the server = %q", got)
	}
}

func TestAnUndoneMoveLeavesAnOlderTripsCopyAlone(t *testing.T) {
	f := newFixture(t)
	h := agreed(t, runMove, f.handoffToServer("0f0f0f0f-1111-2222-3333-565656565651"))
	dir, name := filepath.Dir(h.Session.History), filepath.Base(h.Session.History)
	want, older := f.read(dir, name), "an older trip's copy\n"
	f.write(dir, name+".handed-off-to-server", older)
	f.write(f.rexState(), "start-fails", " · claude")
	if _, err := h.Run(context.Background()); err == nil {
		t.Fatal("the move succeeded with Rex failing to start the session")
	}
	if got := f.read(dir, name); got != want {
		t.Errorf("the transcript here is %q after the undo, want %q", got, want)
	}
	if got := f.read(dir, name+".handed-off-to-server"); got != older {
		t.Errorf("the older trip's copy is %q, want it untouched", got)
	}
}

func TestASessionDoesntMoveToOrFromAMachineWithoutItsAgent(t *testing.T) {
	f := newFixture(t)
	push := f.handoffToServer("0f0f0f0f-1111-2222-3333-121212121212")
	push.Host.Claude, push.Host.Codex = "", "codex"
	push.Preview = true
	if _, err := push.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "fakehost doesn't have Claude Code") {
		t.Errorf("moving a Claude Code session to a Codex-only host: %v", err)
	}
	if status := f.git(f.remote, "status", "--porcelain"); status != "" {
		t.Errorf("the refused move still changed the server's clone:\n%s", status)
	}
	thread := "01a24d85-2721-7c92-886e-359cffbaaa51"
	codexPush := Move{Kind: "push", HostName: "server", Host: serverHost(push.Host.Claude), Session: harness.Found{Harness: codex.H.Name(), ID: thread, History: f.codexThread(f.home, thread, f.local, false), Cwd: f.local}, Preview: true}
	if _, err := codexPush.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "fakehost doesn't have Codex") {
		t.Errorf("moving a Codex session to a host without Codex: %v", err)
	}

	id := "0f0f0f0f-1111-2222-3333-343434343434"
	server := filepath.Join(f.home, "server")
	f.sessionLeftOnServer(server, id)
	if err := os.MkdirAll(filepath.Join(server, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(f.home, "bin", "claude"), filepath.Join(server, "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	pull := takeBack(id, serverHost("~/bin/claude"))
	pull.Preview = true
	if _, err := pull.Run(context.Background()); err == nil || !strings.Contains(err.Error(), f.machine().Name()+" doesn't have Claude Code") {
		t.Errorf("taking a session back to a machine without Claude Code: %v", err)
	}
	f.codexThread(server, thread, f.remote, false)
	if err := os.Rename(filepath.Join(f.home, "bin", "codex"), filepath.Join(server, "bin", "codex")); err != nil {
		t.Fatal(err)
	}
	codexPull := takeBack(thread, Host{SSH: "fakehost", Codex: "~/bin/codex", Roots: []string{"~/developer"}, LocalRoots: []string{"~/laptop"}})
	codexPull.Preview = true
	if _, err := codexPull.Run(context.Background()); err == nil || !strings.Contains(err.Error(), f.machine().Name()+" doesn't have Codex") {
		t.Errorf("taking a Codex session back to a machine without Codex: %v", err)
	}
}
