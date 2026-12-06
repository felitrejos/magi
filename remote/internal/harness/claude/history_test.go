package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func local(t *testing.T) *sh.Local {
	t.Helper()
	l, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestSessionFilesFindTheSidecarAndExplainAMissingTranscript(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "s1.jsonl", "{}")
	write(t, dir, "s1/subagents/a.jsonl", "{}")
	set, err := sessionFiles(local(t), filepath.Join(dir, "s1.jsonl"))
	if err != nil || strings.Join(set.Files, ",") != "s1.jsonl,s1" || !set.Subagents {
		t.Fatalf("set = %+v, %v", set, err)
	}
	for _, missing := range []string{filepath.Join(dir, "gone.jsonl"), filepath.Join(dir, "no-such-project", "s1.jsonl")} {
		if _, err := sessionFiles(local(t), missing); err == nil || !strings.Contains(err.Error(), "isn't there") {
			t.Errorf("a missing transcript %s gave %v", missing, err)
		}
	}
}

func TestMemoryIsMergedNotReplaced(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "memory")
	write(t, from, "MEMORY.md", "- [Deploys](deploys.md) — laptop wording\n- [Style](style.md) — tabs\n")
	write(t, from, "style.md", "tabs")
	write(t, from, "deploys.md", "laptop deploys")
	write(t, to, "MEMORY.md", "- [Deploys](deploys.md) — host wording\n- [Hosts](hosts.md) — names\n")
	write(t, to, "hosts.md", "names")
	write(t, to, "deploys.md", "host deploys, newer")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(to, "deploys.md"), future, future); err != nil {
		t.Fatal(err)
	}

	if err := syncMemory(local(t), from, local(t), to); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(to, "MEMORY.md")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("MEMORY.md there: %v, %v; want it private", info.Mode(), err)
	}
	want := "- [Deploys](deploys.md) — laptop wording\n- [Style](style.md) — tabs\n- [Hosts](hosts.md) — names\n"
	if got := read(t, to, "MEMORY.md"); got != want {
		t.Errorf("MEMORY.md =\n%s\nwant:\n%s", got, want)
	}
	if got := read(t, to, "style.md") + "|" + read(t, to, "hosts.md") + "|" + read(t, to, "deploys.md"); got != "tabs|names|host deploys, newer" {
		t.Errorf("memory files = %q", got)
	}
}

func TestProjectSlugMatchesClaudeFolderNames(t *testing.T) {
	for dir, want := range map[string]string{
		"/home/me/developer/acme/api-server": "-home-me-developer-acme-api-server",
		"/home/me/café":                      "-home-me-caf-",
		"/home/me/a😀b":                       "-home-me-a--b",
	} {
		got, err := projectSlug(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("projectSlug(%q) = %q, want %q", dir, got, want)
		}
	}
}
