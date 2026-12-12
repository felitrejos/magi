package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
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
	must(f.t, err)
	must(f.t, os.MkdirAll(dir, 0o700))
	a := &appFixture{fixture: f, logged: logged, dir: dir, q: &requests{here: here, machines: []string{here, "server", "box"}, logger: log.New(logged, "", 0), claims: map[string]*claim{}}}
	a.live(here)
	return a
}

func (a *appFixture) live(machine string, sessions ...liveEntry) {
	a.t.Helper()
	path, err := livePath(machine)
	if err != nil {
		a.t.Fatal(err)
	}
	if err := store.WriteJSON(path, liveMachine{Answering: true, Sessions: append([]liveEntry{}, sessions...)}); err != nil {
		a.t.Fatal(err)
	}
}

func appRequest(kind, session, from, to, digest string) request {
	return request{V: 1, ID: newSessionID(), Kind: kind, Session: session, From: from, To: to, PID: os.Getpid(), Created: time.Now(), Digest: digest}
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
	path, _ := store.Dir("moves.json")
	var moves appMoves
	store.ReadJSON(path, &moves)
	i := slices.IndexFunc(moves.Moves, func(m moveEntry) bool { return m.Request == id })
	if i < 0 {
		return moveEntry{}, false
	}
	return moves.Moves[i], true
}

func (a *appFixture) until(id string, done func(moveEntry) bool) moveEntry {
	a.t.Helper()
	var e moveEntry
	if !eventually(time.Minute, func() bool { found, ok := a.entry(id); e = found; return ok && done(e) }) {
		a.t.Fatalf("request %s never got there; it's %+v", id, e)
	}
	return e
}

func finished(e moveEntry) bool {
	return !e.Finished.IsZero()
}

func (a *appFixture) ask(req request) moveEntry {
	a.t.Helper()
	a.write(req)
	a.q.poll()
	return a.until(req.ID, finished)
}

func cli(id, state string) liveEntry {
	return liveEntry{ID: id, Title: "api", Folder: "/x", State: state}
}

func (a *appFixture) idleSession(id string) sessionProc {
	a.t.Helper()
	proc, _ := a.localSession(id, "idle")
	a.live(a.q.here, cli(id, "idle"))
	return proc
}

func TestTheAppPreviewsThenMovesASessionToTheListItsYesWasFor(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "1a1a1a1a-1111-2222-3333-666666666666"
	a := f.app()
	proc := a.idleSession(id)
	preview := a.ask(appRequest("preview", id, a.q.here, "server", ""))
	if want := agreed(t, pushHere, Move{HostName: "server", Session: harness.Found{ID: id}}).Digest; preview.State != "confirm" || preview.Digest != want || preview.Error != "" || preview.List == nil || !slices.Equal(preview.List.Secrets, []string{".env"}) || !slices.Equal(preview.List.Untracked, []string{"dir with space/untracked.bin"}) {
		t.Errorf("preview = %+v, list %+v, want digest %s", preview, preview.List, want)
	}
	if !stillOpen(proc.exited) || f.read(f.remote, ".env") != "<missing>" {
		t.Fatal("the preview stopped the session or copied something")
	}
	e := a.ask(appRequest("move", id, a.q.here, "server", preview.Digest))
	if e.State != "moved" || e.Error != "" {
		t.Fatalf("move = %+v", e)
	}
	if f.read(f.remote, ".env") != "SECRET=1" {
		t.Error("the session's work didn't go")
	}
	if got := a.logged.String(); !strings.Contains(got, "app: moving session 1a1a1a1a from "+a.q.here+" to server: sync\n") || !strings.Contains(got, "Moved session 1a1a1a1a to server") || strings.Contains(got, ".env") || strings.Contains(got, "untracked.bin") {
		t.Errorf("logged:\n%s", got)
	}
}

