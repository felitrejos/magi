package main

import (
	"cmp"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (f *fixture) taskHost() {
	f.t.Helper()
	f.config(`local_roots = ["~/laptop"]
exclude = ["node_modules"]
[hosts.server]
claude = "~/bin/claude"
codex = "~/bin/codex"
roots = ["~/developer"]
secrets = [".env", "secret.txt"]
`)
}

func (f *fixture) task(spec TaskSpec) *started {
	f.t.Helper()
	spec.Host, spec.Dir = "server", cmp.Or(spec.Dir, f.local)
	if spec.From == nil {
		spec.From = claude.H
	}
	s, err := startTask(context.Background(), spec)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) waitForTask(id string) *taskReport {
	f.t.Helper()
	var r *taskReport
	if !eventually(20*time.Second, func() bool {
		var err error
		if r, err = taskStatus(id); err != nil {
			f.t.Fatal(err)
		}
		return r.State.State != "running"
	}) {
		f.t.Fatalf("task %s still running: %s", id, describeReport(r))
	}
	return r
}

func (f *fixture) finishedTask(spec TaskSpec) (*started, *taskReport) {
	f.t.Helper()
	s := f.task(spec)
	f.waitForTask(s.Task.ID)
	r, err := collectTask(s.Task.ID, false)
	if err != nil {
		f.t.Fatal(err)
	}
	return s, r
}

const claudeSession = "0b7c1a9e-1f2d-4e5a-9c3b-8d7e6f5a4b3c"

func fakeDelegate(does string) string {
	return "#!/bin/sh\ncat >/dev/null\n" + does + `echo '{"type":"result","subtype":"success","result":"ok","session_id":"` + claudeSession + `"}'` + "\n"
}

func (f *fixture) untouched(before string) {
	f.t.Helper()
	if after := f.git(f.local, "status", "--porcelain"); after != before {
		f.t.Errorf("the local checkout changed:\n%s\nwas:\n%s", after, before)
	}
	f.serverUntouched()
}

func (f *fixture) serverUntouched() {
	f.t.Helper()
	if ref := f.git(f.local, "for-each-ref", "refs/worktree", "refs/magi"); ref != "" {
		f.t.Errorf("the local checkout got refs: %s", ref)
	}
	if status := f.git(f.remote, "status", "--porcelain"); status != "" {
		f.t.Errorf("the server's own checkout changed:\n%s", status)
	}
	if ref := f.git(f.remote, "for-each-ref", "refs/magi", "refs/worktree", "refs/heads/magi"); ref != "" {
		f.t.Errorf("the server's own checkout got refs: %s", ref)
	}
}

func TestARunElsewhereTaskRunsOnACopyOfTheWorkingTreeAndReturnsItsOutput(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.messUp(f.local)
	before := f.git(f.local, "status", "--porcelain")
	f.rexStart("acme", "shell", "sleep", "60")

	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	task := f.task(TaskSpec{Kind: kindRun, Command: `cat edited.txt; echo; cat .env; echo; ` + sh.Quote(git) + ` status --porcelain; ls node_modules 2>&1; exit 3`}).Task
	if !strings.HasPrefix(task.Checkout, f.home+"/.magi/tasks/"+task.ID+"/") {
		t.Errorf("checkout at %s", task.Checkout)
	}
	if windows, active := f.rexWindows(), f.rexSession(task.Tab.Session).Active; !strings.Contains(windows, "acme api · run "+task.ID) || active == task.Tab.Window {
		t.Errorf("Rex windows = %q with %s active, want an inactive task tab in the project's session", windows, active)
	}

	if r := f.waitForTask(task.ID); r.State.State != "done" || r.State.Exit != "exit 3" {
		t.Fatalf("status = %+v", r.State)
	}
	r, err := collectTask(task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	o := r.Task.Outcome
	if o == nil || o.Exit != "exit 3" {
		t.Fatalf("outcome = %+v", o)
	}
	for _, want := range []string{"staged then edited", "SECRET=1", "MM edited.txt", `?? "dir with space/"`, "No such file"} {
		if !strings.Contains(o.Tail, want) {
			t.Errorf("output lacks %q:\n%s", want, o.Tail)
		}
	}
	if log := f.read(filepath.Dir(o.Log), filepath.Base(o.Log)); !strings.Contains(log, "magi: running:") {
		t.Errorf("log = %q", log)
	}
	if _, err := os.Stat(task.Dir); !os.IsNotExist(err) {
		t.Errorf("the task's copy is still there: %v", err)
	}
	if windows := f.rexWindows(); strings.Contains(windows, task.ID) {
		t.Errorf("the task's tab is still open: %s", windows)
	}
	f.untouched(before)
	if again, err := collectTask(task.ID, false); err != nil || again.Task.Outcome.Exit != "exit 3" {
		t.Errorf("collecting again = %+v, %v", again, err)
	}
	if text := describeReport(r); !strings.Contains(text, "exit 3") || !strings.Contains(text, o.Log) {
		t.Errorf("report:\n%s", text)
	}
}

const fakeDelegateClaude = `#!/bin/sh
prompt=$(cat)
printf '%s\n' "$@" "MAGI_DELEGATE=$MAGI_DELEGATE" > "$HOME/claude-args"
printf '{"type":"system","subtype":"init","session_id":"` + claudeSession + `"}\n'
printf 'claude was here\n' > claude.txt
printf 'changed by claude\n' > kept.txt
rm -f committed.txt
printf '{"type":"result","subtype":"success","is_error":false,"num_turns":3,"total_cost_usd":0.12,"result":"Did: %s"}\n' "$prompt"
`

func TestADelegatedTaskAppliesItsChangesHereAndKeepsThemOnABranch(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegateClaude)
	f.messUp(f.local)
	staged := f.git(f.local, "diff", "--cached", "--name-status")
	args, err := delegateArgs(claude.H, delegateInput{AllowedTools: []string{"Bash(go test:*)"}})
	if err != nil {
		t.Fatal(err)
	}
	s, r := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "tidy up", Args: args})
	id := s.Task.ID
	o := r.Task.Outcome
	if !strings.HasPrefix(o.Message, "Did: tidy up") || !strings.Contains(o.Message, "3 turns") {
		t.Errorf("message = %q", o.Message)
	}
	if o.Branch != "magi/task-"+id {
		t.Fatalf("branch = %q (note %q)", o.Branch, o.Note)
	}
	changed := f.git(f.local, "diff", "--name-status", s.Task.Base, o.Branch)
	if changed != "A\tclaude.txt\nD\tcommitted.txt\nM\tkept.txt" {
		t.Errorf("the branch changes:\n%s", changed)
	}
	if parent := f.git(f.local, "rev-parse", o.Branch+"^"); parent != s.Task.Base {
		t.Errorf("the branch's parent is %s, want the working tree snapshot %s", parent, s.Task.Base)
	}
	if !o.Applied || o.Unapplied != "" {
		t.Fatalf("applied = %v, unapplied = %q", o.Applied, o.Unapplied)
	}
	if got := f.read(f.local, "kept.txt"); got != "changed by claude\n" {
		t.Errorf("kept.txt here = %q", got)
	}
	if got := f.read(f.local, "claude.txt"); got != "claude was here\n" {
		t.Errorf("claude.txt here = %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.local, "committed.txt")); !os.IsNotExist(err) {
		t.Errorf("committed.txt is still here: %v", err)
	}
	if got := f.read(f.local, "edited.txt"); got != "staged then edited" {
		t.Errorf("the user's own edit changed: %q", got)
	}
	if got := f.git(f.local, "diff", "--cached", "--name-status"); got != staged {
		t.Errorf("what's staged changed:\n%s\nwas:\n%s", got, staged)
	}
	f.serverUntouched()
	if _, err := exec.LookPath("jq"); err == nil {
		if view := f.read(s.Task.Dir, "view"); !strings.Contains(view, "magi: Claude finished (success)") {
			t.Errorf("the tab shows:\n%s", view)
		}
	}
	if claudeArgs := f.read(f.home, "claude-args"); !strings.Contains(claudeArgs, "--allowedTools\nBash(go test:*)") || !strings.Contains(claudeArgs, "MAGI_DELEGATE=1") {
		t.Errorf("claude didn't get the task's arguments:\n%s", claudeArgs)
	}
	if text := describeReport(r); !strings.Contains(text, "have been applied to your working tree") || !strings.Contains(text, "git diff "+shortCommit(s.Task.Base)+" "+o.Branch) {
		t.Errorf("report:\n%s", text)
	}
	if again, err := collectTask(id, false); err != nil || f.read(f.local, "kept.txt") != "changed by claude\n" || !again.Task.Outcome.Applied {
		t.Errorf("collecting again = %v", err)
	}
}

