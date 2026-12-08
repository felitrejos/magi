package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "rex"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func local(t *testing.T) *sh.Local {
	t.Helper()
	l, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeCodex(t *testing.T, script string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	path := filepath.Join(bin, "codex")
	write(t, path, "#!/bin/sh\n"+script)
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func hold(t *testing.T, dir, id string) {
	t.Helper()
	holdFrom(t, self(t), dir, id, "app-server", "--listen", "unix://", "--managed-daemon")
}

func holdFrom(t *testing.T, program, dir, id string, args ...string) *exec.Cmd {
	t.Helper()
	path := filepath.Join(dir, "thread-writer-locks", id+".lock")
	write(t, path, "")
	cmd := exec.Command(program, args...)
	cmd.Env = append(os.Environ(), "MAGI_TEST_HOLDS="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("%s didn't hold thread %s: %q, %v", program, id, line, err)
	}
	return cmd
}

func holdInApp(t *testing.T, dir, id string) {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), "ChatGPT.app")
	write(t, filepath.Join(bundle, "Contents", "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.openai.codex</string></dict></plist>`)
	program := filepath.Join(bundle, "Contents", "Resources", "codex-cli", "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self(t), program); err != nil {
		t.Fatal(err)
	}
	holdFrom(t, program, dir, id, "app-server", "--listen", "unix://")
}

func codexProgram(t *testing.T) string {
	t.Helper()
	program := filepath.Join(t.TempDir(), "codex")
	if err := os.Symlink(self(t), program); err != nil {
		t.Fatal(err)
	}
	return program
}

func ownProcess(t *testing.T, dir, id string, args ...string) *exec.Cmd {
	t.Helper()
	return holdFrom(t, codexProgram(t), dir, id, append([]string{"--no-daemon"}, args...)...)
}

const (
	started  = `{"timestamp":"2026-12-06T22:41:44.119Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`
	context1 = `{"timestamp":"2026-12-06T22:41:44.200Z","ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","cwd":"/Users/sam/code/shop \"v2\"","approval_policy":"on-request"}}`
	complete = `{"timestamp":"2026-12-06T22:41:46.994Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`
	later    = `{"timestamp":"2026-12-06T22:42:10.500Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`
)

func TestLiveListsOnlyHeldThreadsWithTheirLatestFolderAndState(t *testing.T) {
	dir := home(t)
	rollout(t, dir, running, started, context1, complete, `{"timestamp":"2026-12-06T22:42:10.000Z","type":"turn_context","payload":{"cwd":"/Users/sam/code/shop"}}`, `{"timestamp":"2026-12-06T22:42:10.500Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`)
	rollout(t, dir, stopped, started, context1, complete)
	write(t, filepath.Join(dir, "thread-writer-locks", stopped+".lock"), "")
	hold(t, dir, running)
	hold(t, dir, "*")
	write(t, filepath.Join(dir, "session_index.jsonl"), `{"id":"`+running+`","thread_name":"First name","updated_at":"2026-12-06T22:41:50Z"}`+"\n"+`{"id":"`+running+`","thread_name":"Fix the \"cart\"","updated_at":"2026-12-06T22:42:00Z"}`+"\n")

	sessions, err := H.Live(local(t))
	if err != nil {
		t.Fatal(err)
	}
	turn := time.Date(2026, 12, 6, 22, 42, 10, 500e6, time.UTC).UnixMilli()
	want := harness.Session{Harness: "codex", ID: running, Name: `Fix the "cart"`, Cwd: "/Users/sam/code/shop", Status: "busy", StatusAt: turn, TurnAt: turn}
	if len(sessions) != 1 || sessions[0] != want {
		t.Fatalf("Live listed %+v, want only %+v", sessions, want)
	}
}

func TestLiveListsTheThreadsItCanReadAndSaysWhichItCant(t *testing.T) {
	dir := home(t)
	rollout(t, dir, running, started, context1)
	rollout(t, dir, stopped, started, `{"timestamp":"2026-12-06T22:41:44.200Z","type":"turn_context","payload":{"cwd":"/srv/bad\u12"}}`)
	hold(t, dir, running)
	hold(t, dir, stopped)

	sessions, err := H.Live(local(t))
	if len(sessions) != 1 || sessions[0].ID != running || err == nil || !strings.Contains(err.Error(), stopped) {
		t.Fatalf("Live listed %+v with %v, want the readable thread and an error naming the other", sessions, err)
	}
	if s, err := H.Caller(local(t), harness.Call{Meta: map[string]any{"threadId": running}}); err != nil || s.ID != running {
		t.Errorf("Caller = %+v, %v, want the readable thread despite the other", s, err)
	}
	if _, err := H.Caller(local(t), harness.Call{Meta: map[string]any{"threadId": stopped}}); err == nil || errors.Is(err, harness.ErrNoSession) {
		t.Errorf("Caller of the unreadable thread = %v, want why it couldn't be read", err)
	}
}

func TestLiveReadsTheFolderAndStateOfATurn(t *testing.T) {
	long := `{"timestamp":"2026-12-06T22:41:45.000Z","type":"response_item","payload":{"type":"message","content":"` + strings.Repeat("x", 1000) + `"}}`
	shop := `/Users/sam/code/shop "v2"`
	for _, c := range []struct {
		name        string
		lines       []string
		cwd         string
		status      string
		interrupted bool
		at          time.Time
	}{
		{"before its first turn", nil, "/Users/sam/started", "idle", false, time.Time{}},
		{"after an aborted turn", []string{started, context1, `{"timestamp":"2026-12-06T22:41:45.000Z","type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`}, shop, "idle", true, time.Date(2026, 12, 6, 22, 41, 45, 0, time.UTC)},
		{"behind a long reply", append(append([]string{started, context1, complete}, slices.Repeat([]string{long}, 300)...), later), shop, "busy", false, time.Date(2026, 12, 6, 22, 42, 10, 500e6, time.UTC)},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := home(t)
			rollout(t, dir, running, c.lines...)
			hold(t, dir, running)

			sessions, err := H.Live(local(t))
			if err != nil {
				t.Fatal(err)
			}
			var at int64
			if !c.at.IsZero() {
				at = c.at.UnixMilli()
			}
			if len(sessions) != 1 || sessions[0].Cwd != c.cwd || sessions[0].Status != c.status || sessions[0].Interrupted != c.interrupted || sessions[0].StatusAt != at {
				t.Fatalf("Live listed %+v, want one %s thread in %s at %v, interrupted %v", sessions, c.status, c.cwd, c.at, c.interrupted)
			}
		})
	}
}

