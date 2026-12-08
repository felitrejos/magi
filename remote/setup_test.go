package main

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/codex"
)

const fakeClaudeToSetUp = "#!/bin/sh\n" + fakeAgents + `case "$1 $2" in
  "auth status")
    if [ -f "$HOME/logged-out" ]; then echo '{"loggedIn":false,"authMethod":"none"}'; exit 1; fi
    if [ -f "$HOME/api-key" ]; then echo '{"loggedIn":true,"authMethod":"api_key","apiProvider":"firstParty","storedClaudeAiLogin":true}'; exit; fi
    if [ -f "$HOME/bedrock" ]; then echo '{"loggedIn":true,"authMethod":"none","apiProvider":"bedrock","storedClaudeAiLogin":true}'; exit; fi
    echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","storedClaudeAiLogin":true}'; exit ;;
  "auth login")
    echo "$*"
    i=0
    while [ ! -f "$HOME/login-ended" ] && [ $i -lt 600 ]; do sleep 0.1; i=$((i + 1)); done
    exit ;;
  "plugin list")
    if [ -d "$HOME/magi-plugin" ]; then printf '[{"id":"magi@magi","version":"1.0.0","enabled":true,"installPath":"%s"}]\n' "$HOME/magi-plugin"; else echo '[]'; fi
    exit ;;
  "plugin marketplace") echo "$*" >> "$HOME/claude-calls"; echo '[]'; exit ;;
  "plugin update") echo "$*" >> "$HOME/claude-calls"; exit ;;
  "plugin install")
    echo "$*" >> "$HOME/claude-calls"
    mkdir -p "$HOME/magi-plugin/bin"
    printf '#!/bin/sh\necho magi ${MAGI_VERSION:-9.9.9}\n' > "$HOME/magi-plugin/bin/magi"
    chmod +x "$HOME/magi-plugin/bin/magi"
    exit ;;
esac
echo "unexpected claude $*" >&2
exit 1
`

