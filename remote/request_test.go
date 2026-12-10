package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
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
	return liveEntry{ID: id, Title: "api", Folder: "/x", State: state, Entrypoint: "cli"}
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
	for _, untested := range []string{"here", "server"} {
		t.Run(untested, func(t *testing.T) {
			f := newFixture(t)
			f.serverHome()
			f.moveHost(fakeClaudeThatStarts)
			id := "1a1a1a1a-1111-2222-3333-777777777777"
			a := f.app()
			a.idleSession(id)
			machine := a.q.here
			if untested == "here" {
				t.Setenv("MAGI_FAKE_CLAUDE_VERSION", "9.9.9")
			} else {
				claude := filepath.Join(f.home, "bin", "claude")
				untestedClaude := f.tool("claude-9.9.9", "#!/bin/sh\nMAGI_FAKE_CLAUDE_VERSION=9.9.9 exec "+sh.Quote(claude)+" \"$@\"\n")
				f.config(strings.Replace(f.read(filepath.Join(f.home, ".config", "magi"), "config.toml"), claude, untestedClaude, 1))
				machine = "fakehost"
			}
			e := a.ask(appRequest("preview", id, a.q.here, "server", ""))
			if e.State != "failed" || !strings.HasPrefix(e.Error, machine+" has Claude Code 9.9.9") {
				t.Errorf("preview = %+v", e)
			}
		})
	}
}

func TestTheAppsMoveAsksAgainWhenWhatGoesChangedSinceItsYes(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	f.messUp(f.local)
	id := "1a1a1a1a-1111-2222-3333-777777777777"
	a := f.app()
	proc := a.idleSession(id)
	yes := a.ask(appRequest("preview", id, a.q.here, "server", "")).Digest
	f.write(f.local, "notes.txt", "new since the yes")
	e := a.ask(appRequest("move", id, a.q.here, "server", yes))
	if e.State != "confirm" || e.Digest == yes || !strings.Contains(e.Error, "what goes changed since the user's yes") || e.List == nil || !slices.Contains(e.List.Untracked, "notes.txt") {
		t.Errorf("move = %+v", e)
	}
	if !stillOpen(proc.exited) || f.read(f.remote, ".env") != "<missing>" {
		t.Error("the session was stopped or its work went")
	}
	if strings.Contains(a.logged.String(), "notes.txt") {
		t.Errorf("the log names a file:\n%s", a.logged.String())
	}
}

