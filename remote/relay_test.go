package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) boxHome(secrets string) (box, repo string) {
	f.t.Helper()
	box = filepath.Join(f.home, "box")
	f.write(f.home, ".fake-ssh-homes", "fakebox "+box+"\n")
	f.rexHost("box", "https://box.tail1.ts.net", "ssh://fakebox")
	f.addConfig(`
[hosts.box]
claude = "` + filepath.Join(f.home, "bin", "claude") + `"
codex = "` + filepath.Join(f.home, "bin", "codex") + `"
roots = ["~/code"]
secrets = [` + secrets + `]
`)
	return box, filepath.Join(box, "code", "acme", "api")
}

func (f *fixture) sessionRunningOnServer(id string) (string, <-chan struct{}) {
	f.t.Helper()
	there := f.sessionToTakeBack(fakeClaudeThatStarts, id)
	f.write(f.remote, "committed.txt", "a commit made on the server")
	f.git(f.remote, "add", "committed.txt")
	f.git(f.remote, "commit", "-qm", "on the server")
	f.write(f.remote, ".env", "TOKEN=server")
	return there, f.runningSession(filepath.Join(f.home, "server"), f.remote, id, "idle").exited
}

func TestMoveSessionMovesASessionFromOneHostToAnotherThroughThisMachine(t *testing.T) {
	for _, c := range []struct {
		name            string
		boxHasTheCommit bool
	}{{"box lacks the session's commit", false}, {"box already has it", true}} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id := "5e5e5e5e-1111-2222-3333-444444444444"
			there, exited := f.sessionRunningOnServer(id)
			box, repo := f.boxHome(`".env"`)
			f.git(f.home, "clone", "-q", f.local, repo)
			f.git(repo, "remote", "set-url", "origin", "git@github.com:acme/api.git")
			if c.boxHasTheCommit {
				f.git(repo, "fetch", "-q", f.remote, "HEAD:refs/remotes/origin/pushed")
			}
			path, _ := forwardPath(id)
			if err := store.WriteJSON(path, forwardRecord{Session: id, Project: "api", Host: "server", RexSession: "session:1", Window: "window:1", Ports: []int{3000}}); err != nil {
				t.Fatal(err)
			}
			laptop := f.git(f.local, "status", "--porcelain") + f.read(f.local, "edited.txt")

			text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "box", "digest": f.yes(id[:8], "box")})
			if failed || !strings.Contains(text, "Moved session 5e5e5e5e from server to box") {
				t.Fatalf("move_session:\n%s", text)
			}
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				t.Fatal("the session on the server wasn't stopped")
			}
			if got, want := f.git(repo, "rev-parse", "HEAD"), f.git(f.remote, "rev-parse", "HEAD"); got != want {
				t.Errorf("box is at %s, the server at %s", got, want)
			}
			if got := f.read(repo, "edited.txt") + "|" + f.read(repo, "committed.txt") + "|" + f.read(repo, ".env"); got != "finished on the server|a commit made on the server|TOKEN=server" {
				t.Errorf("files on box = %q", got)
			}
			if got, want := f.git(repo, "status", "--porcelain"), f.git(f.remote, "status", "--porcelain"); got != want {
				t.Errorf("box status:\n%s\nwant:\n%s", got, want)
			}
			if got := f.read(filepath.Dir(f.transcript(box, repo, id)), id+".jsonl"); !strings.Contains(got, f.remote) {
				t.Errorf("transcript on box = %q", got)
			}
			if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" || f.read(filepath.Dir(there), filepath.Base(there)+".handed-off-to-box") == "<missing>" {
				t.Error("the server's transcript wasn't retired")
			}
			if f.git(f.remote, "rev-parse", "-q", "--verify", parkedRef) == "" {
				t.Error("the server checkout wasn't marked as handed off")
			}
			for _, dir := range []string{f.remote, repo, f.local} {
				if refs := f.git(dir, "for-each-ref", "refs/magi"); refs != "" {
					t.Errorf("%s kept refs: %s", dir, refs)
				}
			}
			if got := f.git(f.local, "status", "--porcelain") + f.read(f.local, "edited.txt"); got != laptop {
				t.Errorf("the move touched this machine's checkout:\n%s\nwas:\n%s", got, laptop)
			}
			if journaled(id) {
				t.Error("the move's journal was left behind")
			}
			if record, err := readForward(path); err != nil || record.Host != "box" || !slices.Equal(record.Ports, []int{3000}) {
				t.Errorf("this machine follows %+v (%v), want the session's port 3000 on box", record, err)
			}
		})
	}
}