func TestSetupMachineSetsUpTheOtherMachineAndChecksBoth(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.tool("claude", fakeClaudeToSetUp)
	if err := os.MkdirAll(filepath.Join(server, "code"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(f.rexState("hosts", "server")); err != nil {
		t.Fatal(err)
	}
	setup := map[string]any{"host": "server", "ssh": "fakehost", "local_roots": []string{"~/laptop"}}

	for down, want := range map[string]string{"": "Network is unreachable", "Host key verification failed.\n": "doesn't know fakehost's host key"} {
		f.write(f.home, "ssh-down", down)
		if text, failed := f.call("setup_machine", setup); failed || !strings.Contains(text, want) || !strings.Contains(text, "setup_machine again") {
			t.Fatalf("with ssh failing with %q:\n%s", down, text)
		}
	}
	if err := os.Remove(filepath.Join(f.home, "ssh-down")); err != nil {
		t.Fatal(err)
	}
	text, failed := f.call("setup_machine", setup)
	tested := os.Getenv("MAGI_FAKE_CODEX_VERSION")
	for _, want := range []string{
		"Installed Rex on server in ~/.local/bin", "Installed the magi plugin on fakehost",
		"Set up Rex's skill and hook for Claude Code and Codex on server", "Set up Rex's skill and hook for Claude Code and Codex on this machine",
		"✓ Claude Code on server runs magi 9.9.9 through its plugin", "✓ logged in to claude.ai on server",
		"✓ Rex 0.1.0-preview.25 on this machine answers, with API revision 24",
		"✓ Codex " + tested + " on this machine is a version magi was tested with", "✓ Codex " + tested + " on server is a version magi was tested with", "✓ Rex 0.1.0-preview.25 on server answers, with API revision 24", "No check failed, so magi is ready to move sessions between this machine and server.",
		"! magi can't check that Rex on server resumes sessions after it restarts\n      that needs Rex API revision 31 or newer there",
	} {
		if failed || !strings.Contains(text, want) {
			t.Errorf("setup_machine lacks %q:\n%s", want, text)
		}
	}
	if calls := f.read(f.rexState(), "calls"); !strings.Contains(calls, "server install ssh://fakehost --label server --yes\n") || f.read(server, "rex-skill") != "claude\ncodex\n" || f.read(f.home, "rex-skill") != "claude\ncodex\n" {
		t.Errorf("Rex wasn't installed on the server with its skill for both agents on both machines:\n%s", calls)
	}
	if calls := f.read(server, "claude-calls"); !strings.Contains(calls, "plugin marketplace add felitrejos/magi") || !strings.Contains(calls, "plugin install magi@magi") {
		t.Errorf("claude ran on the server with %q", calls)
	}
	started := f.read(f.home, "service-calls")
	if !strings.Contains(started, watchService) {
		t.Errorf("the watcher wasn't started here: %q", started)
	}
	newer := version
	version = "1.1.0"
	t.Cleanup(func() { version = newer })
	f.write(filepath.Join(server, ".claude"), "settings.json", `{"env": {"MAGI_VERSION": "dev"}}`)
	if text, failed := f.call("setup_machine", setup); failed || !strings.Contains(text, "magi watch already runs here") || !strings.Contains(text, "Updated the magi plugin on fakehost") || !strings.Contains(text, "Claude Code on server runs magi dev through its plugin") {
		t.Errorf("checking again with a newer plugin here:\n%s", text)
	}
	if calls := f.read(server, "claude-calls"); !strings.Contains(calls, "plugin marketplace update magi") || !strings.Contains(calls, "plugin update magi@magi") {
		t.Errorf("the older plugin on the server wasn't updated: %q", calls)
	}
	if again := f.read(f.home, "service-calls"); strings.Count(again, "bootstrap")+strings.Count(again, "restart") != 1 {
		t.Errorf("checking again restarted the watcher: %q", again)
	}
	f.write(server, "rex-api", "23")
	text, _ = f.call("setup_machine", setup)
	if calls := f.read(f.rexState(), "calls"); strings.Count(calls, "server install") != 2 || !strings.Contains(text, "✗ Rex 0.1.0-preview.25 on server has API revision 23, and magi needs 24 or newer\n      call setup_machine again, which installs or updates Rex there with rex server install ssh://fakehost") || !strings.Contains(text, "Updated Rex on server") {
		t.Errorf("checking with Rex too old there didn't update it once, or let it pass:\n%s\n%s", calls, text)
	}
	f.write(server, "rex-api", "31")
	f.write(f.home, "rex-api", "31")
	f.write(f.rexState(), "api-server", "31")
	f.write(server, "logged-out", "")
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "✗ Claude Code isn't logged in to claude.ai on server\n      finish the Claude login in the Rex tab that just opened in Rex session magi on fakehost, which no Rex app showed, then call setup_machine again") {
		t.Errorf("logged out on the server:\n%s", text)
	}
	f.write(f.rexState(), "clients.json", rexClients)
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "finish the Claude login in the Rex tab already open in Rex session magi on fakehost, then call") || strings.Count(f.rexWindows(), "claude login") != 1 {
		t.Errorf("asking again while logged out opened another tab:\n%s\n%s", f.rexWindows(), text)
	}
	f.write(server, "rex-status-fails", "")
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "checking or opening the Rex tab for it on server failed") || strings.Count(f.rexWindows(), "claude login") != 1 {
		t.Errorf("a login tab that couldn't be checked wasn't kept, or the failure wasn't said:\n%s\n%s", f.rexWindows(), text)
	}
	endLogin(t, f, server)
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "checking or opening the Rex tab for it on server failed") || slices.ContainsFunc(f.rexFake().Sessions, func(s *fakeSession) bool { return s.Label == "magi" }) {
		t.Errorf("a login tab that couldn't be recorded was left open:\n%s\n%s", f.rexWindows(), text)
	}
	if err := os.Remove(filepath.Join(server, "rex-status-fails")); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "finish the Claude login in the Rex tab that just opened") || strings.Count(f.rexWindows(), "claude login") != 1 {
		t.Errorf("asking again after the login tab ended didn't open one new tab:\n%s\n%s", f.rexWindows(), text)
	}
	if err := os.Rename(filepath.Join(server, "logged-out"), filepath.Join(server, "bedrock")); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "✗ Claude Code on server uses bedrock\n      Remote Control needs") || slices.ContainsFunc(f.rexFake().Sessions, func(s *fakeSession) bool { return s.Label == "magi" }) || f.read(filepath.Join(f.home, ".magi", "logins"), "server.json") != "<missing>" {
		t.Errorf("with Bedrock on the server, the text is wrong, or the magi session or record setup made for the login is still there:\n%s\n%s", f.rexWindows(), text)
	}
	if err := os.Rename(filepath.Join(server, "bedrock"), filepath.Join(server, "api-key")); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "✗ Claude Code on server uses api_key authentication instead of its claude.ai login\n      Remote Control needs that login") {
		t.Errorf("with an API key on the server:\n%s", text)
	}
	if err := os.Remove(filepath.Join(server, "api-key")); err != nil {
		t.Fatal(err)
	}
	service, err := watchServicePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(service); err != nil {
		t.Fatal(err)
	}
	f.tool("launchctl", "#!/bin/sh\necho no >&2\nexit 1\n")
	f.tool("systemctl", "#!/bin/sh\necho no >&2\nexit 1\n")
	if text, failed := f.call("setup_machine", setup); failed || !strings.Contains(text, "✗ magi watch couldn't start here") || !strings.Contains(text, "✓ Rex 0.1.0-preview.25 on server answers, with API revision 31\n  ✓ Rex's resume rule for Claude Code is in force on server\n  ✓ Rex's resume rule for Codex is in force on server") || !strings.Contains(text, "✓ Rex's resume rule for Claude Code is in force on this machine") || strings.Contains(text, "No check failed") || !strings.Contains(text, "Fix what failed above, then call setup_machine again.") {
		t.Errorf("with the watcher failing to start:\n%s", text)
	}
	for _, product := range []string{"Claude Code", "Codex"} {
		off := "rex-" + map[string]string{"Claude Code": "claude", "Codex": "codex"}[product] + "-rule-off"
		f.write(server, off, "")
		if text, _ := f.call("setup_machine", setup); !strings.Contains(text, "! Rex on server has no resume rule for "+product+" in force\n") {
			t.Errorf("with Rex on the server not resuming %s, setup didn't warn about it:\n%s", product, text)
		}
		if err := os.Remove(filepath.Join(server, off)); err != nil {
			t.Fatal(err)
		}
	}
	if saved := f.read(filepath.Join(f.home, ".config", "magi"), "config.toml"); strings.Contains(saved, "secrets") || strings.Contains(saved, "exclude") {
		t.Errorf("setup froze the default secrets and exclude into the config:\n%s", saved)
	}
	h, err := loadHost("server")
	if err != nil || h.SSH != "fakehost" || strings.Join(h.Roots, ",") != "~/code" || strings.Join(h.LocalRoots, ",") != "~/laptop" || path.Base(h.Codex) != "codex" {
		t.Errorf("host = %+v, %v", h, err)
	}
	f.write(f.rexState(), "down", "")
	f.tool("codex", "#!/bin/sh\nif [ \"$1\" = login ]; then exit 1; fi\necho \"codex-cli $MAGI_FAKE_CODEX_VERSION\"\n")
	var checked strings.Builder
	if _, err := doctor(f.machine(), "server", h, &checked); err == nil || !strings.Contains(checked.String(), "✗ Rex isn't answering on server") || !strings.Contains(checked.String(), "! Codex on server isn't logged in") {
		t.Errorf("with Rex down on the server, %v:\n%s", err, checked.String())
	}
}

