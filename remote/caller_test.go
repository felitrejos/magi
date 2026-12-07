package main

import (
	"strings"
	"testing"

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

func TestACodexCallerDelegatesToCodexByDefault(t *testing.T) {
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