func TestARelayedSessionStartsAFolderOnAHostWithoutTheProjectAndCopiesOnlySecretsBothHostsAllow(t *testing.T) {
	f := newFixture(t)
	id := "5e5e5e5e-1111-2222-3333-555555555555"
	f.sessionRunningOnServer(id)
	_, repo := f.boxHome(`"*.pem"`)
	f.write(f.remote, ".git/info/exclude", "*.pem\n")
	f.write(f.remote, "key.pem", "only box allows these")

	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "box", "digest": f.yes(id[:8], "box")})
	if failed || !strings.Contains(text, "box didn't have the project yet, so it now lives at "+repo) {
		t.Fatalf("move_session:\n%s", text)
	}
	if got, want := f.git(repo, "rev-parse", "HEAD"), f.git(f.remote, "rev-parse", "HEAD"); got != want {
		t.Errorf("box is at %s, the server at %s", got, want)
	}
	if got := f.read(repo, "edited.txt") + "|" + f.read(repo, ".env") + "|" + f.read(repo, "key.pem"); got != "finished on the server|<missing>|<missing>" {
		t.Errorf("files on box = %q", got)
	}
}

func TestARelayedFolderThatIsntAGitRepoListsEverySecretFileItCopies(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	_, repo := f.boxHome(`"*.pem"`)
	notes := filepath.Join(filepath.Dir(f.remote), "notes")
	f.write(notes, "todo.txt", "write the docs")
	f.write(notes, "key.pem", "only box lists these")
	id := "5e5e5e5e-1111-2222-3333-aaaaaaaaaaaa"
	f.quitSession(server, notes, id)

	text, _ := f.call("move_session", map[string]any{"session": id, "to": "box"})
	if !strings.Contains(text, "secret files, by name only: key.pem") || strings.Contains(text, "only box lists these") {
		t.Fatalf("the list for the yes:\n%s", text)
	}
	text, failed := f.call("move_session", map[string]any{"session": id, "to": "box", "digest": digestIn(t, text)})
	if failed {
		t.Fatalf("move_session:\n%s", text)
	}
	if got := f.read(filepath.Join(filepath.Dir(repo), "notes"), "key.pem"); got != "only box lists these" {
		t.Errorf("key.pem on box = %q", got)
	}
}

func TestTheAppMovesASessionBetweenTwoHosts(t *testing.T) {
	f := newFixture(t)
	id := "5e5e5e5e-1111-2222-3333-666666666666"
	f.sessionRunningOnServer(id)
	_, repo := f.boxHome(`".env"`)
	a := f.app()
	a.live("server", cli(id, "idle"))
	a.live("box")
	yes := a.ask(appRequest("preview", id, "server", "box", "")).Digest
	if e := a.ask(appRequest("move", id, "server", "box", yes)); e.State != "moved" {
		t.Fatalf("move = %+v", e)
	}
	if got := f.read(repo, "committed.txt"); got != "a commit made on the server" {
		t.Errorf("committed.txt on box = %q", got)
	}
}

func TestARelayCutOffBeforeRetiringIsFinishedOnceTheSourceAnswersAgain(t *testing.T) {
	f := newFixture(t)
	id := "5e5e5e5e-1111-2222-3333-777777777777"
	there, _ := f.sessionRunningOnServer(id)
	box, repo := f.boxHome(`".env"`)
	yes := f.yes(id[:8], "box")
	f.cutOff(id, "retire", "", "relay", id, "server", "box", yes)
	f.write(f.home, "ssh-down-fakehost", "")
	if out := f.status(); !journaled(id) || !strings.Contains(out, "magi can't reach server") || !strings.Contains(out, "The copy on box is the live one") {
		t.Fatalf("with the server down:\n%s", out)
	}
	os.Remove(filepath.Join(f.home, "ssh-down-fakehost"))
	out := f.status()
	if journaled(id) || !strings.Contains(out, "The copy on box is the live one") {
		t.Errorf("once the server answers:\n%s", out)
	}
	if f.read(filepath.Dir(there), filepath.Base(there)+".handed-off-to-box") == "<missing>" {
		t.Error("the server's transcript wasn't retired")
	}
	if f.read(filepath.Dir(f.transcript(box, repo, id)), id+".jsonl") == "<missing>" {
		t.Error("the transcript on box is gone")
	}
}