func TestReinstallingTheWatcherWaitsForTheOldOneToExit(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd only")
	}
	newFixture(t)
	if err := installWatch(io.Discard); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/elsewhere")
	if err := installWatch(io.Discard); err != nil {
		t.Fatalf("reinstalling the watcher while the old one was still exiting: %v", err)
	}
}

func TestUninstallStopsTheWatcherAndRemovesTheBinariesOnly(t *testing.T) {
	f := newFixture(t)
	f.config("local_roots = [\"~/laptop\"]\n")
	if err := installWatch(io.Discard); err != nil {
		t.Fatal(err)
	}
	f.write(f.home, "service-calls", "")
	f.write(filepath.Join(f.home, ".magi", "bin"), "magi-1.0.0", "binary")
	f.write(filepath.Join(f.home, ".magi"), "handoffs.jsonl", "{}\n")
	f.tool("codex", "#!/bin/sh\necho 'config.toml: parse error' >&2\nexit 1\n")
	if text, failed := f.call("uninstall", nil); failed || !strings.Contains(text, "are kept. To finish, the user uninstalls the magi plugin in Claude Code with /plugin") || !strings.Contains(text, "Removing magi from Codex failed, so the user removes it there: ") || strings.Count(text, "\n") != 1 {
		t.Fatalf("uninstall, where Codex can't read its config:\n%s", text)
	}
	service, err := watchServicePath()
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{service, filepath.Join(f.home, ".magi", "bin")} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("%s is still there", gone)
		}
	}
	if f.read(filepath.Join(f.home, ".magi"), "handoffs.jsonl") != "{}\n" || f.read(filepath.Join(f.home, ".config", "magi"), "config.toml") == "<missing>" {
		t.Error("uninstall removed magi's config or state")
	}
	if calls := f.read(f.home, "service-calls"); !strings.Contains(calls, "bootout") && !strings.Contains(calls, "disable --now") {
		t.Errorf("the watcher wasn't stopped: %q", calls)
	}
}

