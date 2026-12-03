package main

import (
	"context"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) sessionLeftOnServer(home, id string) string {
	f.t.Helper()
	f.messUp(f.local)
	ws := f.workspace(f.local)
	if err := f.push(f.remoteHost(), ws, Placement{Root: f.remote}); err != nil {
		f.t.Fatal(err)
	}
	if err := park(f.machine(), ws.Root, ws); err != nil {
		f.t.Fatal(err)
	}
	f.write(f.remote, "edited.txt", "finished on the server")
	transcript := f.transcript(home, f.remote, id)
	f.write(filepath.Dir(transcript), filepath.Base(transcript), `{"cwd":"`+f.remote+`","entrypoint":"cli"}`+"\n")
	return transcript
}

func TestPullBringsTheSessionAndItsWorkBackFromTheServer(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-888888888888"
	transcript := f.sessionLeftOnServer(f.home, id)
	f.write(f.remote, "host-new.txt", "made on the server")
	f.tool("claude", fakeClaudeThatStarts)

	res, err := agreed(t, runMove, Move{Kind: "pull", HostName: "server", Host: Host{SSH: "fakehost", Claude: "claude", Roots: []string{"~/developer"}, LocalRoots: []string{"~/laptop"}, Secrets: []string{".env"}}, Session: remoteSession{ID: id}, Out: io.Discard}).Run(context.Background())
	if err != nil {
		t.Fatalf("pull failed after %s: %v", res.Summary(), err)
	}
	if res.ToDir != f.local || len(res.Notes) > 0 {
		t.Errorf("pulled = %+v", res)
	}
	if got, want := f.git(f.local, "status", "--porcelain"), f.git(f.remote, "status", "--porcelain"); got != want {
		t.Errorf("laptop status:\n%s\nwant:\n%s", got, want)
	}
	if got := f.read(f.local, "edited.txt") + "|" + f.read(f.local, "host-new.txt"); got != "finished on the server|made on the server" {
		t.Errorf("files on the laptop = %q", got)
	}
	if ref := f.git(f.local, "for-each-ref", parkedRef); ref != "" {
		t.Errorf("the laptop is still marked as parked after the session came back: %s", ref)
	}
	localSlug, _ := projectSlug(f.local)
	if got := f.read(filepath.Join(f.home, ".claude", "projects", localSlug), id+".jsonl"); !strings.Contains(got, f.remote) {
		t.Errorf("transcript on the laptop = %q", got)
	}
	if got := f.read(filepath.Dir(transcript), id+".jsonl.handed-off-to-"+f.machine().Name()); got == "<missing>" {
		t.Error("the server's transcript wasn't retired")
	}
	if ref := f.git(f.remote, "rev-parse", "-q", "--verify", parkedRef); ref == "" {
		t.Error("the server checkout wasn't marked as handed off")
	}
	if refs := f.git(f.remote, "for-each-ref", "refs/magi"); refs != "" {
		t.Errorf("the server kept refs after the pull: %s", refs)
	}
}

func TestWatchTakesBackASessionTheServerAsksItTo(t *testing.T) {
	f := newFixture(t)
	f.tool("claude", fakeClaudeThatStarts)
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\nsecrets = [\".env\"]\n")
	out := f.workspace(f.local)
	if err := f.push(f.remoteHost(), out, Placement{Root: f.remote}); err != nil {
		t.Fatal(err)
	}
	if err := park(f.machine(), out.Root, out); err != nil {
		t.Fatal(err)
	}
	f.write(f.remote, "edited.txt", "finished on the server")
	id := "0f0f0f0f-1111-2222-3333-999999999999"
	stale := "0f0f0f0f-1111-2222-3333-999999999998"
	slug, _ := projectSlug(f.remote)
	f.write(filepath.Join(f.home, ".claude", "projects", slug), id+".jsonl", `{"cwd":"`+f.remote+`","entrypoint":"cli"}`+"\n")
	me := f.machine().Name()
	if err := writeWanted(id, wanted{To: me, PID: os.Getpid(), Note: "dev server on :3000"}); err != nil {
		t.Fatal(err)
	}
	if err := writeWanted(stale, wanted{To: me, PID: 999999}); err != nil {
		t.Fatal(err)
	}
	host, err := loadHost("server")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logged logged
	remote, err := newRemote(ctx, host)
	if err != nil {
		t.Fatal(err)
	}
	w := newWatcher("server", "", nil, log.New(&logged, "", 0), "")
	w.m = remote
	f.follow(w, me)
	t.Cleanup(func() { t.Log(logged.String()) })
	wantedFile, _ := store.SessionPath("wanted", id, ".json")
	staleFile, _ := store.SessionPath("wanted", stale, ".json")
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if _, err := os.Stat(wantedFile); os.IsNotExist(err) {
			break
		}
	}
	if _, err := os.Stat(wantedFile); !os.IsNotExist(err) {
		t.Fatal("the request was never taken")
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt on the laptop = %q", got)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Error("a request whose session is gone was kept")
	}
	localSlug, _ := projectSlug(f.local)
	if got := f.read(filepath.Join(f.home, ".claude", "projects", localSlug), id+".jsonl"); !strings.Contains(got, f.remote) {
		t.Errorf("transcript on the laptop = %q", got)
	}
}

