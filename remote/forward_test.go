package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/felitrejos/magi/remote/internal/store"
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
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Equal(f.forwards(), want) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	return f.forwards()
}

func (f *fixture) rexSession(label string) string {
	f.t.Helper()
	s, err := f.rexFake().session(label)
	if err != nil {
		f.t.Fatal(err)
	}
	return s.ID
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
	if err != nil {
		f.t.Fatal(err)
	}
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
	if err != nil {
		f.t.Fatal(err)
	}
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
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

func (f *fixture) waitForStatus(want string) string {
	f.t.Helper()
	text := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if text, _ = f.call("status", nil); strings.Contains(text, want) {
			break
		}
	}
	return text
}

func (f *fixture) subscribed(scope string) {
	f.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if found, _ := filepath.Glob(f.rexState("subscribed", scope+"-*")); len(found) > 0 {
			return
		}
	}
	f.t.Fatalf("nothing subscribed to Rex's events for %s", scope)
}

func listen(t *testing.T, address string) int {
	t.Helper()
	l, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err := agreed(t, runMove, f.handoffToServer(id)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if windows := f.rexWindows(); !strings.Contains(windows, "magi ports · api") {
		t.Fatalf("Rex has the windows %q, want the moved session's ports followed in magi's own session", windows)
	}
	session, claude := f.blockIn("acme", "api · claude")
	f.rexStart("acme", "notes", "sleep", "60")
	f.subscribed(session)
	open, taken, wide, six, native, npm := freePort(t), listen(t, "127.0.0.1:0"), listen(t, ":0"), listen(t, "[::1]:0"), freePort(t), freePort(t)
	withClaudes := portsPayload("ok", open, taken, wide, six, native, npm)
	withClaudes["ports"].([]map[string]any)[4]["pid"] = 4242
	withClaudes["ports"].([]map[string]any)[5]["pid"] = 4343
	withClaudes["processes"] = []map[string]any{
		{"pid": 4242, "user_id": 501, "name": "2.1.334", "argv0": "claude"},
		{"pid": 4343, "user_id": 501, "name": "node", "argv0": "node", "script": "/usr/lib/node_modules/@anthropic-ai/claude-code/cli.js"},
	}
	f.portsNow(session, claude, withClaudes)
	forwarding := fmt.Sprintf("server %s %d:localhost:%d active", session, open, open)
	if got := f.waitForForwards(forwarding); !slices.Equal(got, []string{forwarding}) {
		t.Fatalf("after the session's program and Claude Code itself opened ports, forwards = %q, want %q", got, forwarding)
	}
	text := f.waitForStatus(fmt.Sprintf("localhost:%d is busy here", six))
	for _, port := range []int{taken, wide, six} {
		if !strings.Contains(text, fmt.Sprintf("localhost:%d is busy here", port)) {
			t.Errorf("status, with ports taken here on 127.0.0.1, on every address and on ::1:\n%s", text)
		}
	}
	if !strings.Contains(text, fmt.Sprintf("localhost:%d  forwarding", open)) {
		t.Errorf("status:\n%s", text)
	}
	extra := freePort(t)
	f.portsChanged(session, claude, "partial", extra)
	kept := []string{forwarding, fmt.Sprintf("server %s %d:localhost:%d active", session, extra, extra)}
	slices.Sort(kept)
	if got := f.waitForForwards(kept...); !slices.Equal(got, kept) {
		t.Errorf("after a partial look found only another port, forwards = %q, want %q", got, kept)
	}
	f.portsChanged(session, claude, "ok", open)
	f.waitForForwards(forwarding)
	f.write(f.rexState("blocks", claude), "ports-fail", "")
	if err := (sh.Rex{Machine: f.machine()}).Split(session, claude, f.remote, [][]string{{"sleep", "60"}}); err != nil {
		t.Fatal(err)
	}
	blocks := f.rexFake().Blocks
	pane := blocks[slices.IndexFunc(blocks, func(b *fakeBlock) bool {
		return b.Window == blocks[slices.IndexFunc(blocks, func(c *fakeBlock) bool { return c.ID == claude })].Window && b.ID != claude
	})].ID
	second := freePort(t)
	f.portsChanged(session, pane, "ok", second)
	both := []string{forwarding, fmt.Sprintf("server %s %d:localhost:%d active", session, second, second)}
	slices.Sort(both)
	if got := f.waitForForwards(both...); !slices.Equal(got, both) {
		t.Errorf("after a pane was split off and Rex couldn't read the first pane's ports, forwards = %q, want %q", got, both)
	}
	os.Remove(f.rexState("blocks", claude, "ports-fail"))
	f.portsChanged(session, claude, "ok")
	f.portsChanged(session, pane, "ok")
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
	f.closeWindowOf(session, pane)
	for deadline := time.Now().Add(5 * time.Second); strings.Contains(f.rexWindows(), "magi ports · api") && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	if windows, text := f.rexWindows(), f.status(); strings.Contains(windows, "magi ports · api") || strings.Contains(text, "0f0f0f0f on server") {
		t.Errorf("after the moved session's tab closed there, Rex has %q and status says\n%s\nwant the follower gone", windows, text)
	}
}

func TestAMovedSessionsPortsAreForwardedThroughRexAndShownInStatus(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, projectFile, "ports = [3000, 5173]\n")
	f.allow(f.local)
	id := "0f0f0f0f-1111-2222-3333-999999999994"
	res, err := agreed(t, runMove, f.handoffToServer(id)).Run(context.Background())
	if err != nil || len(res.Notes) > 0 || !slices.Equal(res.Ports, []int{3000, 5173}) {
		t.Fatalf("handoff: %v, notes %q, ports %v", err, res.Noted(), res.Ports)
	}
	want := []string{"server " + f.rexSession("acme") + " 3000:localhost:3000 active", "server " + f.rexSession("acme") + " 5173:localhost:5173 active"}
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
	for deadline := time.Now().Add(5 * time.Second); strings.Count(f.read(f.rexState(), "calls"), "forward new -s "+f.rexSession("acme")+" -L 3000:") < 2 && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	if got := f.waitForForwards(want...); !slices.Equal(got, want) {
		t.Errorf("after its forwards stopped, forwards = %q, want them started again", got)
	}
	f.write(f.rexState(), "down", "")
	if text, failed := f.call("status", nil); failed || !strings.Contains(text, "0f0f0f0f on server  stopped") {
		t.Errorf("status while Rex is down here:\n%s", text)
	}
	if err := startForwards(f.machine(), forwardRecord{Session: "0f0f0f0f-1111-2222-3333-999999999998", Project: "web", Host: "server", RexSession: f.rexSession("acme"), Ports: []int{3001}}); err == nil || f.read(f.rexState(), "autostarted") != "<missing>" {
		t.Errorf("following ports while Rex is down here gave %v, and started Rex: %v", err, f.read(f.rexState(), "autostarted") != "<missing>")
	}
	os.Remove(f.rexState("down"))
	f.write(f.rexState(), "quits-after-status", "")
	if err := startForwards(f.machine(), forwardRecord{Session: "0f0f0f0f-1111-2222-3333-999999999998", Project: "web", Host: "server", RexSession: f.rexSession("acme"), Ports: []int{3001}}); err == nil || f.read(f.rexState(), "autostarted") != "<missing>" {
		t.Errorf("following ports as Rex quit here gave %v, and started Rex: %v", err, f.read(f.rexState(), "autostarted") != "<missing>")
	}
}

