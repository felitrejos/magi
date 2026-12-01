package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

type appFixture struct {
	*fixture
	q      *requests
	logged *strings.Builder
	dir    string
}

func (f *fixture) app() *appFixture {
	f.t.Helper()
	here := f.machine().Name()
	logged := &strings.Builder{}
	dir, err := store.Dir("requests")
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	liveFiles.Lock()
	liveMoves = map[string][]moveEntry{}
	liveFiles.Unlock()
	a := &appFixture{fixture: f, logged: logged, dir: dir, q: &requests{here: here, machines: []string{here, "server", "box"}, logger: log.New(logged, "", 0), active: map[string]bool{}}}
	a.live(here)
	return a
}

func (a *appFixture) live(machine string, sessions ...liveEntry) {
	a.t.Helper()
	path, err := livePath(machine)
	if err != nil {
		a.t.Fatal(err)
	}
	var live liveMachine
	store.ReadJSON(path, &live)
	live.Answering, live.Sessions = true, append([]liveEntry{}, sessions...)
	if err := store.WriteJSON(path, live); err != nil {
		a.t.Fatal(err)
	}
}

func (a *appFixture) request(kind, session, from, to, digest string) request {
	return request{V: 1, ID: store.NewSessionID(), Kind: kind, Session: session, From: from, To: to, PID: os.Getpid(), Created: time.Now(), Digest: digest}
}

func (a *appFixture) write(req request) string {
	a.t.Helper()
	return a.writeAs(req.ID, req)
}

func (a *appFixture) writeAs(name string, req request) string {
	a.t.Helper()
	data, err := json.Marshal(req)
	if err != nil {
		a.t.Fatal(err)
	}
	path := filepath.Join(a.dir, name+".json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		a.t.Fatal(err)
	}
	return path
}

func (a *appFixture) entry(id string) (moveEntry, bool) {
	a.t.Helper()
	path, _ := livePath(a.q.here)
	var live liveMachine
	store.ReadJSON(path, &live)
	i := slices.IndexFunc(live.Moves, func(m moveEntry) bool { return m.Request == id })
	if i < 0 {
		return moveEntry{}, false
	}
	return live.Moves[i], true
}

func (a *appFixture) until(id string, done func(moveEntry) bool) moveEntry {
	a.t.Helper()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if e, ok := a.entry(id); ok && done(e) {
			return e
		}
	}
	e, _ := a.entry(id)
	a.t.Fatalf("request %s never got there; it's %+v", id, e)
	return e
}

func (a *appFixture) ask(req request) moveEntry {
	a.t.Helper()
	a.write(req)
	a.q.poll()
	return a.until(req.ID, func(e moveEntry) bool { return !e.Finished.IsZero() })
}

func cli(id, state string) liveEntry {
	return liveEntry{ID: id, Title: "api", Folder: "/x", State: state, Entrypoint: "cli"}
}

func running(cmd *exec.Cmd) bool {
	return cmd.Process.Signal(syscall.Signal(0)) == nil
}

func TestTheAppPreviewsAMoveWithoutStoppingTheSession(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "1a1a1a1a-1111-2222-3333-555555555555"
	proc, _ := f.localSession(id, "idle")
	a := f.app()
	a.live(a.q.here, cli(id, "idle"))
	e := a.ask(a.request("preview", id, a.q.here, "server", ""))
	want := agreed(t, pushHere, Move{HostName: "server", Session: remoteSession{ID: id}}).Digest
	if e.State != "confirm" || e.Digest != want || e.List == nil || !slices.Equal(e.List.Secrets, []string{".env"}) || !slices.Equal(e.List.Untracked, []string{"dir with space/untracked.bin"}) || e.Title != "api" {
		t.Errorf("preview = %+v, list %+v, want digest %s", e, e.List, want)
	}
	if !running(proc) || f.read(f.remote, ".env") != "<missing>" {
		t.Error("the preview stopped the session or copied something")
	}
}