func TestTheAppIsToldWhyAMoveCantGoWithoutTheStepItFailedIn(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-777777777777"
	a := f.app()
	a.idleSession(id)
	t.Setenv("MAGI_FAKE_CLAUDE_VERSION", "9.9.9")
	if e := a.ask(appRequest("preview", id, a.q.here, "server", "")); e.State != "failed" || !strings.HasPrefix(e.Error, a.q.here+" has Claude Code 9.9.9") {
		t.Errorf("preview = %+v", e)
	}
}

func TestTheAppPullsASessionFromAHost(t *testing.T) {
	f := newFixture(t)
	id := "1a1a1a1a-1111-2222-3333-888888888888"
	f.sessionToTakeBack(fakeClaudeThatStarts, id)
	a := f.app()
	a.live("server", cli(id, "idle"))
	yes := a.ask(appRequest("preview", id, "server", a.q.here, "")).Digest
	if e := a.ask(appRequest("move", id, "server", a.q.here, yes)); e.State != "moved" {
		t.Fatalf("move = %+v", e)
	}
	if got := f.read(f.local, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt here = %q", got)
	}
}

func TestTheAppsMoveWaitsForABusyTurnToEnd(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	every := requestEvery
	requestEvery = 20 * time.Millisecond
	t.Cleanup(func() { requestEvery = every })
	id := "1a1a1a1a-1111-2222-3333-999999999999"
	a := f.app()
	proc := a.idleSession(id)
	yes := a.ask(appRequest("preview", id, a.q.here, "server", "")).Digest
	a.live(a.q.here, cli(id, "busy"))
	req := appRequest("move", id, a.q.here, "server", yes)
	a.write(req)
	a.q.poll()
	a.until(req.ID, func(e moveEntry) bool { return e.State == "waiting" })
	if !stillOpen(proc.exited) {
		t.Error("the session was stopped while its turn ran")
	}
	a.live(a.q.here, cli(id, "idle"))
	if e := a.until(req.ID, finished); e.State != "moved" {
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
	a := f.app()
	proc := a.idleSession(id)
	for _, c := range []struct {
		name, state, err string
		waitsItOut       bool
		then             func(path string)
	}{
		{"waiting on the user", "failed", "is waiting on you", false, func(string) { a.live(a.q.here, cli(id, "waiting")) }},
		{"deleted", "cancelled", "", false, func(path string) { os.Remove(path) }},
		{"still busy", "failed", "was still in its turn after 500ms", true, func(string) {}},
	} {
		a.live(a.q.here, cli(id, "busy"))
		req := appRequest("move", id, a.q.here, "server", strings.Repeat("0", 64))
		asked := time.Now()
		a.write(req)
		a.q.poll()
		a.until(req.ID, func(e moveEntry) bool { return e.State == "waiting" })
		c.then(filepath.Join(a.dir, "taken", req.ID+".json"))
		if e := a.until(req.ID, finished); e.State != c.state || !strings.Contains(e.Error, c.err) {
			t.Errorf("%s: %+v", c.name, e)
		}
		if waited := time.Since(asked); c.waitsItOut && waited < turnWait {
			t.Errorf("%s: the wait gave up after %s, before its %s were up", c.name, waited, turnWait)
		}
	}
	if !stillOpen(proc.exited) {
		t.Error("the session was stopped")
	}
}

func TestTheAppsRequestIsCheckedBeforeAnythingRuns(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	must(t, os.Mkdir(filepath.Join(a.dir, "taken"), 0o700))
	id := "1a1a1a1a-1111-2222-3333-cccccccccccc"
	for name, c := range map[string]struct {
		change func(*request)
		after  func(path string)
		want   string
	}{
		"a link": {after: func(p string) {
			os.Rename(p, filepath.Join(a.dir, "taken", "real.json"))
			os.Symlink("real.json", p)
		}, want: "the request is a link or another kind of file"},
		"a pipe": {after: func(p string) {
			os.Remove(p)
			syscall.Mkfifo(p, 0o600)
		}, want: "the request is a link or another kind of file"},
		"readable by group": {after: func(p string) { os.Chmod(p, 0o640) }, want: "the request can be read or written by other users"},
		"too large":         {after: func(p string) { f.rewrite(p, func(s string) string { return s + strings.Repeat(" ", requestSize) }) }, want: "larger than 4096 bytes"},
		"unknown field": {after: func(p string) {
			f.rewrite(p, func(s string) string { return strings.Replace(s, `{"v":1`, `{"v":1,"run":"rm -rf ~"`, 1) })
		}, want: "isn't JSON with only the fields magi reads"},
		"not a session":    {change: func(r *request) { r.Session = "../x" }, want: "isn't a session id"},
		"unknown machine":  {change: func(r *request) { r.To = "nas" }, want: "a machine magi doesn't know"},
		"too old":          {change: func(r *request) { r.Created = time.Now().Add(-3 * time.Minute) }, want: "too old"},
		"from the future":  {change: func(r *request) { r.Created = time.Now().Add(time.Minute) }, want: "written in the future"},
		"move without yes": {change: func(r *request) { r.Kind, r.Digest = "move", "" }, want: "needs the digest"},
	} {
		req := appRequest("preview", id, a.q.here, "server", "")
		key := req.ID
		if c.change != nil {
			c.change(&req)
		}
		path := a.writeAs(key, req)
		if c.after != nil {
			c.after(path)
		}
		a.q.poll()
		e := a.until(key, finished)
		if e.State != "failed" || !strings.Contains(e.Error, c.want) || e.List != nil {
			t.Errorf("%s: %+v", name, e)
		}
		if !strings.Contains(a.logged.String(), "request "+store.ShortID(key)+" refused: "+e.Error+"\n") {
			t.Errorf("%s: the log doesn't give the fixed reason:\n%s", name, a.logged.String())
		}
		for _, left := range []string{path, filepath.Join(a.dir, "taken", key+".json")} {
			if _, err := os.Lstat(left); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s: %s is still there", name, left)
			}
		}
	}
	if strings.Contains(a.logged.String(), "rm -rf") || strings.Contains(a.logged.String(), "nas") {
		t.Errorf("the log repeats what a request said:\n%s", a.logged.String())
	}
}