func TestSetupMachineWithoutAHostSetsUpOnlyThisMachine(t *testing.T) {
	f := newFixture(t)
	text, failed := f.call("setup_machine", map[string]any{})
	app := strings.Contains(text, "menu bar app")
	if failed || !strings.Contains(text, "magi watch runs in the background") || strings.Contains(text, "Saved") || strings.Contains(text, "✗") ||
		app != (runtime.GOOS == "darwin") || app && !strings.Contains(text, "This magi is a dev build, so it doesn't install the menu bar app.\n") {
		t.Errorf("setup_machine without a host:\n%s", text)
	}
	service, err := watchServicePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(service); err != nil {
		t.Fatal(err)
	}
	f.tool("launchctl", "#!/bin/sh\necho no >&2\nexit 1\n")
	f.tool("systemctl", "#!/bin/sh\necho no >&2\nexit 1\n")
	if text, _ := f.call("setup_machine", map[string]any{}); !strings.Contains(text, "✗ magi watch couldn't start here") || !strings.Contains(text, "Fix what failed above, then call setup_machine again.") {
		t.Errorf("with the watcher failing to start, setup without a host:\n%s", text)
	}
}

func TestSetupMachineRefusesWSLOnEitherMachine(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.tool("claude", fakeClaudeToSetUp)
	f.tool("uname", "#!/bin/sh\nif [ \"$*\" = -r ] && [ \"$HOME\" = \"$MAGI_TEST_WSL_HOME\" ]; then echo 5.15.153.1-microsoft-standard-WSL2; exit; fi\nexec command -p uname \"$@\"\n")
	for home, who := range map[string]string{f.home: "This machine", server: "server"} {
		t.Setenv("MAGI_TEST_WSL_HOME", home)
		text, failed := f.call("setup_machine", map[string]any{"host": "server", "ssh": "fakehost", "local_roots": []string{"~/laptop"}})
		if failed || !strings.HasPrefix(text, who+" runs in WSL (kernel 5.15.153.1-microsoft-standard-WSL2), which magi doesn't support") {
			t.Errorf("with WSL in %s:\n%s", home, text)
		}
		if _, err := loadHost("server"); err == nil {
			t.Errorf("with WSL in %s the machine was saved", home)
		}
	}
}

func TestSetupMachineSavesNothingWithAnExcludeMagiCantUse(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.tool("claude", fakeClaudeToSetUp)
	f.write(filepath.Join(server, "code"), "x", "")
	f.config("exclude = [\"build/cache\"]\n")
	if text, failed := f.call("setup_machine", map[string]any{"host": "server", "ssh": "fakehost", "local_roots": []string{"~/laptop"}}); !failed || !strings.Contains(text, `"build/cache"`) {
		t.Errorf("setup with a bad exclude:\n%s", text)
	}
	if saved := f.read(filepath.Join(f.home, ".config", "magi"), "config.toml"); strings.Contains(saved, "server") {
		t.Errorf("setup saved the machine anyway:\n%s", saved)
	}
}