func TestADelegatedTaskAskedToKeepItsBranchLeavesTheWorkingTreeAlone(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegateClaude)
	f.messUp(f.local)
	before := f.git(f.local, "status", "--porcelain")
	_, r := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "tidy up", Keep: true})
	if o := r.Task.Outcome; o.Applied || o.Branch == "" {
		t.Fatalf("outcome = %+v", o)
	}
	f.untouched(before)
	if text := describeReport(r); !strings.Contains(text, "your working tree wasn't touched") || !strings.Contains(text, "| git apply") {
		t.Errorf("report:\n%s", text)
	}
}

func TestChangesThatClashWithEditsMadeHereSinceAreLeftOnTheBranch(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegate("sleep 1\nprintf 'theirs\\n' > kept.txt\nprintf new > added.txt\n"))
	s := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	f.write(f.local, "kept.txt", "mine\n")
	f.waitForTask(s.Task.ID)
	r, err := collectTask(s.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	o := r.Task.Outcome
	if o.Applied || !strings.Contains(o.Unapplied, "kept.txt") || o.Branch == "" {
		t.Fatalf("outcome = %+v", o)
	}
	if got := f.read(f.local, "kept.txt"); got != "mine\n" {
		t.Errorf("kept.txt here = %q", got)
	}
	if _, err := os.Stat(filepath.Join(f.local, "added.txt")); !os.IsNotExist(err) {
		t.Errorf("part of the changes was applied: %v", err)
	}
	if text := describeReport(r); !strings.Contains(text, "couldn't be applied") || !strings.Contains(text, "git apply --3way") {
		t.Errorf("report:\n%s", text)
	}
}

func TestADelegatedTaskThatChangesNothingSaysSo(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegate(""))
	_, r := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "look"})
	if r.Task.Outcome.Branch != "" || !strings.Contains(describeReport(r), "It changed no files.") {
		t.Errorf("report:\n%s", describeReport(r))
	}
}

