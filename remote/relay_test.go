package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

func (f *fixture) boxHome(secrets string) (box, repo string) {
	f.t.Helper()
	box = filepath.Join(f.home, "box")
	f.write(f.home, ".fake-ssh-homes", "fakebox "+box+"\n")
	f.rexHost("box", "https://box.tail1.ts.net", "ssh://fakebox")
	f.config(f.read(filepath.Join(f.home, ".config", "magi"), "config.toml") + `
[hosts.box]
claude = "` + filepath.Join(f.home, "bin", "claude") + `"
roots = ["~/code"]
secrets = [` + secrets + `]
`)
	return box, filepath.Join(box, "code", "acme", "api")
}

func (f *fixture) sessionRunningOnServer(server, id string) <-chan struct{} {
	f.t.Helper()
	f.git(f.home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	f.sessionLeftOnServer(server, id)
	f.write(f.remote, "committed.txt", "a commit made on the server")
	f.git(f.remote, "add", "committed.txt")
	f.git(f.remote, "commit", "-qm", "on the server")
	f.write(f.remote, ".env", "TOKEN=server")
	proc := exec.Command(f.tool("claude-session-"+id[:8], "#!/bin/sh\nsleep 60\n"))
	if err := proc.Start(); err != nil {
		f.t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { proc.Wait(); close(exited) }()
	f.t.Cleanup(func() { proc.Process.Kill(); <-exited })
	pid := strconv.Itoa(proc.Process.Pid)
	f.write(filepath.Join(server, ".claude", "sessions"), pid+".json", `{"pid":`+pid+`,"sessionId":"`+id+`","cwd":"`+f.remote+`","startedAt":1,"status":"idle","entrypoint":"cli"}`)
	return exited
}

func TestMoveSessionMovesASessionFromOneHostToAnotherThroughThisMachine(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	box, repo := f.boxHome(`".env"`)
	f.git(f.home, "clone", "-q", f.local, repo)
	f.git(repo, "remote", "set-url", "origin", "git@github.com:acme/api.git")
	id := "5e5e5e5e-1111-2222-3333-444444444444"
	exited := f.sessionRunningOnServer(server, id)
	there := f.transcript(server, f.remote, id)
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
}

func TestARelayArrivesWhenTheTargetAlreadyHasTheSessionsCommit(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	_, repo := f.boxHome(`".env"`)
	f.git(f.home, "clone", "-q", f.local, repo)
	f.git(repo, "remote", "set-url", "origin", "git@github.com:acme/api.git")
	id := "5e5e5e5e-1111-2222-3333-999999999999"
	f.sessionRunningOnServer(server, id)
	f.git(repo, "fetch", "-q", f.remote, "HEAD:refs/remotes/origin/pushed")

	text, failed := f.call("move_session", map[string]any{"session": id[:8], "to": "box", "digest": f.yes(id[:8], "box")})
	if failed || !strings.Contains(text, "Moved session 5e5e5e5e from server to box") {
		t.Fatalf("move_session:\n%s", text)
	}
	if got, want := f.git(repo, "rev-parse", "HEAD"), f.git(f.remote, "rev-parse", "HEAD"); got != want {
		t.Errorf("box is at %s, the server at %s", got, want)
	}
	if got := f.read(repo, "edited.txt"); got != "finished on the server" {
		t.Errorf("edited.txt on box = %q", got)
	}
}

func TestARelayedSessionStartsAFolderOnAHostWithoutTheProjectAndCopiesOnlySecretsBothHostsAllow(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	_, repo := f.boxHome(`"*.pem"`)
	id := "5e5e5e5e-1111-2222-3333-555555555555"
	f.sessionRunningOnServer(server, id)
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
	transcript := f.transcript(server, notes, id)
	f.write(filepath.Dir(transcript), filepath.Base(transcript), `{"cwd":"`+notes+`","entrypoint":"cli"}`+"\n")

	text, _ := f.call("move_session", map[string]any{"session": id, "to": "box"})
	if !strings.Contains(text, "secret files, by name only: key.pem") {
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
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	_, repo := f.boxHome(`".env"`)
	id := "5e5e5e5e-1111-2222-3333-666666666666"
	f.sessionRunningOnServer(server, id)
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
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	box, repo := f.boxHome(`".env"`)
	id := "5e5e5e5e-1111-2222-3333-777777777777"
	f.sessionRunningOnServer(server, id)
	there := f.transcript(server, f.remote, id)
	yes := digestIn(t, func() string {
		text, _ := f.call("move_session", map[string]any{"session": id[:8], "to": "box"})
		return text
	}())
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

func TestARelayFromAShallowCloneArrivesWhereItsHistoryIsMissing(t *testing.T) {
	f := newFixture(t)
	shallow := filepath.Join(f.home, "developer", "shallow", "api")
	f.shallowClone(shallow)
	r := f.remoteHost()
	ws, err := readWorkspace(r, shallow, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(f.home, "box", "shallow", "api")
	f.git(f.home, "init", "-q", "-b", "main", fresh)
	if err := relayGit(r, f.machine(), ws, fresh); err != nil {
		t.Fatalf("relaying a shallow clone: %v", err)
	}
	if got := f.git(fresh, "rev-list", "HEAD"); got != ws.Git.Head {
		t.Errorf("history on box = %s, want only %s", got, ws.Git.Head)
	}
	if got := f.read(fresh, "wip.txt"); got != "uncommitted" {
		t.Errorf("wip.txt = %q", got)
	}
}

func TestARelayThatFailsAfterStoppingTheSessionReopensItOnTheSourceAndKeepsItsForwards(t *testing.T) {
	f := newFixture(t)
	server := f.serverHome()
	f.moveHost(fakeClaudeThatStarts)
	_, repo := f.boxHome(`".env"`)
	f.git(f.home, "clone", "-q", f.local, repo)
	f.git(repo, "remote", "set-url", "origin", "git@github.com:acme/api.git")
	id := "5e5e5e5e-1111-2222-3333-888888888888"
	f.sessionRunningOnServer(server, id)
	path, _ := forwardPath(id)
	if err := store.WriteJSON(path, forwardRecord{Session: id, Project: "api", Host: "server", RexSession: "session:1", Window: "window:1", Ports: []int{3000}}); err != nil {
		t.Fatal(err)
	}
	yes := digestIn(t, func() string {
		text, _ := f.call("move_session", map[string]any{"session": id[:8], "to": "box"})
		return text
	}())
	cutOff := func(step string) {
		if step == "recheck" {
			f.write(repo, "there.txt", "committed on box meanwhile")
			f.git(repo, "add", "there.txt")
			f.git(repo, "commit", "-qm", "there")
		}
	}
	_, err := moveBetween(f.machine().Name(), "server", "box", Move{Session: remoteSession{ID: id}, Digest: yes, Out: io.Discard, Progress: cutOff})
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
