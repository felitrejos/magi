package codex

import (
	"context"
	"errors"
	"os"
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

func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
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

func rollout(t *testing.T, dir, id string, lines ...string) string {
	t.Helper()
	path := filepath.Join(dir, "sessions", "2026", "12", "06", "rollout-2026-12-06T23-41-43-"+id+".jsonl")
	content := `{"timestamp":"2026-12-06T22:41:43.511Z","type":"session_meta","payload":{"id":"` + id + `","timestamp":"2026-12-06T22:41:43.500Z","cwd":"/Users/sam/started","originator":"codex_exec","cli_version":"0.174.0","source":"cli","history_mode":"paginated","base_instructions":{"text":"You are Codex."}}}` + "\n"
	for _, line := range lines {
		content += line + "\n"
	}
	write(t, path, content)
	return path
}

func hold(t *testing.T, dir, id string) {
	t.Helper()
	path := filepath.Join(dir, "thread-writer-locks", id+".lock")
	write(t, path, "")
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { file.Close() })
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
}

const (
	started  = `{"timestamp":"2026-12-06T22:41:44.119Z","ordinal":1,"type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`
	context1 = `{"timestamp":"2026-12-06T22:41:44.200Z","ordinal":2,"type":"turn_context","payload":{"turn_id":"t1","cwd":"/Users/sam/code/shop \"v2\"","approval_policy":"on-request"}}`
	complete = `{"timestamp":"2026-12-06T22:41:46.994Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}`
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
	want := harness.Session{Harness: "codex", ID: running, Name: `Fix the "cart"`, Cwd: "/Users/sam/code/shop", Status: "busy", StatusAt: time.Date(2026, 12, 6, 22, 42, 10, 500e6, time.UTC).UnixMilli(), Refusal: refusal}
	if len(sessions) != 1 || sessions[0] != want {
		t.Fatalf("Live listed %+v, want only %+v", sessions, want)
	}
}

func TestLiveReadsAThreadBeforeItsFirstTurn(t *testing.T) {
	dir := home(t)
	rollout(t, dir, running)
	hold(t, dir, running)

	sessions, err := H.Live(local(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Cwd != "/Users/sam/started" || sessions[0].Status != "idle" || sessions[0].StatusAt != 0 {
		t.Fatalf("Live listed %+v, want the idle thread in the folder it started in", sessions)
	}
}

func TestLiveFoldsAnEscapedFolderBackAndEndsATurnOnAbort(t *testing.T) {
	dir := home(t)
	rollout(t, dir, running, started, context1, `{"timestamp":"2026-12-06T22:41:45.000Z","type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`)
	hold(t, dir, running)

	sessions, err := H.Live(local(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Cwd != `/Users/sam/code/shop "v2"` || sessions[0].Status != "idle" {
		t.Fatalf("Live listed %+v, want the idle thread in the quoted folder", sessions)
	}
}

func TestLiveFindsTheLatestTurnBehindALongReply(t *testing.T) {
	dir := home(t)
	long := `{"timestamp":"2026-12-06T22:41:45.000Z","type":"response_item","payload":{"type":"message","content":"` + strings.Repeat("x", 1000) + `"}}`
	lines := []string{started, context1, complete}
	for range 300 {
		lines = append(lines, long)
	}
	rollout(t, dir, running, append(lines, `{"timestamp":"2026-12-06T22:42:10.500Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}`)...)
	hold(t, dir, running)

	sessions, err := H.Live(local(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].Cwd != `/Users/sam/code/shop "v2"` || sessions[0].Status != "busy" || sessions[0].StatusAt != time.Date(2026, 12, 6, 22, 42, 10, 500e6, time.UTC).UnixMilli() {
		t.Fatalf("Live listed %+v, want the busy thread in the folder of its last turn context", sessions)
	}
}

func TestTheWatcherRereadsAThreadOnlyWhenItChanges(t *testing.T) {
	dir := home(t)
	path := rollout(t, dir, running, started, context1)
	hold(t, dir, running)
	index := filepath.Join(dir, "session_index.jsonl")
	write(t, index, "")
	reply := `{"timestamp":"2026-12-06T22:41:45.000Z","ordinal":3,"type":"response_item","payload":{"type":"message","content":"` + strings.Repeat("x", 1000) + `"}}`
	out, err := sh.Run(local(t), ThreadFunctions+`
for tick in 0 1 2 3 4; do
  before=${codex_seen-}
  codex_watch $tick
  if [ "${codex_seen-}" != "$before" ]; then
    if [ -z "$codex" ]; then echo none; else printf '%s' "$codex" | sed 's/^codex //'; fi
  else
    echo same
  fi
  case $tick in
    0) i=0; while [ $i -lt 300 ]; do printf '%s\n' "$5" >> "$1"; i=$((i + 1)); done; printf '%s\n' "$2" >> "$1" ;;
    1) printf '%s\n' "$4" >> "$3" ;;
    3) mv "$1" "$1.archived" ;;
  esac
done`, path, complete, index, `{"id":"`+running+`","thread_name":"Cart","updated_at":"2026-12-06T22:42:00Z"}`, reply)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for line := range strings.Lines(string(out)) {
		s, err := H.Decode([]byte(line))
		switch word := strings.TrimSpace(line); {
		case word == "same" || word == "none":
			got = append(got, word)
		case err != nil:
			t.Fatalf("unreadable line %q: %v", line, err)
		default:
			got = append(got, s.Status+" "+s.Name+" "+s.Cwd)
		}
	}
	shop := ` /Users/sam/code/shop "v2"`
	if want := []string{"busy " + shop, "idle " + shop, "idle Cart" + shop, "same", "none"}; !slices.Equal(got, want) {
		t.Errorf("over five ticks the watcher read %q, want %q", got, want)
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
	if f, err := H.Find(local(t), stopped); err != nil || f.Live != nil {
		t.Fatalf("Find of a thread nothing holds gave %+v, %v", f, err)
	}
	if _, err := H.Find(local(t), "01a24d99-0000-7000-8000-000000000000"); !errors.Is(err, harness.ErrNoSession) {
		t.Fatalf("Find of a missing thread gave %v", err)
	}
}

func TestIsAgentKnowsCodexByItsProgramOrItsPackage(t *testing.T) {
	for _, c := range []struct {
		argv0, script string
		want          bool
	}{
		{"/opt/homebrew/bin/codex", "", true},
		{"node", "/usr/lib/node_modules/@openai/codex/bin/codex.js", true},
		{"node", "/srv/app/server.js", false},
		{"/usr/bin/codexify", "", false},
	} {
		if got := H.IsAgent(c.argv0, c.script); got != c.want {
			t.Errorf("IsAgent(%q, %q) = %v, want %v", c.argv0, c.script, got, c.want)
		}
	}
}
