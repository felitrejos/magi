//go:build contract

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func TestContractCodexRegistersMagiInItsConfig(t *testing.T) {
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal("codex isn't installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	bin := filepath.Join(home, ".magi", "bin")
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "magi-9.9.9"), []byte(fakeMagiBuild), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("magi-9.9.9", filepath.Join(bin, "magi")); err != nil {
		t.Fatal(err)
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	config := func() string {
		data, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
		return string(data)
	}

	if note, err := codex.H.Install(local, "dev"); err != nil || !strings.Contains(note, "Registered magi") {
		t.Fatalf("Install = %q, %v", note, err)
	}
	if note, err := codex.H.Install(local, "dev"); err != nil || note != "" {
		t.Errorf("Install again = %q, %v; config:\n%s", note, err, config())
	}
	if runs, err := codex.H.Check(local); err != nil || runs != "magi 9.9.9 through its config" {
		t.Errorf("Check = %q, %v; config:\n%s", runs, err, config())
	}
	copyDir := filepath.Join(home, ".magi", "tasks", "t1", "checkout", "a b")
	trusted := "\n[projects." + quoteTOML(copyDir) + "]\ntrust_level = \"trusted\"\n"
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config()+trusted), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := codex.H.ForgetCopy(local, copyDir); err != nil || strings.Contains(config(), "trust_level") {
			t.Errorf("ForgetCopy = %v; config:\n%s", err, config())
		}
	}
	if _, err := codex.H.Check(local); err != nil {
		t.Errorf("forgetting a copy changed magi's entry: %v; config:\n%s", err, config())
	}
	for range 2 {
		if _, err := codex.H.Uninstall(local); err != nil {
			t.Errorf("Uninstall = %v", err)
		}
	}
	if _, err := codex.H.Check(local); err == nil || !strings.Contains(err.Error(), "isn't among Codex's MCP servers") {
		t.Errorf("Check after Uninstall = %v; config:\n%s", err, config())
	}
}

func quoteTOML(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}