func TestPullingASessionTakesTheMoveLock(t *testing.T) {
	f := newFixture(t)
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	id := "0f0f0f0f-1111-2222-3333-777777777771"
	unlock, err := lockMove(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := pullHere(Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard}); err == nil || !strings.Contains(err.Error(), "already being moved") {
		t.Fatalf("err = %v, want the pull refused while the session is being moved", err)
	}
}

func TestAPullWithoutLocalRootsSaysSoBeforeLookingOnTheServer(t *testing.T) {
	f := newFixture(t)
	f.config("[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	_, err := pullHere(Move{HostName: "server", Session: remoteSession{ID: "0f0f0f0f-1111-2222-3333-777777777779"}, Out: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "local_roots isn't set") {
		t.Fatalf("err = %v, want the missing local_roots named", err)
	}
}

func TestATakenBackSessionGetsTheNoteItsLastTurnLeft(t *testing.T) {
	f := newFixture(t)
	turnEndPoll = 50 * time.Millisecond
	t.Cleanup(func() { turnEndPoll = 2 * time.Second })
	server := f.serverHome()
	f.moveHost("#!/bin/sh\n" + fakeAgents + "printf '%s\\n' \"$@\" > \"$HOME/claude-args\"\n" + fakeStart + "exec sleep 60\n")
	id := "0f0f0f0f-1111-2222-3333-999999999990"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.sessionLeftOnServer(server, id)
	proc := exec.Command(f.tool("claude-session", "#!/bin/sh\nsleep 60\n"))
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	go proc.Wait()
	t.Cleanup(func() { proc.Process.Kill() })
	pid := strconv.Itoa(proc.Process.Pid)
	live := func(status string) {
		f.write(filepath.Join(server, ".claude", "sessions"), pid+".json", `{"entrypoint":"cli","pid":`+pid+`,"sessionId":"`+id+`","cwd":"`+f.remote+`","startedAt":1,"status":"`+status+`"}`)
	}
	request := func(note string) {
		f.write(filepath.Join(server, ".magi", "wanted"), id+".json", `{"to":"laptop","pid":`+pid+`,"note":"`+note+`"}`)
	}
	live("busy")
	request("dev server on :3000")
	go func() {
		time.Sleep(300 * time.Millisecond)
		request("dev server on :3000; still running when the turn ended: pnpm dev")
		live("idle")
	}()
	if _, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard})); err != nil {
		t.Fatal(err)
	}
	if args := f.read(f.home, "claude-args"); !strings.Contains(args, "still running when the turn ended: pnpm dev") {
		t.Errorf("the session here started with %q", args)
	}
}

func (f *fixture) sessionToTakeBack(fake string) (string, string) {
	f.t.Helper()
	server := f.serverHome()
	f.moveHost(fake)
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	return id, f.sessionLeftOnServer(server, id)
}

func TestATakeLogsItsStepsButNoFileNames(t *testing.T) {
	f := newFixture(t)
	id, _ := f.sessionToTakeBack(fakeClaudeThatStarts)
	f.armedBack(id)
	t.Setenv("HOME", f.home)
	var logged strings.Builder
	take("server", f.remoteHost(), id, log.New(&logged, "", 0))
	if got := logged.String(); !strings.Contains(got, "server: taking session 0f0f0f0f back: sync\n") || !strings.Contains(got, "Brought session 0f0f0f0f back") || strings.Contains(got, ".env") || strings.Contains(got, "untracked.bin") {
		t.Errorf("logged:\n%s", got)
	}
}

func TestATakeIsRefusedWhenWhatGoesChangedSinceTheYesInTheSession(t *testing.T) {
	f := newFixture(t)
	id, _ := f.sessionToTakeBack(fakeClaudeThatStarts)
	f.armedBack(id)
	t.Setenv("HOME", f.home)
	f.write(f.remote, "notes.txt", "new since the yes")
	var logged strings.Builder
	take("server", f.remoteHost(), id, log.New(&logged, "", 0))
	if got := logged.String(); !strings.Contains(got, "taking session 0f0f0f0f back failed: what goes changed since the user's yes") || strings.Contains(got, "notes.txt") || strings.Contains(got, "back: sync") {
		t.Errorf("logged:\n%s", got)
	}
	if got := f.read(f.local, "edited.txt"); got == "finished on the server" {
		t.Error("the session's work came here although what goes changed since the yes")
	}
	wanted := filepath.Join(f.home, "server", ".magi", "wanted")
	if f.read(wanted, id+".json") != "<missing>" || f.read(wanted, id+".refused") == "<missing>" {
		t.Fatal("the request wasn't set aside as refused, so the watcher would try again with the same yes every minute")
	}
	t.Setenv("HOME", filepath.Join(f.home, "server"))
	var out strings.Builder
	if err := promptHook(strings.NewReader(`{"session_id":"`+id+`"}`), &out); err != nil || !strings.Contains(out.String(), `"additionalContext"`) || !strings.Contains(out.String(), "what goes changed since the user's yes") || !strings.Contains(out.String(), "notes.txt") || !strings.Contains(out.String(), "--digest ") || strings.Contains(out.String(), `"decision"`) {
		t.Errorf("the next prompt: %v\n%s", err, out.String())
	}
	if f.read(wanted, id+".refused") != "<missing>" {
		t.Error("the refused request is still there after the session was told")
	}
}