func TestCancellingATaskStopsItAndRemovesItsCopy(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	marker := filepath.Join(f.home, "still-running")
	s := f.task(TaskSpec{Kind: kindRun, Command: "sleep 30 && touch " + sh.Quote(marker)})
	if r, err := taskStatus(s.Task.ID); err != nil || r.State.State != "running" {
		t.Fatalf("status = %+v, %v", r, err)
	}
	r, err := collectTask(s.Task.ID, false)
	if err != nil || r.Task.Outcome != nil || r.State.State != "running" {
		t.Fatalf("collecting a running task = %+v, %v", r, err)
	}
	r, err = collectTask(s.Task.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if r.Task.Outcome == nil || r.Task.Outcome.State != "cancelled" {
		t.Fatalf("outcome = %+v", r.Task.Outcome)
	}
	if _, err := os.Stat(s.Task.Dir); !os.IsNotExist(err) {
		t.Errorf("the task's copy is still there: %v", err)
	}
	if out, _ := exec.Command("pgrep", "-f", "touch "+marker).Output(); len(out) > 0 {
		t.Errorf("the command is still running: %s", out)
	}
}

func TestAPlainFolderTaskBringsTheFolderBack(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	notes := filepath.Join(f.home, "laptop", "notes")
	f.write(notes, "todo.md", "one")
	f.write(notes, "node_modules/x", "skip")
	f.tool("claude", fakeDelegate("printf two > todo.md\n"))
	_, r := f.finishedTask(TaskSpec{Kind: kindDelegate, Dir: notes, Prompt: "edit"})
	files := r.Task.Outcome.Files
	if got := f.read(files, "todo.md"); got != "two" {
		t.Errorf("todo.md back here = %q", got)
	}
	if got := f.read(notes, "todo.md"); got != "one" {
		t.Errorf("the original folder changed: %q", got)
	}
	if got := f.read(files, "node_modules/x"); got != "<missing>" {
		t.Errorf("an excluded folder was copied: %q", got)
	}
}

const threeHosts = `
[hosts.homelab]
claude = "claude"
roots = ["~/developer"]

[hosts.small]
claude = "claude"
roots = ["~/developer"]

[hosts.gpu]
claude = "claude"
codex = "codex"
roots = ["~/developer"]
`

func (f *fixture) threeHosts() {
	f.t.Helper()
	f.rexHost("homelab", "https://homelab.tail1.ts.net", "ssh://homelab")
	f.rexHost("small", "ssh://me@box/run/rex.sock")
	f.rexHost("gpu", "ssh://gpu")
	f.config(threeHosts)
}

func (f *fixture) probesEach(outputs map[string]string, others string) {
	f.t.Helper()
	saved := probeMachine
	probeMachine = func(_ context.Context, name string, _ Host) (*fleetMachine, error) {
		if out, ok := outputs[name]; ok {
			return parsePlatform(name, out), nil
		}
		return parsePlatform(name, others), nil
	}
	f.t.Cleanup(func() { probeMachine = saved })
}

const quietLinux = "Ubuntu 24.04\nx86_64\ndocker\n4\n0.10 0.10 0.10\n8000000000 6000000000\n0 2048 1794928938 normal\n0\n"

func TestTheFirstMachineInConfigOrderWithRoomIsChosen(t *testing.T) {
	f := newFixture(t)
	f.threeHosts()
	f.probesEach(map[string]string{"homelab": strings.Replace(quietLinux, "\n0\n", "\n1\n", 1)}, quietLinux)
	picks, skipped, err := chooseHosts(context.Background(), "", claude.H)
	if err != nil {
		t.Fatal(err)
	}
	if len(picks) != 3 || picks[0].Host != "homelab" || picks[1].Host != "small" || picks[2].Host != "gpu" || len(skipped) != 0 {
		t.Fatalf("picks = %+v, skipped %v", picks, skipped)
	}
	if !strings.Contains(picks[0].Why, "first machine in your list with room") {
		t.Errorf("reasons = %+v", picks)
	}
	if picks, _, err := chooseHosts(context.Background(), "gpu", claude.H); err != nil || len(picks) != 1 || picks[0].Host != "gpu" {
		t.Errorf("asking for gpu gave %+v, %v", picks, err)
	}
	if picks, skipped, err := chooseHosts(context.Background(), "", codex.H); err != nil || len(picks) != 1 || picks[0].Host != "gpu" || strings.Join(skipped, "; ") != "homelab doesn't have Codex set up; small doesn't have Codex set up" {
		t.Errorf("a Codex task gave %+v, skipped %v, %v", picks, skipped, err)
	}
	if _, _, err := chooseHosts(context.Background(), "small", codex.H); err == nil || !strings.Contains(err.Error(), "Codex isn't set up on small") {
		t.Errorf("asking for a Codex task on small: %v", err)
	}
	if _, _, err := chooseHosts(context.Background(), "nowhere", claude.H); err == nil || !strings.Contains(err.Error(), "configured hosts: gpu, homelab, small") {
		t.Errorf("asking for an unknown host: %v", err)
	}

	f.config(strings.Replace(threeHosts, "[hosts.homelab]\n", "[hosts.homelab]\nmax_agents = 1\n", 1))
	picks, skipped, _ = chooseHosts(context.Background(), "", claude.H)
	if picks[0].Host != "small" || len(skipped) != 1 || !strings.Contains(skipped[0], "homelab has no room: 1 agents are working there, its budget is 1") {
		t.Errorf("with homelab full: picks %+v, skipped %v", picks, skipped)
	}
	if picks, _, _ := chooseHosts(context.Background(), "", nil); picks[0].Host != "homelab" {
		t.Errorf("a command isn't an agent, so homelab still has room: %+v", picks)
	}

	cfg, _, _ := loadMachines()
	text := describeMachines(surveyFleet(context.Background(), cfg, true), needsInput{})
	for _, want := range []string{
		"- homelab (ssh homelab): reachable; budget: at most 1 working agents; NO ROOM now: 1 agents are working there",
		"- gpu (ssh gpu): reachable; budget: no budget; ",
		"; agents: Claude Code, Codex\n",
		"; agents: Claude Code\n",
		"1 agent sessions working",
		"Suggested: small,",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("machines lacks %q:\n%s", want, text)
		}
	}
	if strings.Index(text, "- homelab") > strings.Index(text, "- small") || strings.Index(text, "- small") > strings.Index(text, "- gpu") {
		t.Errorf("machines aren't in config order:\n%s", text)
	}
}

func TestMachinesWhoseLoadIsUnknownAreTriedInConfigOrder(t *testing.T) {
	f := newFixture(t)
	f.threeHosts()
	f.probesEach(nil, "Ubuntu 24.04\nx86_64\n\n")
	picks, _, err := chooseHosts(context.Background(), "", claude.H)
	if err != nil {
		t.Fatal(err)
	}
	if picks[0].Host != "homelab" || !strings.Contains(picks[0].Why, "its load is unknown") {
		t.Errorf("picks = %+v", picks)
	}
}

