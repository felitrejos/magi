//go:build contract

package antigravity

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func contractHome(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("agy"); err != nil {
		t.Fatal("agy isn't installed")
	}
	dir := home(t)
	bus := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", bus)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+filepath.Join(bus, "bus"))
	return dir
}

// startAgy runs the real agy, logged out, until it has made its summary database.
func startAgy(t *testing.T, dir string) {
	t.Helper()
	work := t.TempDir()
	cmd := exec.Command("script", "-qfec", "agy", "/dev/null")
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("script", "-q", "/dev/null", "agy")
	}
	cmd.Dir, cmd.Env = work, append(os.Environ(), "TERM=xterm-256color")
	_, err := cmd.StdinPipe()
	must(t, err)
	must(t, cmd.Start())
	defer quit(t, cmd)
	db := filepath.Join(dir, "conversation_summaries.db")
	columns := "select 'ready' where (select count(*) from (select conversation_id, title, status, last_modified_time, last_user_input_time, workspace_uris from conversation_summaries)) >= 0"
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if out, _ := exec.Command("sh", "-c", functions+`agy_sql "$1" "$2"`, "sh", db, columns).Output(); strings.TrimSpace(string(out)) == "ready" {
			return
		}
	}
	t.Fatal("agy never made its summary database with the columns magi reads")
}

// script starts agy in a session of its own, so agy leads its own process group.
func quit(t *testing.T, script *exec.Cmd) {
	t.Helper()
	out, _ := exec.Command("pgrep", "-P", strconv.Itoa(script.Process.Pid)).Output()
	for _, field := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(field)
		must(t, err)
		syscall.Kill(-pid, syscall.SIGKILL)
	}
	script.Process.Kill()
	script.Wait()
	for _, field := range strings.Fields(string(out)) {
		pid, _ := strconv.Atoi(field)
		for deadline := time.Now().Add(10 * time.Second); syscall.Kill(-pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("agy %d didn't quit", pid)
			}
		}
	}
}

func TestContractAgysSummaryHasWhatMagiReads(t *testing.T) {
	dir := contractHome(t)
	if err := exec.Command("agy", "login", "--status").Run(); err == nil {
		t.Fatal("agy login --status succeeded with no login, so setup would read it as logged in")
	}
	startAgy(t, dir)
	work, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	sqlite(t, filepath.Join(dir, "conversation_summaries.db"), `insert into conversation_summaries
		(conversation_id, title, last_modified_time, workspace_uris, status, last_user_input_time) values
		('`+busy+`', 'Round the cart total', '2026-12-11 11:46:45.6467+00:00', '', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:46:40+00:00'),
		('`+closed+`', '', '2026-12-11 11:49:00+00:00', '', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00');`)
	for _, id := range []string{busy, closed} {
		sqlite(t, filepath.Join(dir, "conversations", id+".db"), "create table steps (idx integer, status integer); insert into steps values (0, 3);")
	}
	pid := hold(t, work, filepath.Join(dir, "presence", busy+".lock"))

	sessions, err := H.Live(local(t))
	must(t, err)
	if len(sessions) != 1 {
		t.Fatalf("Live gave %+v, want the one conversation agy has open", sessions)
	}
	s := sessions[0]
	if s.ID != busy || s.Status != "busy" || s.PID != pid || s.Cwd != work || s.Name != "Round the cart total" || s.TurnAt != time.Date(2026, 12, 11, 11, 46, 40, 0, time.UTC).UnixMilli() {
		t.Errorf("Live read agy's summary as %+v", s)
	}
	f, err := H.Find(local(t), closed)
	if err != nil || f.Live != nil || f.Recorded.Status != "idle" || f.Recorded.TurnAt != time.Date(2026, 12, 11, 11, 48, 0, 0, time.UTC).UnixMilli() {
		t.Errorf("Find read the closed conversation as %+v, %v", f, err)
	}
}

func TestContractAgyRunsMagisPluginFromThisCheckout(t *testing.T) {
	contractHome(t)
	plugin, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "plugin"))
	must(t, err)
	var checked struct {
		Components struct{ Hooks, MCPServers, Skills int } `json:"components"`
	}
	out, err := exec.Command("agy", "plugin", "validate", plugin, "--json").Output()
	must(t, err)
	must(t, json.Unmarshal(out, &checked))
	if c := checked.Components; c.Hooks != 0 || c.MCPServers != 1 || c.Skills != 1 {
		t.Errorf("agy loads %+v from magi's plugin, want its MCP server and handoff skill and none of the Claude Code plugin's hooks", c)
	}
	var claude struct{ Version string }
	data, err := os.ReadFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"))
	must(t, err)
	must(t, json.Unmarshal(data, &claude))
	magi := filepath.Join(os.Getenv("HOME"), ".magi", "bin", "magi-"+claude.Version)
	write(t, magi, "#!/bin/sh\necho magi from this checkout\n")
	must(t, os.Chmod(magi, 0o755))
	t.Setenv("MAGI_VERSION", "")
	if out, err := exec.Command("agy", "plugin", "install", plugin).CombinedOutput(); err != nil {
		t.Fatalf("installing magi's plugin from this checkout: %v\n%s", err, out)
	}
	if runs, err := H.Check(local(t)); err != nil || runs != "magi from this checkout through its plugin" {
		t.Errorf("Check gave %q, %v", runs, err)
	}
}