func TestTheWatcherReadsOnlyWhatEachThreadAppended(t *testing.T) {
	dir := home(t)
	const other = "01a24d90-1111-7222-8333-444444444444"
	path := rollout(t, dir, running, started, context1)
	otherPath := rollout(t, dir, other, started, context1)
	hold(t, dir, running)
	hold(t, dir, other)
	index := filepath.Join(dir, "session_index.jsonl")
	write(t, index, "")
	cut := strings.Index(later, "_msg")
	out, err := sh.Run(local(t), sh.ProcScript+ThreadFunctions+`
for tick in 0 1 2 3 4 5; do
  codex_watch $tick
  printf '%s--\n' "$codex"
  case $tick in
    0) printf '%s\n' "$2" >> "$1"; sed 's/task_started/turn_aborted/' "$7" > "$7.new"; cat "$7.new" > "$7" ;;
    1) printf '%s' "$5" >> "$1" ;;
    2) printf '%s\n' "$6" >> "$1" ;;
    3) printf '%s\n' "$4" >> "$3" ;;
    4) mv "$1" "$1.archived" ;;
  esac
done`, path, complete, index, `{"id":"`+running+`","thread_name":"Cart","updated_at":"2026-12-06T22:42:00Z"}`, later[:cut], later[cut:], otherPath)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for tick := range strings.SplitSeq(strings.TrimSuffix(string(out), "--\n"), "--\n") {
		var states []string
		for line := range strings.Lines(tick) {
			s, err := H.Decode([]byte(strings.TrimPrefix(line, "codex ")))
			if err != nil {
				t.Fatalf("unreadable line %q: %v", line, err)
			}
			states = append(states, s.ID[:8]+" "+s.Status+" "+time.UnixMilli(s.TurnAt).UTC().Format("15:04:05")+" "+s.Name)
		}
		got = append(got, strings.Join(states, ", "))
	}
	want := []string{
		"01a24d85 busy 22:41:44 , 01a24d90 busy 22:41:44 ",
		"01a24d85 idle 22:41:44 , 01a24d90 busy 22:41:44 ",
		"01a24d85 idle 22:41:44 , 01a24d90 busy 22:41:44 ",
		"01a24d85 busy 22:42:10 , 01a24d90 busy 22:41:44 ",
		"01a24d85 busy 22:42:10 Cart, 01a24d90 busy 22:41:44 ",
		"01a24d90 busy 22:41:44 ",
	}
	if !slices.Equal(got, want) {
		t.Errorf("over six ticks the watcher read\n%q, want\n%q", got, want)
	}
}