func TestBudgetsParseMemoryAndQuietHours(t *testing.T) {
	for text, want := range map[string]float64{"4G": 4 << 30, "512M": 512 << 20, "1.5GB": 1.5 * (1 << 30), "2 GiB": 2 << 30, "100": 100} {
		if got, err := parseMemory(text); err != nil || got != want {
			t.Errorf("parseMemory(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	if _, err := parseMemory("lots"); err == nil {
		t.Error("parseMemory accepted lots")
	}
	b, err := Host{MaxAgents: 2, MinFreeMemory: "4G", QuietHours: "22:00-07:00"}.budget()
	if err != nil {
		t.Fatal(err)
	}
	at := func(clock string) time.Time {
		c, _ := time.Parse("15:04", clock)
		return time.Date(2026, 11, 15, c.Hour(), c.Minute(), 0, 0, time.Local)
	}
	for clock, quiet := range map[string]bool{"21:59": false, "22:00": true, "03:00": true, "06:59": true, "07:00": false, "12:00": false} {
		if got := b.quietAt(at(clock)); got != quiet {
			t.Errorf("quiet at %s = %v", clock, got)
		}
	}
	if got := b.String(); got != "at most 2 working agents, at least 4.0 GB free memory, nothing new 22:00-07:00" {
		t.Errorf("budget = %q", got)
	}
	tight := &fleetMachine{MemoryTotal: 8 << 30, MemoryUsed: 6 << 30, Cores: 4}
	if got := b.noRoom(at("12:00"), tight, true); !strings.Contains(got, "2.0 GB of memory is free there, its budget needs 4.0 GB") {
		t.Errorf("noRoom = %q", got)
	}
	if err := (Host{SSH: "x", Claude: "c", Roots: []string{"~/d"}, QuietHours: "late"}).validate("x"); err == nil {
		t.Error("a bad quiet_hours was accepted")
	}
}

func TestTheTargetRechecksItsBudgetWhenATaskStarts(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", "#!/bin/sh\n"+fakeAgents+"cat >/dev/null\nsleep 30\n")
	f.addConfig("max_agents = 1\n")
	first := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	_, err := startTask(context.Background(), TaskSpec{Kind: kindDelegate, Host: "server", Dir: f.local, Prompt: "y"})
	var full *noRoomError
	if !errors.As(err, &full) || !strings.HasPrefix(full.Reason, "1 agents are already running there") {
		t.Fatalf("second delegate = %v", err)
	}
	f.task(TaskSpec{Kind: kindRun, Command: "true"})
	tasks, _ := listTasks()
	if len(tasks) != 2 {
		t.Errorf("%d task records, want the delegate and the command", len(tasks))
	}
	collectTask(first.Task.ID, true)
	collectTask(f.task(TaskSpec{Kind: kindDelegate, Prompt: "z"}).Task.ID, true)

	f.register(f.home, sleeping(t), `"sessionId":"0a0a0a0a-1111-2222-3333-444444444445","cwd":"/srv","status":"waiting"`)
	f.tool("claude", "#!/bin/sh\nexit 3\n")
	if _, err := startTask(context.Background(), TaskSpec{Kind: kindDelegate, Host: "server", Dir: f.local, Prompt: "w"}); err == nil || !strings.Contains(err.Error(), "couldn't count the agent sessions working on server") {
		t.Errorf("a delegate where claude can't list its sessions = %v, want it refused", err)
	}
}

func TestADelegatedClaudeNeverBypassesPermissions(t *testing.T) {
	args, err := delegateArgs(claude.H, delegateInput{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(args[:8], " "); got != "-p --output-format stream-json --verbose --permission-mode acceptEdits --permission-prompts none" {
		t.Errorf("args = %s", got)
	}
	for _, mode := range []string{"bypassPermissions", "default", "plan"} {
		if _, err := delegateArgs(claude.H, delegateInput{PermissionMode: mode}); err == nil {
			t.Errorf("permission mode %s was accepted", mode)
		}
	}
	if _, err := delegateArgs(claude.H, delegateInput{AllowedTools: []string{"--dangerously-skip-permissions"}}); err == nil {
		t.Error("a flag was accepted as an allowed tool")
	}
	allowed, err := delegateArgs(claude.H, delegateInput{AllowedTools: []string{"Bash(docker build:*)", "Bash(curl:*)"}})
	if err != nil {
		t.Fatal(err)
	}
	prompt := allowed[slices.Index(allowed, "--append-system-prompt")+1]
	if !strings.Contains(prompt, "You may run these without approval: Bash(docker build:*), Bash(curl:*).") || !strings.Contains(prompt, "A denied command doesn't block these") {
		t.Errorf("the delegate isn't told what it may run:\n%s", prompt)
	}
	if strings.Contains(args[9], "without approval") {
		t.Errorf("a delegate with nothing allowed is told it has rules: %s", args[9])
	}
}

func TestADelegateTakesOnlyAnAgentMagiKnowsAndAModelName(t *testing.T) {
	from := caller{agent: codex.H}
	if _, err := from.delegator("gemini"); err == nil {
		t.Error("an agent magi doesn't know was accepted")
	}
	if d, err := from.delegator("claude"); err != nil || d != harness.Delegator(claude.H) {
		t.Errorf("a Codex caller naming claude got %v, %v", d, err)
	}
	for _, h := range harnesses {
		d, ok := h.(harness.Delegator)
		if !ok {
			continue
		}
		if _, err := delegateArgs(d, delegateInput{Model: "--yolo"}); err == nil {
			t.Errorf("%s took a flag as its model", h.Name())
		}
	}
}

func TestTheToolServerOffersItsTools(t *testing.T) {
	f := newFixture(t)
	f.threeHosts()
	connect := func(agent harness.Harness) *mcp.ClientSession {
		serverSide, clientSide := mcp.NewInMemoryTransports()
		if _, err := newMCPServer(agent, 0).Connect(context.Background(), serverSide, nil); err != nil {
			t.Fatal(err)
		}
		session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(context.Background(), clientSide, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	names := func(session *mcp.ClientSession) string {
		tools, err := session.ListTools(context.Background(), nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tool := range tools.Tools {
			names = append(names, tool.Name)
		}
		return strings.Join(names, " ")
	}
	session := connect(claude.H)
	if text := session.InitializeResult().Instructions; !strings.Contains(text, "run it here instead, or don't run it") || !strings.Contains(text, "run `magi tasks wait <task id>` as a background shell command") || !strings.Contains(text, "the handoff skill") {
		t.Errorf("instructions = %q", text)
	}
	all := "allow_project cancel_task delegate diff handoff machines move_session run_elsewhere session_elsewhere sessions setup_machine status task_reply task_result task_status uninstall unpark"
	if got := names(session); got != all {
		t.Errorf("tools = %s", got)
	}
	underCodex := connect(codex.H)
	if text := underCodex.InitializeResult().Instructions; !strings.Contains(text, "check on task <task id> with task_status now and then") || strings.Contains(text, "magi tasks wait") || strings.Contains(text, "magi wait") || !strings.Contains(text, "the handoff skill") {
		t.Errorf("instructions for Codex = %q", text)
	}
	if got := names(underCodex); got != all {
		t.Errorf("tools for Codex = %s", got)
	}
	tools, err := underCodex.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Description, "magi wait") || strings.Contains(tool.Description, "magi tasks wait") || strings.Contains(tool.Description, "Remote Control so") {
			t.Errorf("%s tells Codex what it can't do: %s", tool.Name, tool.Description)
		}
	}
	ctx := context.Background()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "machines"})
	if err != nil || res.IsError {
		t.Fatalf("machines = %+v, %v", res, err)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "- small (ssh me@box)") {
		t.Errorf("machines:\n%s", text)
	}
	res, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "task_result", Arguments: map[string]any{"task_id": "nope"}})
	if err != nil || !res.IsError {
		t.Errorf("task_result for a bad id = %+v, %v", res, err)
	}
	t.Setenv("MAGI_DELEGATE", "1")
	if got := names(connect(claude.H)); got != "diff machines sessions task_status" {
		t.Errorf("a delegated Claude is offered %s", got)
	}
}

func TestASessionTaskBringsItsChangesBackOnceTheUserQuits(t *testing.T) {
	session := "printf '%s\\n' \"$@\" > \"$HOME/args\"\nwhile [ ! -f \"$HOME/quit\" ]; do sleep 0.1; done\nprintf done > session.txt\n"
	for _, c := range []struct {
		agent   harness.Harness
		program string
		trust   string
		args    func(id string) string
		forgets bool
	}{
		{claude.H, "#!/bin/sh\n" + fakeAgents + session, "trust the copy's folder", func(id string) string { return "--remote-control\napi task " + id + "\n--\nhello there\n" }, false},
		{codex.H, "#!/bin/sh\nif [ \"$1\" = --no-daemon ]; then\n" + session + "exit\nfi\nexec \"$MAGI_TEST_FAKE_CODEX\" \"$@\"\n", "Codex there first asks whether to trust the copy's folder", func(string) string { return "--no-daemon\n--\nhello there\n" }, true},
	} {
		t.Run(c.agent.Product(), func(t *testing.T) {
			f := newFixture(t)
			f.taskHost()
			f.tool(c.agent.Name(), c.program)
			f.write(f.home, ".claude.json", `{"projects":{}}`)
			s := f.task(TaskSpec{Kind: kindSession, Harness: c.agent.Name(), From: c.agent, Prompt: "hello there"})
			if text := describeStarted(s, "test", waits{}); !strings.Contains(text, c.trust) {
				t.Errorf("start report doesn't mention the trust prompt:\n%s", text)
			}
			if !waitForFile(t, filepath.Join(f.home, "args"), 10*time.Second) {
				t.Fatal("the session didn't start")
			}
			if got := f.read(f.home, "args"); got != c.args(s.Task.ID) {
				t.Errorf("args = %q", got)
			}
			if r, err := collectTask(s.Task.ID, false); err != nil || r.Task.Outcome != nil {
				t.Fatalf("a live session was collected: %+v, %v", r, err)
			}
			f.write(f.home, "quit", "")
			f.waitForTask(s.Task.ID)
			r, err := collectTask(s.Task.ID, false)
			if err != nil {
				t.Fatal(err)
			}
			if got := f.git(f.local, "diff", "--name-only", s.Task.Base, r.Task.Outcome.Branch); got != "session.txt" {
				t.Errorf("the branch changes %q; report:\n%s", got, describeReport(r))
			}
			if forgot := strings.Contains(f.read(f.home, "codex-writes"), `"keyPath":"projects.\"`+s.Task.Checkout+`\""`); forgot != c.forgets {
				t.Errorf("Codex's trust in the copy removed: %v, want %v", forgot, c.forgets)
			}
		})
	}
}

func TestASecretIgnoredOnlyHereNeverReachesTheResultBranch(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegate("printf changed > kept.txt\n"))
	f.write(filepath.Join(f.local, ".git", "info"), "exclude", "secret.txt\n")
	f.write(f.local, "secret.txt", "hunter2")
	f.write(f.local, "untracked.txt", "mine")
	s := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	if got := f.read(s.Task.Checkout, "secret.txt"); got != "hunter2" {
		t.Fatalf("the secret didn't reach the copy: %q", got)
	}
	f.waitForTask(s.Task.ID)
	r, err := collectTask(s.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.git(f.local, "diff", "--name-status", s.Task.Base, r.Task.Outcome.Branch); got != "M\tkept.txt" {
		t.Errorf("the branch changes:\n%s", got)
	}
	if files := f.git(f.local, "ls-tree", "-r", "--name-only", r.Task.Outcome.Branch); strings.Contains(files, "secret.txt") {
		t.Errorf("the secret is on the branch:\n%s", files)
	}
}

func TestACollectThatCannotFetchKeepsTheCopyAndACancellingRetryStillBringsTheChangesBack(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegate("printf changed > kept.txt\n"))
	s := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	f.waitForTask(s.Task.ID)
	moved := f.local + "-moved"
	if err := os.Rename(f.local, moved); err != nil {
		t.Fatal(err)
	}
	if _, err := collectTask(s.Task.ID, false); err == nil || !strings.Contains(err.Error(), "was kept") {
		t.Fatalf("collect = %v", err)
	}
	if _, err := os.Stat(s.Task.Checkout); err != nil {
		t.Fatalf("the copy is gone: %v", err)
	}
	if err := os.Rename(moved, f.local); err != nil {
		t.Fatal(err)
	}
	r, err := collectTask(s.Task.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if o := r.Task.Outcome; o.Branch == "" || o.State == "cancelled" {
		t.Errorf("retry = %+v", o)
	}
}

func TestTaskScriptsOnlyTouchTaskFolders(t *testing.T) {
	f := newFixture(t)
	for _, dir := range []string{f.home + "/.magi/tasks/..", f.home + "/.magi/tasks/abc", f.home + "/elsewhere/0123abcd", f.home + "/.magi/tasks/0123abcd/.."} {
		if _, err := sh.Run(f.machine(), taskScript, "remove", dir); err == nil || !strings.Contains(err.Error(), "isn't a task folder") {
			t.Errorf("remove %s: %v", dir, err)
		}
	}
}

const fakeTurnsClaude = `#!/bin/sh
prompt=$(cat)
printf '%s\n' "$@" >> "$HOME/claude-turns"
echo --- >> "$HOME/claude-turns"
case " $* " in
  *" --resume "*) printf two > two.txt ;;
  *) printf one > one.txt ;;
esac
printf '{"type":"system","subtype":"init","session_id":"` + claudeSession + `"}\n'
printf '{"type":"result","subtype":"success","num_turns":1,"result":"did: %s"}\n' "$prompt"
`

func TestAFollowUpResumesTheSameClaudeAndMovesTheBranchForward(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeTurnsClaude)
	args, _ := delegateArgs(claude.H, delegateInput{})
	s, first := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "first", Args: args})
	id := s.Task.ID
	if !first.Task.Outcome.Kept || !strings.Contains(describeReport(first), "task_reply") {
		t.Fatalf("the copy wasn't kept for follow-ups:\n%s", describeReport(first))
	}
	if _, err := os.Stat(s.Task.Checkout); err != nil {
		t.Fatalf("the copy is gone: %v", err)
	}
	tip := f.git(f.local, "rev-parse", "magi/task-"+id)

	if _, err := replyTask(context.Background(), claude.H, id, "second"); err != nil {
		t.Fatal(err)
	}
	f.waitForTask(id)
	second, err := collectTask(id, false)
	if err != nil {
		t.Fatal(err)
	}
	o := second.Task.Outcome
	if !strings.HasPrefix(o.Message, "did: second") || second.Task.Turn != 2 {
		t.Errorf("second turn = %+v (turn %d)", o, second.Task.Turn)
	}
	if parent := f.git(f.local, "rev-parse", "magi/task-"+id+"^"); parent != tip {
		t.Errorf("the second turn's commit sits on %s, want the first turn's %s", parent, tip)
	}
	if got := f.git(f.local, "diff", "--name-only", s.Task.Base, "magi/task-"+id); got != "one.txt\ntwo.txt" {
		t.Errorf("the branch changes %q", got)
	}
	if !strings.Contains(o.Diffstat, "two.txt") || strings.Contains(o.Diffstat, "one.txt") {
		t.Errorf("the turn's diffstat = %q", o.Diffstat)
	}
	if !o.Applied || f.read(f.local, "one.txt") != "one" || f.read(f.local, "two.txt") != "two" {
		t.Errorf("both turns' changes aren't here: applied %v, unapplied %q", o.Applied, o.Unapplied)
	}
	if !strings.HasSuffix(o.Log, id+"-2.log") {
		t.Errorf("log = %s", o.Log)
	}
	turns := strings.Split(f.read(f.home, "claude-turns"), "---\n")
	if second.Task.Session != claudeSession || strings.Contains(turns[0], "--resume") || !strings.Contains(turns[1], "--resume\n"+second.Task.Session+"\n") || !strings.Contains(turns[1], "acceptEdits") {
		t.Errorf("claude was run with:\n%s", strings.Join(turns, "---\n"))
	}

	transcript := f.transcript(f.home, s.Task.RunDir, second.Task.Session)
	f.write(filepath.Dir(transcript), filepath.Base(transcript), "{}\n")
	closed, err := collectTask(id, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(transcript)); !os.IsNotExist(err) {
		t.Errorf("closing kept the task's transcripts: %v", err)
	}
	if !strings.Contains(describeReport(closed), "has been removed") {
		t.Errorf("closing doesn't say so:\n%s", describeReport(closed))
	}
	if _, err := os.Stat(s.Task.Dir); !os.IsNotExist(err) {
		t.Errorf("cancelling didn't remove the kept copy: %v", err)
	}
	if _, err := replyTask(context.Background(), claude.H, id, "third"); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("a reply after closing = %v", err)
	}
}