func TestUninstallStopsTheForwards(t *testing.T) {
	f := newFixture(t)
	f.write(f.local, projectFile, "ports = [3000]\n")
	f.allow(f.local)
	id := "0f0f0f0f-1111-2222-3333-999999999995"
	if _, err := agreed(t, runMove, f.handoffToServer(id)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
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
	host := Host{SSH: "fakehost", Claude: "claude", Roots: []string{"~/developer"}, LocalRoots: []string{"~/laptop"}, Secrets: []string{".env"}}
	if err := startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Window: shell.Window, Ports: []int{3000}}); err != nil {
		t.Fatal(err)
	}
	f.waitForForwards("server "+session+" 3000:localhost:3000 active", "server "+session+" 8080:localhost:8080 orphaned")
	if _, err := agreed(t, runMove, Move{Kind: "pull", HostName: "server", Host: host, Session: remoteSession{ID: id}, NoTab: true, Out: io.Discard}).Run(context.Background()); err != nil {
		t.Fatal(err)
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
	legacy, _ := forwardPath("0f0f0f0f-1111-2222-3333-999999999997")
	f.write(filepath.Dir(legacy), filepath.Base(legacy), `{"session":"0f0f0f0f-1111-2222-3333-999999999997","host":"server","ssh":"fakehost","ports":[4000],"pid":1,"state":"connected"}`)
	if err := startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Window: shell.Window, Ports: []int{3000}}); err != nil {
		t.Fatal(err)
	}
	active := "server " + session + " 3000:localhost:3000 active"
	f.waitForForwards(active)
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() { keepForwards(ctx, log.New(io.Discard, "", 0)); close(kept) }()
	t.Cleanup(func() { cancel(); <-kept })
	for deadline := time.Now().Add(5 * time.Second); f.read(filepath.Dir(legacy), filepath.Base(legacy)) != "<missing>" && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	if f.read(filepath.Dir(legacy), filepath.Base(legacy)) != "<missing>" {
		t.Error("a record from magi 1 is still there")
	}
	f.subscribed("all")
	f.write(f.rexState(), "start-fails", "ports · ")
	f.closeWindowOf(f.blockIn("magi", "ports · api"))
	for deadline := time.Now().Add(5 * time.Second); f.read(f.rexState(), "failed-starts") == "<missing>" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	if f.read(f.rexState(), "failed-starts") == "<missing>" {
		t.Fatal("the watcher didn't try to reopen the closed forward")
	}
	if err := os.Remove(f.rexState("start-fails")); err != nil {
		t.Fatal(err)
	}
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
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if found, _ := filepath.Glob(f.rexState("subscribed", "all-*")); len(found) == 0 {
			break
		}
	}
	if err := os.Remove(f.rexState("down")); err != nil {
		t.Fatal(err)
	}
	if got := f.waitForForwards(active); !slices.Equal(got, []string{active}) {
		t.Errorf("after Rex restarted, forwards = %q, want %q", got, active)
	}
	if text := f.waitForStatus("localhost:3000  forwarding"); !strings.Contains(text, "localhost:3000  forwarding") {
		t.Errorf("status after restoring:\n%s", text)
	}
}

