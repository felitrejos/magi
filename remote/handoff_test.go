package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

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

func TestRexLauncherOpensItsOwnWindowAndCleansUp(t *testing.T) {
	f := newFixture(t)
	rex := sh.Rex{Machine: f.remoteHost()}

	first, err := rex.Start(`my.group "x"`, "api · claude", f.remote, []string{"sleep", "60"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if !first.SessionCreated || !strings.HasPrefix(first.Session, "session:") || !strings.HasPrefix(first.Window, "window:") || !strings.HasPrefix(first.Block, "block:") {
		t.Fatalf("first tab = %+v", first)
	}
	second, err := rex.Start(`my.group "x"`, "web · claude", f.remote, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if second.SessionCreated || second.Session != first.Session {
		t.Fatalf("second tab = %+v, want a window in the same session", second)
	}
	if got := f.rexWindows(); got != "my.group \"x\" api · claude\nmy.group \"x\" web · claude" {
		t.Errorf("windows = %q", got)
	}
	if active := strings.TrimSpace(f.read(f.rexState("sessions", first.Session), "active")); active != first.Window {
		t.Errorf("the active window is %s, want the first one, since the second didn't take focus", active)
	}
	if err := rex.Discard(second); err != nil {
		t.Fatal(err)
	}
	if err := rex.Discard(first); err != nil {
		t.Fatal(err)
	}
	if sessions := f.rex("ls", "--json"); strings.Contains(sessions, "my.group") {
		t.Errorf("session left behind: %s", sessions)
	}
	if err := rex.Discard(first); err != nil {
		t.Errorf("discarding a tab that's already gone: %v", err)
	}
}

func TestDiscardingTheTabThatStartedASessionLeavesTheUsersOtherTabs(t *testing.T) {
	f := newFixture(t)
	rex := sh.Rex{Machine: f.remoteHost()}
	tab, err := rex.Start("acme", "api · claude", f.remote, []string{"sleep", "60"}, true)
	if err != nil {
		t.Fatal(err)
	}
	f.rex("window", "new", "-s", "acme", "notes", "--json", "--", "sleep", "60")
	if err := rex.Discard(tab); err != nil {
		t.Fatal(err)
	}
	if got := f.rexWindows(); got != "acme notes" {
		t.Errorf("windows = %q, want only the user's own tab left in the acme session", got)
	}
}

func TestAHandoffMovesTheSessionAndOpensItInItsOwnTab(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-444444444444"
	h := f.handoffToServer(id)
	f.messUp(f.local)
	res, err := agreed(t, runMove, h).Run(context.Background())
	if err != nil {
		t.Fatalf("handoff failed after %s: %v", res.Summary(), err)
	}
	if res.ToDir != f.remote || res.NewFolder != "" {
		t.Errorf("handed off to %s (new folder %q), want the existing clone %s", res.ToDir, res.NewFolder, f.remote)
	}
	if got, want := f.git(f.remote, "status", "--porcelain"), f.git(f.local, "status", "--porcelain"); got != want {
		t.Errorf("server status:\n%s\nwant:\n%s", got, want)
	}
	if got := f.read(f.remote, ".env"); got != "SECRET=1" {
		t.Errorf(".env on the server = %q", got)
	}
	remoteSlug, _ := projectSlug(f.remote)
	if got := f.read(filepath.Join(f.home, ".claude", "projects", remoteSlug), id+".jsonl"); !strings.Contains(got, f.local) {
		t.Errorf("transcript on the server = %q", got)
	}
	if ref := f.git(f.local, "rev-parse", "-q", "--verify", parkedRef); ref == "" {
		t.Error("the laptop checkout wasn't marked as handed off")
	}
	if windows := f.rexWindows(); windows != "acme api · claude" {
		t.Errorf("Rex windows = %q, want the session's own tab in the acme session", windows)
	}
}

const rexClients = `{
  "clients": [
    {"client_id": "client:app", "info": {"kind": "app", "platform": "macos"}, "connection_state": "connected"},
    {"client_id": "client:away", "info": {"kind": "app", "platform": "ios"}, "connection_state": "away"},
    {"client_id": "client:cli", "info": {"kind": "cli"}, "connection_state": "connected"},
    {"client_id": "client:bare", "connection_state": "connected"}
  ]
}
`

func TestAHandoffShowsTheNewTabInTheConnectedRexApps(t *testing.T) {
	f := newFixture(t)
	f.write(f.rexState(), "clients.json", rexClients)
	res, err := f.handoffToServer("0f0f0f0f-1111-2222-3333-444444444445").Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Where != "open in Rex on fakehost (1 connected)" || len(res.Notes) > 0 {
		t.Errorf("where = %q, notes %q", res.Where, res.Noted())
	}
	var asked []string
	for _, call := range strings.Split(f.read(f.rexState(), "calls"), "\n") {
		if strings.Contains(call, " do ") {
			asked = append(asked, call)
		}
	}
	if len(asked) != 1 || !strings.HasPrefix(asked[0], "-C client:app do session.select session_id=session:") || !strings.Contains(asked[0], " window_id=window:") {
		t.Errorf("rex was asked %q, want the connected app alone to show the new tab", asked)
	}
}

func TestAHandoffSaysWhenTheRexAppCantShowTheNewTab(t *testing.T) {
	f := newFixture(t)
	f.write(f.rexState(), "clients.json", rexClients)
	f.write(f.rexState(), "remote-control-off", "")
	res, err := f.handoffToServer("0f0f0f0f-1111-2222-3333-444444444446").Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Where != "running in Rex session acme on fakehost" || !strings.Contains(res.Noted(), "showing the new tab failed: the Rex app connected to fakehost didn't show it, so turn on Remote Control in its settings") {
		t.Errorf("where = %q, notes %q", res.Where, res.Noted())
	}
}

func TestAFailedHandoffLeavesNoTabAndARetryPicksUpFromIt(t *testing.T) {
	f := newFixture(t)
	h := f.handoffToServer("0f0f0f0f-1111-2222-3333-777777777777")
	f.messUp(f.local)
	h = agreed(t, runMove, h)
	aside := filepath.Join(f.home, "aside.jsonl")
	if err := os.Rename(h.Session.Transcript, aside); err != nil {
		t.Fatal(err)
	}
	_, err := h.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "transcript") || !strings.Contains(err.Error(), "trying again updates it") {
		t.Fatalf("err = %v, want a transcript failure that says a retry updates the copy", err)
	}
	if windows := f.rexWindows(); windows != "" {
		t.Errorf("a failed handoff left Rex windows: %s", windows)
	}
	if err := os.Rename(aside, h.Session.Transcript); err != nil {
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
