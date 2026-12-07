package main

import (
	"strings"
	"testing"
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