const codexThread = "01a24d85-2721-7c92-886e-359cffbaaa49"

const fakeDelegateCodex = `#!/bin/sh
{ printf '%s\n' "$@"; echo ---; } >> "$HOME/codex-calls"
rollout=$HOME/.codex/sessions/2026/12/07/rollout-2026-12-07T10-00-00-` + codexThread + `.jsonl
case $1 in
  delete) rm "$rollout"; exit ;;
  exec) ;;
  *) exit ;;
esac
prompt=$(cat)
mkdir -p "${rollout%/*}"
printf '{"type":"session_meta","payload":{"id":"` + codexThread + `","cwd":"%s","source":"exec"}}\n' "$(pwd -P)" >> "$rollout"
printf '{"type":"thread.started","thread_id":"` + codexThread + `"}\n{"type":"turn.started"}\n'
case " $* " in
  *" resume "*) printf two > two.txt ;;
  *) printf one > one.txt ;;
esac
printf '{"type":"item.completed","item":{"id":"item_0","type":"file_change","changes":[{"path":"one.txt","kind":"add"}],"status":"completed"}}\n'
printf '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"did: %s"}}\n{"type":"turn.completed","usage":{}}\n' "$prompt"
`

func TestADelegatedCodexRunsAndContinuesItsThread(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("codex", fakeDelegateCodex)
	args, err := delegateArgs(codex.H, delegateInput{})
	if err != nil {
		t.Fatal(err)
	}
	s, first := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "first", Harness: "codex", Args: args})
	id, thread := s.Task.ID, codexThread
	if o := first.Task.Outcome; o.Message != "did: first" || first.Task.Session != thread || !o.Applied || f.read(f.local, "one.txt") != "one" {
		t.Fatalf("first turn: session %q, outcome %+v", first.Task.Session, o)
	}
	if text := describeReport(first); !strings.Contains(text, "Codex's final message:\ndid: first") {
		t.Errorf("report:\n%s", text)
	}
	if _, err := exec.LookPath("jq"); err == nil {
		if view := f.read(s.Task.Dir, "view"); !strings.Contains(view, "did: first") || !strings.Contains(view, "→ edit one.txt") || !strings.Contains(view, "magi: Codex finished") {
			t.Errorf("the tab shows:\n%s", view)
		}
	}
	if _, err := replyTask(context.Background(), claude.H, id, "second"); err != nil {
		t.Fatal(err)
	}
	f.waitForTask(id)
	second, err := collectTask(id, false)
	if err != nil {
		t.Fatal(err)
	}
	if o := second.Task.Outcome; o.Message != "did: second" || f.read(f.local, "two.txt") != "two" {
		t.Errorf("second turn: %+v", o)
	}
	if _, err := collectTask(id, true); err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(f.read(f.home, "codex-calls"), "---\n")
	if len(calls) != 4 || !strings.HasPrefix(calls[0], "exec\n") || strings.Contains(calls[0], "resume") || !strings.HasSuffix(calls[1], "resume\n"+thread+"\n-\n") || calls[2] != "delete\n"+thread+"\n--force\n" {
		t.Errorf("codex was run with:\n%s", strings.Join(calls, "---\n"))
	}
}

