package main

import (
	"context"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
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
	return f.quitSession(home, f.remote, id)
}

func TestPullBringsTheSessionAndItsWorkBackFromTheServer(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-888888888888"
	transcript := f.sessionLeftOnServer(f.home, id)
	f.write(f.remote, "host-new.txt", "made on the server")
	f.tool("claude", fakeClaudeThatStarts)

	res := f.moved(takeBack(id, serverHost("claude")))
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
	if got := f.read(filepath.Dir(f.transcript(f.home, f.local, id)), id+".jsonl"); !strings.Contains(got, f.remote) {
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

func TestAPullRefusesASessionAlreadyRunningHere(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-888888888889"
	server := f.serverHome()
	f.clone(f.remote)
	transcript := f.sessionLeftOnServer(server, id)
	f.tool("claude", fakeClaudeThatStarts)
	f.runningSession(f.home, f.local, id, "idle")
	pull := takeBack(id, serverHost("claude"))
	pull.Preview = true
	if _, err := pull.Run(context.Background()); err == nil || !strings.Contains(err.Error(), "already running on "+f.machine().Name()) {
		t.Fatalf("pulling a session that already runs here: %v", err)
	}
	if f.read(filepath.Dir(transcript), id+".jsonl") == "<missing>" {
		t.Error("the refused pull retired the server's copy")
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
	f.quitSession(f.home, f.remote, id)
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
	if !eventually(30*time.Second, func() bool { _, err := os.Stat(wantedFile); return os.IsNotExist(err) }) {
		t.Fatal("the request was never taken")
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt on the laptop = %q", got)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Error("a request whose session is gone was kept")
	}
	if got := f.read(filepath.Dir(f.transcript(f.home, f.local, id)), id+".jsonl"); !strings.Contains(got, f.remote) {
		t.Errorf("transcript on the laptop = %q", got)
	}
}

func TestAPullWithoutLocalRootsSaysSoBeforeLookingOnTheServer(t *testing.T) {
	f := newFixture(t)
	f.config("[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	_, err := pullHere(Move{HostName: "server", Session: harness.Found{ID: "0f0f0f0f-1111-2222-3333-777777777779"}, Out: io.Discard})
	if err == nil || !strings.Contains(err.Error(), "local_roots isn't set") {
		t.Fatalf("err = %v, want the missing local_roots named", err)
	}
}

func TestATakenBackSessionGetsTheNoteItsLastTurnLeft(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999990"
	f.sessionToTakeBack("#!/bin/sh\n"+fakeAgents+"printf '%s\\n' \"$@\" > \"$HOME/claude-args\"\n"+fakeStart+"exec sleep 60\n", id)
	server, pid := filepath.Join(f.home, "server"), running(t, "claude-session").pid
	live := func(status string) {
		f.register(server, pid, `"entrypoint":"cli","sessionId":"`+id+`","cwd":"`+f.remote+`","startedAt":1,"status":"`+status+`"`)
	}
	request := func(note string) {
		f.write(filepath.Join(server, ".magi", "wanted"), id+".json", `{"to":"laptop","pid":`+strconv.Itoa(pid)+`,"note":"`+note+`"}`)
	}
	live("busy")
	request("dev server on :3000")
	turnEnds := &onSaying{said: "Waiting for the session on", then: func() {
		request("dev server on :3000; still running when the turn ended: pnpm dev")
		live("idle")
	}}
	if _, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: turnEnds})); err != nil {
		t.Fatal(err)
	}
	if turnEnds.then != nil {
		t.Fatal("the pull never waited for the session's turn to end")
	}
	if args := f.read(f.home, "claude-args"); !strings.Contains(args, "still running when the turn ended: pnpm dev") {
		t.Errorf("the session here started with %q", args)
	}
}

type onSaying struct {
	said string
	then func()
}

func (w *onSaying) Write(p []byte) (int, error) {
	if w.then != nil && strings.Contains(string(p), w.said) {
		w.then()
		w.then = nil
	}
	return len(p), nil
}

func (f *fixture) sessionToTakeBack(fake, id string) string {
	f.t.Helper()
	server := f.serverHome()
	f.moveHost(fake)
	f.clone(f.remote)
	return f.sessionLeftOnServer(server, id)
}

func TestATakeLogsItsStepsButNoFileNames(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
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
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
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
	if err := promptHook(strings.NewReader(`{"session_id":"`+id+`"}`), &out); err != nil || !strings.Contains(out.String(), `"additionalContext"`) || !strings.Contains(out.String(), "what goes changed since the user's yes") || !strings.Contains(out.String(), "notes.txt") || !strings.Contains(out.String(), "call the handoff tool again with to "+f.machine().Name()+" and digest ") || strings.Contains(out.String(), `"decision"`) {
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
	f.write(filepath.Join(server, ".magi", "watchers"), here, `{"secrets":[".env"]}`)
	proc := f.runningSession(server, f.remote, id, "busy")
	f.parent = proc.pid
	defer os.Remove(filepath.Join(server, ".claude", "sessions", strconv.Itoa(proc.pid)+".json"))
	out, err := f.handoff(here, "", "")
	if err != nil || !strings.HasPrefix(out, "Not armed") {
		f.t.Fatalf("arm without a yes: %v\n%s", err, out)
	}
	yes := digestIn(f.t, out)
	if out, err = f.handoff(here, "", yes); err != nil || !strings.HasPrefix(out, "Asked "+here) {
		f.t.Fatalf("arm with a yes: %v\n%s", err, out)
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
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
	f.armedBack(id)
	f.write(f.remote, "notes.txt", "written in the turn")
	var out strings.Builder
	if err := stopHook(strings.NewReader(`{"session_id":"`+id+`"}`), &out); err != nil || !strings.Contains(out.String(), `"decision":"block"`) || !strings.Contains(out.String(), "what goes changed since the user's yes") || !strings.Contains(out.String(), "notes.txt") || !strings.Contains(out.String(), "call the handoff tool again with to "+f.machine().Name()+" and digest ") {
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
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	there := f.sessionToTakeBack("#!/bin/sh\n"+fakeAgents+"exec sleep 60\n", id)
	res, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard}))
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
	id := "0f0f0f0f-1111-2222-3333-999999999989"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
	f.write(filepath.Join(f.home, "server"), ".claude.json", `{"projects":{"`+f.remote+`":{"hasTrustDialogAccepted":true}}}`)
	f.write(f.home, ".claude.json", `{}`)
	if _, err := pullHere(agreed(t, pullHere, Move{HostName: "server", Session: harness.Found{ID: id}, Out: io.Discard})); err != nil {
		t.Fatal(err)
	}
	if trusted, err := claude.H.Trusted(f.machine(), f.local); err != nil || !trusted {
		t.Errorf("trusted here = %v, %v", trusted, err)
	}
	if !waitForFile(t, filepath.Join(f.local, "setup.txt"), 10*time.Second) {
		t.Error("the project's setup didn't run here")
	}
}

func TestACodexThreadAsksToBeTakenBackInsteadOfAnEarlierHandoff(t *testing.T) {
	f := newFixture(t)
	server, here := f.serverHome(), f.machine().Name()
	f.codexHost()
	f.clone(f.remote)
	t.Setenv("HOME", server)
	f.write(filepath.Join(server, ".magi", "watchers"), here, `{"secrets":[".env"]}`)
	id := "01a24d85-2721-7c92-886e-359cffbaaa58"
	f.codexThread(server, id, f.remote, true)
	f.write(filepath.Join(server, ".magi", "wanted"), id+".refused", `{"to":"`+here+`","pid":0,"harness":"codex"}`)
	f.write(filepath.Join(server, ".magi", "armed"), id+".json", `{"host":"elsewhere","nonce":"earlier"}`)
	if out := f.codexHandsOff(id, here, ""); !strings.HasPrefix(out, "Asked "+here) {
		t.Fatalf("handoff back:\n%s", out)
	}
	wanted := filepath.Join(server, ".magi", "wanted")
	if got := f.read(wanted, id+".json"); !strings.Contains(got, `"harness":"codex"`) {
		t.Errorf("the request reads %s", got)
	}
	if f.read(wanted, id+".refused") != "<missing>" || f.read(filepath.Join(server, ".magi", "armed"), id+".json") != "<missing>" {
		t.Error("asking to be taken back left the earlier refusal or the handoff armed elsewhere, so two moves could run")
	}
}

func TestTakingBackACodexThreadIsDroppedWhenItsTurnIsInterruptedOrAnotherStarts(t *testing.T) {
	nextTurnEnded := `{"timestamp":"2026-12-06T22:42:40.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t2"}}` + "\n"
	for _, c := range []struct {
		name, then string
		quit       bool
		want       string
	}{
		{name: "another turn", then: codexTurnComplete + codexNextTurn, want: "a new turn started before magi could move it"},
		{name: "another turn that already ended", then: codexTurnComplete + codexNextTurn + nextTurnEnded, want: "a new turn started before magi could move it"},
		{name: "interrupted", then: codexTurnAborted, want: "its turn was interrupted before magi could move it"},
		{name: "quit mid-turn", quit: true, want: "its turn was interrupted before magi could move it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, id, server, rollout := askedToTakeACodexThreadBack(t)
			f.codexAppends(rollout, c.then)
			if c.quit {
				f.codexQuits(server, id)
			}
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

func TestTakingBackACodexThreadThatRunsInItsOwnProcessQuitsItThereOrTriesAgainOnlyWhenThatCouldHelp(t *testing.T) {
	for _, c := range []struct {
		name, front, want string
		settled, moved    bool
	}{
		{name: "in front of its Rex pane", want: "Brought session", settled: true, moved: true},
		{name: "its Rex pane is gone", front: "-", want: "isn't the program in front of a Rex pane", settled: true},
		{name: "Rex can't be reached", front: "unreachable", want: "magi couldn't reach the Rex pane"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			server, here := f.serverHome(), f.machine().Name()
			f.codexHost()
			f.clone(f.remote)
			t.Setenv("HOME", server)
			f.write(filepath.Join(server, ".magi", "watchers"), here, `{"secrets":[".env"]}`)
			id := "01a24d85-2721-7c92-886e-359cffbaaa6a"
			rollout := f.codexThread(server, id, f.remote, false)
			f.codexInItsOwnProcess(server, id, "block:01e1", false)
			switch c.front {
			case "-":
				os.Remove(filepath.Join(f.rexState("foreground"), "block:01e1"))
			case "unreachable":
				f.write(f.rexState(), "unreachable", "")
			}
			if out := f.codexHandsOff(id, here, ""); !strings.HasPrefix(out, "Asked "+here) {
				t.Fatalf("handoff back:\n%s", out)
			}
			f.codexAppends(rollout, codexTurnComplete)
			t.Setenv("HOME", f.home)
			var logged strings.Builder
			take("server", f.remoteHost(), id, log.New(&logged, "", 0))
			if got := logged.String(); !strings.Contains(got, c.want) {
				t.Errorf("taking the thread back logged:\n%s", got)
			}
			if settled := f.read(filepath.Join(server, ".magi", "wanted"), id+".json") == "<missing>"; settled != c.settled {
				t.Errorf("request settled = %v, want %v, so the watcher would try again a minute later only if that could help\n%s", settled, c.settled, logged.String())
			}
			if keys, want := f.read(f.rexState("keys"), "block:01e1"), map[bool]string{true: "ctrl+c\n", false: "<missing>"}[c.moved]; keys != want {
				t.Errorf("keys pressed in the Codex's Rex pane: %q, want %q", keys, want)
			}
			if c.moved && !waitForFile(t, filepath.Join(f.home, ".codex", "fake-daemons", id), 10*time.Second) {
				t.Errorf("the thread wasn't resumed here; Rex windows %q", f.rexWindows())
			}
		})
	}
}

func TestTakingBackACodexThreadDependsOnTheRequestOnlyUntilTheStop(t *testing.T) {
	for _, c := range []struct {
		name, at, want string
		calls, restart bool
	}{
		{name: "withdrawn while the turn runs", at: "back: stop", want: "the request to take session ffbaaa5b back was withdrawn on server"},
		{name: "given way to a restart while the turn runs", at: "back: stop", want: "magi's watcher restarted", restart: true},
		{name: "removed by the watcher once the thread stopped", at: "back: recheck", want: "Brought session ffbaaa5b back from server", calls: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, id, server, rollout := askedToTakeACodexThreadBack(t)
			t.Setenv("HOME", f.home)
			if c.calls {
				f.codexAppends(rollout, codexTurnComplete)
			}
			var logged strings.Builder
			wanted := filepath.Join(server, ".magi", "wanted", id+".json")
			remove := &onSaying{said: c.at, then: func() {
				if c.restart {
					t.Cleanup(func() { reopenTaking(t) })
					taking.close()
				} else {
					os.Remove(wanted)
				}
				if !c.calls {
					f.codexAppends(rollout, codexTurnComplete)
				}
			}}
			take("server", f.remoteHost(), id, log.New(io.MultiWriter(&logged, remove), "", 0))
			if got := logged.String(); !strings.Contains(got, c.want) {
				t.Errorf("taking the thread back logged:\n%s", got)
			}
			if calls := f.codexCalls(server); (calls != "") != c.calls || strings.Contains(calls, "unarchive") {
				t.Errorf("magi's calls to Codex on the server:\n%s", calls)
			}
			if _, err := os.Stat(wanted); c.restart && err != nil {
				t.Errorf("the request to take the thread back is gone after the watcher gave way to a restart: %v", err)
			}
			here := strings.Replace(rollout, server, f.home, 1)
			if got := f.read(filepath.Dir(here), filepath.Base(here)); c.calls && !strings.Contains(got, "dev server on :3000") {
				t.Errorf("the thread came back without the note its last turn left:\n%s", got)
			}
		})
	}
}

func askedToTakeACodexThreadBack(t *testing.T) (f *fixture, id, server, rollout string) {
	t.Helper()
	f = newFixture(t)
	server, here := f.serverHome(), f.machine().Name()
	f.codexHost()
	f.clone(f.remote)
	t.Setenv("HOME", server)
	f.write(filepath.Join(server, ".magi", "watchers"), here, `{"secrets":[".env"]}`)
	id = "01a24d85-2721-7c92-886e-359cffbaaa5b"
	rollout = f.codexThread(server, id, f.remote, true)
	if out := f.codexHandsOff(id, here, "dev server on :3000"); !strings.HasPrefix(out, "Asked "+here) {
		t.Fatalf("handoff back:\n%s", out)
	}
	return f, id, server, rollout
}

func TestSettlingARequestToBeTakenBackLeavesANewerOneAlone(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.home, ".magi", "wanted")
	id := "01a24d85-2721-7c92-886e-359cffbaaa5a"
	if err := writeWanted(id, wanted{To: "laptop", Harness: "codex", Since: 1765061010000}); err != nil {
		t.Fatal(err)
	}
	if err := settleRequest(f.machine(), id, 1765061000000, false); err != nil {
		t.Fatal(err)
	}
	if f.read(dir, id+".json") == "<missing>" {
		t.Fatal("settling a request for an earlier turn removed the newer one")
	}
	if err := settleRequest(f.machine(), id, 1765061010000, true); err != nil {
		t.Fatal(err)
	}
	if f.read(dir, id+".json") != "<missing>" || f.read(dir, id+".refused") == "<missing>" {
		t.Error("the request wasn't set aside as refused")
	}
}