func TestARelayThatFailsAfterStoppingTheSessionReopensItOnTheSourceAndKeepsItsForwards(t *testing.T) {
	f := newFixture(t)
	id := "5e5e5e5e-1111-2222-3333-888888888888"
	f.sessionRunningOnServer(id)
	_, repo := f.boxHome(`".env"`)
	f.git(f.home, "clone", "-q", f.local, repo)
	f.git(repo, "remote", "set-url", "origin", "git@github.com:acme/api.git")
	path, _ := forwardPath(id)
	if err := store.WriteJSON(path, forwardRecord{Session: id, Project: "api", Host: "server", RexSession: "session:1", Window: "window:1", Ports: []int{3000}}); err != nil {
		t.Fatal(err)
	}
	_, err := moveBetween(f.machine().Name(), "server", "box", Move{Session: harness.Found{ID: id}, Digest: f.yes(id[:8], "box"), Out: io.Discard, Progress: f.commitOnRecheck(repo)})
	if err == nil || !strings.HasPrefix(err.Error(), "sync: ") || !strings.Contains(err.Error(), "magi reopened it on server in a Rex tab") {
		t.Fatalf("err = %v", err)
	}
	if journaled(id) {
		t.Error("the failed relay's journal was left behind")
	}
	if record, err := readForward(path); err != nil || record.Host != "server" || record.Window == "window:1" || !slices.Equal(record.Ports, []int{3000}) {
		t.Errorf("this machine follows %+v (%v), want port 3000 on server, in the tab the session reopened in", record, err)
	}
}

func TestACodexThreadOnAHostMovesOnUnlessItIsResumedThereDuringTheMove(t *testing.T) {
	for _, c := range []struct {
		name    string
		to      string
		resumed bool
	}{
		{"relayed to box", "box", false},
		{"relayed to box and resumed on the server", "box", true},
		{"pulled here and resumed on the server", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			server := f.serverHome()
			f.codexHost()
			f.clone(f.remote)
			id := "01a24d85-2721-7c92-886e-359cffbaaa70"
			there := f.idleCodexThread(server, id, f.remote)
			sent := f.read(filepath.Dir(there), filepath.Base(there))
			to, toHome := f.machine().Name(), f.home
			if c.to == "box" {
				box, _ := f.boxHome(`".env"`)
				to, toHome = "box", box
			}
			m := Move{Session: harness.Found{ID: id}, Out: io.Discard, Progress: func(step string) {
				if c.resumed && step == "transcript" {
					f.codexDaemon(server, id)
				}
			}}
			move := func(m Move) (Result, error) { return moveBetween(f.machine().Name(), "server", to, m) }
			_, err := move(agreed(t, move, m))
			copied := strings.Replace(there, server, toHome, 1)
			if !c.resumed {
				if err != nil {
					t.Fatalf("relaying: %v", err)
				}
				if f.read(filepath.Dir(there), filepath.Base(there)) != "<missing>" || f.read(filepath.Dir(archivedRollout(there)), filepath.Base(there)) != sent {
					t.Error("the thread on the server wasn't archived as it was sent")
				}
				if !waitForFile(t, filepath.Join(toHome, ".codex", "fake-daemons", id), 10*time.Second) {
					t.Fatal("the thread wasn't resumed on box")
				}
				if got := f.read(filepath.Dir(copied), filepath.Base(copied)); !strings.HasPrefix(got, sent) || !strings.Contains(got, `"cwd":"`+filepath.Join(toHome, "code", "acme", "api")+`"`) {
					t.Errorf("the rollout on box is\n%s", got)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "the session on fakehost was resumed during the move, so magi left it as it is") {
				t.Fatalf("err = %v", err)
			}
			if f.read(filepath.Dir(there), filepath.Base(there)) != sent {
				t.Errorf("the thread resumed on the server is\n%s", f.read(filepath.Dir(there), filepath.Base(there)))
			}
			if f.read(filepath.Dir(copied), filepath.Base(copied)) != "<missing>" || exists(filepath.Join(toHome, ".codex", "fake-daemons"), id) {
				t.Errorf("the copy on %s was left live", to)
			}
			if journaled(id) {
				t.Error("the undone move's journal was left behind")
			}
			if entries, err := readLog(); err != nil || len(entries) > 0 {
				t.Errorf("the undone move was logged as a handoff: %+v, %v", entries, err)
			}
		})
	}
}
