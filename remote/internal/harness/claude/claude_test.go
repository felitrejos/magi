package claude

import "testing"

func TestATaskResultIsTheSessionClaudeStartedAndItsResult(t *testing.T) {
	const session = "0b7c1a9e-1f2d-4e5a-9c3b-8d7e6f5a4b3c"
	start := `{"type":"system","subtype":"init","session_id":"` + session + `"}` + "\n"
	for _, c := range []struct{ name, log, session, message string }{
		{"finished", start + `{"type":"result","subtype":"success","num_turns":3,"total_cost_usd":0.12,"result":"Done."}` + "\n", session, "Done.\n\n(3 turns, $0.12)"},
		{"stopped", start + `{"type":"result","subtype":"error_max_turns","is_error":true,"num_turns":9,"total_cost_usd":1.5,"result":"Ran out."}` + "\n", session, "Claude stopped with error_max_turns after 9 turns ($1.50). Ran out."},
		{"setup output only", `{"session_id":"` + session + `"}` + "\nnpm ERR! missing script\n", "", ""},
	} {
		if got, message := H.TaskResult([]byte(c.log)); got != c.session || message != c.message {
			t.Errorf("%s: session %q, message %q; want %q, %q", c.name, got, message, c.session, c.message)
		}
	}
}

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