func (f *fixture) rewrite(path string, change func(string) string) {
	f.t.Helper()
	must(f.t, os.WriteFile(path, []byte(change(f.read(filepath.Dir(path), filepath.Base(path)))), 0o600))
}

func TestRequestsInAFolderOthersCanReachOrBehindALinkAreLeftAlone(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	elsewhere := filepath.Join(f.home, "elsewhere")
	f.write(elsewhere, "1a1a1a1a-1111-2222-3333-000000000001.json", "{}")
	must(t, os.Chmod(elsewhere, 0o700))
	must(t, os.Symlink(elsewhere, filepath.Join(a.dir, "taken")))
	a.q.claims["1a1a1a1a-1111-2222-3333-000000000001"] = &claim{at: time.Now().Add(-time.Hour)}
	req := appRequest("preview", "1a1a1a1a-1111-2222-3333-cccccccccccc", a.q.here, "server", "")
	waiting := a.write(req)
	a.q.poll()
	if _, err := os.Stat(filepath.Join(elsewhere, "1a1a1a1a-1111-2222-3333-000000000001.json")); err != nil {
		t.Error("a file behind a link named taken was removed")
	}
	must(t, os.Remove(filepath.Join(a.dir, "taken")))
	must(t, os.Chmod(a.dir, 0o755))
	a.q.poll()
	a.q.poll()
	if _, err := os.Stat(waiting); err != nil {
		t.Error("a request was taken from a folder that isn't private")
	}
	if _, ok := a.entry(req.ID); ok {
		t.Error("a request was run from a folder that isn't private")
	}
	if got := a.logged.String(); strings.Count(got, "the requests can't be read") != 2 || !strings.Contains(got, "the taken folder is a link") || !strings.Contains(got, "the requests folder can be read or written by other users") {
		t.Errorf("logged:\n%s", got)
	}
}

