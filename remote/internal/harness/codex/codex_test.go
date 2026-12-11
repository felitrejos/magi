package codex

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

const (
	running = "01a24d85-2721-7c92-886e-359cffbaaa49"
	stopped = "01a24d88-085a-7050-9d3b-bf7041e3b52a"
)

func TestMain(m *testing.M) {
	if lock := os.Getenv("MAGI_TEST_HOLDS"); lock != "" {
		file, err := os.Open(lock)
		if err == nil {
			err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	t.Setenv("REX_BLOCK", "")
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(os.Getenv("HOME"), ".local", "bin")
	must(t, os.MkdirAll(bin, 0o755))
	must(t, os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\nexit 1\n"), 0o755))
	return dir
}

func local(t *testing.T) *sh.Local {
	t.Helper()
	l, err := sh.NewLocal(context.Background())
	must(t, err)
	return l
}

func write(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o644))
}

func fakeCodex(t *testing.T, script string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	path := filepath.Join(bin, "codex")
	write(t, path, "#!/bin/sh\n"+script)
	must(t, os.Chmod(path, 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return path
}

func rollout(t *testing.T, dir, id string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, "sessions", "2026", "12", "06", "rollout-2026-12-06T23-41-43-"+id+".jsonl")
	content := `{"timestamp":"2026-12-06T22:41:43.511Z","type":"session_meta","payload":{"id":"` + id + `","timestamp":"2026-12-06T22:41:43.500Z","cwd":"/Users/sam/started","originator":"codex-tui","cli_version":"0.174.0","source":"vscode","thread_source":"user","history_mode":"paginated","base_instructions":{"text":"You are Codex."}}}` + "\n"
	for _, line := range lines {
		content += line + "\n"
	}
	write(t, path, content)
	return path
}

func self(t *testing.T) string {
	t.Helper()
	program, err := os.Executable()
	must(t, err)
	return program
}

func hold(t *testing.T, dir, id string) {
	t.Helper()
	holdFrom(t, self(t), dir, id, "app-server", "--listen", "unix://", "--managed-daemon")
}

func holdFrom(t *testing.T, program, dir, id string, args ...string) {
	t.Helper()
	path := filepath.Join(dir, "thread-writer-locks", id+".lock")
	write(t, path, "")
	cmd := exec.Command(program, args...)
	cmd.Env = append(os.Environ(), "MAGI_TEST_HOLDS="+path)
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("%s didn't hold thread %s: %q, %v", program, id, line, err)
	}
}

func ownProcess(t *testing.T, dir, id string) {
	t.Helper()
	program := filepath.Join(t.TempDir(), "codex")
	must(t, os.Symlink(self(t), program))
	holdFrom(t, program, dir, id, "--no-daemon")
}

const (
	started  = `{"timestamp":"2026-12-06T22:41:44.119Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`
	context1 = `{"timestamp":"2026-12-06T22:41:44.200Z","ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","cwd":"/Users/sam/code/shop \"v2\"","approval_policy":"on-request"}}`
	complete = `{"timestamp":"2026-12-06T22:41:46.994Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`
	later    = `{"timestamp":"2026-12-06T22:42:10.500Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`
)

func TestLiveAndFindReadEachThreadsLatestFolderAndState(t *testing.T) {
	dir := home(t)
	const (
		aborted = "01a24d90-1111-7222-8333-444444444444"
		fresh   = "01a24d91-1111-7222-8333-444444444444"
	)
	path := rollout(t, dir, running, started, context1, complete, `{"timestamp":"2026-12-06T22:42:10.000Z","type":"turn_context","payload":{"cwd":"/Users/sam/code/shop"}}`, later)
	rollout(t, dir, aborted, started, context1, `{"timestamp":"2026-12-06T22:41:45.000Z","type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`)
	rollout(t, dir, fresh)
	rollout(t, dir, stopped, started, context1, complete)
	write(t, filepath.Join(dir, "thread-writer-locks", stopped+".lock"), "")
	for _, id := range []string{running, aborted, fresh, "*"} {
		hold(t, dir, id)
	}
	write(t, filepath.Join(dir, "session_index.jsonl"), `{"id":"`+running+`","thread_name":"First name","updated_at":"2026-12-06T22:41:50Z"}`+"\n"+`{"id":"`+running+`","thread_name":"Fix the \"cart\"","updated_at":"2026-12-06T22:42:00Z"}`+"\n")

	sessions, err := H.Live(local(t))
	must(t, err)
	got := map[string]harness.Session{}
	for _, s := range sessions {
		got[s.ID] = s
	}
	turn := time.Date(2026, 12, 6, 22, 42, 10, 500e6, time.UTC).UnixMilli()
	if want := (harness.Session{Harness: "codex", ID: running, Name: `Fix the "cart"`, Cwd: "/Users/sam/code/shop", Status: "busy", StatusAt: turn, TurnAt: turn}); len(got) != 3 || got[running] != want {
		t.Fatalf("Live listed %+v, want the three held threads and %+v", sessions, want)
	}
	if s := got[aborted]; s.Cwd != `/Users/sam/code/shop "v2"` || s.Status != "idle" || !s.Interrupted || s.StatusAt != time.Date(2026, 12, 6, 22, 41, 45, 0, time.UTC).UnixMilli() {
		t.Errorf("Live listed the aborted thread as %+v, want it idle and interrupted since its turn ended", s)
	}
	if s := got[fresh]; s.Cwd != "/Users/sam/started" || s.Status != "idle" || s.StatusAt != 0 {
		t.Errorf("Live listed a thread before its first turn as %+v, want it idle in the folder it started in", s)
	}
	if f, err := H.Find(local(t), running); err != nil || f.Harness != "codex" || f.History != path || f.Live == nil || f.Cwd != "/Users/sam/code/shop" {
		t.Errorf("Find gave %+v, %v", f, err)
	}
	if f, err := H.Find(local(t), stopped); err != nil || f.Live != nil || f.Recorded.Status != "idle" || f.Recorded.TurnAt != time.Date(2026, 12, 6, 22, 41, 44, 119e6, time.UTC).UnixMilli() {
		t.Errorf("Find of a thread nothing holds gave %+v, %v", f, err)
	}
	if _, err := H.Find(local(t), "01a24d99-0000-7000-8000-000000000000"); !errors.Is(err, harness.ErrNoSession) {
		t.Errorf("Find of a missing thread gave %v", err)
	}
}

func TestTheWatcherReadsAThreadsLineOnlyOnceItEnds(t *testing.T) {
	dir := home(t)
	path := rollout(t, dir, running, started, context1, complete)
	hold(t, dir, running)
	cut := strings.Index(later, "_msg")
	out, err := sh.Run(local(t), sh.ProcScript+threadFunctions+`
for tick in 0 1 2; do
  codex_watch $tick
  printf '%s--\n' "$codex"
  case $tick in
    0) printf '%s' "$2" >> "$1" ;;
    1) printf '%s\n' "$3" >> "$1" ;;
  esac
done`, path, later[:cut], later[cut:])
	must(t, err)
	var got []string
	for tick := range strings.SplitSeq(strings.TrimSuffix(string(out), "--\n"), "--\n") {
		s, err := H.Decode([]byte(strings.TrimPrefix(strings.TrimSuffix(tick, "\n"), "codex ")))
		if err != nil {
			t.Fatalf("unreadable tick %q: %v", tick, err)
		}
		got = append(got, s.Status+" "+time.UnixMilli(s.TurnAt).UTC().Format("15:04:05"))
	}
	if want := []string{"idle 22:41:44", "idle 22:41:44", "busy 22:42:10"}; !slices.Equal(got, want) {
		t.Errorf("over three ticks the watcher read %q, want %q", got, want)
	}
}

func TestStopLeavesAThreadItCantQuitWhereItIs(t *testing.T) {
	for _, c := range []struct {
		name, want string
		turn       []string
		holder     func(t *testing.T, dir string)
		stop       bool
	}{
		{name: "a codex --no-daemon mid-turn", turn: []string{started, context1}, holder: func(t *testing.T, dir string) {
			t.Setenv("REX_BLOCK", "block:01d9")
			ownProcess(t, dir, running)
		}},
		{name: "a codex --no-daemon outside Rex", want: "the thread runs in a Codex process of its own on ", holder: func(t *testing.T, dir string) { ownProcess(t, dir, running) }, stop: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := home(t)
			turn := c.turn
			if turn == nil {
				turn = []string{started, context1, complete}
			}
			rollout(t, dir, running, turn...)
			c.holder(t, dir)
			stopped, err := H.StopIfIdle(local(t), harness.Session{ID: running})
			if stopped || err == nil || c.want == "" && !errors.Is(err, harness.ErrBusy) || c.want != "" && !strings.Contains(err.Error(), c.want) {
				t.Errorf("StopIfIdle gave %v, %v, want %q", stopped, err, c.want)
			}
			if c.stop {
				sessions, err := H.Live(local(t))
				must(t, err)
				if err := H.Stop(local(t), sessions); err == nil || !strings.Contains(err.Error(), c.want) {
					t.Errorf("Stop gave %v, want %q", err, c.want)
				}
			}
			if held, err := H.RunningThere(local(t), running); !held || err != nil {
				t.Errorf("the thread's holder was ended: %v, %v", held, err)
			}
		})
	}
}

