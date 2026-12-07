package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/codex"
)

func TestWorkSentFromAnUnnamedOrUnknownSessionFallsBack(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	t.Setenv("CLAUDE_PROJECT_DIR", f.local)
	run := func() string {
		t.Helper()
		text, failed := f.call("run_elsewhere", map[string]any{"command": "true", "host": "server"})
		if failed {
			t.Fatal(text)
		}
		return text
	}

	f.parent = sleeping(t)
	f.register(f.home, f.parent, `"sessionId":"07f37932"`)
	if text := run(); !strings.Contains(text, `tab "`+f.machine().Name()+` ← api"`) {
		t.Errorf("from an unnamed session:\n%s", text)
	}
	f.parent = sleeping(t)
	if text := run(); !strings.Contains(text, `tab "api · run `) {
		t.Errorf("from no known session:\n%s", text)
	}
}

func TestWorkSentFromACodexThreadIsLabelledAndFollowedWithTaskStatus(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	thread := "01a24d85-2721-7c92-886e-359cffbaaa50"
	f.codexThread(f.home, thread, f.local, true)
	f.agent = codex.H
	run := func() string {
		t.Helper()
		text, failed := f.call("run_elsewhere", map[string]any{"command": "true", "host": "server", "dir": f.local})
		if failed {
			t.Fatal(text)
		}
		return text
	}

	f.meta = map[string]any{"threadId": thread}
	if text := run(); !strings.Contains(text, `tab "`+f.machine().Name()+` ← api"`) || !strings.Contains(text, "check on task ") || strings.Contains(text, "magi tasks wait") {
		t.Errorf("from a Codex thread:\n%s", text)
	}
	f.meta = map[string]any{"threadId": "not-a-thread"}
	if text := run(); !strings.Contains(text, `tab "api · run `) {
		t.Errorf("from a call naming no thread:\n%s", text)
	}
}

func TestACodexCallerDelegatesToCodexUnlessItNamesAnotherAgent(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("codex", fakeDelegateCodex)
	f.agent = codex.H
	text, failed := f.call("delegate", map[string]any{"task": "first", "host": "server", "dir": f.local})
	if failed {
		t.Fatal(text)
	}
	id := strings.Fields(strings.TrimPrefix(text, "Started task "))[0]
	if r := f.waitForTask(id); r.Task.Harness != codex.H.Name() || !strings.Contains(f.read(f.home, "codex-calls"), "exec") {
		t.Errorf("the task ran with %q; codex calls:\n%s", r.Task.Harness, f.read(f.home, "codex-calls"))
	}
	collectTask(id, true)
}

func TestASessionTaskFromCodexStartsCodexAndForgetsTheCopysTrust(t *testing.T) {
	f := newFixture(t)
	f.taskHost()
	f.tool("codex", strings.Replace(fakeCodex, `echo "codex-cli $MAGI_FAKE_CODEX_VERSION"`, `if [ "$1" = --no-daemon ]; then
  printf '%s\n' "$@" > "$HOME/codex-args"
  while [ ! -f "$HOME/quit" ]; do sleep 0.1; done
  printf done > session.txt
  exit
fi
echo "codex-cli $MAGI_FAKE_CODEX_VERSION"`, 1))
	s := f.task(TaskSpec{Kind: kindSession, Harness: "codex", From: codex.H, Prompt: "hello there"})
	if text := describeStarted(s, "test", waits{}); !strings.Contains(text, "Codex there first asks whether to trust the copy's folder") {
		t.Errorf("start report:\n%s", text)
	}
	if !waitForFile(t, filepath.Join(f.home, "codex-args"), 10*time.Second) {
		t.Fatal("codex didn't start")
	}
	if got := f.read(f.home, "codex-args"); got != "--no-daemon\n--\nhello there\n" {
		t.Errorf("codex args = %q", got)
	}
	f.write(f.home, "quit", "")
	f.waitForTask(s.Task.ID)
	r, err := collectTask(s.Task.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.git(f.local, "diff", "--name-only", s.Task.Base, r.Task.Outcome.Branch); got != "session.txt" {
		t.Errorf("the branch changes %q", got)
	}
	if writes := f.read(f.home, "codex-writes"); !strings.Contains(writes, `"keyPath":"projects.\"`+s.Task.Checkout+`\"","value":null,"mergeStrategy":"replace"`) {
		t.Errorf("Codex's trust in the copy wasn't removed; writes:\n%s", writes)
	}
}