func TestOnlyADelegatedAgentWhoseSessionIsKnownTakesFollowUps(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	s := f.task(TaskSpec{Kind: kindRun, Command: "true"})
	if _, err := replyTask(context.Background(), claude.H, s.Task.ID, "more"); err == nil || !strings.Contains(err.Error(), "only a delegated agent") {
		t.Errorf("reply to a run task = %v", err)
	}
	f.tool("claude", "#!/bin/sh\ncat >/dev/null\nsleep 30\n")
	d := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	if _, err := replyTask(context.Background(), claude.H, d.Task.ID, "more"); err == nil || !strings.Contains(err.Error(), "still working") {
		t.Errorf("reply to a running delegate = %v", err)
	}
	collectTask(d.Task.ID, true)
	f.tool("claude", "#!/bin/sh\ncat >/dev/null\necho '{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"--dangerously-skip-permissions\"}'\necho 'claude: not logged in'\n")
	_, quiet := f.finishedTask(TaskSpec{Kind: kindDelegate, Prompt: "x"})
	if _, err := replyTask(context.Background(), claude.H, quiet.Task.ID, "more"); quiet.Task.Session != "" || quiet.Task.Outcome.Kept || !strings.Contains(describeReport(quiet), "never started a session") || err == nil || !strings.Contains(err.Error(), "never started a session") {
		t.Errorf("a delegate whose log names no session took %q, kept its copy (%v), and a reply = %v", quiet.Task.Session, quiet.Task.Outcome.Kept, err)
	}
	collectTask(quiet.Task.ID, true)
}

