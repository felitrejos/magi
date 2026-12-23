package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/felitrejos/magi/remote/internal/harness"
)

const fakeMagiBuild = `#!/bin/sh
v=$(readlink "$0" 2>/dev/null || basename "$0")
echo "magi ${v#magi-}"
`

func fakeRelease(t *testing.T, versions ...string) (dir string, sum [32]byte) {
	t.Helper()
	dir, build := t.TempDir(), t.TempDir()
	must(t, os.WriteFile(filepath.Join(build, "magi"), []byte(fakeMagiBuild), 0o755))
	archive := filepath.Join(build, "magi.tar.gz")
	if out, err := exec.Command("tar", "-czf", archive, "-C", build, "magi").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(archive)
	must(t, err)
	for _, version := range versions {
		must(t, os.WriteFile(filepath.Join(dir, archiveName(version)), data, 0o644))
	}
	return dir, sha256.Sum256(data)
}

func archiveName(version string) string {
	return fmt.Sprintf("magi_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
}

func TestThePluginFetchesAndChecksItsBinary(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	launcher, err := os.ReadFile(filepath.Join("..", "plugin", "bin", "magi"))
	must(t, err)
	release, sum := fakeRelease(t, "9.9.7", "9.9.8", "9.9.9")
	for _, p := range []string{filepath.Join(dir, "plugin", "bin"), filepath.Join(dir, "plugin", ".claude-plugin")} {
		must(t, os.MkdirAll(p, 0o755))
	}
	must(t, os.WriteFile(filepath.Join(dir, "plugin", "bin", "magi"), launcher, 0o755))
	run := func(version, checksums string) (string, error) {
		t.Helper()
		must(t, os.WriteFile(filepath.Join(dir, "plugin", ".claude-plugin", "plugin.json"), []byte(`{"name": "magi", "version": "`+version+`"}`), 0o644))
		must(t, os.WriteFile(filepath.Join(release, "magi_"+version+"_checksums.txt"), []byte(checksums), 0o644))
		cmd := exec.Command(filepath.Join(dir, "plugin", "bin", "magi"), "version")
		cmd.Env = append(os.Environ(), "HOME="+home, "MAGI_RELEASE_URL=file://"+release, "MAGI_VERSION=")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for version, checksums := range map[string]string{"9.9.7": "", "9.9.8": strings.Repeat("0", 64) + "  " + archiveName("9.9.8") + "\n"} {
		if out, err := run(version, checksums); err == nil || !strings.Contains(out, "doesn't match its checksum") {
			t.Fatalf("checksums %q: %q, %v", checksums, out, err)
		}
		if _, err := os.Stat(filepath.Join(home, ".magi", "bin", "magi-"+version)); !os.IsNotExist(err) {
			t.Fatalf("a download with checksums %q was installed", checksums)
		}
	}
	if out, err := run("9.9.9", fmt.Sprintf("%x  %s\n", sum, archiveName("9.9.9"))); err != nil || out != "magi 9.9.9\n" {
		t.Fatalf("a good checksum: %q, %v", out, err)
	}
	if link, err := os.Readlink(filepath.Join(home, ".magi", "bin", "magi")); err != nil || link != "magi-9.9.9" {
		t.Errorf("the stable link = %q, %v", link, err)
	}
}

func TestEveryPluginRunsMagisLauncherAtTheClaudeCodePluginsVersion(t *testing.T) {
	type server struct {
		Command        string
		Args           []string
		EnvVars        []string `json:"env_vars"`
		ToolTimeoutSec int      `json:"tool_timeout_sec"`
		TimeoutSeconds int
	}
	var claude, codex, agy, agyConfig struct {
		Version    string
		McpServers map[string]server
	}
	for file, v := range map[string]any{".claude-plugin/plugin.json": &claude, ".codex-plugin/plugin.json": &codex, ".antigravity-plugin/plugin.json": &agy, "mcp_config.json": &agyConfig} {
		data, err := os.ReadFile(filepath.Join("..", "plugin", file))
		must(t, err)
		must(t, json.Unmarshal(data, v))
	}
	for name, v := range map[string]string{"Codex": codex.Version, "Antigravity": agy.Version} {
		if v == "" || v != claude.Version {
			t.Errorf("the %s plugin is version %q and the Claude Code plugin %q; release them together", name, v, claude.Version)
		}
	}
	c := codex.McpServers["magi"]
	if c.Command != "sh" || len(c.Args) != 2 || c.Args[0] != "-c" || !strings.Contains(c.Args[1], "/magi/magi/"+claude.Version+"/bin/magi\" mcp --harness codex") {
		t.Errorf("the Codex plugin's server runs %s %q, not its own launcher at version %s", c.Command, c.Args, claude.Version)
	}
	if !slices.Contains(c.EnvVars, harness.DelegateVar) || !slices.Contains(c.EnvVars, "SSH_AUTH_SOCK") {
		t.Errorf("the Codex plugin passes magi only %q; a delegated Codex's magi needs %s, and magi's ssh needs SSH_AUTH_SOCK", c.EnvVars, harness.DelegateVar)
	}
	a := agyConfig.McpServers["magi"]
	if a.Command != "sh" || !slices.Equal(a.Args, []string{"${PLUGIN_ROOT}/bin/magi", "mcp", "--harness", "agy"}) {
		t.Errorf("the Antigravity plugin's server runs %s %q, not its own launcher; agy expands ${PLUGIN_ROOT} only in args", a.Command, a.Args)
	}
	if c.ToolTimeoutSec != 900 || a.TimeoutSeconds != 900 {
		t.Errorf("the plugins give magi's tools %d s in Codex and %d s in Antigravity; setup_machine can take 10 minutes, so both need 900", c.ToolTimeoutSec, a.TimeoutSeconds)
	}
}
