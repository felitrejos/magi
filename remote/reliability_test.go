package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func (f *fixture) claudeTabHere() (sh.Rex, sh.Tab) {
	f.t.Helper()
	rex := sh.Rex{Machine: f.machine()}
	tab, err := rex.Start("acme", "api · claude", f.local, []string{"sleep", "60"}, false)
	if err != nil {
		f.t.Fatal(err)
	}
	return rex, tab
}

func TestWhenTheOriginalCantBeClosedTheNewCopyIsStoppedAndNothingIsParked(t *testing.T) {
	f := newFixture(t)
	h := f.handoffToServer("0f0f0f0f-1111-2222-3333-555555555551")
	h.Retire = func() (int, error) { return 0, errors.New("no shell") }
	_, err := h.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "the copy on server was stopped") {
		t.Fatalf("err = %v", err)
	}
	if windows := f.rexWindows(); strings.Contains(windows, "claude") {
		t.Errorf("the new copy's tab is still open: %q", windows)
	}
	if ref := f.git(f.local, "for-each-ref", parkedRef); ref != "" {
		t.Errorf("the checkout here stayed parked: %s", ref)
	}
}

func TestAnInterruptedHandoffStopsTheNewCopy(t *testing.T) {
	f := newFixture(t)
	h := f.handoffToServer("0f0f0f0f-1111-2222-3333-555555555552")
	ctx, cancel := context.WithCancel(context.Background())
	h.Progress = func(step string) {
		if step == "start" {
			cancel()
		}
	}
	_, err := h.Run(ctx)
	if err == nil {
		t.Fatal("an interrupted handoff reported success")
	}
	if windows := f.rexWindows(); strings.Contains(windows, "claude") {
		t.Errorf("the new copy's tab is still open: %q", windows)
	}
}

func TestAHandoffIsRefusedWhenTheSessionAlreadyRunsThere(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555553"
	h := f.handoffToServer(id)
	runProgram(t, "claude", "--resume", id)
	_, err := h.Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "already running on server") {
		t.Fatalf("err = %v", err)
	}
	if windows := f.rexWindows(); strings.Contains(windows, "claude") {
		t.Errorf("a refused handoff opened a tab: %q", windows)
	}
}

