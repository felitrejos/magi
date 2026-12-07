//go:build contract

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func codexHome(t *testing.T, magi string) (string, *sh.Local) {
	t.Helper()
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
	if err := os.WriteFile(filepath.Join(bin, "magi-9.9.9"), []byte(magi), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("magi-9.9.9", filepath.Join(bin, "magi")); err != nil {
		t.Fatal(err)
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return home, local
}

func TestContractCodexRegistersMagiInItsConfig(t *testing.T) {
	home, local := codexHome(t, fakeMagiBuild)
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
	turnedOff := strings.Replace(config(), "tool_timeout_sec = 900", "tool_timeout_sec = 300\nenabled = false", 1)
	if err := os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(turnedOff), 0o644); err != nil {
		t.Fatal(err)
	}
	if note, err := codex.H.Install(local, "dev"); err != nil || !strings.Contains(note, "Registered magi") {
		t.Errorf("Install over a changed entry the user turned off = %q, %v; config:\n%s", note, err, config())
	}
	if runs, err := codex.H.Check(local); err != nil || !strings.Contains(runs, "which is turned off there") {
		t.Errorf("Check after rewriting a turned-off entry = %q, %v; config:\n%s", runs, err, config())
	}
	copyDir := filepath.Join(home, ".magi", "tasks", "t1", "checkout", `R&D "a" b`)
	if err := os.MkdirAll(copyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	physical, err := filepath.EvalSymlinks(copyDir)
	if err != nil {
		t.Fatal(err)
	}
	trusted := "\n[projects." + quoteTOML(physical) + "]\ntrust_level = \"trusted\"\n"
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

const recordingMagi = `#!/bin/sh
if [ "$1" = version ]; then echo "magi 9.9.9"; exit; fi
{ echo "cwd=$(pwd -P)"; env; } > "$HOME/recorded.tmp"
mv "$HOME/recorded.tmp" "$HOME/recorded"
`

// Codex is pointed at a model server on a closed local port, so it starts
// magi's MCP server and never reaches OpenAI.
func TestContractCodexStartsMagiInTheThreadsFolderWithItsVariables(t *testing.T) {
	home, local := codexHome(t, recordingMagi)
	if _, err := codex.H.Install(local, "dev"); err != nil {
		t.Fatal(err)
	}
	work, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "exec", "--skip-git-repo-check",
		"-c", "analytics.enabled=false",
		"-c", `model_providers.nowhere={name="nowhere",base_url="http://127.0.0.1:9/v1",wire_api="responses",request_max_retries=0,stream_max_retries=0}`,
		"-c", "model_provider=nowhere", "-c", "model=none", "hi")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "MAGI_DELEGATE=1", "REX_RUNTIME_DIR=/rex", "SSH_AUTH_SOCK=/agent.sock", "MAGI_NOT_LISTED=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	var recorded []byte
	for ctx.Err() == nil {
		if recorded, err = os.ReadFile(filepath.Join(home, "recorded")); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	got := string(recorded)
	for _, want := range []string{"cwd=" + work + "\n", "MAGI_DELEGATE=1\n", "REX_RUNTIME_DIR=/rex\n", "SSH_AUTH_SOCK=/agent.sock\n", "CODEX_HOME=" + filepath.Join(home, ".codex") + "\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("magi under codex exec lacks %q; it got:\n%s", want, got)
		}
	}
	if strings.Contains(got, "MAGI_NOT_LISTED") {
		t.Errorf("magi got a variable its entry doesn't list:\n%s", got)
	}
}

func quoteTOML(s string) string {
	return `"` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + `"`
}
