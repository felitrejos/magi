package semver

import "testing"

func TestAVersionIsReadFromTheStartOfTheText(t *testing.T) {
	for text, want := range map[string]Version{"2.1.300 (Claude Code)": {2, 1, 300}, "0.174.0": {0, 174, 0}} {
		if got, ok := Parse(text); !ok || got != want {
			t.Errorf("Parse(%q) = %v, %v, want %v", text, got, ok, want)
		}
	}
	for _, text := range []string{"", "dev", "1.2", "1.x.3", "codex-cli 0.174.0"} {
		if got, ok := Parse(text); ok {
			t.Errorf("Parse(%q) = %v, want no version", text, got)
		}
	}
}

func TestOnlyAnOlderReleaseIsOlder(t *testing.T) {
	for _, c := range []struct {
		installed, current string
		want               bool
	}{
		{"1.9.9", "1.10.0", true},
		{"1.10.0", "1.10.0", false},
		{"2.0.0", "1.10.0", false},
		{"1.0.0", "dev", false},
		{"dev", "1.0.0", false},
	} {
		if got := Older(c.installed, c.current); got != c.want {
			t.Errorf("Older(%q, %q) = %v, want %v", c.installed, c.current, got, c.want)
		}
	}
}
