package claude

import "testing"

func TestOnlyASessionStartedWithClaudeInATerminalCanMove(t *testing.T) {
	for entrypoint, movable := range map[string]bool{"cli": true, "claude-desktop": false, "sdk-cli": false, "claude-vscode": false, "": false} {
		s, err := H.Decode([]byte(`{"entrypoint":"` + entrypoint + `"}`))
		if err != nil {
			t.Fatal(err)
		}
		if got := s.Refusal == ""; got != movable {
			t.Errorf("entrypoint %q: movable %v, want %v (%q)", entrypoint, got, movable, s.Refusal)
		}
	}
}