func TestTheAppMovesASessionToTheListItsYesWasFor(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "1a1a1a1a-1111-2222-3333-666666666666"
	proc, _ := f.localSession(id, "idle")
	go proc.Wait()
	a := f.app()
	a.live(a.q.here, cli(id, "idle"))
	yes := a.ask(a.request("preview", id, a.q.here, "server", "")).Digest
	e := a.ask(a.request("move", id, a.q.here, "server", yes))
	if e.State != "moved" || !strings.Contains(e.Where, "tmux") || e.Error != "" || !slices.ContainsFunc(e.Steps, func(s stepTime) bool { return s.Name == "sync" }) {
		t.Fatalf("move = %+v", e)
	}
	if f.read(f.remote, ".env") != "SECRET=1" {
		t.Error("the session's work didn't go")
	}
	if entries, err := readLog(); err != nil || len(entries) != 1 || entries[0].Via != "app" || entries[0].Session != id {
		t.Errorf("log = %+v, %v", entries, err)
	}
	if got := a.logged.String(); !strings.Contains(got, "app: moving session 1a1a1a1a from "+a.q.here+" to server: sync\n") || !strings.Contains(got, "Moved session 1a1a1a1a to server") || strings.Contains(got, ".env") || strings.Contains(got, "untracked.bin") {
		t.Errorf("logged:\n%s", got)
	}
}

func TestTheAppsMoveAsksAgainWhenWhatGoesChangedSinceItsYes(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "1a1a1a1a-1111-2222-3333-777777777777"
	proc, _ := f.localSession(id, "idle")
	a := f.app()
	a.live(a.q.here, cli(id, "idle"))
	yes := a.ask(a.request("preview", id, a.q.here, "server", "")).Digest
	f.write(f.local, "notes.txt", "new since the yes")
	e := a.ask(a.request("move", id, a.q.here, "server", yes))
	if e.State != "confirm" || e.Digest == yes || !strings.Contains(e.Error, "what goes changed since the user's yes") || e.List == nil || !slices.Contains(e.List.Untracked, "notes.txt") {
		t.Errorf("move = %+v", e)
	}
	if !running(proc) || f.read(f.remote, ".env") != "<missing>" {
		t.Error("the session was stopped or its work went")
	}
	if strings.Contains(a.logged.String(), "notes.txt") {
		t.Errorf("the log names a file:\n%s", a.logged.String())
	}
}

func TestTheAppPullsASessionFromAHost(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-888888888888"
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.sessionLeftOnServer(server, id)
	a := f.app()
	a.live("server", cli(id, "idle"))
	yes := a.ask(a.request("preview", id, "server", a.q.here, "")).Digest
	if e := a.ask(a.request("move", id, "server", a.q.here, yes)); e.State != "moved" {
		t.Fatalf("move = %+v", e)
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt here = %q", got)
	}
}

func TestTheAppsMoveOfABusySessionWaitsForItsTurnToEnd(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	every := requestEvery
	requestEvery = 20 * time.Millisecond
	t.Cleanup(func() { requestEvery = every })
	id := "1a1a1a1a-1111-2222-3333-999999999999"
	proc, _ := f.localSession(id, "idle")
	go proc.Wait()
	a := f.app()
	a.live(a.q.here, cli(id, "busy"))
	yes := a.ask(a.request("preview", id, a.q.here, "server", "")).Digest
	req := a.request("move", id, a.q.here, "server", yes)
	a.write(req)
	a.q.poll()
	a.until(req.ID, func(e moveEntry) bool { return e.State == "waiting" })
	time.Sleep(100 * time.Millisecond)
	if !running(proc) {
		t.Fatal("the busy session was stopped")
	}
	a.live(a.q.here, cli(id, "idle"))
	if e := a.until(req.ID, func(e moveEntry) bool { return !e.Finished.IsZero() }); e.State != "moved" {
		t.Errorf("move = %+v", e)
	}
}

func TestTheAppsWaitEndsWhenTheSessionWaitsOnTheUserOrTheRequestIsDeletedOrTimeRunsOut(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	every, wait := requestEvery, turnWait
	requestEvery, turnWait = 20*time.Millisecond, 500*time.Millisecond
	t.Cleanup(func() { requestEvery, turnWait = every, wait })
	id := "1a1a1a1a-1111-2222-3333-aaaaaaaaaaaa"
	proc, _ := f.localSession(id, "idle")
	a := f.app()
	for _, c := range []struct {
		name, state, err string
		then             func(path string)
	}{
		{"waiting on the user", "failed", "is waiting on you", func(string) { a.live(a.q.here, cli(id, "waiting")) }},
		{"deleted", "cancelled", "", func(path string) { os.Remove(path) }},
		{"still busy", "failed", "was still in its turn after 500ms", func(string) {}},
	} {
		a.live(a.q.here, cli(id, "busy"))
		req := a.request("move", id, a.q.here, "server", strings.Repeat("0", 64))
		a.write(req)
		a.q.poll()
		a.until(req.ID, func(e moveEntry) bool { return e.State == "waiting" })
		c.then(filepath.Join(a.dir, "taken", req.ID+".json"))
		if e := a.until(req.ID, func(e moveEntry) bool { return !e.Finished.IsZero() }); e.State != c.state || !strings.Contains(e.Error, c.err) {
			t.Errorf("%s: %+v", c.name, e)
		}
	}
	if !running(proc) {
		t.Error("the session was stopped")
	}
}