func TestASessionThatMovedRefusesNewInput(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555554"
	input := `{"session_id":"` + id + `"}`
	var out strings.Builder
	if err := promptHook(strings.NewReader(input), &out); err != nil || out.String() != "" {
		t.Fatalf("before moving: %q, %v", out.String(), err)
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := markMoved(local, id, "server"); err != nil {
		t.Fatal(err)
	}
	if err := promptHook(strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	var reply map[string]string
	if err := json.Unmarshal([]byte(out.String()), &reply); err != nil || reply["decision"] != "block" || !strings.Contains(reply["reason"], "ask it to move session 0f0f0f0f here") {
		t.Fatalf("reply = %q, %v", out.String(), err)
	}
	if err := clearMoved(local, id); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := promptHook(strings.NewReader(input), &out); err != nil || out.String() != "" {
		t.Errorf("after coming back: %q, %v", out.String(), err)
	}
	if _, err := os.Stat(filepath.Join(f.home, ".magi", "moved", id)); !os.IsNotExist(err) {
		t.Errorf("the marker is still there: %v", err)
	}
}

func TestEveryHandoffStepFitsInsideTheHooksTimeLimit(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "plugin", "hooks", "hooks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
				Timeout int    `json:"timeout"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	const hookLimit = 200 * time.Second
	stop := config.Hooks["Stop"][0].Hooks[0]
	if stop.Command != `"${CLAUDE_PLUGIN_ROOT}/bin/magi" hook stop` || time.Duration(stop.Timeout)*time.Second != hookLimit {
		t.Fatalf("the Stop hook is %+v, want the plugin's magi hook stop with %s", stop, hookLimit)
	}
	worst := recoverBudget + prepareBudget + launchBudget + finishBudget + projectPanesLimit + cleanupBudget
	if worst > hookLimit-5*time.Second {
		t.Errorf("a handoff can take %s, more than the hook's %s", worst, hookLimit)
	}
}

func TestARecordedTabThatIsGoneClosesNothingElse(t *testing.T) {
	f := newFixture(t)
	rex, tab := f.claudeTabHere()
	gone, err := rex.Start("acme", "web · claude", f.local, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	f.rex("block", "close", gone.Block)
	if err := rex.Discard(gone); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.rexWindows(), "api · claude") {
		t.Fatal("a record for a window that's gone closed another one")
	}
	tab.SessionCreated = false
	if err := rex.Discard(tab); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.rexWindows(), "api · claude") {
		t.Error("the recorded window wasn't closed")
	}
}

func TestARecordedRexWindowClosesAfterItsFirstBlockHasExited(t *testing.T) {
	f := newFixture(t)
	rex, tab := f.claudeTabHere()
	if _, err := rex.Split(tab.Block, true, f.local, []string{"sleep", "60"}); err != nil {
		t.Fatal(err)
	}
	f.rex("block", "close", tab.Block)
	tab.SessionCreated = false
	if err := rex.Discard(tab); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(f.rexWindows(), "api · claude") {
		t.Error("the window outlived its first block's process and stayed open with the project's blocks")
	}
}

func (f *fixture) blockPID(block string) int {
	f.t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(f.read(f.rexState("blocks", block), "pid")))
	if err != nil {
		f.t.Fatal(err)
	}
	return pid
}

func TestRetireClosesTheRecordedTabWhenItsSessionBlockClosesFirst(t *testing.T) {
	f := newFixture(t)
	rex, tab := f.claudeTabHere()
	if _, err := rex.Split(tab.Block, true, f.local, []string{"sleep", "60"}); err != nil {
		t.Fatal(err)
	}
	id := "0f0f0f0f-1111-2222-3333-999999999993"
	if err := recordTab(rex.Machine, id, tab); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(f.home, "s.jsonl")
	f.write(f.home, "s.jsonl", "{}")
	if _, err := retire(f.machine(), "laptop", id, transcript, f.blockPID(tab.Block)); err != nil {
		t.Fatal(err)
	}
	if !waitForFile(t, transcript+".handed-off-to-laptop", 10*time.Second) {
		t.Fatal("the transcript wasn't retired")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !strings.Contains(f.rexWindows(), "api · claude") {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Error("retiring the session left its window open with the project's blocks")
}

func TestAfterAHandoffTheRexBlockTheSessionRanInCloses(t *testing.T) {
	f := newFixture(t)
	var started struct {
		Windows []struct {
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := json.Unmarshal([]byte(f.rex("new", "work", "--json", "--", "sleep", "60")), &started); err != nil {
		t.Fatal(err)
	}
	block := started.Windows[0].Blocks[0]
	original := exec.Command("sleep", "60")
	if err := original.Start(); err != nil {
		t.Fatal(err)
	}
	go original.Wait()
	transcript := filepath.Join(f.home, "session.jsonl")
	f.write(f.home, "session.jsonl", "{}\n")
	t.Setenv("REX_BLOCK", block)
	if _, err := retire(f.machine(), "server", "0f0f0f0f-1111-2222-3333-555555555556", transcript, original.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if !waitForFile(t, transcript+".handed-off-to-server", 10*time.Second) {
		t.Fatal("the transcript wasn't marked as handed off")
	}
	deadline := time.Now().Add(5 * time.Second)
	for strings.Contains(f.rex("block", "ls", "-s", "work", "--json"), block) {
		if time.Now().After(deadline) {
			t.Fatalf("the original's block %s is still open", block)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestSessionsAndTheirDiffsAreReadOverSSH(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	id := "0f0f0f0f-1111-2222-3333-555555555558"
	f.write(filepath.Join(f.home, ".claude", "sessions"), strconv.Itoa(os.Getpid())+".json", `{"pid":`+strconv.Itoa(os.Getpid())+`,"sessionId":"`+id+`","cwd":"`+f.local+`","name":"fix login"}`)
	f.write(f.local, "kept.txt", "changed")
	f.write(f.local, "brand-new.txt", "new")
	all, err := everySession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if text := describeSessions(all); !strings.Contains(text, "server:") {
		t.Errorf("sessions lack the server:\n%s", text)
	}
	if _, _, err := findAnySession(all, "fix login"); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Errorf("the same session on both fixture machines should be ambiguous, got %v", err)
	}
	m, s, err := findAnySession(all[1:], "0f0f0f0f")
	if err != nil {
		t.Fatal(err)
	}
	diff, err := sessionDiff(m.Machine, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "+changed") || !strings.Contains(diff, "new file: brand-new.txt") {
		t.Errorf("diff = %q", diff)
	}
	f.config("[hosts")
	if _, err := everySession(context.Background()); err == nil {
		t.Error("a broken config was read as no other machines")
	}
}

func TestASessionStartedInATabCanFindMagiEvenWithABarePath(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.home, ".local", "bin"), "magi", "#!/bin/sh\necho found\n")
	if err := os.Chmod(filepath.Join(f.home, ".local", "bin", "magi"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh.InDir(f.local, "sh", "-c", "magi")[0], sh.InDir(f.local, "sh", "-c", "magi")[1:]...)
	cmd.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "found" {
		t.Fatalf("out = %q, %v", out, err)
	}
}

func TestHandingBackFindsTheMachineTheUserMeant(t *testing.T) {
	machines := []string{"felipes-macbook-pro", "homelab", "nas"}
	for wanted, want := range map[string]string{"felipes-macbook-pro": "felipes-macbook-pro", "Mac": "felipes-macbook-pro", "macbook": "felipes-macbook-pro", "a": "", "server": ""} {
		if got := matchMachine(machines, wanted); got != want {
			t.Errorf("matchMachine(%q) = %q, want %q", wanted, got, want)
		}
	}
}