func TestClosingIdleCopiesReportsWhatFailedAndSkipsOneAnotherMagiHolds(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	idle := Outcome{State: "done", Kept: true, Ended: time.Now().Add(-2 * keepCopies)}
	unreachable := &Task{ID: "0000000a", Kind: kindDelegate, Host: "gone", Outcome: &idle}
	held := &Task{ID: "0000000b", Kind: kindDelegate, Host: "server", Outcome: &idle}
	for _, task := range []*Task{unreachable, held} {
		if err := task.save(); err != nil {
			t.Fatal(err)
		}
	}
	unlock, err := lockTask(held.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	note := sweepTasks()
	if !strings.Contains(note, "task 0000000a") || strings.Contains(note, "0000000b") {
		t.Errorf("note = %q", note)
	}
}

const fakeSenderClaude = "#!/bin/sh\n" + fakeAgents + `prompt=$(cat)
printf '{"type":"result","subtype":"success","num_turns":1,"result":"did: %s","session_id":"` + claudeSession + `"}\n' "$prompt"
`

func TestAFollowUpLeavesATaskBranchCheckedOutHereAlone(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeDelegate("printf changed >> kept.txt\n"))
	s := f.task(TaskSpec{Kind: kindDelegate, Prompt: "x", Keep: true})
	id := s.Task.ID
	f.waitForTask(id)
	first, err := collectTask(id, false)
	if err != nil {
		t.Fatal(err)
	}
	branch := first.Task.Outcome.Branch
	f.git(f.local, "worktree", "add", "-q", f.local+"-review", branch)
	before := f.git(f.local, "rev-parse", branch)
	if _, err := replyTask(context.Background(), claude.H, id, "more"); err != nil {
		t.Fatal(err)
	}
	f.waitForTask(id)
	if _, err := collectTask(id, false); err == nil || !strings.Contains(err.Error(), "checked out") {
		t.Errorf("collecting into a checked-out branch = %v", err)
	}
	if got := f.git(f.local, "rev-parse", branch); got != before {
		t.Errorf("the checked-out branch moved from %s to %s", before, got)
	}
}