func TestTheAppCantMoveSessionsItShouldNeverSend(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	a := f.app()
	desktop, rc, gone := "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb1", "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb2", "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb3"
	inApp := liveEntry{ID: desktop, Title: "app", State: "idle", Entrypoint: "claude-desktop", HostSession: "local_1"}
	underRC := liveEntry{ID: rc, Title: "rc", State: "idle", Entrypoint: "sdk-cli"}
	a.live(a.q.here, inApp, underRC)
	for id, want := range map[string]string{
		desktop: "wasn't started with the claude command",
		rc:      "wasn't started with the claude command",
		gone:    "isn't running on " + a.q.here,
	} {
		if e := a.ask(a.request("preview", id, a.q.here, "server", "")); e.State != "failed" || !strings.Contains(e.Error, want) {
			t.Errorf("%s: %+v", id, e)
		}
	}
	stale := "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb4"
	path, _ := livePath("server")
	if err := store.WriteJSON(path, liveMachine{Sessions: []liveEntry{cli(stale, "idle")}}); err != nil {
		t.Fatal(err)
	}
	if e := a.ask(a.request("preview", stale, "server", a.q.here, "")); e.State != "failed" || !strings.Contains(e.Error, "server isn't answering") {
		t.Errorf("a session on a machine that stopped answering: %+v", e)
	}
}

func TestTheAppsRequestIsCheckedBeforeAnythingRuns(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-cccccccccccc"
	proc, _ := f.localSession(id, "idle")
	a := f.app()
	a.live(a.q.here, cli(id, "idle"))
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	yes := strings.Repeat("0", 64)
	for name, c := range map[string]struct {
		change func(*request)
		after  func(path string)
		want   string
	}{
		"another version":  {change: func(r *request) { r.V = 2 }, want: "version 2"},
		"another id":       {change: func(r *request) { r.ID = store.NewSessionID() }, want: "isn't its file name"},
		"another kind":     {change: func(r *request) { r.Kind = "delete" }, want: `"delete" isn't a kind`},
		"not a session":    {change: func(r *request) { r.Session = "../x" }, want: "is not a session id"},
		"unknown machine":  {change: func(r *request) { r.To = "nas" }, want: `doesn't know`},
		"to itself":        {change: func(r *request) { r.To = r.From }, want: "between " + a.q.here + " and another machine"},
		"host to host":     {change: func(r *request) { r.From, r.To = "server", "box" }, want: "between " + a.q.here + " and another machine"},
		"too old":          {change: func(r *request) { r.Created = time.Now().Add(-3 * time.Minute) }, want: "too old"},
		"from the future":  {change: func(r *request) { r.Created = time.Now().Add(time.Minute) }, want: "written in the future"},
		"app gone":         {change: func(r *request) { r.PID = ended.Process.Pid }, want: "isn't running"},
		"no pid":           {change: func(r *request) { r.PID = 0 }, want: "isn't running"},
		"move without yes": {change: func(r *request) { r.Kind, r.Digest = "move", "" }, want: "needs the digest"},
		"uppercase digest": {change: func(r *request) { r.Kind, r.Digest = "move", strings.ToUpper(strings.Repeat("ab", 32)) }, want: "needs the digest"},
		"preview with yes": {change: func(r *request) { r.Digest = yes }, want: "takes no digest"},
		"unknown field": {after: func(p string) {
			f.rewrite(p, func(s string) string { return strings.Replace(s, `{"v":1`, `{"v":1,"run":"rm -rf ~"`, 1) })
		}, want: "unknown field"},
		"more after":        {after: func(p string) { f.rewrite(p, func(s string) string { return s + "{}" }) }, want: "more after its JSON"},
		"too large":         {after: func(p string) { f.rewrite(p, func(s string) string { return s + strings.Repeat(" ", requestSize) }) }, want: "larger than 4096 bytes"},
		"readable by group": {after: func(p string) { os.Chmod(p, 0o640) }, want: "the request can be read or written by other users"},
		"a pipe": {after: func(p string) {
			os.Remove(p)
			syscall.Mkfifo(p, 0o600)
		}, want: "the request is a link or another kind of file"},
		"a link": {after: func(p string) {
			target := filepath.Join(f.home, "elsewhere.json")
			os.Rename(p, target)
			os.Symlink(target, p)
		}, want: "too many levels of symbolic links"},
	} {
		req := a.request("preview", id, a.q.here, "server", "")
		key := req.ID
		if c.change != nil {
			c.change(&req)
		}
		path := a.writeAs(key, req)
		if c.after != nil {
			c.after(path)
		}
		a.q.poll()
		e := a.until(key, func(e moveEntry) bool { return !e.Finished.IsZero() })
		if e.State != "failed" || !strings.Contains(e.Error, c.want) || e.List != nil {
			t.Errorf("%s: %+v", name, e)
		}
		for _, left := range []string{path, filepath.Join(a.dir, "taken", key+".json")} {
			if _, err := os.Lstat(left); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: %s is still there", name, left)
			}
		}
	}
	if err := os.Chmod(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if e := a.ask(a.request("preview", id, a.q.here, "server", "")); e.State != "failed" || !strings.Contains(e.Error, "the requests folder can be read or written by other users") {
		t.Errorf("a folder others can read: %+v", e)
	}
	if !running(proc) || strings.Contains(a.logged.String(), "Moved") {
		t.Error("a refused request stopped or moved the session")
	}
}

