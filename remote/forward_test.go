package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
)

func (f *fixture) forwards() []string {
	f.t.Helper()
	var forwards []string
	for _, fw := range f.rexFake().Forwards {
		state := "orphaned"
		if alive(fw.PID) {
			state = "active"
		} else if fw.Away {
			state = "away"
		}
		forwards = append(forwards, strings.Join(append([]string{fw.Server, fw.Session}, fw.Listens...), " ")+" "+state)
	}
	slices.Sort(forwards)
	return forwards
}

func (f *fixture) waitForForwards(want ...string) []string {
	f.t.Helper()
	eventually(5*time.Second, func() bool { return slices.Equal(f.forwards(), want) })
	return f.forwards()
}

func portsPayload(status string, ports ...int) map[string]any {
	listed := make([]map[string]any, len(ports))
	for i, p := range ports {
		listed[i] = map[string]any{"port": p, "address": "127.0.0.1", "protocol": "tcp"}
	}
	return map[string]any{"status": status, "ports": listed, "processes": []any{}}
}

func (f *fixture) portsChanged(session, block, status string, ports ...int) {
	f.t.Helper()
	f.portsNow(session, block, portsPayload(status, ports...))
}

func (f *fixture) portsNow(session, block string, payload map[string]any) {
	f.t.Helper()
	current, err := json.Marshal(payload)
	must(f.t, err)
	f.write(f.rexState("blocks", block), "ports.json", string(current))
	f.reportPorts(session, block, payload)
}

