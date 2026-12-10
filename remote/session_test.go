package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

func TestWaitForRemoteControlWaitsForTheNewSessionsBridge(t *testing.T) {
	f := newFixture(t)
	launched := time.Now()
	waitBriefly := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_, err := claude.H.WaitStarted(f.remoteHost().With(ctx), "s1", launched)
		return err
	}
	if err := waitBriefly(); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("with no session files: err = %v, want a timeout rather than a script failure", err)
	}
	f.register(f.home, sleeping(t), `"entrypoint":"cli","sessionId":"s1","startedAt":1000,"bridgeSessionId":"old"`)
	fresh := sleeping(t)
	started := strconv.FormatInt(launched.UnixMilli(), 10)
	f.register(f.home, fresh, `"entrypoint":"cli","sessionId":"s1","startedAt":`+started)
	if err := waitBriefly(); err == nil {
		t.Fatal("an earlier run's bridge, or a new session without one, counted as up")
	}

	f.register(f.home, fresh, `"entrypoint":"cli","sessionId":"s1","startedAt":`+started+`,"bridgeSessionId":"cse_1"`)
	if _, err := claude.H.WaitStarted(f.remoteHost(), "s1", launched); err != nil {
		t.Fatalf("the new session's bridge wasn't seen: %v", err)
	}
}