func TestMagiReachesItsMachinesAtTheirRexHostsSSHEndpoints(t *testing.T) {
	f := newFixture(t)
	f.rexHost("ported", "https://ported.tail1.ts.net", "ssh://me@fakehost:2222/run/rex.sock")
	f.rexHost("web", "https://web.tail1.ts.net")
	f.config("[hosts.server]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n[hosts.ported]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n[hosts.web]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n[hosts.gone]\nclaude = \"claude\"\nroots = [\"~/developer\"]\n")
	h, err := loadHost("ported")
	if err != nil || h.SSH != "me@fakehost:2222" {
		t.Fatalf("ported = %+v, %v", h, err)
	}
	for _, host := range []Host{h, {SSH: "me@[fd00::1]:2200"}} {
		if _, err := newRemote(context.Background(), host); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.read(f.home, "ssh-ports"); got != "me@fakehost 2222\nme@fd00::1 2200\n" {
		t.Errorf("ssh wasn't given each endpoint's host and port: %q", got)
	}
	f.probesEach(nil, quietLinux)
	text, failed := f.call("machines", nil)
	for _, want := range []string{
		"- server (ssh fakehost): reachable",
		"- ported (ssh me@fakehost:2222): reachable",
		"- gone: CAN'T BE USED: gone isn't a machine magi can reach: it isn't one of your Rex hosts",
		"- web: CAN'T BE USED: web has no ssh:// endpoint in Rex, only https://web.tail1.ts.net, and magi needs one",
	} {
		if failed || !strings.Contains(text, want) {
			t.Errorf("machines lacks %q:\n%s", want, text)
		}
	}
	if text, failed := f.call("sessions", nil); failed || !strings.Contains(text, "gone: not reachable (gone isn't a machine magi can reach: it isn't one of your Rex hosts") {
		t.Errorf("sessions doesn't say why gone was left out:\n%s", text)
	}
	if text, failed := f.call("setup_machine", map[string]any{"host": "web"}); failed || !strings.Contains(text, "rex hosts edit web") || strings.Contains(f.read(f.rexState(), "calls"), "server install") {
		t.Errorf("setting up a Rex host without an ssh endpoint:\n%s", text)
	}
	f.write(f.rexState(), "down", "")
	if text, failed := f.call("sessions", nil); failed || !strings.Contains(text, "server: not reachable (magi's machines are your Rex hosts, and listing them failed") {
		t.Errorf("with Rex down here, sessions:\n%s", text)
	}
}

func endLogin(t *testing.T, f *fixture, server string) {
	t.Helper()
	_, block := f.blockIn("magi", "claude login")
	eventually(5*time.Second, func() bool {
		return strings.Contains(f.read(f.rexState("blocks", block), "log"), "auth login --claudeai")
	})
	if login := f.read(f.rexState("blocks", block), "log"); !strings.Contains(login, "auth login --claudeai") {
		t.Errorf("the login tab runs %q", login)
	}
	f.write(server, "login-ended", "")
	defer os.Remove(filepath.Join(server, "login-ended"))
	if !eventually(5*time.Second, func() bool { return f.read(f.rexState("blocks", block), "exited") != "<missing>" }) {
		t.Fatalf("the login tab didn't end:\n%s", f.read(f.rexState("blocks", block), "log"))
	}
}

func TestSetupWorksWhereOnlyCodexIsInstalled(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	if err := os.Remove(filepath.Join(f.home, "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(server, "code"), 0o755); err != nil {
		t.Fatal(err)
	}
	if text, failed := f.call("setup_machine", nil); failed || !strings.Contains(text, "Set up Rex's skill and hook for Codex on this machine") || !strings.Contains(text, "Registered magi as an MCP server in Codex's config on "+f.machine().Name()) || strings.Contains(text, "Claude Code") {
		t.Errorf("setting up only this machine, with only Codex:\n%s", text)
	}
	text, failed := f.call("setup_machine", map[string]any{"host": "server", "local_roots": []string{"~/laptop"}})
	for _, want := range []string{
		"Set up Rex's skill and hook for Codex on server",
		"Codex on server asks to trust Rex's hook before it first runs it, and again if Rex changes it; magi never trusts it for you.",
		"No check failed, so magi is ready to move sessions between this machine and server.",
	} {
		if failed || !strings.Contains(text, want) {
			t.Errorf("setup_machine lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "Claude Code") || strings.Contains(text, "plugin") {
		t.Errorf("setting up a machine with only Codex mentions Claude Code or its plugin:\n%s", text)
	}
	if h, err := loadHost("server"); err != nil || h.Claude != "" || path.Base(h.Codex) != "codex" {
		t.Errorf("host = %+v, %v", h, err)
	}
	if f.read(server, "rex-skill") != "codex\n" {
		t.Errorf("Rex's skill on the server was set up for %q, want Codex", f.read(server, "rex-skill"))
	}
	skill, err := os.ReadFile(filepath.Join("..", "plugin", "skills", "handoff", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	skills := func(home string) string { return filepath.Join(home, ".agents", "skills", "magi-handoff") }
	for _, home := range []string{f.home, server} {
		if got := f.read(skills(home), "SKILL.md"); got != string(skill) {
			t.Errorf("the handoff skill for Codex in %s is %q", home, got)
		}
		entry := f.read(home, "codex-mcp.json")
		if !strings.Contains(entry, `"command":"`+home+`/.magi/bin/magi","args":["mcp","--harness","codex"],"env_vars":["SSH_AUTH_SOCK",`) || !strings.Contains(entry, `"tool_timeout_sec":900.0`) {
			t.Errorf("magi's entry in Codex's config in %s: %s", home, entry)
		}
	}
	for _, want := range []string{"Registered magi as an MCP server in Codex's config on fakehost", "✓ Codex on server runs magi dev through its config", "✓ Codex on this machine runs magi dev through its config"} {
		if !strings.Contains(text, want) {
			t.Errorf("setup_machine lacks %q:\n%s", want, text)
		}
	}
	tested := os.Getenv("MAGI_FAKE_CODEX_VERSION")
	t.Setenv("MAGI_FAKE_CODEX_VERSION", "9.9.9")
	if text, failed := f.call("setup_machine", map[string]any{"host": "server"}); failed || !strings.Contains(text, "doesn't move them until then") || !strings.Contains(text, "No check failed, so magi is ready to send work to server.") {
		t.Errorf("setup_machine with a Codex magi wasn't tested with:\n%s", text)
	}
	t.Setenv("MAGI_FAKE_CODEX_VERSION", tested)
	f.write(skills(server), "SKILL.md", "an older skill")
	host, err := loadHost("server")
	if err != nil {
		t.Fatal(err)
	}
	remote, err := newRemote(context.Background(), host)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := codex.H.Check(remote); err == nil || !strings.Contains(err.Error(), "magi's handoff skill for Codex there isn't this magi's") {
		t.Errorf("checking a stale handoff skill: %v", err)
	}
	f.write(filepath.Join(server, ".codex"), "fake-daemon-version", "9.9.9")
	if text, failed := f.call("setup_machine", map[string]any{"host": "server"}); failed || !strings.Contains(text, "Codex's background server 9.9.9 on server isn't a version magi was tested with") || !strings.Contains(text, "No check failed, so magi is ready to send work to server.") {
		t.Errorf("setup_machine where Codex's background server is a version magi wasn't tested with:\n%s", text)
	}
	if text, failed := f.call("uninstall", nil); failed || !strings.Contains(text, "Removed magi from Codex's MCP servers.") || strings.Contains(text, "/plugin") {
		t.Errorf("uninstall:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(f.home, "codex-mcp.json")); !os.IsNotExist(err) {
		t.Errorf("uninstall left magi in Codex's config here: %v", err)
	}
	if _, err := os.Stat(skills(f.home)); !os.IsNotExist(err) {
		t.Errorf("uninstall left magi's handoff skill for Codex here: %v", err)
	}

	if err := os.Remove(filepath.Join(f.home, "bin", "codex")); err != nil {
		t.Fatal(err)
	}
	if text, _ := f.call("setup_machine", map[string]any{"host": "server"}); !strings.Contains(text, "Neither Claude Code nor Codex is installed on server.") {
		t.Errorf("setting up a machine whose agent was uninstalled:\n%s", text)
	}
}

func TestMagiInstallCodexSetsMagiUpInCodexHere(t *testing.T) {
	f := newFixture(t)
	var out strings.Builder
	if err := installHere("codex", &out); err != nil || !strings.Contains(out.String(), "Registered magi as an MCP server in Codex's config") || !strings.Contains(f.read(f.home, "codex-mcp.json"), `"args":["mcp","--harness","codex"]`) {
		t.Fatalf("install codex: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := installHere("codex", &out); err != nil || out.String() != "magi is already set up in Codex on this machine.\n" {
		t.Errorf("install codex again: %v\n%s", err, out.String())
	}
	if err := installHere("claude", &out); err == nil || !strings.Contains(err.Error(), "gets magi from the plugin") {
		t.Errorf("install claude: %v", err)
	}
	if err := os.Remove(filepath.Join(f.home, "bin", "codex")); err != nil {
		t.Fatal(err)
	}
	if err := installHere("codex", &out); err == nil || !strings.Contains(err.Error(), "Codex isn't installed on this machine") {
		t.Errorf("without Codex: %v", err)
	}
}