func TestAFollowerWhoseSessionEndedLeavesANewerForwardAlone(t *testing.T) {
	f := newFixture(t)
	tab := f.rexStart("acme", "api · claude", "sleep", "60")
	f.rexStart("acme", "notes", "sleep", "60")
	id := "0f0f0f0f-1111-2222-3333-999999999995"
	path, err := forwardPath(id)
	if err != nil {
		t.Fatal(err)
	}
	record := forwardRecord{Session: id, Project: "api", Host: "server", RexSession: tab.Session, Window: tab.Window, Started: time.Now().Add(-time.Minute)}
	if err := store.WriteJSON(path, record); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- followForwards(id) }()
	f.subscribed(tab.Session)
	record.Started = time.Now()
	if err := store.WriteJSON(path, record); err != nil {
		t.Fatal(err)
	}
	f.closeWindowOf(tab.Session, tab.Block)
	select {
	case err := <-ended:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the follower didn't end with its session's tab")
	}
	if got, err := readForward(path); err != nil || !got.Started.Equal(record.Started) {
		t.Errorf("after the older follower ended, the forward record is %+v (%v), want the newer one kept", got, err)
	}
}

func TestTheWatcherReopensAFollowerThatKeepsExitingAtMostOncePerRecheck(t *testing.T) {
	f := newFixture(t)
	was := forwardRecheck
	forwardRecheck = time.Second
	t.Cleanup(func() { forwardRecheck = was })
	shell := f.rexStart("acme", "shell", "sleep", "60")
	ctx, cancel := context.WithCancel(context.Background())
	kept := make(chan struct{})
	go func() { keepForwards(ctx, log.New(io.Discard, "", 0)); close(kept) }()
	t.Cleanup(func() { cancel(); <-kept })
	f.subscribed("all")
	f.write(filepath.Join(f.home, ".magi", "bin"), "magi", "#!/bin/sh\nexit 0\n")
	if err := startForwards(f.machine(), forwardRecord{Session: "0f0f0f0f-1111-2222-3333-999999999994", Project: "api", Host: "server", RexSession: shell.Session, Window: shell.Window}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(forwardRecheck)
	before := strings.Count(f.read(f.rexState(), "calls"), `"label":"ports · api"`)
	time.Sleep(3 * forwardRecheck)
	if starts := strings.Count(f.read(f.rexState(), "calls"), `"label":"ports · api"`) - before; starts > 4 {
		t.Errorf("a follower that exits at once was started %d times in %s, want at most one reopen per %s", starts, 3*forwardRecheck, forwardRecheck)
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
	if _, err := agreed(t, runMove, f.handoffToServer(id)).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	session, claude := f.blockIn("acme", "api · claude")
	f.write(f.rexState("blocks", claude), "ports.json", `{"status":"unsupported","ports":[],"processes":[]}`)
	f.subscribed(session)
	looks := func() int { return strings.Count(f.read(f.rexState(), "calls"), "-S server block ls -s "+session) }
	for deadline := time.Now().Add(5 * time.Second); looks() < 2 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
	}
	if looks() < 2 {
		t.Fatal("the follower never looked at the session's ports again after it started")
	}
	here, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := here.Addr().(*net.TCPAddr).Port
	f.reportPorts(session, claude, portsPayload("ok", port))
	f.waitForStatus(fmt.Sprintf("localhost:%d is busy here", port))
	here.Close()
	forwarding := fmt.Sprintf("server %s %d:localhost:%d active", session, port, port)
	if got := f.waitForForwards(forwarding); !slices.Equal(got, []string{forwarding}) {
		t.Errorf("after the port here was freed, forwards = %q, want %q", got, forwarding)
	}
}

func TestAnEndingFollowerStopsWaitingForTheForwardsLockWhenItIsStopped(t *testing.T) {
	f := newFixture(t)
	path, err := store.Dir("forwards.lock")
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := store.Lock(path, errors.New("the forwards lock is held"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	w := &follower{record: forwardRecord{Session: "0f0f0f0f-1111-2222-3333-999999999991"}}
	done := make(chan error, 1)
	go func() { done <- w.forget(stopped, f.machine()) }()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a stopped follower forgot its record without the lock")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("a stopped follower kept waiting for the forwards lock")
	}
}