func TestTheAppSaysInItsOwnWordsWhenASessionStartsATurnAsItStops(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	id := "1a1a1a1a-1111-2222-3333-777777777778"
	a := f.app()
	proc, _ := a.localSession(id, "busy")
	a.live(a.q.here, cli(id, "idle"))
	yes := a.ask(appRequest("preview", id, a.q.here, "server", "")).Digest
	if e := a.ask(appRequest("move", id, a.q.here, "server", yes)); e.State != "failed" || e.Error != "the session started a turn just as it was about to move, so it stays where it is" {
		t.Errorf("move = %+v", e)
	}
	if !stillOpen(proc.exited) {
		t.Error("the busy session was stopped")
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

func TestTheAppsMoveQueuesBehindAnotherAndWaitsForABusyTurnToEnd(t *testing.T) {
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
	a.q.moving.Lock()
	req := appRequest("move", id, a.q.here, "server", yes)
	cancelled := appRequest("move", id, a.q.here, "server", yes)
	a.write(req)
	a.write(cancelled)
	a.q.poll()
	a.until(req.ID, func(e moveEntry) bool { return e.State == "queued" })
	a.until(cancelled.ID, func(e moveEntry) bool { return e.State == "queued" })
	if err := os.Remove(filepath.Join(a.dir, "taken", cancelled.ID+".json")); err != nil {
		t.Fatal(err)
	}
	if e := a.until(cancelled.ID, finished); e.State != "cancelled" || !stillOpen(proc.exited) {
		t.Errorf("a queued move the app cancelled: %+v", e)
	}
	a.live(a.q.here, cli(id, "busy"))
	a.q.moving.Unlock()
	a.until(req.ID, func(e moveEntry) bool { return e.State == "waiting" })
	a.live(a.q.here, cli(id, "idle"))
	if e := a.until(req.ID, finished); e.State != "moved" {
		t.Errorf("move = %+v", e)
	}
	a.q.moving.Lock()
	again := appRequest("move", id, a.q.here, "server", yes)
	a.write(again)
	a.q.poll()
	a.until(again.ID, func(e moveEntry) bool { return e.State == "queued" })
	a.live(a.q.here, cli(id, "waiting"))
	a.q.moving.Unlock()
	if e := a.until(again.ID, finished); e.State != "failed" || !strings.Contains(e.Error, "is waiting on you") {
		t.Errorf("a queued move whose session then waits on the user: %+v", e)
	}
}

func TestTheAppsWaitEndsWhenTheSessionWaitsOnTheUserOrEndsOrTheRequestIsDeletedOrTheWatcherRestartsOrTimeRunsOut(t *testing.T) {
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
		{"ended", "failed", "isn't running", false, func(string) { a.live(a.q.here) }},
		{"deleted", "cancelled", "", false, func(path string) { os.Remove(path) }},
		{"still busy", "failed", "was still in its turn after 500ms", true, func(string) {}},
		{"not answering", "failed", "isn't answering", true, func(string) {
			path, _ := livePath(a.q.here)
			store.WriteJSON(path, liveMachine{Sessions: []liveEntry{cli(id, "idle")}})
		}},
		{"the watcher waiting to restart", "failed", "magi's watcher restarted", false, func(string) {
			taking.close()
			t.Cleanup(func() { reopenTaking(t) })
		}},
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

func TestTheAppCantMoveSessionsItShouldNeverSend(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	a := f.app()
	desktop, gone := "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb1", "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb4"
	a.live(a.q.here, liveEntry{ID: desktop, Title: "app", State: "idle", Entrypoint: "claude-desktop", Refusal: "it isn't a terminal claude session"})
	for id, want := range map[string]string{
		desktop: "can't move: it isn't a terminal claude session",
		gone:    "isn't running on " + a.q.here,
	} {
		if e := a.ask(appRequest("preview", id, a.q.here, "server", "")); e.State != "failed" || !strings.Contains(e.Error, want) {
			t.Errorf("%s: %+v", id, e)
		}
	}
	path, _ := livePath("server")
	if err := store.WriteJSON(path, liveMachine{Sessions: []liveEntry{cli(gone, "idle")}}); err != nil {
		t.Fatal(err)
	}
	if e := a.ask(appRequest("preview", gone, "server", a.q.here, "")); e.State != "failed" || !strings.Contains(e.Error, "server isn't answering") {
		t.Errorf("a session on a machine that stopped answering: %+v", e)
	}
}

func TestTheAppsRequestIsCheckedBeforeAnythingRuns(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	ended := exec.Command("true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(a.dir, "taken"), 0o700); err != nil {
		t.Fatal(err)
	}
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
		"more after":       {after: func(p string) { f.rewrite(p, func(s string) string { return s + "{}" }) }, want: "more after its JSON"},
		"another version":  {change: func(r *request) { r.V = 2 }, want: "isn't version 1"},
		"another id":       {change: func(r *request) { r.ID = newSessionID() }, want: "isn't its file name"},
		"another kind":     {change: func(r *request) { r.Kind = "delete" }, want: "neither a preview nor a move"},
		"not a session":    {change: func(r *request) { r.Session = "../x" }, want: "isn't a session id"},
		"unknown machine":  {change: func(r *request) { r.To = "nas" }, want: "a machine magi doesn't know"},
		"same machine":     {change: func(r *request) { r.From, r.To = "server", "server" }, want: "moves a session to the machine it's on"},
		"too old":          {change: func(r *request) { r.Created = time.Now().Add(-3 * time.Minute) }, want: "too old"},
		"from the future":  {change: func(r *request) { r.Created = time.Now().Add(time.Minute) }, want: "written in the future"},
		"app gone":         {change: func(r *request) { r.PID = ended.Process.Pid }, want: "isn't running"},
		"move without yes": {change: func(r *request) { r.Kind, r.Digest = "move", "" }, want: "needs the digest"},
		"preview with yes": {change: func(r *request) { r.Digest = strings.Repeat("0", 64) }, want: "takes no digest"},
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
	if err := os.WriteFile(path, []byte(change(f.read(filepath.Dir(path), filepath.Base(path)))), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestRequestsInAFolderOthersCanReachOrBehindALinkAreLeftAlone(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	elsewhere := filepath.Join(f.home, "elsewhere")
	f.write(elsewhere, "1a1a1a1a-1111-2222-3333-000000000001.json", "{}")
	if err := os.Chmod(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(a.dir, "taken")); err != nil {
		t.Fatal(err)
	}
	a.q.claims["1a1a1a1a-1111-2222-3333-000000000001"] = &claim{at: time.Now().Add(-time.Hour)}
	req := appRequest("preview", "1a1a1a1a-1111-2222-3333-cccccccccccc", a.q.here, "server", "")
	waiting := a.write(req)
	a.q.poll()
	if _, err := os.Stat(filepath.Join(elsewhere, "1a1a1a1a-1111-2222-3333-000000000001.json")); err != nil {
		t.Error("a file behind a link named taken was removed")
	}
	if err := os.Remove(filepath.Join(a.dir, "taken")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(a.dir, 0o755); err != nil {
		t.Fatal(err)
	}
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
	if err := os.Remove(filepath.Join(a.dir, "taken", req.ID+".json")); err != nil {
		t.Fatal(err)
	}
	path := a.write(req)
	a.q.poll()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("the replayed request is still there")
	}
	if again, _ := a.entry(req.ID); again.Finished != first.Finished || !strings.Contains(a.logged.String(), "was taken before") {
		t.Errorf("the replayed request ran again: %+v", again)
	}
}

func TestTakenRequestsGoOnceTheyExpireAndNoLongerRun(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	taken := filepath.Join(a.dir, "taken")
	if err := os.Mkdir(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	expired, running, fresh, folder := newSessionID(), newSessionID(), newSessionID(), newSessionID()
	for _, id := range []string{expired, running, fresh} {
		f.write(taken, id+".json", "{}")
	}
	if err := os.MkdirAll(filepath.Join(taken, folder+".json", "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-requestTTL - time.Second)
	a.q.claims[expired], a.q.claims[running], a.q.claims[fresh], a.q.claims[folder] = &claim{at: old}, &claim{at: old, running: true}, &claim{at: time.Now()}, &claim{at: old}
	a.q.poll()
	for id, want := range map[string]bool{expired: false, running: true, fresh: true, folder: true} {
		if _, err := os.Stat(filepath.Join(taken, id+".json")); (err == nil) != want {
			t.Errorf("taken request %s kept %v, want %v", id, err == nil, want)
		}
	}
	if _, ok := a.q.claims[expired]; ok {
		t.Error("an expired request is still remembered")
	}
}

func TestARestartMarksTheAppsUnfinishedMovesAndSettlesTheInterruptedOnes(t *testing.T) {
	f := newFixture(t)
	a := f.app()
	cutOff, gone, done, old, failed, elsewhere := newSessionID(), newSessionID(), newSessionID(), newSessionID(), newSessionID(), newSessionID()
	var journals []string
	for _, id := range []string{cutOff, failed, elsewhere} {
		journal, _ := movePath(id)
		f.write(filepath.Dir(journal), filepath.Base(journal), "{}")
		journals = append(journals, journal)
	}
	path, _ := store.Dir("moves.json")
	if err := store.WriteJSON(path, appMoves{[]moveEntry{
		{Request: cutOff, Session: cutOff, From: a.q.here, To: "server", State: "moving", Step: "sync"},
		{Request: failed, Session: failed, From: a.q.here, To: "server", State: "moving", Step: "sync"},
		{Request: elsewhere, Session: elsewhere, From: a.q.here, To: "server", State: "moving", Step: "sync"},
		{Request: gone, Session: gone, State: "moving", Step: "sync"},
		{Request: done, State: "moved", Finished: time.Now()},
		{Request: old, State: "moved", Finished: time.Now().Add(-movesKept - time.Second)},
	}}); err != nil {
		t.Fatal(err)
	}
	taken := filepath.Join(a.dir, "taken")
	if err := os.Mkdir(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	f.write(taken, cutOff+".json", "{}")
	if err := a.q.restore(); err != nil {
		t.Fatal(err)
	}
	if e, _ := a.entry(cutOff); e.State != "interrupted" || e.Step != "" || !strings.Contains(e.Error, "settles it on its own") || !e.Finished.IsZero() {
		t.Errorf("a move with a journal: %+v", e)
	}
	if e, _ := a.entry(gone); e.State != "failed" || e.Error != "magi's watcher restarted" || e.Finished.IsZero() {
		t.Errorf("a move without a journal: %+v", e)
	}
	_, kept := a.entry(done)
	_, stale := a.entry(old)
	if !kept || stale {
		t.Errorf("finished moves: recent kept %v, old kept %v", kept, stale)
	}
	a.q.poll()
	if _, remembered := a.q.claims[cutOff]; !remembered {
		t.Error("a request taken before the restart isn't remembered")
	}
	for _, journal := range journals {
		os.Remove(journal)
	}
	a.live("server", cli(elsewhere, "idle"))
	a.q.settle([]recovered{{session: cutOff, live: "server", settled: true}, {session: failed, live: a.q.here, settled: true, report: "the copy here is the live one"}})
	if e, _ := a.entry(cutOff); e.State != "moved" || e.Finished.IsZero() {
		t.Errorf("a move settled on its target: %+v", e)
	}
	if e, _ := a.entry(failed); e.State != "failed" || e.Error != "the copy here is the live one" {
		t.Errorf("a move settled on its source: %+v", e)
	}
	if e, _ := a.entry(elsewhere); e.State != "moved" {
		t.Errorf("a move settled by another magi that now runs on its target: %+v", e)
	}
}

func TestMoveSessionLeavesASessionThatIsntATerminalSessionWhereItIs(t *testing.T) {
	for _, c := range []struct {
		name, entrypoint string
		live             bool
	}{
		{"quit in the Claude app", `,"entrypoint":"claude-desktop"`, false},
		{"live from the SDK", `,"entrypoint":"sdk-cli"`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			server := f.serverHome()
			f.moveHost(fakeClaudeThatStarts)
			f.clone(f.remote)
			id := "1a1a1a1a-1111-2222-3333-bbbbbbbbbbb5"
			transcript := f.quitSession(server, f.remote, id)
			var exited <-chan struct{}
			if c.live {
				proc := running(t, "claude-session-"+id[:8])
				f.register(server, proc.pid, `"sessionId":"`+id+`","cwd":"`+f.remote+`","startedAt":1,"status":"idle"`+c.entrypoint)
				exited = proc.exited
			} else {
				f.write(filepath.Dir(transcript), filepath.Base(transcript), `{"cwd":"`+f.remote+`"`+c.entrypoint+"}\n")
			}
			if text, failed := f.call("move_session", map[string]any{"session": id, "to": f.machine().Name()}); !failed || !strings.Contains(text, "isn't a terminal claude session") {
				t.Fatalf("move_session:\n%s", text)
			}
			if f.read(filepath.Dir(transcript), filepath.Base(transcript)) == "<missing>" || c.live && !stillOpen(exited) {
				t.Error("the session was stopped or its transcript retired")
			}
		})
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

func TestARequestMadeWhileTheWatcherWaitsToRestartIsLeftForTheRestartedWatcher(t *testing.T) {
	f := newFixture(t)
	f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	a := f.app()
	id := newSessionID()
	a.idleSession(id)
	t.Cleanup(func() { reopenTaking(t) })
	taking.close()
	req := appRequest("preview", id, a.q.here, "server", "")
	path := a.write(req)
	a.q.poll()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the request was taken: %v", err)
	}
	if _, claimed := a.q.claims[req.ID]; claimed {
		t.Error("the request was claimed, so the restarted watcher would never run it")
	}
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
	if err := os.Mkdir(blocker, 0o700); err != nil {
		t.Fatal(err)
	}
	path := a.write(req)
	a.q.poll()
	a.q.poll()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("the request was removed after taking it failed once: %v", err)
	}
	if n := strings.Count(a.logged.String(), "stays for the next try"); n != 1 {
		t.Errorf("taking the request failed twice and was logged %d times, want once", n)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	a.q.poll()
	if e := a.until(req.ID, finished); e.State != "confirm" {
		t.Errorf("the request once it could be taken: %+v", e)
	}
}