func (f *fixture) armedBack(id string) string {
	f.t.Helper()
	server, here := filepath.Join(f.home, "server"), f.machine().Name()
	f.t.Setenv("HOME", server)
	f.t.Setenv("CLAUDE_PID", "4242")
	f.write(filepath.Join(server, ".magi", "watchers"), here, `{"secrets":[".env"]}`)
	var out strings.Builder
	if err := arm(here, id, "", "", &out); err != nil || !strings.HasPrefix(out.String(), "Not armed") {
		f.t.Fatalf("arm without a yes: %v\n%s", err, out.String())
	}
	yes := digestIn(f.t, out.String())
	out.Reset()
	if err := arm(here, id, "", yes, &out); err != nil || !strings.HasPrefix(out.String(), "Asked "+here) {
		f.t.Fatalf("arm with a yes: %v\n%s", err, out.String())
	}
	return yes
}

func TestARefusedHandBackThatCantBeListedIsDroppedAfterOnePrompt(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999988"
	wanted := filepath.Join(f.home, ".magi", "wanted")
	f.write(wanted, id+".refused", `{"to":"gone","pid":1}`)
	if err := promptHook(strings.NewReader(`{"session_id":"`+id+`"}`), io.Discard); err == nil {
		t.Error("a refused hand-back to a machine that doesn't take sessions back said nothing")
	}
	if f.read(wanted, id+".refused") != "<missing>" {
		t.Error("the refused request stays, so every prompt fails")
	}
}

func TestTheTurnEndAsksAgainWhenWhatGoesBackChangedSinceTheYes(t *testing.T) {
	f := newFixture(t)
	id, _ := f.sessionToTakeBack(fakeClaudeThatStarts)
	f.armedBack(id)
	f.write(f.remote, "notes.txt", "written in the turn")
	var out strings.Builder
	if err := stopHook(strings.NewReader(`{"session_id":"`+id+`"}`), &out); err != nil || !strings.Contains(out.String(), `"decision":"block"`) || !strings.Contains(out.String(), "what goes changed since the user's yes") || !strings.Contains(out.String(), "notes.txt") || !strings.Contains(out.String(), "--digest ") {
		t.Errorf("stop hook: %v\n%s", err, out.String())
	}
	if f.read(filepath.Join(f.home, "server", ".magi", "wanted"), id+".json") != "<missing>" {
		t.Error("the request to take the session back stayed")
	}
}

func TestAPullSucceedsWhenRemoteControlIsSlowToComeUp(t *testing.T) {
	f := newFixture(t)
	budget := launchBudget
	launchBudget = time.Second
	t.Cleanup(func() { launchBudget = budget })
	id, there := f.sessionToTakeBack("#!/bin/sh\n" + fakeAgents + "exec sleep 60\n")
	res, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard}))
	if message := res.Report(); err != nil || !strings.Contains(message, "Brought session 0f0f0f0f back from server") || !strings.Contains(message, "Remote Control") {
		t.Fatalf("message %q, err %v", message, err)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" {
		t.Error("the copy on the server wasn't retired")
	}
}

func TestAPulledSessionOpensTrustedLikeTheFolderItLeftAndRunsTheProjectsSetupHere(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, projectFile, "setup = \"echo ready > setup.txt\"\n")
	f.allow(f.local)
	id, _ := f.sessionToTakeBack(fakeClaudeThatStarts)
	f.write(filepath.Join(f.home, "server"), ".claude.json", `{"projects":{"`+f.remote+`":{"hasTrustDialogAccepted":true}}}`)
	f.write(f.home, ".claude.json", `{}`)
	if _, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: remoteSession{ID: id}, Out: io.Discard})); err != nil {
		t.Fatal(err)
	}
	if trusted, err := isTrusted(f.machine(), f.local); err != nil || !trusted {
		t.Errorf("trusted here = %v, %v", trusted, err)
	}
	if !waitForFile(t, filepath.Join(f.local, "setup.txt"), 10*time.Second) {
		t.Error("the project's setup didn't run here")
	}
}