func TestTrustCarriesOverToTheOtherMachineAndKeepsEverythingElse(t *testing.T) {
	f := newFixture(t)
	f.write(f.home, ".claude.json", `{"numStartups":7,"projects":{"`+f.home+`/Projects":{"hasTrustDialogAccepted":true,"allowedTools":["Bash"]}}}`)
	r := f.remoteHost()
	local := f.remoteHost()
	if err := carryTrust(claude.H, local, r, filepath.Join(f.home, "Projects", "api"), f.remote); err != nil {
		t.Fatal(err)
	}
	if trusted, err := claude.H.Trusted(r, f.remote); err != nil || !trusted {
		t.Fatalf("trusted = %v, err = %v", trusted, err)
	}
	data, _ := os.ReadFile(filepath.Join(f.home, ".claude.json"))
	for _, kept := range []string{`"numStartups": 7`, `"allowedTools"`} {
		if !strings.Contains(string(data), kept) {
			t.Errorf("lost %s: %s", kept, data)
		}
	}
	if info, err := os.Stat(filepath.Join(f.home, ".claude.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode().Perm(), err)
	}
	untrusted := filepath.Join(f.home, "elsewhere")
	if err := carryTrust(claude.H, local, r, untrusted, filepath.Join(f.home, "copy")); err != nil {
		t.Fatal(err)
	}
	if trusted, _ := claude.H.Trusted(r, filepath.Join(f.home, "copy")); trusted {
		t.Error("a folder not trusted here was trusted there")
	}
}

func TestStopSessionStopsOnlyClaudeAndNotAnotherProgramNamingTheSession(t *testing.T) {
	f := newFixture(t)
	f.tool("ps", "#!/bin/sh\nPATH=${PATH#*:} ps \"$@\" | sed 's/^/   /'\n")
	sessionID := "11111111-2222-3333-4444-555555555555"
	other := running(t, "tail", "--resume", sessionID).exited
	session := running(t, "claude", "--resume", sessionID).exited
	if err := claude.H.StopAll(f.remoteHost(), sessionID); err != nil {
		t.Fatalf("stopSession failed: %v", err)
	}
	select {
	case <-session:
	case <-time.After(5 * time.Second):
		t.Fatal("the session process was not stopped")
	}
	select {
	case <-other:
		t.Fatal("another program naming the session was killed too")
	case <-time.After(300 * time.Millisecond):
	}
	if running, err := claude.H.RunningThere(f.remoteHost(), sessionID); err != nil || running {
		t.Errorf("runningThere = %v, %v with only the other program left", running, err)
	}
}

func TestStatusListsHandoffsAndParkedCheckouts(t *testing.T) {
	f := newFixture(t)
	if err := appendLog(logEntry{Time: time.Now(), Kind: "push", Session: "33333333-0000-0000-0000-000000000000", From: f.machine().Name(), To: "server", FromDir: f.local, ToDir: "/e"}); err != nil {
		t.Fatal(err)
	}
	ws := f.workspace(f.local)
	if err := park(f.machine(), ws.Root, ws); err != nil {
		t.Fatal(err)
	}
	wanted := filepath.Join(f.home, ".magi", "wanted")
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa54", f.local, true)
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa58", f.local, false)
	f.write(wanted, "01a24d85-2721-7c92-886e-359cffbaaa54.refused", `{"to":"laptop","pid":0,"harness":"codex"}`)
	f.write(wanted, "01a24d85-2721-7c92-886e-359cffbaaa58.refused", `{"to":"laptop","pid":0,"harness":"codex"}`)
	f.write(wanted, "01a24d85-2721-7c92-886e-359cffbaaa57.refused", `{"to":"laptop","pid":0,"harness":"codex"}`)
	text, failed := f.call("status", nil)
	if failed || !strings.Contains(text, "33333333") || !strings.Contains(text, ":"+f.local+" → server:/e") || !strings.Contains(text, "call unpark with its folder:\n  "+f.local+"\n") || !strings.Contains(text, "Not taken back, since what goes needs the user's yes:\n  ffbaaa54  by laptop. In that session, call the handoff tool again with to laptop") || strings.Contains(text, "ffbaaa57") || strings.Contains(text, "ffbaaa58") {
		t.Fatalf("status:\n%s", text)
	}
	if text, failed := f.call("unpark", map[string]any{"dir": f.local}); failed || !strings.Contains(text, "no longer parked") {
		t.Fatalf("unpark: %s", text)
	}
	if f.read(wanted, "01a24d85-2721-7c92-886e-359cffbaaa57.refused") != "<missing>" || f.read(wanted, "01a24d85-2721-7c92-886e-359cffbaaa58.refused") != "<missing>" {
		t.Error("status kept a refused hand-back of a session that isn't here or isn't running any more")
	}
	if text, _ := f.call("status", nil); strings.Contains(text, "call unpark") {
		t.Errorf("after unpark:\n%s", text)
	}
}

func TestSessionStateComesFromClaudeAgentsAndTheLinkFromTheRegistry(t *testing.T) {
	f := newFixture(t)
	pid := sleeping(t)
	f.register(f.home, pid, `"entrypoint":"cli","sessionId":"0a0a0a0a-1111-2222-3333-444444444444","cwd":"/old","status":"idle","bridgeSessionId":"cse_1","procStart":"Wed Nov 18 18:37:12 2026"`)
	f.tool("claude", `#!/bin/sh
[ "$1 $2" = "agents --json" ] || exit 1
cat <<'EOF'
[
  {
    "pid": `+fmt.Sprint(pid)+`,
    "cwd": "/srv/api",
    "startedAt": 1795027035220,
    "sessionId": "0a0a0a0a-1111-2222-3333-444444444444",
    "name": "fix login",
    "status": "busy"
  },
  {
    "pid": 1,
    "cwd": "/srv/web",
    "startedAt": 1795027035221,
    "sessionId": "0b0b0b0b-1111-2222-3333-444444444444",
    "name": "deploy",
    "status": "waiting",
    "waitingFor": "permission"
  }
]
EOF
`)
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa49", "/srv/shop", true)
	all, err := everySession(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	text := describeSessions(all)
	for _, want := range []string{
		"  0a0a0a0a  fix login  busy  /srv/api  https://claude.ai/code/cse_1\n",
		"  ffbaaa49  shop  busy  /srv/shop  Codex\n",
		"  0b0b0b0b  deploy  waiting (permission)  /srv/web  can't move: it isn't a terminal claude session\n",
		"Waiting on you: deploy (0b0b0b0b) on " + f.machine().Name() + " (permission).\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("sessions lack %q:\n%s", want, text)
		}
	}
	out, err := sh.Run(f.machine(), platformScript, "claude")
	if err != nil {
		t.Fatal(err)
	}
	if m := parsePlatform("here", string(out)); !m.measured() || m.MemoryTotal <= 0 || m.Working != 1 {
		t.Errorf("this machine's own probe = %+v from %q, want its load and memory and the one session claude agents calls busy", m, out)
	}
}

func TestFindSessionPrefersTheNewestRecordAndRejectsBadIDs(t *testing.T) {
	f := newFixture(t)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	f.write(f.home, ".claude/projects/-x/"+id+".jsonl", `{"cwd":"/old"}`+"\n")
	older, newer := sleeping(t), sleeping(t)
	f.register(f.home, older, `"entrypoint":"cli","sessionId":"`+id+`","cwd":"/stale","startedAt":100`)
	f.register(f.home, newer, `"entrypoint":"cli","sessionId":"`+id+`","cwd":"/live","startedAt":200`)
	s, err := findSession(f.remoteHost(), id)
	if err != nil {
		t.Fatal(err)
	}
	if s.Live == nil || s.Live.PID != newer || s.Cwd != "/live" {
		t.Errorf("session = %+v, want the newest record", s)
	}
	if _, err := findSession(f.remoteHost(), "*"); err == nil || !strings.Contains(err.Error(), "is not a session id") {
		t.Errorf("err = %v, want an invalid id refusal", err)
	}
}

func TestStopAtTurnEndWaitsForTheTurnAndOnlyStopsClaude(t *testing.T) {
	f := newFixture(t)
	id := "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	fake := startProcess(t, exec.Command("sh", "-c", "sleep 30; : claude --resume "+id))
	pid := strconv.Itoa(fake.pid)
	f.write(f.home, ".claude/sessions/"+pid+".json", `{"entrypoint":"cli","pid":`+pid+`,"sessionId":"`+id+`","status":"busy"}`)
	idle := `{"entrypoint":"cli","pid":` + pid + `,"sessionId":"` + id + `","status":"idle"}`
	waiting, stopped := make(chan struct{}), make(chan error, 1)
	go func() {
		_, err := stopAtTurnEnd(claude.H, f.remoteHost(), harness.Found{ID: id, Live: &harness.Session{ID: id, PID: fake.pid}}, 0, nil, &onSaying{said: "Waiting", then: func() { close(waiting) }})
		stopped <- err
	}()
	select {
	case <-waiting:
	case err := <-stopped:
		t.Fatalf("magi stopped the session without waiting for its turn to end: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("magi never said it was waiting for the turn to end")
	}
	time.Sleep(300 * time.Millisecond)
	if !alive(fake.pid) {
		t.Fatal("magi stopped the session while its turn ran")
	}
	if err := os.WriteFile(filepath.Join(f.home, ".claude/sessions", pid+".json"), []byte(idle), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	select {
	case <-fake.exited:
	case <-time.After(5 * time.Second):
		t.Fatal("the session process wasn't stopped")
	}

	other := sleeping(t)
	if _, err := stopAtTurnEnd(claude.H, f.remoteHost(), harness.Found{ID: id, Live: &harness.Session{ID: id, PID: other}}, 0, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !alive(other) {
		t.Error("a process that isn't Claude was stopped")
	}
}

func TestArmAsksAMachineThatWatchesToTakeTheSessionBack(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555556"
	f.config("[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	heartbeat := filepath.Join(f.home, ".magi", "watchers", "Felipes-MacBook-Pro")
	f.write(filepath.Dir(heartbeat), filepath.Base(heartbeat), `{"secrets":[".env"],"exclude":["node_modules"]}`)
	proc, _ := f.localSession(id, "busy")
	f.parent = proc.pid
	t.Setenv("CLAUDE_PID", strconv.Itoa(proc.pid))
	if _, err := f.handoff("mac", "dev server on :3000", ""); err != nil {
		t.Fatal(err)
	}
	path, _ := store.SessionPath("wanted", id, ".json")
	var w wanted
	if err := json.Unmarshal([]byte(f.read(filepath.Dir(path), filepath.Base(path))), &w); err != nil || w.To != "Felipes-MacBook-Pro" || w.PID != proc.pid || w.Note != "dev server on :3000" {
		t.Errorf("wanted = %+v, %v", w, err)
	}
	var out strings.Builder
	if err := stopHook(strings.NewReader(`{"session_id":"`+id+`","background_tasks":[{"type":"shell","command":"npm run dev"}]}`), &out); err != nil || !strings.Contains(out.String(), "Waiting for Felipes-MacBook-Pro") {
		t.Fatalf("stop hook: %q, %v", out.String(), err)
	}
	if err := json.Unmarshal([]byte(f.read(filepath.Dir(path), filepath.Base(path))), &w); err != nil || !strings.Contains(w.Note, "npm run dev") {
		t.Errorf("after the turn the request is %+v, %v; want it kept with what was still running", w, err)
	}
	if _, err := f.handoff("laptop", "", ""); err == nil || !strings.Contains(err.Error(), "Felipes-MacBook-Pro") {
		t.Errorf("arm to a name no watcher matches gave %v; want it to name the machines that watch", err)
	}
	old := time.Now().Add(-time.Minute)
	if err := os.Chtimes(heartbeat, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.handoff("mac", "", ""); err == nil || !strings.Contains(err.Error(), "set up magi with this machine") {
		t.Errorf("arm with only a stale watcher gave %v", err)
	}
}

func TestArmWaitsForTheUsersYesWhenSecretFilesGo(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555557"
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	f.write(filepath.Join(f.home, ".magi", "watchers"), "Felipes-MacBook-Pro", `{"secrets":["credentials.json"]}`)
	f.write(f.local, ".env", "K=1")
	f.write(f.local, ".gitignore", ".env*\nnode_modules/\ncredentials.json\n")
	f.write(f.local, "credentials.json", "{}")
	proc, _ := f.localSession(id, "busy")
	f.parent = proc.pid
	for _, c := range []struct{ to, kind, block, secrets, done string }{
		{"server", "armed", "What goes to server:", "secret files, by name only: .env\n", "Armed: "},
		{"mac", "wanted", "What goes to Felipes-MacBook-Pro:", "secret files, by name only: credentials.json\n", "Asked Felipes-MacBook-Pro"},
	} {
		path, _ := store.SessionPath(c.kind, id, ".json")
		out, err := f.handoff(c.to, "", "")
		if err != nil || !strings.HasPrefix(out, "Not armed: this copy needs the user's yes first") || !strings.Contains(out, "call the handoff tool again with to "+c.to+" and digest ") || !strings.Contains(out, c.block) || !strings.Contains(out, c.secrets) {
			t.Errorf("arm %s without a yes: %v\n%s", c.to, err, out)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("arm %s without a yes left %s", c.to, path)
		}
		yes := digestIn(t, out)
		f.write(f.local, "notes-"+c.to+".txt", "new since the yes")
		out, err = f.handoff(c.to, "", yes)
		if err != nil || !strings.HasPrefix(out, "Not armed: what goes changed since the user's yes") || !strings.Contains(out, "notes-"+c.to+".txt") {
			t.Errorf("arm %s with a yes to an older list: %v\n%s", c.to, err, out)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("arm %s with a yes to an older list left %s", c.to, path)
		}
		yes = digestIn(t, out)
		if out, err = f.handoff(c.to, "", yes); err != nil || !strings.HasPrefix(out, c.done) {
			t.Errorf("arm %s with a yes: %v\n%s", c.to, err, out)
		}
		var record struct{ Digest string }
		if err := store.ReadJSON(path, &record); err != nil || record.Digest != yes {
			t.Errorf("arm %s with a yes recorded %+v, %v", c.to, record, err)
		}
	}
}

func TestArmLeavesASessionThatIsntATerminalSessionWhereItIs(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555558"
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	f.parent = os.Getpid()
	f.localSession(id, "idle")
	f.register(f.home, os.Getpid(), `"sessionId":"`+id+`","cwd":"`+f.local+`","status":"idle","entrypoint":"sdk-cli"`)
	if _, err := f.handoff("server", "", ""); err == nil || !strings.Contains(err.Error(), "this session can't move: it isn't a terminal claude session") {
		t.Errorf("arm gave %v", err)
	}
}

func TestTheHandoffToolNeedsAConfiguredHostAndTheCallingSession(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-555555555555"
	f.config("local_roots = [\"~/laptop\"]\n[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	f.parent = sleeping(t)
	if _, err := f.handoff("server", "", ""); err == nil || !strings.Contains(err.Error(), "only a session can hand itself off") {
		t.Errorf("a call from no session gave %v", err)
	}
	unread := "0f0f0f0f-1111-2222-3333-555555555556"
	f.parent = f.runningSession(f.home, f.local, unread, "busy").pid
	if _, err := f.handoff("server", "", ""); err == nil || !strings.Contains(err.Error(), "couldn't be read, so nothing was armed") {
		t.Errorf("a handoff whose copy can't be read gave %v", err)
	}
	if path, _ := store.SessionPath("armed", unread, ".json"); f.read(filepath.Dir(path), filepath.Base(path)) != "<missing>" {
		t.Error("a session whose copy couldn't be read was armed")
	}
	proc, _ := f.localSession(id, "busy")
	f.parent = proc.pid
	if _, err := f.handoff("nowhere", "", ""); err == nil || !strings.Contains(err.Error(), "server") {
		t.Errorf("a handoff to an unknown host gave %v", err)
	}
	wanted := filepath.Join(f.home, ".magi", "wanted")
	f.write(wanted, id+".json", `{"to":"laptop"}`)
	f.write(wanted, id+".refused", `{"to":"laptop"}`)
	out, err := f.handoff("server", "dev server on :3000", "")
	if err != nil || !strings.Contains(out, "What goes to server:\n  branch main") {
		t.Fatalf("handoff: %q, %v", out, err)
	}
	if f.read(wanted, id+".json") != "<missing>" || f.read(wanted, id+".refused") != "<missing>" {
		t.Error("handing off to a host left the request to be taken back, so two moves could run")
	}
	path, _ := store.SessionPath("armed", id, ".json")
	var a armed
	if err := json.Unmarshal([]byte(f.read(filepath.Dir(path), filepath.Base(path))), &a); err != nil || a.Host != "server" || a.PID != proc.pid || a.Note != "dev server on :3000" {
		t.Errorf("armed = %+v, %v", a, err)
	}
}

func TestTheStopHookOnlyMovesASessionArmedFromItsOwnProcess(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-666666666666"
	input := `{"session_id":"` + id + `","transcript_path":"/nowhere.jsonl","cwd":"/nowhere"}`
	var out strings.Builder
	if err := stopHook(strings.NewReader(input), &out); err != nil || out.Len() != 0 {
		t.Fatalf("an unarmed session: output %q, err %v", out.String(), err)
	}
	path, _ := store.SessionPath("armed", id, ".json")
	f.write(filepath.Dir(path), filepath.Base(path), `{"host":"server","pid":1}`)
	t.Setenv("CLAUDE_PID", "2")
	if err := stopHook(strings.NewReader(input), &out); err != nil || out.Len() != 0 {
		t.Fatalf("a session armed by another process: output %q, err %v", out.String(), err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the armed file outlived the turn it was meant for")
	}
}

func TestTheStopHookHandsOffOnlyWhatTheUserSaidYesTo(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-666666666667"
	proc, hook := f.armedToMove(id)
	f.parent = proc.pid
	f.write(f.local, "notes.txt", "untracked")
	said, err := f.handoff("server", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.handoff("server", "", digestIn(t, said)); err != nil {
		t.Fatal(err)
	}
	f.write(f.local, "more.txt", "written after the yes")
	var out strings.Builder
	if err := stopHook(strings.NewReader(hook), &out); err != nil || !strings.Contains(out.String(), `"decision":"block"`) || !strings.Contains(out.String(), "what goes changed since the user's yes") || !strings.Contains(out.String(), "more.txt") || !strings.Contains(out.String(), "call the handoff tool again with to server and digest ") {
		t.Fatalf("stop hook: %q, %v", out.String(), err)
	}
	select {
	case <-proc.exited:
		t.Error("the session was stopped")
	case <-time.After(300 * time.Millisecond):
	}
	if f.read(f.remote, "notes.txt") != "<missing>" {
		t.Error("the copy went across")
	}
	if _, err := f.handoff("server", "", digestIn(t, out.String())); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := stopHook(strings.NewReader(hook), &out); err != nil || !strings.Contains(out.String(), "This copy is closing") {
		t.Fatalf("stop hook after the new yes: %q, %v", out.String(), err)
	}
	select {
	case <-proc.exited:
	case <-time.After(10 * time.Second):
		t.Error("the session here kept running after it was handed off")
	}
}

func TestHandoffPromptCarriesTheNoteWhatWasStillRunningAndSubagentTranscripts(t *testing.T) {
	var input hookInput
	stop := `{"session_id":"s","background_tasks":[
		{"id":"b1","type":"shell","status":"running","description":"Start the dev server","command":"pnpm dev"},
		{"id":"a1","type":"subagent","status":"running","description":"Migrate the billing tests","agent_type":"general-purpose"}]}`
	if err := json.Unmarshal([]byte(stop), &input); err != nil {
		t.Fatal(err)
	}
	note := stillRunning("the subagent had done a.ts and b.ts", input.BackgroundTasks)
	p := handoffPrompt(Prompt{From: "laptop", To: "server", OldDir: "/a", NewDir: "/b", Git: true, Note: note, Sidecar: "/h/.claude/projects/-b/s1"})
	for _, want := range []string{
		"the subagent had done a.ts and b.ts; still running when the turn ended: Start the dev server (shell pnpm dev); Migrate the billing tests (subagent)",
		"/h/.claude/projects/-b/s1/subagents",
		"staged and unstaged",
		"confirming you're on server",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt is missing %q:\n%s", want, p)
		}
	}
	if got := stillRunning("", input.BackgroundTasks[:1]); got != "still running when the turn ended: Start the dev server (shell pnpm dev)" {
		t.Errorf("with no note of Claude's the note is %q", got)
	}
	if got := stillRunning("", nil); got != "" {
		t.Errorf("with nothing running the note is %q", got)
	}
}

func TestNothingWaitingSaysWhichMachinesWentUnchecked(t *testing.T) {
	server := machineSessions{Name: "server", Sessions: []harness.Session{{ID: "0a0a0a0a-1111-2222-3333-444444444444", Name: "fix login", Status: "idle", Cwd: "/srv/api"}}, Unread: map[string]error{"codex": errors.New("timed out")}}
	text := describeSessions([]machineSessions{{Name: "laptop"}, {Name: "nas", Err: errors.New("timed out")}, server})
	if want := "Nothing that magi could check is waiting on you. Not checked: nas, server.\n"; !strings.HasPrefix(text, want) {
		t.Fatalf("sessions start %q, want %q", text, want)
	}
	if want := "server: Codex sessions couldn't be read: timed out\nserver:\n  0a0a0a0a  fix login  idle  /srv/api\n"; !strings.Contains(text, want) {
		t.Errorf("sessions lack the ones that were read:\n%s", text)
	}
}

func TestCodexThreadsStartedTogetherShowAndMatchApart(t *testing.T) {
	box := machineSessions{Name: "box", Sessions: []harness.Session{
		{Harness: "codex", ID: "019af2c4-1111-7aaa-8bbb-0000000000a1", Name: "cart", Status: "idle", Cwd: "/srv/shop"},
		{Harness: "codex", ID: "019af2c4-2222-7ccc-8ddd-0000000000b2", Name: "tax", Status: "idle", Cwd: "/srv/shop"},
	}}
	text := describeSessions([]machineSessions{box})
	for _, want := range []string{"  000000a1  cart  idle", "  000000b2  tax  idle"} {
		if !strings.Contains(text, want) {
			t.Errorf("sessions lack %q:\n%s", want, text)
		}
	}
	if _, s, err := findAnySession([]machineSessions{box}, "000000b2"); err != nil || s.Name != "tax" {
		t.Errorf("the short id shown found %+v, %v", s, err)
	}
}

func TestASessionThatEndsHasEndedEvenWhenAnotherAgentCantBeRead(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-dddddddddddd"
	proc, _ := f.localSession(id, "busy")
	f.codexThread(f.home, "01a24d85-2721-7c92-886e-359cffbaaa49", `/srv/bad\u12`, true)
	done := make(chan string, 1)
	go func() {
		text, err := waitSession("0f0f0f0f", 50*time.Millisecond)
		done <- text + fmt.Sprint(err)
	}()
	time.Sleep(time.Second)
	if err := syscall.Kill(proc.pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	<-proc.exited
	select {
	case got := <-done:
		if want := "api (0f0f0f0f) on " + f.machine().Name() + " ended.<nil>"; got != want {
			t.Errorf("wait = %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the wait didn't return once the session ended")
	}
}

func TestWaitingOnASessionReturnsOnceItIsntBusy(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-dddddddddddd"
	proc, _ := f.localSession(id, "busy")
	done := make(chan string, 1)
	go func() {
		text, err := waitSession("0f0f0f0f", 50*time.Millisecond)
		done <- text + fmt.Sprint(err)
	}()
	select {
	case got := <-done:
		t.Fatalf("the wait returned while the session was busy: %s", got)
	case <-time.After(300 * time.Millisecond):
	}
	f.register(f.home, proc.pid, `"entrypoint":"cli","sessionId":"`+id+`","cwd":"`+f.local+`","startedAt":1,"status":"idle"`)
	select {
	case got := <-done:
		if want := "api (0f0f0f0f) on " + f.machine().Name() + " is idle.<nil>"; got != want {
			t.Errorf("wait = %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the wait didn't return once the session was idle")
	}
}
