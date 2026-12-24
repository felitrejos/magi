//go:build contract

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
)

// codexHome is a Codex home whose magi marketplace is this checkout, and
// magi, which the plugin's launcher runs as its own version instead of
// downloading that release.
func codexHome(t *testing.T, magi string) (string, *sh.Local) {
	t.Helper()
	if _, err := exec.LookPath("codex"); err != nil {
		t.Fatal("codex isn't installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	bin := filepath.Join(home, ".magi", "bin")
	must(t, os.MkdirAll(filepath.Join(home, ".codex"), 0o755))
	must(t, os.MkdirAll(bin, 0o755))
	repo, err := filepath.Abs("..")
	must(t, err)
	must(t, os.WriteFile(filepath.Join(bin, "magi-"+pluginVersion(t)), []byte(magi), 0o755))
	t.Setenv("MAGI_VERSION", "")
	if out, err := exec.Command("codex", "plugin", "marketplace", "add", repo).CombinedOutput(); err != nil {
		t.Fatalf("adding this checkout as Codex's magi marketplace: %v\n%s", err, out)
	}
	local, err := sh.NewLocal(context.Background())
	must(t, err)
	return home, local
}

func pluginVersion(t *testing.T) string {
	t.Helper()
	var plugin struct{ Version string }
	data, err := os.ReadFile(filepath.Join("..", "plugin", ".claude-plugin", "plugin.json"))
	if err == nil {
		err = json.Unmarshal(data, &plugin)
	}
	must(t, err)
	return plugin.Version
}

func TestContractCodexInstallsMagisPlugin(t *testing.T) {
	home, local := codexHome(t, fakeMagiBuild)
	config := func() string {
		data, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
		return string(data)
	}

	if note, err := codex.H.Install(local, "dev"); err != nil || !strings.Contains(note, "Installed the magi plugin in Codex") {
		t.Fatalf("Install = %q, %v", note, err)
	}
	if note, err := codex.H.Install(local, "dev"); err != nil || note != "" {
		t.Errorf("Install again = %q, %v", note, err)
	}
	if runs, err := codex.H.Check(local); err != nil || runs != "magi "+pluginVersion(t)+" through its plugin" {
		t.Errorf("Check = %q, %v", runs, err)
	}
	copyDir := filepath.Join(home, ".magi", "tasks", "t1", "checkout", `R&D "a" b`)
	must(t, os.MkdirAll(copyDir, 0o755))
	physical, err := filepath.EvalSymlinks(copyDir)
	must(t, err)
	trusted := "\n[projects." + quoteTOML(physical) + "]\ntrust_level = \"trusted\"\n"
	must(t, os.WriteFile(filepath.Join(home, ".codex", "config.toml"), []byte(config()+trusted), 0o644))
	for range 2 {
		if err := codex.H.ForgetCopy(local, copyDir); err != nil || strings.Contains(config(), "trust_level") {
			t.Errorf("ForgetCopy = %v; config:\n%s", err, config())
		}
	}
	for range 2 {
		if _, err := codex.H.Uninstall(local); err != nil {
			t.Errorf("Uninstall = %v", err)
		}
	}
	if _, err := codex.H.Check(local); err == nil || !strings.Contains(err.Error(), "isn't installed in Codex") {
		t.Errorf("Check after Uninstall = %v", err)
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
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "codex", "exec", "--skip-git-repo-check",
		"-c", "analytics.enabled=false",
		"-c", `model_providers.nowhere={name="nowhere",base_url="http://127.0.0.1:9/v1",wire_api="responses",request_max_retries=0,stream_max_retries=0}`,
		"-c", "model_provider=nowhere", "-c", "model=none", "hi")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "MAGI_DELEGATE=1", "REX_RUNTIME_DIR=/rex", "SSH_AUTH_SOCK=/agent.sock", "MAGI_NOT_LISTED=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	defer cmd.Wait()
	defer syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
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

// The model is a local stand-in that always asks to run a command outside the sandbox.
func TestContractCodexSaysWhenAThreadWaitsOnTheUser(t *testing.T) {
	x := rexServer(t)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, event := range []string{
			`{"type":"response.created","response":{"id":"r1"}}`,
			`{"type":"response.output_item.done","item":{"type":"function_call","call_id":"c1","name":"exec_command","arguments":"{\"cmd\":\"true\",\"sandbox_permissions\":\"require_escalated\",\"justification\":\"Go on?\"}"}}`,
			`{"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}}`,
		} {
			fmt.Fprintf(w, "data: %s\n\n", event)
		}
	}))
	defer model.Close()
	work, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	home := filepath.Join(x.Machine.Home(), ".codex")
	t.Setenv("CODEX_HOME", home)
	must(t, os.MkdirAll(home, 0o755))
	must(t, os.WriteFile(filepath.Join(home, "config.toml"), []byte(`model = "none"
model_provider = "local"
approval_policy = "on-request"
sandbox_mode = "read-only"
analytics.enabled = false
features.plugins = false
[model_providers.local]
name = "local"
base_url = "`+model.URL+`/v1"
wire_api = "responses"
[projects.`+quoteTOML(work)+`]
trust_level = "trusted"
`), 0o644))
	defer func() {
		for _, name := range []string{"daemon-updater.pid", "daemon.pid"} {
			var process struct{ PID int }
			if data, err := os.ReadFile(filepath.Join(home, "app-server-daemon", name)); err == nil && json.Unmarshal(data, &process) == nil && process.PID > 1 {
				syscall.Kill(process.PID, syscall.SIGKILL)
			}
		}
	}()

	for _, command := range [][]string{{"codex", "--", "hi"}, {"codex", "--no-daemon", "--", "hi"}} {
		tab, err := x.Start("codex", "hi", work, append([]string{"env", "CODEX_HOME=" + home}, command...), true)
		must(t, err)
		status := func(want string) {
			t.Helper()
			var got []harness.Session
			for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
				got, _ = codex.H.Live(x.Machine)
				if len(got) > 0 {
					newest := slices.MaxFunc(got, func(a, b harness.Session) int { return cmp.Compare(a.TurnAt, b.TurnAt) })
					if newest.Status+waitingOn(newest) == want {
						return
					}
				}
			}
			screen, _ := exec.Command("rex", "capture", "-b", tab.Block, "--trim").Output()
			says, _ := exec.Command("rex", "block", "call", "-b", tab.Block, "program_status").Output()
			t.Fatalf("%q lists %+v, want it %s; Rex says %s\n%s", command, got, want, says, screen)
		}
		status("waiting (permission)")
		must(t, exec.Command("rex", "send-key", "-b", tab.Block, "escape").Run())
		status("idle")
		must(t, x.Discard(tab))
	}
}