func TestFindGivesTheRolloutAndTheRunningThread(t *testing.T) {
	dir := home(t)
	path := rollout(t, dir, running, started, context1, complete)
	hold(t, dir, running)
	rollout(t, dir, stopped, started, context1, complete)

	f, err := H.Find(local(t), running)
	if err != nil || f.Harness != "codex" || f.History != path || f.Live == nil || f.Cwd != `/Users/sam/code/shop "v2"` {
		t.Fatalf("Find gave %+v, %v", f, err)
	}
	if f, err := H.Find(local(t), stopped); err != nil || f.Live != nil || f.Recorded.Status != "idle" || f.Recorded.TurnAt != time.Date(2026, 12, 6, 22, 41, 44, 119e6, time.UTC).UnixMilli() {
		t.Fatalf("Find of a thread nothing holds gave %+v, %v", f, err)
	}
	if _, err := H.Find(local(t), "01a24d99-0000-7000-8000-000000000000"); !errors.Is(err, harness.ErrNoSession) {
		t.Fatalf("Find of a missing thread gave %v", err)
	}
}

func TestAThreadHeldOutsideCodexsDaemonSaysWhereItIsOpen(t *testing.T) {
	dir := home(t)
	const (
		daemon = running
		own    = "01a24d92-1111-7222-8333-444444444444"
		app    = "01a24d93-1111-7222-8333-444444444444"
		editor = "01a24d94-1111-7222-8333-444444444444"
		resume = "01a24d95-1111-7222-8333-444444444444"
		asked  = "01a24d96-1111-7222-8333-444444444444"
		debug  = "01a24d97-1111-7222-8333-444444444444"
		named  = "01a24d98-1111-7222-8333-444444444444"
	)
	for _, id := range []string{daemon, own, app, editor, resume, asked, debug, named} {
		rollout(t, dir, id, started, context1, complete)
	}
	hold(t, dir, daemon)
	t.Setenv("REX_BLOCK", "block:01d9")
	tui := ownProcess(t, dir, own)
	t.Setenv("REX_BLOCK", "")
	prompted := ownProcess(t, dir, asked, "-m", "exec", "--", "review the auth changes")
	release := filepath.Join(t.TempDir(), "codex-aarch64-apple-darwin")
	if err := os.Symlink(self(t), release); err != nil {
		t.Fatal(err)
	}
	fromRelease := holdFrom(t, release, dir, named, "--no-daemon")
	holdFrom(t, codexProgram(t), dir, editor, "app-server", "--listen", "stdio://")
	holdFrom(t, codexProgram(t), dir, resume, "-c", "model=o4", "exec", "resume", resume, "go on")
	holdFrom(t, codexProgram(t), dir, debug, "debug", "app-server")
	const other = "another Codex program has it open, such as an editor or codex exec; close it there first||0"
	want := map[string]string{
		daemon: "||0",
		own:    "||" + fmt.Sprint(tui.Process.Pid),
		asked:  "it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first||" + fmt.Sprint(prompted.Process.Pid),
		editor: other,
		resume: other,
		debug:  other,
		named:  "it runs in a Codex process of its own outside a Rex pane, so magi can't quit it; quit it there first||" + fmt.Sprint(fromRelease.Process.Pid),
	}
	if runtime.GOOS == "darwin" {
		holdInApp(t, dir, app)
		want[app] = "the ChatGPT app has it open; quit the app to move it|" + app + "|0"
	}
	live, err := H.Live(local(t))
	if err != nil || len(live) != len(want) {
		t.Fatalf("Live gave %+v, %v", live, err)
	}
	for _, s := range live {
		if got := fmt.Sprintf("%s|%s|%d", s.Refusal, s.HostSession, s.PID); got != want[s.ID] {
			t.Errorf("Live: thread %s has refusal, host and process %q, want %q", s.ID, got, want[s.ID])
		}
		f, err := H.Find(local(t), s.ID)
		if err != nil || f.Live == nil || f.Live.Refusal != s.Refusal || f.Live.HostSession != s.HostSession || f.Live.PID != s.PID {
			t.Errorf("Find of thread %s gave %+v, %v, want what Live gave", s.ID, f.Live, err)
		}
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
		{name: "an editor's Codex", want: "another Codex program has the thread open on ", holder: func(t *testing.T, dir string) {
			holdFrom(t, codexProgram(t), dir, running, "app-server", "--listen", "stdio://")
		}},
		{name: "the ChatGPT app", want: "the ChatGPT app has the thread open on ", holder: func(t *testing.T, dir string) {
			if runtime.GOOS != "darwin" {
				t.Skip("the ChatGPT app runs only on macOS")
			}
			holdInApp(t, dir, running)
		}},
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
				if err != nil {
					t.Fatal(err)
				}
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
		subagent    = "Codex started it itself"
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
		{name: "an exec thread", meta: `"originator":"codex_exec","source":"exec"`, want: notTerminal},
		{name: "an IDE's thread", meta: `"originator":"codex_vscode","source":"vscode","thread_source":"user"`, want: notTerminal},
		{name: "a fork", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user",` + base, want: forked},
		{name: "a subagent", meta: `"originator":"codex-tui","source":{"subagent":"review"},"thread_source":"subagent",` + base, want: subagent},
		{name: "a rewound thread", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user"`, files: []string{"sessions/2026/12/06/rollout-2026-12-06T23-41-43-ID_01a24d90-0000-7000-8000-000000000000.jsonl"}, want: split},
		{name: "a thread with a leftover archived copy", meta: `"originator":"codex-tui","source":"vscode","thread_source":"user"`, files: []string{"archived_sessions/rollout-2026-12-06T23-41-43-ID.jsonl"}},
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
		{"/home/me/.local/bin/codex-x86_64-unknown-linux-musl", "", true},
		{"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js", true},
		{"node", "/srv/app/server.js", false},
		{"/usr/bin/codexify", "", false},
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
	if err != nil {
		t.Fatal(err)
	}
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

func TestAFollowUpGivesItsFolderAndOptionsBeforeTheThread(t *testing.T) {
	codex := fakeCodex(t, "")
	command := H.Delegate(local(t), running, "/copy", []string{"--json"})
	if want := []string{codex, "exec", "--json", "--add-dir", "/copy", "resume", running, "-"}; !slices.Equal(command, want) {
		t.Errorf("command = %q, want %q", command, want)
	}
}

func TestCleaningATaskDeletesOnlyAThreadThatRanInItsCopy(t *testing.T) {
	dir := home(t)
	copy := t.TempDir()
	physical, err := filepath.EvalSymlinks(copy)
	if err != nil {
		t.Fatal(err)
	}
	rollout(t, dir, running, `{"timestamp":"2026-12-06T22:41:44.200Z","type":"turn_context","payload":{"turn_id":"t1","cwd":"`+physical+`"}}`)
	rollout(t, dir, stopped)
	calls := filepath.Join(t.TempDir(), "calls")
	fakeCodex(t, "printf '%s\\n' \"$@\" >> '"+calls+"'\n")

	for _, id := range []string{stopped, "01a24d99-0000-7000-8000-000000000000", running} {
		if err := H.CleanTask(local(t), copy, id); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := os.ReadFile(calls)
	if want := "delete\n" + running + "\n--force\n"; string(got) != want {
		t.Errorf("codex ran with %q, want only %q", got, want)
	}
}

func TestForgettingACopyRemovesCodexsTrustInItsFoldersUnderEitherSpelling(t *testing.T) {
	copy := filepath.Join(t.TempDir(), `R&D "a" b`)
	if err := os.Mkdir(copy, 0o755); err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(copy)
	if err != nil {
		t.Fatal(err)
	}
	writes := filepath.Join(t.TempDir(), "writes")
	fakeCodex(t, "read -r _\nprintf '{\"id\":1,\"result\":{}}\\n'\nread -r w\nprintf '%s\\n' \"$w\" > '"+writes+"'\nprintf '{\"id\":2,\"method\":\"item/tool/requestUserInput\",\"params\":{}}\\n{\"id\":2,\"result\":{\"status\":\"ok\"}}\\n'\n")

	gone := filepath.Join(t.TempDir(), "gone")
	if err := H.ForgetCopy(local(t), copy, gone); err != nil {
		t.Fatal(err)
	}
	var request struct {
		Params struct {
			Edits []configEdit `json:"edits"`
		} `json:"params"`
	}
	got, _ := os.ReadFile(writes)
	if err := json.Unmarshal(got, &request); err != nil {
		t.Fatalf("the write %s: %v", got, err)
	}
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	for _, dir := range []string{copy, physical, gone} {
		want := configEdit{KeyPath: `projects."` + quote.Replace(dir) + `"`, MergeStrategy: "replace"}
		if !slices.Contains(request.Params.Edits, want) {
			t.Errorf("the edits %+v lack %+v", request.Params.Edits, want)
		}
	}
}

func TestInstallRewritesMagisEntryOnlyWhenItDiffers(t *testing.T) {
	fakeCodex(t, `case "$1 $2" in
  "mcp list") cat "$HOME/mcp.json"; exit ;;
esac
read -r _
printf '{"id":1,"result":{}}\n'
read -r w
printf '%s\n' "$w" >> "$HOME/writes"
printf '{"id":2,"result":{"status":"ok"}}\n'
`)
	m := local(t)
	write(t, filepath.Join(m.Home(), ".magi", "bin", "magi"), "#!/bin/sh\necho magi dev\n")
	if err := os.Chmod(filepath.Join(m.Home(), ".magi", "bin", "magi"), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := func(enabled bool, timeout int) string {
		e := wanted(m)
		data, err := json.Marshal(map[string]any{"name": "magi", "enabled": enabled, "transport": map[string]any{"type": "stdio", "command": e.Command, "args": e.Args, "env_vars": e.EnvVars}, "tool_timeout_sec": timeout})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	other := `{"name":"other","enabled":true,"transport":{"type":"stdio","command":"other","args":[],"env_vars":["HOME",{"name":"TOKEN","source":"remote"}]},"tool_timeout_sec":60.0}`
	for _, c := range []struct {
		name, servers string
		writes        bool
		check         string
	}{
		{"none", `[]`, true, "isn't among Codex's MCP servers"},
		{"the same", "[" + entry(true, toolTimeout) + "]", false, "magi dev through its config"},
		{"the same next to a server whose variables come from elsewhere", "[" + other + "," + entry(true, toolTimeout) + "]", false, "magi dev through its config"},
		{"another timeout", "[" + entry(true, 300) + "]", true, "isn't the one magi writes"},
		{"the same, turned off", "[" + entry(false, toolTimeout) + "]", false, "magi dev through its config, which is turned off there"},
	} {
		write(t, filepath.Join(m.Home(), "mcp.json"), c.servers)
		os.Remove(filepath.Join(m.Home(), "writes"))
		runs, err := H.Check(m)
		if got := runs + fmt.Sprint(err); !strings.Contains(got, c.check) {
			t.Errorf("%s: Check = %q, %v; want %q", c.name, runs, err, c.check)
		}
		note, err := H.Install(m, "dev")
		_, statErr := os.Stat(filepath.Join(m.Home(), "writes"))
		if err != nil || (statErr == nil) != c.writes || strings.Contains(note, "Registered") != c.writes {
			t.Errorf("%s: Install = %q, %v; wrote %v, want %v", c.name, note, err, statErr == nil, c.writes)
		}
	}
}

func TestARetiredRolloutIsTheArchivedFileOfTheSameName(t *testing.T) {
	const name = "rollout-2026-12-06T23-41-43-" + running + ".jsonl"
	if got := H.RetiredAs(harness.Found{History: "/h/.codex/sessions/2026/12/06/" + name}, "server"); got != "/h/.codex/archived_sessions/"+name {
		t.Errorf("RetiredAs = %s", got)
	}
}

func TestAResumedThreadsDaemonGetsTheMachinesOwnSSHAgentInsteadOfARexForward(t *testing.T) {
	agents := filepath.Join(t.TempDir(), "agent", "4f2a")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	terminal := filepath.Join(agents, "t-7")
	for _, c := range []struct {
		name, sock, ambient, want string
	}{
		{"a Rex terminal on a machine with an agent", terminal, "/run/user/1000/ssh-agent.sock\n", "/run/user/1000/ssh-agent.sock"},
		{"a Rex terminal on a machine without one", terminal, "", "unset"},
		{"another agent", "/run/user/1000/ssh-agent.sock", "/elsewhere.sock", "/run/user/1000/ssh-agent.sock"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(agents, "ambient"), []byte(c.ambient), 0o600); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", "-c", resumeScript, "sh", "sh", "-c", `printf %s "${SSH_AUTH_SOCK-unset}"`)
			cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+c.sock)
			out, err := cmd.Output()
			if err != nil || string(out) != c.want {
				t.Errorf("SSH_AUTH_SOCK = %q, %v, want %q", out, err, c.want)
			}
		})
	}
}

func TestCodexsCopyOfTheHandoffSkillIsThePlugins(t *testing.T) {
	plugin, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "plugin", "skills", "handoff", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(plugin) != handoffSkill {
		t.Error("internal/harness/codex/handoff.md differs from plugin/skills/handoff/SKILL.md; copy the plugin's over it")
	}
}