func (f *fixture) rewrite(path string, change func(string) string) {
	f.t.Helper()
	if err := os.WriteFile(path, []byte(change(f.read(filepath.Dir(path), filepath.Base(path)))), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestARequestRunsAtMostOnce(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-dddddddddddd"
	f.localSession(id, "idle")
	a := f.app()
	a.live(a.q.here, cli(id, "idle"))
	req := a.request("preview", id, a.q.here, "server", "")
	first := a.ask(req)
	path := a.write(req)
	a.q.poll()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the replayed request is still there")
	}
	if again, _ := a.entry(req.ID); again.Finished != first.Finished || !strings.Contains(a.logged.String(), "was already taken") {
		t.Errorf("the replayed request ran again: %+v", again)
	}
}

func TestTheAppsMovesStayInTheLiveFileForAMinuteAfterTheyFinishAndARestartFailsTheUnfinished(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	moving, finished, old, added := "2a2a2a2a-1111-2222-3333-444444444444", "3a3a3a3a-1111-2222-3333-444444444444", "4a4a4a4a-1111-2222-3333-444444444444", "5a5a5a5a-1111-2222-3333-444444444444"
	path, _ := livePath(a.q.here)
	if err := store.WriteJSON(path, liveMachine{Sessions: []liveEntry{}, Moves: []moveEntry{
		{Request: moving, State: "moving", Step: "sync"},
		{Request: finished, State: "moved", Finished: time.Now()},
		{Request: old, State: "moved", Finished: time.Now().Add(-movesKept - time.Second)},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := restoreMoves(a.q.here); err != nil {
		t.Fatal(err)
	}
	w := newWatcher(a.q.here, "", nil, log.New(io.Discard, "", 0), "")
	if err := w.save(); err != nil {
		t.Fatal(err)
	}
	_, kept := a.entry(finished)
	_, gone := a.entry(old)
	if e, _ := a.entry(moving); e.State != "failed" || e.Error != "magi's watcher restarted" || e.Step != "" || e.Finished.IsZero() || !kept || gone {
		t.Errorf("after a restart: unfinished %+v, finished kept %v, old kept %v", e, kept, gone)
	}
	a.q.report(moveEntry{Request: added, State: "checking"})
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := w.save(); err != nil {
		t.Fatalf("a save over an unreadable live file: %v", err)
	}
	if e, ok := a.entry(added); !ok || e.State != "checking" {
		t.Errorf("a save lost a move reported since: %+v", e)
	}
}

func TestTakenRequestsStayUntilTheyExpireAndNoLongerRun(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	taken := filepath.Join(a.dir, "taken")
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	expired, running, fresh := store.NewSessionID(), store.NewSessionID(), store.NewSessionID()
	old := time.Now().Add(-requestTTL - time.Second)
	for _, id := range []string{expired, running, fresh} {
		f.write(taken, id+".json", "{}")
	}
	for _, id := range []string{expired, running} {
		if err := os.Chtimes(filepath.Join(taken, id+".json"), old, old); err != nil {
			t.Fatal(err)
		}
	}
	a.q.active[running] = true
	a.ask(a.request("preview", "1a1a1a1a-1111-2222-3333-eeeeeeeeeeee", a.q.here, "server", ""))
	for id, want := range map[string]bool{expired: false, running: true, fresh: true} {
		if _, err := os.Stat(filepath.Join(taken, id+".json")); (err == nil) != want {
			t.Errorf("taken request %s kept %v, want %v", id, err == nil, want)
		}
	}
}