func TestARequestRunsAtMostOnceEvenAfterTheAppDeletesIt(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-dddddddddddd"
	a := f.app()
	a.idleSession(id)
	req := appRequest("preview", id, a.q.here, "server", "")
	first := a.ask(req)
	must(t, os.Remove(filepath.Join(a.dir, "taken", req.ID+".json")))
	path := a.write(req)
	a.q.poll()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the replayed request is still there")
	}
	if again, _ := a.entry(req.ID); again.Finished != first.Finished || !strings.Contains(a.logged.String(), "was taken before") {
		t.Errorf("the replayed request ran again: %+v", again)
	}
}

func TestARestartMarksTheAppsUnfinishedMovesAndSettlesTheInterruptedOnes(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	cutOff, gone, done, failed := newSessionID(), newSessionID(), newSessionID(), newSessionID()
	var journals []string
	for _, id := range []string{cutOff, failed} {
		journal, _ := movePath(id)
		f.write(filepath.Dir(journal), filepath.Base(journal), "{}")
		journals = append(journals, journal)
	}
	path, _ := store.Dir("moves.json")
	if err := store.WriteJSON(path, appMoves{[]moveEntry{
		{Request: cutOff, Session: cutOff, From: a.q.here, To: "server", State: "moving", Step: "sync"},
		{Request: failed, Session: failed, From: a.q.here, To: "server", State: "moving", Step: "sync"},
		{Request: gone, Session: gone, State: "moving", Step: "sync"},
		{Request: done, State: "moved", Finished: time.Now()},
	}}); err != nil {
		t.Fatal(err)
	}
	taken := filepath.Join(a.dir, "taken")
	must(t, os.Mkdir(taken, 0o700))
	f.write(taken, cutOff+".json", "{}")
	must(t, a.q.restore())
	if e, _ := a.entry(cutOff); e.State != "interrupted" || e.Step != "" || !strings.Contains(e.Error, "settles it on its own") || !e.Finished.IsZero() {
		t.Errorf("a move with a journal: %+v", e)
	}
	if e, _ := a.entry(gone); e.State != "failed" || e.Error != "magi's watcher restarted" || e.Finished.IsZero() {
		t.Errorf("a move without a journal: %+v", e)
	}
	if _, kept := a.entry(done); !kept {
		t.Error("a finished move wasn't kept")
	}
	a.q.poll()
	if _, remembered := a.q.claims[cutOff]; !remembered {
		t.Error("a request taken before the restart isn't remembered")
	}
	for _, journal := range journals {
		os.Remove(journal)
	}
	a.q.settle([]recovered{{session: cutOff, live: "server", settled: true}, {session: failed, live: a.q.here, settled: true, report: "the copy here is the live one"}})
	if e, _ := a.entry(cutOff); e.State != "moved" || e.Finished.IsZero() {
		t.Errorf("a move settled on its target: %+v", e)
	}
	if e, _ := a.entry(failed); e.State != "failed" || e.Error != "the copy here is the live one" {
		t.Errorf("a move settled on its source: %+v", e)
	}
}

func newSessionID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func TestARequestThatCantBeTakenStaysForTheNextTry(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	a := f.app()
	id := newSessionID()
	a.idleSession(id)
	a.q.poll()
	req := appRequest("preview", id, a.q.here, "server", "")
	blocker := filepath.Join(a.dir, "taken", req.ID+".json")
	must(t, os.Mkdir(blocker, 0o700))
	path := a.write(req)
	a.q.poll()
	a.q.poll()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("the request was removed after taking it failed once: %v", err)
	}
	if n := strings.Count(a.logged.String(), "stays for the next try"); n != 1 {
		t.Errorf("taking the request failed twice and was logged %d times, want once", n)
	}
	must(t, os.Remove(blocker))
	a.q.poll()
	if e := a.until(req.ID, finished); e.State != "confirm" {
		t.Errorf("the request once it could be taken: %+v", e)
	}
}