func TestADelegatedTaskKeepsItsSendersTabNameAcrossFollowUps(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("claude", fakeSenderClaude)
	sender := sleeping(t)
	f.register(f.home, sender, `"sessionId":"9fb6fe92","name":"fix login"`)
	args, _ := delegateArgs(claude.H, delegateInput{})
	from, err := caller{claude.H, harness.Call{Parent: sender}}.session(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s := f.task(TaskSpec{Kind: kindDelegate, Prompt: "first", Args: args, Sender: from})
	id := s.Task.ID
	label := f.machine().Name() + " ← fix login"
	if !strings.Contains(describeStarted(s, "why", waits{shell: true}), "tab \""+label+"\"") {
		t.Errorf("started:\n%s", describeStarted(s, "why", waits{shell: true}))
	}
	f.waitForTask(id)
	if _, err := collectTask(id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := replyTask(context.Background(), claude.H, id, "second"); err != nil {
		t.Fatal(err)
	}
	windows := f.rexWindows()
	if !slices.ContainsFunc(strings.Split(windows, "\n"), func(w string) bool { return strings.HasSuffix(w, " "+label) }) || strings.Contains(windows, " · delegate ") {
		t.Errorf("Rex windows = %q", windows)
	}
	f.waitForTask(id)
}

func TestCollectingTheTaskThatStartedARexSessionEndsIt(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.finishedTask(TaskSpec{Kind: kindRun, Command: "true"})
	if _, err := f.rexFake().session("acme"); err == nil {
		t.Errorf("collecting the task left its empty session: %+v", f.rexFake().Sessions)
	}
}

func TestWaitingOnATaskReturnsOnceItFinishes(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	s := f.task(TaskSpec{Kind: kindRun, Command: "sleep 1; echo finished"})
	r, err := waitTask(s.Task.ID, 100*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if r.State.State != "done" || r.State.Exit != "exit 0" || !strings.Contains(r.State.Tail, "finished") {
		t.Fatalf("waited until %+v", r.State)
	}
	if r.Task.Outcome != nil {
		t.Error("waiting collected the task; task_result should")
	}
	if _, err := waitTask("nosuchtask", time.Millisecond); err == nil {
		t.Error("waiting on an unknown task succeeded")
	}
	if text := describeStarted(s, "the first machine with room", waits{shell: true}); !strings.Contains(text, "magi tasks wait "+s.Task.ID) {
		t.Errorf("the start message doesn't say how to wait:\n%s", text)
	}
}

func TestRemovingACopyThatCantBeFullyDeletedSaysSo(t *testing.T) {
	f := newFixture(t)
	dir := filepath.Join(f.home, ".magi", "tasks", "abcdef12")
	locked := filepath.Join(dir, "checkout", "__pycache__")
	f.write(locked, "x.pyc", "written by root in a container")
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	_, err := sh.Run(f.remoteHost(), taskScript, "remove", dir)
	if err == nil || !strings.Contains(err.Error(), "couldn't be removed") {
		t.Fatalf("removing reported %v", err)
	}
	os.Chmod(locked, 0o700)
	if _, err := sh.Run(f.remoteHost(), taskScript, "remove", dir); err != nil {
		t.Fatalf("removing a plain copy: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("the copy is still there: %v", err)
	}
}

func TestForgettingATaskRemovesEveryTurnsLog(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir, err := store.Dir("tasks")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	names := []string{"1a2b3c4d.json", "1a2b3c4d.log", "1a2b3c4d-2.log", "1a2b3c4d-3.log", "9f9f9f9f-2.log"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := (&Task{ID: "1a2b3c4d"}).forget(); err != nil {
		t.Fatal(err)
	}
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 1 || filepath.Base(left[0]) != "9f9f9f9f-2.log" {
		t.Errorf("left %v", left)
	}
}

func TestAMachineWithOnlyCodexIsListedAndItsBudgetCountsItsBusyThreads(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.config("[hosts.server]\ncodex = \"~/bin/codex\"\nroots = [\"~/developer\"]\nmax_agents = 1\n")
	if text, failed := f.call("sessions", nil); failed || strings.Contains(text, "Not checked") {
		t.Errorf("sessions with a Codex-only host:\n%s", text)
	}
	host, err := loadHost("server")
	if err != nil {
		t.Fatal(err)
	}
	remote, err := newRemote(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	next := &Task{Host: "server", Kind: kindDelegate, Dir: filepath.Join(server, ".magi", "tasks", "0e0f0a0b")}
	f.codexThread(server, newSessionID(), filepath.Join(server, ".magi", "tasks", "0a0b0c0d", "checkout"), true)
	if err := checkRoom(remote, host, next, "room"); err != nil {
		t.Errorf("checking room next to a busy thread in magi's own task = %v, want room", err)
	}
	f.codexThread(server, newSessionID(), f.remote, true)
	if text, failed := f.call("machines", nil); failed || !strings.Contains(text, "agents: Codex\n") || !strings.Contains(text, "1 agent sessions working") {
		t.Errorf("machines with a Codex-only host running a busy thread:\n%s", text)
	}
	var full *noRoomError
	if err := checkRoom(remote, host, next, "room"); !errors.As(err, &full) || !strings.HasPrefix(full.Reason, "1 agents are already running there") {
		t.Errorf("checking room next to a busy thread on a Codex-only host = %v, want no room", err)
	}
}
