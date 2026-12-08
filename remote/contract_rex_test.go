//go:build contract

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func rexServer(t *testing.T) sh.Rex {
	t.Helper()
	if _, err := exec.LookPath("rex"); err != nil {
		t.Skip("rex isn't installed")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	runtime := shortDir(t)
	for key, value := range map[string]string{
		"HOME":            home,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"XDG_STATE_HOME":  filepath.Join(home, ".state"),
		"XDG_DATA_HOME":   filepath.Join(home, ".data"),
		"XDG_RUNTIME_DIR": runtime,
		"REX_RUNTIME_DIR": runtime,
	} {
		t.Setenv(key, value)
	}
	for _, key := range []string{"REX_BLOCK", "REX_SERVER", "REX_CLIENT"} {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
	var log strings.Builder
	server := exec.Command("rex", "server", "run", "--restore=false", "--state-dir", filepath.Join(home, "state"))
	server.Stdout, server.Stderr = &log, &log
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Process.Signal(os.Interrupt)
		server.Wait()
	})
	for deadline := time.Now().Add(10 * time.Second); exec.Command("rex", "--autostart=false", "server", "status").Run() != nil; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the Rex server never answered:\n%s", log.String())
		}
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return sh.Rex{Machine: local}
}

func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "rx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

type rexView struct {
	Active  string `json:"active_window_id"`
	Windows []struct {
		ID     string `json:"window_id"`
		Layers []struct {
			Blocks []struct {
				ID string `json:"block_id"`
			} `json:"blocks"`
		} `json:"layers"`
	} `json:"windows"`
}