func TestRefusalSaysWhyAThreadCantMove(t *testing.T) {
	const (
		notTerminal = "it isn't a terminal Codex session"
		forked      = "it continues another session's history, as a fork or a rewind does"
		split       = "Codex keeps its history in more than one file"
		packed      = "Codex compressed its history"
	)
	base := `"history_base":{"thread_id":"01a24d85-0000-7000-8000-000000000000","ordinal":4}`
	for _, c := range []struct {
		name, meta string
		files      []string
		want       string
	}{
		{name: "a TUI thread in Codex's daemon", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user"`},
		{name: "a TUI thread of its own", meta: `"originator":"codex-tui","source":"cli","thread_source":"user"`},
		{name: "an older Codex's terminal thread", meta: `"originator":"codex_cli_rs","source":"cli"`},
		{name: "a terminal thread with no originator", meta: `"source":"cli"`},
		{name: "an IDE's thread", meta: `"originator":"codex_vscode","source":"vscode","thread_source":"user"`, want: notTerminal},
		{name: "a fork", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user",` + base, want: forked},
		{name: "a rewound thread", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user"`, files: []string{"sessions/2026/12/06/rollout-2026-12-06T23-41-43-ID_01a24d90-0000-7000-8000-000000000000.jsonl"}, want: split},
		{name: "a compressed thread", files: []string{"sessions/2026/12/06/rollout-2026-12-06T23-41-43-ID.jsonl.zst"}, want: packed},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := home(t)
			if c.meta != "" {
				write(t, filepath.Join(dir, "sessions", "2026", "12", "06", "rollout-2026-12-06T23-41-43-"+stopped+".jsonl"),
					`{"timestamp":"2026-12-06T22:41:43.511Z","type":"session_meta","payload":{"id":"`+stopped+`","cwd":"/Users/sam/started",`+c.meta+`,"base_instructions":{"text":"You are Codex, \"originator\":\"elsewhere\"."}}}`+"\n"+started+"\n")
			}
			for _, file := range c.files {
				content := started + "\n"
				if strings.HasSuffix(file, ".zst") {
					content = "\x28\xb5\x2f\xfd"
				}
				write(t, filepath.Join(dir, strings.ReplaceAll(file, "ID", stopped)), content)
			}
			if got, err := H.Refusal(local(t), harness.Found{Harness: "codex", ID: stopped}); err != nil || got != c.want {
				t.Errorf("Refusal = %q, %v, want %q", got, err, c.want)
			}
		})
	}
	if got, err := H.Refusal(nil, harness.Found{ID: stopped, Live: &harness.Session{Refusal: packed}}); err != nil || got != packed {
		t.Errorf("Refusal of a running thread = %q, %v, want its listed refusal", got, err)
	}
}

func TestIsAgentKnowsCodexByItsProgramOrItsPackage(t *testing.T) {
	for _, c := range []struct {
		argv0, script string
		want          bool
	}{
		{"/opt/homebrew/bin/codex", "", true},
		{"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js", true},
	} {
		if got := H.IsAgent(c.argv0, c.script); got != c.want {
			t.Errorf("IsAgent(%q, %q) = %v, want %v", c.argv0, c.script, got, c.want)
		}
	}
}

func TestATaskResultIsTheThreadAndItsMessageOnceTheTurnEnds(t *testing.T) {
	started := `{"type":"thread.started","thread_id":"` + running + `"}` + "\n" + `{"type":"turn.started"}` + "\n"
	for _, c := range []struct{ name, log, session, message string }{
		{"finished", started + `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Looking."}}
{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"go test ./...","aggregated_output":"","exit_code":null,"status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"Fixed the test."}}
{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":5}}
`, running, "Fixed the test."},
		{"failed", started + `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Halfway."}}
{"type":"error","message":"You've hit your usage limit."}
{"type":"turn.failed","error":{"message":"You've hit your usage limit."}}
`, running, "Codex stopped: You've hit your usage limit. Halfway."},
		{"cut off", started + `{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"Looking."}}
`, running, ""},
		{"setup named another thread", `{"type":"thread.started","thread_id":"` + stopped + `"}` + "\n" + started + `{"type":"turn.completed","usage":{}}
`, running, ""},
		{"never started", "magi: setting up: npm ci\nnpm ERR! missing script\n", "", ""},
	} {
		if session, message := H.TaskResult([]byte(c.log)); session != c.session || message != c.message {
			t.Errorf("%s: session %q, message %q; want %q, %q", c.name, session, message, c.session, c.message)
		}
	}
}

func TestADelegatedCodexGetsItsSandboxAndRefusesClaudeOptions(t *testing.T) {
	args, err := H.DelegateArgs(harness.Delegation{Model: "gpt-5.5"}, `Say "done".`)
	must(t, err)
	want := []string{"--json", "--skip-git-repo-check", "--sandbox", "workspace-write", "-c", "sandbox_workspace_write.network_access=false", "-c", `approval_policy="never"`, "-c", `developer_instructions="Say \"done\"."`, "--model", "gpt-5.5"}
	if !slices.Equal(args, want) {
		t.Errorf("args = %q\nwant %q", args, want)
	}
	for _, d := range []harness.Delegation{{PermissionMode: "acceptEdits"}, {AllowedTools: []string{"Bash(go test:*)"}}} {
		if _, err := H.DelegateArgs(d, ""); err == nil || !strings.Contains(err.Error(), "workspace-write sandbox") {
			t.Errorf("%+v: %v", d, err)
		}
	}
}

func TestCleaningATaskDeletesOnlyAThreadThatRanInItsCopy(t *testing.T) {
	dir := home(t)
	copy := t.TempDir()
	physical, err := filepath.EvalSymlinks(copy)
	must(t, err)
	rollout(t, dir, running, `{"timestamp":"2026-12-06T22:41:44.200Z","type":"turn_context","payload":{"turn_id":"t1","cwd":"`+physical+`"}}`)
	rollout(t, dir, stopped)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeCodex(t, "printf '%s\\n' \"$@\" >> '"+calls+"'\n")

	for _, id := range []string{stopped, "01a24d99-0000-7000-8000-000000000000", running} {
		must(t, H.CleanTask(local(t), copy, id))
	}
	got, _ := os.ReadFile(calls)
	if want := "delete\n" + running + "\n--force\n"; string(got) != want {
		t.Errorf("codex ran with %q, want only %q", got, want)
	}
}

func TestAResumedThreadsDaemonGetsTheMachinesOwnSSHAgentInsteadOfARexForward(t *testing.T) {
	agents := filepath.Join(t.TempDir(), "agent", "4f2a")
	must(t, os.MkdirAll(agents, 0o700))
	terminal := filepath.Join(agents, "t-7")
	for _, c := range []struct {
		name, sock, ambient, want string
	}{
		{"a Rex terminal on a machine with an agent", terminal, "/run/user/1000/ssh-agent.sock\n", "/run/user/1000/ssh-agent.sock"},
		{"a Rex terminal on a machine without one", terminal, "", "unset"},
		{"another agent", "/run/user/1000/ssh-agent.sock", "/elsewhere.sock", "/run/user/1000/ssh-agent.sock"},
	} {
		t.Run(c.name, func(t *testing.T) {
			must(t, os.WriteFile(filepath.Join(agents, "ambient"), []byte(c.ambient), 0o600))
			cmd := exec.Command("sh", "-c", resumeScript, "sh", "sh", "-c", `printf %s "${SSH_AUTH_SOCK-unset}"`)
			cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+c.sock)
			out, err := cmd.Output()
			if err != nil || string(out) != c.want {
				t.Errorf("SSH_AUTH_SOCK = %q, %v, want %q", out, err, c.want)
			}
		})
	}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
