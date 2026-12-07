package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func TestWhenTheOriginalCantBeClosedTheNewCopyIsStoppedAndNothingIsParked(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555551"
	h := f.handoffToServer(id)
	if err := os.MkdirAll(filepath.Join(f.home, ".magi", "moved", id), 0o755); err != nil {
		t.Fatal(err)
	}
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
	running(t, "claude", "--resume", id)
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

func TestRetiringKeepsTheMoveRecordedWhenTheHistoryIsGone(t *testing.T) {
	for name, retireGone := range map[string]func(f *fixture, id, history, journal string) error{
		"by the retirer": func(f *fixture, id, history, journal string) error {
			return retireCommand([]string{strconv.Itoa(sleeping(t)), "0s", "laptop", id, history, "", journal, "claude"})
		},
		"at once": func(f *fixture, id, history, journal string) error {
			_, err := retire(claude.H, f.machine(), "laptop", harness.Found{ID: id, History: history}, 0)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			id := "0f0f0f0f-1111-2222-3333-999999999995"
			f.write(filepath.Join(f.home, ".magi", "tabs"), id, "session:01\nwindow:01\nfalse\n")
			journal, err := movePath(id)
			if err != nil {
				t.Fatal(err)
			}
			f.write(filepath.Dir(journal), filepath.Base(journal), "{}")
			if err := retireGone(f, id, filepath.Join(f.home, "gone.jsonl"), journal); err == nil {
				t.Fatal("retiring a session whose history is gone succeeded")
			}
			for _, kept := range []string{journal, filepath.Join(f.home, ".magi", "tabs", id)} {
				if _, err := os.Stat(kept); err != nil {
					t.Errorf("%s went: %v", kept, err)
				}
			}
		})
	}
}

func TestRetireFindsRexInLocalBin(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999994"
	f.write(filepath.Join(f.home, ".magi", "tabs"), id, "session:01\nwindow:01\nfalse\n")
	called := filepath.Join(f.home, "rex-called")
	f.write(filepath.Join(f.home, ".local", "bin"), "rex", "#!/bin/sh\necho \"$*\" > "+strconv.Quote(called)+"\n")
	if err := os.Chmod(filepath.Join(f.home, ".local", "bin", "rex"), 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(f.home, "s.jsonl")
	f.write(f.home, "s.jsonl", "{}")
	if _, err := retire(claude.H, f.machine(), "laptop", harness.Found{ID: id, History: transcript}, 0); err != nil {
		t.Fatal(err)
	}
	if got := f.read(f.home, "rex-called"); !strings.Contains(got, `do - --args {"op":"discard","session":"session:01","window":"window:01","created":false}`) {
		t.Errorf("rex in ~/.local/bin got %q", got)
	}
}

func TestRetireClosesTheRecordedTabWhenItsSessionBlockClosesFirst(t *testing.T) {
	f := newFixture(t)
	rex := sh.Rex{Machine: f.machine()}
	tab, err := rex.Start("acme", "api · claude", f.local, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := rex.Split(tab.Session, tab.Block, f.local, [][]string{{"sleep", "60"}}); err != nil {
		t.Fatal(err)
	}
	id := "0f0f0f0f-1111-2222-3333-999999999993"
	if err := recordTab(rex.Machine, id, tab); err != nil {
		t.Fatal(err)
	}
	block, err := f.rexFake().block("", tab.Block)
	if err != nil {
		t.Fatal(err)
	}
	pid := block.PID
	transcript := filepath.Join(f.home, "s.jsonl")
	f.write(f.home, "s.jsonl", "{}")
	if _, err := retire(claude.H, f.machine(), "laptop", harness.Found{ID: id, History: transcript}, pid); err != nil {
		t.Fatal(err)
	}
	if !waitForFile(t, transcript+".handed-off-to-laptop", 10*time.Second) {
		t.Fatal("the transcript wasn't retired")
	}
	if !eventually(5*time.Second, func() bool { return !strings.Contains(f.rexWindows(), "api · claude") }) {
		t.Fatal("retiring the session left its window open with the project's blocks")
	}
	if _, err := f.rexFake().session("acme"); err == nil {
		t.Error("retiring the session left the empty Rex session magi made for it")
	}
}

func TestAfterAHandoffTheRexBlockTheSessionRanInCloses(t *testing.T) {
	f := newFixture(t)
	block := f.rexStart("work", "shell", "sleep", "60").Block
	original := sleeping(t)
	transcript := filepath.Join(f.home, "session.jsonl")
	f.write(f.home, "session.jsonl", "{}\n")
	t.Setenv("REX_BLOCK", block)
	if _, err := retire(claude.H, f.machine(), "server", harness.Found{ID: "0f0f0f0f-1111-2222-3333-555555555556", History: transcript}, original); err != nil {
		t.Fatal(err)
	}
	if !waitForFile(t, transcript+".handed-off-to-server", 10*time.Second) {
		t.Fatal("the transcript wasn't marked as handed off")
	}
	if !eventually(5*time.Second, func() bool { return !slices.Contains(f.rexBlocks("work"), block) }) {
		t.Fatalf("the original's block %s is still open", block)
	}
}

func TestSessionsAndTheirDiffsAreReadOverSSH(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	id := "0f0f0f0f-1111-2222-3333-555555555558"
	f.register(f.home, os.Getpid(), `"entrypoint":"cli","sessionId":"`+id+`","cwd":"`+f.local+`","name":"fix login"`)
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
	cmd := exec.Command(sh.WithLocalBin("sh", "-c", "magi")[0], sh.WithLocalBin("sh", "-c", "magi")[1:]...)
	cmd.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "found" {
		t.Fatalf("out = %q, %v", out, err)
	}
}

func TestHandingBackFindsTheMachineTheUserMeant(t *testing.T) {
	machines := []string{"felipes-macbook-pro", "homelab", "nas"}
	for wanted, want := range map[string]string{"felipes-macbook-pro": "felipes-macbook-pro", "Mac": "felipes-macbook-pro", "a": "", "server": ""} {
		if got := matchMachine(machines, wanted); got != want {
			t.Errorf("matchMachine(%q) = %q, want %q", wanted, got, want)
		}
	}
}