func viewRex(t *testing.T, session string) rexView {
	t.Helper()
	out, err := exec.Command("rex", "--autostart=false", "api", "call", "-s", session, "session.view").Output()
	if err != nil {
		t.Fatalf("viewing %s: %v", session, err)
	}
	var v rexView
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func rexLabels(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("rex", "--autostart=false", "do", "-e", `local l = {} for _, s in ipairs(rex.call("session.list").sessions or {}) do l[#l + 1] = s.label end return table.concat(l, " ")`).Output()
	if err != nil {
		t.Fatal(err)
	}
	var labels string
	if err := json.Unmarshal(out, &labels); err != nil {
		t.Fatal(err)
	}
	return labels
}

func TestContractRexScripts(t *testing.T) {
	rex := rexServer(t)
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	for _, profile := range []string{".profile", ".bash_profile", ".zprofile"} {
		if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), profile), []byte("export MAGI_PROFILE=login\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	one, err := rex.Start("magi-contract", "one", dir, []string{"sh", "-c", `echo "$MAGI_PROFILE" > "$0.new"; mv "$0.new" "$0"; exec sleep 60`, started}, true)
	if err != nil {
		t.Fatal(err)
	}
	two, err := rex.Start("MAGI-CONTRACT", "two", dir, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !one.SessionCreated || two.SessionCreated || two.Session != one.Session || !strings.HasPrefix(one.Block, "block:") || !strings.HasPrefix(two.Window, "window:") {
		t.Fatalf("tabs = %+v, %+v, want the second in the session the first created", one, two)
	}
	if v := viewRex(t, one.Session); len(v.Windows) != 2 || v.Active != one.Window {
		t.Errorf("the session has %d windows with %s active, want two with the first active", len(v.Windows), v.Active)
	}

	if err := rex.Split(one.Session, one.Block, dir, [][]string{{"sleep", "60"}, {"sleep", "60"}}); err != nil {
		t.Fatal(err)
	}
	if v := viewRex(t, one.Session); len(v.Windows[0].Layers[0].Blocks) != 3 {
		t.Errorf("after splitting, the first window has %+v, want three blocks", v.Windows[0].Layers)
	}

	focus, err := os.ReadFile("../mac/Magi/focus.lua")
	if err != nil {
		t.Fatal(err)
	}
	appFocus := func(block string) (string, error) {
		cmd := exec.Command("rex", "--autostart=false", "do", "-", "--args", `{"block":"`+block+`"}`)
		cmd.Stdin = strings.NewReader(string(focus))
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	if session, err := appFocus(two.Block); err != nil || session != `"`+two.Session+`"` || viewRex(t, one.Session).Active != two.Window {
		t.Errorf("the menu bar app's focus script on the second tab gave %s, %v, and %s is active, want %s and %s", session, err, viewRex(t, one.Session).Active, two.Session, two.Window)
	}
	if _, err := appFocus("block:01a234af-c782-78ca-8537-da173ee60000"); sh.ExitCode(err) != sh.RexNotFound {
		t.Errorf("the menu bar app's focus script on a block Rex doesn't know gave %v, want exit 3", err)
	}
	for _, call := range [][]string{{"call", "-b", "block:01a234af-c782-78ca-8537-da173ee60000", "process"}, {"send-key", "-b", "block:01a234af-c782-78ca-8537-da173ee60000", "ctrl+c"}} {
		if out, err := exec.Command("rex", append([]string{"--autostart=false", "block"}, call...)...).CombinedOutput(); sh.ExitCode(err) != sh.RexNotFound {
			t.Errorf("rex block %s on a block Rex doesn't know gave %s, %v, want exit 3, which magi takes for a Codex pane that's gone", call[0], out, err)
		}
	}
	if out, err := exec.Command("rex", "--autostart=false", "block", "call", "-b", one.Block, "process").Output(); err != nil || !regexp.MustCompile(`^\{.*"foreground":\{"pid":[0-9]+[,}]`).Match(out) || strings.Contains(strings.TrimSpace(string(out)), "\n") {
		t.Errorf("rex block call process gave %s, %v, want one line of JSON whose foreground object starts with its pid, which magi reads with sed", out, err)
	}

	if shown, err := rex.Show(one); shown != nil || err != nil {
		t.Errorf("with no Rex app connected, Show = %q, %v", shown, err)
	}

	status, err := rex.Status()
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "codex"} {
		if rule, err := rex.Resumes(agent); err != nil || !rule {
			t.Errorf("Rex's %s resume rule in force = %v, %v, want its built-in rule", agent, rule, err)
		}
	}
	for label, endpoint := range map[string]string{"self": "unix://" + os.Getenv("REX_RUNTIME_DIR") + "/server.sock", "gone": "unix://" + shortDir(t) + "/server.sock"} {
		if out, err := exec.Command("rex", "--autostart=false", "hosts", "add", label, endpoint).CombinedOutput(); err != nil {
			t.Fatalf("adding the host %s: %v\n%s", label, err, out)
		}
	}
	if versions, err := rex.Versions([]string{"self", "gone"}); err != nil || len(versions) != 1 || versions["self"] != status.Version {
		t.Errorf("versions = %v, %v, want only self's %s", versions, err, status.Version)
	}
	if versions, err := rex.Versions([]string{"gone"}); err != nil || len(versions) != 0 {
		t.Errorf("versions with no host answering = %v, %v, want none", versions, err)
	}

	if !waitForFile(t, started, 10*time.Second) {
		t.Fatal("the first tab's command never started")
	}
	if got, _ := os.ReadFile(started); string(got) != "login\n" {
		t.Errorf("the tab's command saw %q from the login profile, want it run with the user's login environment", got)
	}
	time.Sleep(time.Second)
	stopping := time.Now()
	if err := rex.Stop(one); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(stopping); took > 2500*time.Millisecond {
		t.Errorf("stopping took %s, so Ctrl-C didn't end the program", took)
	}
	if v := viewRex(t, one.Session); len(v.Windows) != 1 || v.Windows[0].ID != two.Window {
		t.Errorf("after stopping the first tab the session has %+v, want only the second", v.Windows)
	}
	for range 2 {
		if err := rex.Discard(two); err != nil {
			t.Fatal(err)
		}
	}
	if labels := rexLabels(t); labels != "magi-contract" {
		t.Errorf("after closing a tab in a session it created, sessions are %q, want it kept", labels)
	}

	three, err := rex.Start("magi-contract-alone", "three", dir, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := rex.Discard(three); err != nil {
		t.Fatal(err)
	}
	if labels := rexLabels(t); labels != "magi-contract" {
		t.Errorf("after closing the last tab of a session magi created, sessions are %q", labels)
	}
	if err := rex.Stop(three); err != nil {
		t.Errorf("stopping a tab whose session is gone gave %v", err)
	}

	group := filepath.Join(dir, "group")
	grouped, err := rex.Start("magi-contract-group", "grouped", dir, []string{"sh", "-c", `sleep 60 & echo "$$ $!" > "$0.new"; mv "$0.new" "$0"; wait; :`, group}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !waitForFile(t, group, 10*time.Second) {
		t.Fatal("the shell in the grouped tab never started")
	}
	data, err := os.ReadFile(group)
	if err != nil {
		t.Fatal(err)
	}
	var shell, child int
	fmt.Sscan(string(data), &shell, &child)
	pgid, err := exec.Command("ps", "-o", "pgid=", "-p", strconv.Itoa(shell)).Output()
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("rex", "--autostart=false", "--timeout=5s", "block", "call", "-b", grouped.Block, "process").Output()
	if front := regexp.MustCompile(`"foreground":\{"pid":([0-9]+)`).FindSubmatch(out); err != nil || front == nil || string(front[1]) != strings.TrimSpace(string(pgid)) || string(front[1]) == strconv.Itoa(child) {
		t.Errorf("rex block call process on a shell running sleep gave %s, %v, want the foreground pid to be the shell's process group %s, which magi compares with Codex's", out, err, strings.TrimSpace(string(pgid)))
	}
	if out, err := exec.Command("rex", "--autostart=false", "--timeout=5s", "block", "send-key", "-b", grouped.Block, "ctrl+c").CombinedOutput(); err != nil {
		t.Errorf("rex block send-key ctrl+c gave %s, %v", out, err)
	}
	if !eventually(5*time.Second, func() bool { return syscall.Kill(shell, 0) != nil }) {
		t.Error("the shell in the pane outlived the Ctrl-C rex sent to it")
	}

	down := shortDir(t)
	t.Setenv("REX_RUNTIME_DIR", down)
	t.Setenv("XDG_RUNTIME_DIR", down)
	if err := errors.Join(rex.Discard(two), rex.Stop(two)); err != nil {
		t.Errorf("with the server down, closing tabs gave %v", err)
	}
	if versions, err := rex.Versions([]string{"self"}); sh.ExitCode(err) != sh.RexUnreachable {
		t.Errorf("with the server down, a script gave %v, %v, want exit 4", versions, err)
	}
}

func rexEvents(t *testing.T, args ...string) <-chan rexEvent {
	t.Helper()
	cmd := exec.Command("rex", append([]string{"--autostart=false"}, args...)...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	events := make(chan rexEvent, 1024)
	go func() {
		defer close(events)
		readEvents(out, func(e rexEvent) { events <- e })
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		for range events {
		}
		cmd.Wait()
	})
	return events
}

func drainEvents(events <-chan rexEvent) {
	for {
		select {
		case <-events:
		default:
			return
		}
	}
}

func awaitEvent(t *testing.T, events <-chan rexEvent, what string, match func(rexEvent) bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e, open := <-events:
			if !open {
				t.Fatalf("Rex's events stopped before %s", what)
			}
			if match(e) {
				return
			}
		case <-deadline:
			t.Errorf("Rex sent no %s within 10 seconds", what)
			return
		}
	}
}

func TestContractRexReportsPortsAndForwardsTheAgentAsMagiReadsThem(t *testing.T) {
	rex := rexServer(t)
	for _, tool := range []string{"python3", "ssh-agent"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("this test needs %s: %v", tool, err)
		}
	}
	if out, err := exec.Command("rex", "--autostart=false", "hosts", "add", "self", "unix://"+os.Getenv("REX_RUNTIME_DIR")+"/server.sock").CombinedOutput(); err != nil {
		t.Fatalf("adding the host self: %v\n%s", err, out)
	}
	dir := t.TempDir()
	tab, err := rex.Start("magi-contract", "claude", dir, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	notes, err := rex.Start("magi-contract", "notes", dir, []string{"sleep", "60"}, false)
	if err != nil {
		t.Fatal(err)
	}
	all := rexEvents(t, "events", "--all", "--json")
	session := rexEvents(t, "-S", "self", "events", "-s", tab.Session, "--json")
	time.Sleep(time.Second)

	port := freePort(t)
	listener := `import socket, sys, time; s = socket.socket(); s.bind(("127.0.0.1", int(sys.argv[1]))); s.listen(); time.sleep(60)`
	if err := rex.Split(tab.Session, tab.Block, dir, [][]string{{"python3", "-c", listener, strconv.Itoa(port)}}); err != nil {
		t.Fatal(err)
	}
	awaitEvent(t, session, "session_view_changed after a split", func(e rexEvent) bool {
		return e.Type == "session_event" && e.Payload.SessionID == tab.Session && e.Payload.Event.Type == "session_view_changed"
	})
	blocks, err := rex.Blocks("self", tab.Session, tab.Window)
	if err != nil || len(blocks) != 2 || !slices.Contains(blocks, tab.Block) {
		t.Fatalf("blocks of the split window = %q, %v, want the tab's and the new pane's", blocks, err)
	}
	pane := blocks[slices.IndexFunc(blocks, func(b string) bool { return b != tab.Block })]
	if runtime.GOOS == "linux" {
		awaitEvent(t, session, fmt.Sprintf("ports_changed with port %d for the new pane", port), func(e rexEvent) bool {
			event := e.Payload.Event
			return event.Type == "block_event" && event.Payload.Name == "ports_changed" && event.Payload.BlockID == pane && event.Payload.Ports.Complete() && event.Payload.Ports.Listening(claude.H.IsAgent)[port] == "localhost"
		})
		if ports, err := rex.Ports("self", tab.Session, pane); err != nil || !ports.Complete() || ports.Listening(claude.H.IsAgent)[port] != "localhost" {
			t.Errorf("the pane's ports = %+v, %v, want port %d on localhost, complete", ports, err, port)
		}
	} else {
		ports, err := rex.Ports("self", tab.Session, pane)
		for deadline := time.Now().Add(5 * time.Second); err == nil && ports.Status == "ok" && len(ports.Listening(claude.H.IsAgent)) == 0 && time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			ports, err = rex.Ports("self", tab.Session, pane)
		}
		if err != nil || ports.Status != "unsupported" || ports.Complete() {
			t.Errorf("the pane's ports on %s = %+v, %v, want Rex to say it can't list them once the pane has started", runtime.GOOS, ports, err)
		}
	}

	socket := filepath.Join(shortDir(t), "agent.sock")
	agent := exec.Command("ssh-agent", "-D", "-a", socket)
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		agent.Process.Kill()
		agent.Wait()
	})
	if !waitForFile(t, socket, 5*time.Second) {
		t.Fatal("ssh-agent never made its socket")
	}
	forward := exec.Command("rex", "--autostart=false", "-S", "self", "forward", "ssh-agent", "-s", tab.Session, "--agent", socket)
	if err := forward.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		forward.Process.Signal(os.Interrupt)
		forward.Wait()
	})
	forwarded := false
	for deadline := time.Now().Add(10 * time.Second); !forwarded && time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if forwarded, err = rex.AgentForwarded("self", tab.Session); err != nil {
			t.Fatal(err)
		}
	}
	if !forwarded {
		t.Error("Rex never listed the SSH agent forward as active")
	}

	drainEvents(all)
	drainEvents(session)
	if err := rex.Discard(tab); err != nil {
		t.Fatal(err)
	}
	closed := map[string]bool{}
	awaitEvent(t, all, "window_closed and block_closed for the closed tab", func(e rexEvent) bool {
		event := e.Payload.Event
		if e.Type == "session_event" && e.Payload.SessionID == tab.Session && (event.Type == "window_closed" && event.Payload.WindowID == tab.Window || event.Type == "block_closed" && event.Payload.BlockID == tab.Block) {
			closed[event.Type] = true
		}
		return len(closed) == 2
	})
	awaitEvent(t, session, "session_view_changed on the session's own stream after its tab closed", func(e rexEvent) bool {
		return e.Type == "session_event" && e.Payload.Event.Type == "session_view_changed"
	})
	if _, err := rex.Blocks("self", tab.Session, tab.Window); sh.ExitCode(err) != sh.RexNotFound {
		t.Errorf("the blocks of a closed window gave %v, want Rex's not found", err)
	}
	drainEvents(all)
	drainEvents(session)
	if out, err := exec.Command("rex", "--autostart=false", "kill", "magi-contract").CombinedOutput(); err != nil {
		t.Fatalf("killing the session: %v\n%s", err, out)
	}
	awaitEvent(t, all, "session_destroyed for the killed session", func(e rexEvent) bool {
		return e.Type == "session_destroyed" && e.Payload.SessionID == notes.Session
	})
	awaitEvent(t, session, "session_view_changed on the session's own stream after it was killed", func(e rexEvent) bool {
		return e.Type == "session_event" && e.Payload.Event.Type == "session_view_changed"
	})
	if _, err := rex.Blocks("self", notes.Session, notes.Window); sh.ExitCode(err) != sh.RexNotFound {
		t.Errorf("the blocks of a killed session's window gave %v, want Rex's not found", err)
	}
}
