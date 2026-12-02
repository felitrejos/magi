package main

import (
	"context"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) forwards() []string {
	f.t.Helper()
	dirs, _ := filepath.Glob(f.rexState("forwards", "*"))
	var forwards []string
	for _, dir := range dirs {
		state := "orphaned"
		if pid, _ := strconv.Atoi(strings.TrimSpace(f.read(dir, "pid"))); alive(pid) {
			state = "active"
		} else if f.read(dir, "away") != "<missing>" {
			state = "away"
		}
		forwards = append(forwards, strings.ReplaceAll(strings.TrimSpace(f.read(dir, "forward")), "\n", " ")+" "+state)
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

func (f *fixture) restoredAsShell(id string) {
	f.t.Helper()
	path, err := store.SessionPath("forwards", id, ".json")
	if err != nil {
		f.t.Fatal(err)
	}
	var record forwardRecord
	if err := store.ReadJSON(path, &record); err != nil {
		f.t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); strings.Contains(f.rexWindows(), "magi") && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
	}
	var shell struct {
		Window string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	}
	if err := json.Unmarshal([]byte(f.rex("window", "new", "-s", "magi", "ports · api", "--json", "--", "sleep", "60")), &shell); err != nil {
		f.t.Fatal(err)
	}
	record.Tab.Window, record.Tab.Block = shell.Window, shell.Blocks[0]
	if err := store.WriteJSON(path, record); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) rexSession(label string) string {
	f.t.Helper()
	sessions, _ := filepath.Glob(f.rexState("sessions", "*"))
	for _, s := range sessions {
		if strings.TrimSpace(f.read(s, "label")) == label {
			return filepath.Base(s)
		}
	}
	f.t.Fatalf("no Rex session %s", label)
	return ""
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
	want := "server " + f.rexSession("acme") + " 3000:localhost:3000 5173:localhost:5173 active"
	if got := f.waitForForwards(want); !slices.Equal(got, []string{want}) {
		t.Fatalf("forwards = %q, want %q", got, want)
	}
	if windows := f.rexWindows(); !strings.Contains(windows, "magi ports · api") {
		t.Errorf("Rex has the windows %q, want the forward in magi's own session", windows)
	}
	if text, failed := f.call("status", nil); failed || !strings.Contains(text, "0f0f0f0f on server  localhost:3000, localhost:5173  forwarding") {
		t.Fatalf("status:\n%s", text)
	}
	f.write(f.rexState(), "down", "")
	if text, failed := f.call("status", nil); failed || !strings.Contains(text, "localhost:5173  stopped") {
		t.Errorf("status while Rex is down here:\n%s", text)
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
	f.rex("new", "acme", "--", "sleep", "60")
	session := f.rexSession("acme")
	f.write(f.rexState("forwards", "left"), "forward", "server\n"+session+"\n8080:localhost:8080\n")
	f.write(f.rexState("forwards", "left"), "pid", "999999\n")
	host := Host{SSH: "fakehost", Claude: "claude", Roots: []string{"~/developer"}, LocalRoots: []string{"~/laptop"}, Secrets: []string{".env"}}
	if err := startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Ports: []int{3000}}); err != nil {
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

func (f *fixture) hangUpForwards() {
	f.t.Helper()
	dirs, _ := filepath.Glob(f.rexState("forwards", "*"))
	for _, dir := range dirs {
		pid, _ := strconv.Atoi(strings.TrimSpace(f.read(dir, "pid")))
		syscall.Kill(pid, syscall.SIGHUP)
	}
}

func TestTheWatcherReopensForwardsThatStoppedOrDidntSurviveARexRestart(t *testing.T) {
	f := newFixture(t)
	f.rex("new", "acme", "--", "sleep", "60")
	session := f.rexSession("acme")
	id := "0f0f0f0f-1111-2222-3333-999999999996"
	legacy, _ := store.SessionPath("forwards", "0f0f0f0f-1111-2222-3333-999999999997", ".json")
	f.write(filepath.Dir(legacy), filepath.Base(legacy), `{"session":"0f0f0f0f-1111-2222-3333-999999999997","host":"server","ssh":"fakehost","ports":[4000],"pid":1,"state":"connected"}`)
	if err := startForwards(f.machine(), forwardRecord{Session: id, Project: "api", Host: "server", RexSession: session, Ports: []int{3000}}); err != nil {
		t.Fatal(err)
	}
	active := "server " + session + " 3000:localhost:3000 active"
	away := "server " + session + " 3000:localhost:3000 away"
	f.waitForForwards(active)
	if err := restoreForwards(); err != nil {
		t.Fatal(err)
	}
	if calls := f.read(f.rexState(), "calls"); strings.Count(calls, "\n-S server forward new") != 1 {
		t.Errorf("a forward that kept running was started again:\n%s", calls)
	}
	if f.read(filepath.Dir(legacy), filepath.Base(legacy)) != "<missing>" {
		t.Error("a record from magi 1 is still there")
	}
	f.hangUpForwards()
	f.waitForForwards(away)
	if err := restoreForwards(); err != nil {
		t.Fatal(err)
	}
	if got := f.waitForForwards(active); !slices.Equal(got, []string{active}) {
		t.Fatalf("after the forward stopped, forwards = %q, want %q", got, active)
	}
	f.write(f.rexState(), "instance", "second")
	f.hangUpForwards()
	f.waitForForwards(away)
	f.restoredAsShell(id)
	if text, _ := f.call("status", nil); !strings.Contains(text, "localhost:3000  stopped") || strings.Contains(text, "localhost:4000") {
		t.Errorf("status after the restart:\n%s", text)
	}
	if err := restoreForwards(); err != nil {
		t.Fatal(err)
	}
	if got := f.waitForForwards(active); !slices.Equal(got, []string{active}) {
		t.Errorf("after the restart, forwards = %q, want %q", got, active)
	}
	if windows := f.rexWindows(); strings.Count(windows, "magi ports · api") != 1 {
		t.Errorf("Rex has the windows %q, want the forward's stale window replaced", windows)
	}
	if text, _ := f.call("status", nil); !strings.Contains(text, "localhost:3000  forwarding") {
		t.Errorf("status after restoring:\n%s", text)
	}
}