func (f *fixture) reportPorts(session, block string, payload map[string]any) {
	f.t.Helper()
	if err := withFakeRex(func(r *fakeRex) error {
		r.emit(session, "block_event", map[string]any{"block_id": block, "creator_name": "com.superlogical.terminal", "name": "ports_changed", "payload": payload})
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) blockIn(group, label string) (string, string) {
	f.t.Helper()
	r := f.rexFake()
	s, err := r.session(group)
	must(f.t, err)
	for _, w := range r.Windows {
		if w.Session == s.ID && w.Label == label {
			for _, b := range r.Blocks {
				if b.Window == w.ID {
					return s.ID, b.ID
				}
			}
		}
	}
	f.t.Fatalf("no %q window in %s: %q", label, group, f.rexWindows())
	return "", ""
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func (f *fixture) waitForStatus(want string) string {
	f.t.Helper()
	text := ""
	eventually(5*time.Second, func() bool { text, _ = f.call("status", nil); return strings.Contains(text, want) })
	return text
}

func (f *fixture) subscribing(scope string) bool {
	found, _ := filepath.Glob(f.rexState("subscribed", scope+"-*"))
	return len(found) > 0
}

func (f *fixture) subscribed(scope string) {
	f.t.Helper()
	if !eventually(5*time.Second, func() bool { return f.subscribing(scope) }) {
		f.t.Fatalf("nothing subscribed to Rex's events for %s", scope)
	}
}

func listen(t *testing.T, address string) int {
	t.Helper()
	l, err := net.Listen("tcp", address)
	must(t, err)
	t.Cleanup(func() { l.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

func (f *fixture) closeWindowOf(session, block string) {
	f.t.Helper()
	blocks := f.rexFake().Blocks
	window := blocks[slices.IndexFunc(blocks, func(b *fakeBlock) bool { return b.ID == block })].Window
	if _, err := sh.Run(f.machine(), `PATH="$HOME/bin:$PATH" exec rex window close -s "$1" "$2"`, session, window); err != nil {
		f.t.Fatal(err)
	}
}

func TestAMovedSessionsPortsAreForwardedAsItsProgramsOpenAndCloseThem(t *testing.T) {
	f := newFixture(t)
	t.Setenv("MAGI_TEST_EVENTS_ONLY", "1")
	id := "0f0f0f0f-1111-2222-3333-999999999998"
	f.moved(f.handoffToServer(id))
	if windows := f.rexWindows(); !strings.Contains(windows, "magi ports · api") {
		t.Fatalf("Rex has the windows %q, want the moved session's ports followed in magi's own session", windows)
	}
	session, claude := f.blockIn("acme", "api · claude")
	f.rexStart("acme", "notes", "sleep", "60")
	f.subscribed(session)
	open, taken, native, npm := freePort(t), listen(t, "127.0.0.1:0"), freePort(t), freePort(t)
	withClaudes := portsPayload("ok", open, taken, native, npm)
	withClaudes["ports"].([]map[string]any)[2]["pid"] = 4242
	withClaudes["ports"].([]map[string]any)[3]["pid"] = 4343
	withClaudes["processes"] = []map[string]any{
		{"pid": 4242, "user_id": 501, "name": "2.1.334", "argv0": "claude"},
		{"pid": 4343, "user_id": 501, "name": "node", "argv0": "node", "script": "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"},
	}
	f.portsNow(session, claude, withClaudes)
	forwarding := fmt.Sprintf("server %s %d:localhost:%d active", session, open, open)
	if got := f.waitForForwards(forwarding); !slices.Equal(got, []string{forwarding}) {
		t.Fatalf("after the session's program and Claude Code itself opened ports, forwards = %q, want %q", got, forwarding)
	}
	if text := f.waitForStatus(fmt.Sprintf("localhost:%d is busy here", taken)); !strings.Contains(text, fmt.Sprintf("localhost:%d is busy here", taken)) || !strings.Contains(text, fmt.Sprintf("localhost:%d  forwarding", open)) {
		t.Errorf("status:\n%s", text)
	}
	f.portsChanged(session, claude, "ok")
	if got := f.waitForForwards(); len(got) > 0 {
		t.Errorf("after the programs closed their ports, forwards = %q, want none", got)
	}
	f.portsChanged(session, claude, "ok", open)
	f.waitForForwards(forwarding)
	if err := withFakeRex(func(r *fakeRex) error {
		r.emit(session, "block_closed", map[string]any{"block_id": claude})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := f.waitForForwards(); len(got) > 0 {
		t.Errorf("after the pane listening on it closed, forwards = %q, want none", got)
	}
	f.closeWindowOf(session, claude)
	eventually(5*time.Second, func() bool { return !strings.Contains(f.rexWindows(), "magi ports · api") })
	if windows, text := f.rexWindows(), f.status(); strings.Contains(windows, "magi ports · api") || strings.Contains(text, "0f0f0f0f on server") {
		t.Errorf("after the moved session's tab closed there, Rex has %q and status says\n%s\nwant the follower gone", windows, text)
	}
}

func TestAMovedSessionsPortsAreForwardedThroughRexAndShownInStatus(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, projectFile, "ports = [3000, 5173]\n")
	f.allow(f.local)
	id := "0f0f0f0f-1111-2222-3333-999999999994"
	if res := f.moved(f.handoffToServer(id)); len(res.Notes) > 0 || !slices.Equal(res.Ports, []int{3000, 5173}) {
		t.Fatalf("handoff notes %q, ports %v", res.Noted(), res.Ports)
	}
	acme := f.rexSession("acme").ID
	want := []string{"server " + acme + " 3000:localhost:3000 active", "server " + acme + " 5173:localhost:5173 active"}
	if got := f.waitForForwards(want...); !slices.Equal(got, want) {
		t.Fatalf("forwards = %q, want %q", got, want)
	}
	if windows := f.rexWindows(); !strings.Contains(windows, "magi ports · api") {
		t.Errorf("Rex has the windows %q, want the forward in magi's own session", windows)
	}
	if text := f.waitForStatus("0f0f0f0f on server  localhost:3000, localhost:5173  forwarding"); !strings.Contains(text, "0f0f0f0f on server  localhost:3000, localhost:5173  forwarding") {
		t.Fatalf("status:\n%s", text)
	}
	for _, fw := range f.rexFake().Forwards {
		syscall.Kill(fw.PID, syscall.SIGTERM)
	}
	eventually(5*time.Second, func() bool {
		return strings.Count(f.read(f.rexState(), "calls"), "forward new -s "+acme+" -L 3000:") >= 2
	})
	if got := f.waitForForwards(want...); !slices.Equal(got, want) {
		t.Errorf("after its forwards stopped, forwards = %q, want them started again", got)
	}
	f.write(f.rexState(), "down", "")
	if text, failed := f.call("status", nil); failed || !strings.Contains(text, "0f0f0f0f on server  stopped") {
		t.Errorf("status while Rex is down here:\n%s", text)
	}
}

func TestUninstallStopsTheForwards(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, projectFile, "ports = [3000]\n")
	f.allow(f.local)
	id := "0f0f0f0f-1111-2222-3333-999999999995"
	f.moved(f.handoffToServer(id))
	if !strings.Contains(f.rexWindows(), "magi ports · api") {
		t.Fatalf("no forward window to stop: %q", f.rexWindows())
	}
	if text, failed := f.call("uninstall", nil); failed {
		t.Fatalf("uninstall:\n%s", text)
	}
	if windows := f.rexWindows(); strings.Contains(windows, "ports · api") {
		t.Errorf("uninstall left the forward running: %q", windows)
	}
}

func TestTakingASessionBackClosesItsForwardsAndLeavesNoneBehind(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999995"
	f.sessionLeftOnServer(f.home, id)
	shell := f.rexStart("acme", "shell", "sleep", "60")
	session := shell.Session
	if err := withFakeRex(func(r *fakeRex) error {
		r.Forwards = append(r.Forwards, &fakeForward{Server: "server", Session: session, Listens: []string{"8080:localhost:8080"}, PID: 999999})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	must(t, startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Window: shell.Window, Ports: []int{3000}}))
	f.waitForForwards("server "+session+" 3000:localhost:3000 active", "server "+session+" 8080:localhost:8080 orphaned")
	f.tool("claude", fakeClaudeThatStarts)
	if res := f.moved(takeBack(id, serverHost("claude"))); len(res.Notes) > 0 {
		t.Errorf("notes: %q", res.Notes)
	}
	if got := f.forwards(); len(got) > 0 {
		t.Errorf("forwards left behind: %q", got)
	}
	if windows := f.rexWindows(); strings.Contains(windows, "magi") {
		t.Errorf("Rex still has the windows %q", windows)
	}
	if text, _ := f.call("status", nil); strings.Contains(text, "localhost:3000") {
		t.Errorf("status still lists the forward:\n%s", text)
	}
}

func TestTheWatcherReopensForwardsAsSoonAsRexSaysTheyClosedOrRexRestarted(t *testing.T) {
	f := newFixture(t)
	was := forwardSubscribing
	forwardSubscribing = time.Hour
	t.Cleanup(func() { forwardSubscribing = was })
	shell := f.rexStart("acme", "shell", "sleep", "60")
	session := shell.Session
	id := "0f0f0f0f-1111-2222-3333-999999999996"
	must(t, startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Window: shell.Window, Ports: []int{3000}}))
	active := "server " + session + " 3000:localhost:3000 active"
	f.waitForForwards(active)
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() { keepForwards(ctx, log.New(io.Discard, "", 0)); close(kept) }()
	t.Cleanup(func() { cancel(); <-kept })
	f.subscribed("all")
	f.write(f.rexState(), "start-fails", "ports · ")
	f.closeWindowOf(f.blockIn("magi", "ports · api"))
	if !eventually(5*time.Second, func() bool { return f.read(f.rexState(), "failed-starts") != "<missing>" }) {
		t.Fatal("the watcher didn't try to reopen the closed forward")
	}
	must(t, os.Remove(f.rexState("start-fails")))
	if got := f.waitForForwards(active); !slices.Equal(got, []string{active}) || strings.Count(f.rexWindows(), "magi ports · api") != 1 {
		t.Fatalf("after its window closed, forwards = %q and windows %q, want %q reopened once", got, f.rexWindows(), active)
	}
	if calls := f.read(f.rexState(), "calls"); strings.Count(calls, "-S server forward new") != 2 {
		t.Errorf("the forward was started other than once at first and once when its window closed:\n%s", calls)
	}
	_, follower := f.blockIn("magi", "ports · api")
	f.write(f.rexState(), "down", "")
	f.write(f.rexState(), "instance", "second")
	for _, b := range f.rexFake().Blocks {
		if b.ID == follower {
			syscall.Kill(-b.PID, syscall.SIGKILL)
		}
	}
	killed := f.rexFake().Forwards[0].PID
	if !eventually(5*time.Second, func() bool { return !alive(killed) }) {
		t.Fatal("the forward Rex ran before it restarted didn't stop")
	}
	eventually(5*time.Second, func() bool { return !f.subscribing("all") })
	must(t, os.Remove(f.rexState("down")))
	if got := f.waitForForwards(active); !slices.Equal(got, []string{active}) {
		t.Errorf("after Rex restarted, forwards = %q, want %q", got, active)
	}
	if text := f.waitForStatus("localhost:3000  forwarding"); !strings.Contains(text, "localhost:3000  forwarding") {
		t.Errorf("status after restoring:\n%s", text)
	}
}

func TestFollowingAMovedSessionAgainKeepsItsFollowerUnlessItsTabChanged(t *testing.T) {
	f := newFixture(t)
	shell := f.rexStart("acme", "shell", "sleep", "60")
	record := forwardRecord{Session: "0f0f0f0f-1111-2222-3333-999999999993", Project: "api", Host: "server", RexSession: shell.Session, Window: shell.Window, Ports: []int{3000}}
	starts := func() int { return strings.Count(f.read(f.rexState(), "calls"), `"label":"ports · api"`) }
	for range 2 {
		if followed, notes := followMoved(f.machine(), record, "acme", false); !followed || len(notes) > 0 {
			t.Fatalf("followed %v, notes %q", followed, notes)
		}
	}
	if n := starts(); n != 1 {
		t.Errorf("following the same tab twice started %d followers, want 1", n)
	}
	other := f.rexStart("acme", "other", "sleep", "60")
	record.Window = other.Window
	if followed, notes := followMoved(f.machine(), record, "acme", false); !followed || len(notes) > 0 || starts() != 2 {
		t.Errorf("following a new tab: followed %v, notes %q, %d followers started, want 2", followed, notes, starts())
	}
}

func TestAPortBusyHereWhenRexReportsItIsForwardedOnceItIsFree(t *testing.T) {
	f := newFixture(t)
	id := "0f0f0f0f-1111-2222-3333-999999999992"
	f.moved(f.handoffToServer(id))
	session, claude := f.blockIn("acme", "api · claude")
	f.write(f.rexState("blocks", claude), "ports.json", `{"status":"unsupported","ports":[],"processes":[]}`)
	f.subscribed(session)
	looks := func() int { return strings.Count(f.read(f.rexState(), "calls"), "-S server block ls -s "+session) }
	if !eventually(5*time.Second, func() bool { return looks() >= 2 }) {
		t.Fatal("the follower never looked at the session's ports again after it started")
	}
	here, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	port := here.Addr().(*net.TCPAddr).Port
	f.reportPorts(session, claude, portsPayload("ok", port))
	f.waitForStatus(fmt.Sprintf("localhost:%d is busy here", port))
	here.Close()
	forwarding := fmt.Sprintf("server %s %d:localhost:%d active", session, port, port)
	if got := f.waitForForwards(forwarding); !slices.Equal(got, []string{forwarding}) {
		t.Errorf("after the port here was freed, forwards = %q, want %q", got, forwarding)
	}
}
