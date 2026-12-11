package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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
)

const (
	busy    = "1a7c3e52-3f1e-4a9b-9d1e-0c2b5f6a7b10"
	waiting = "2b8d4f63-4a2f-4bac-8e2f-1d3c6a7b8c21"
	idle    = "3c9e5a74-5b3a-4cbd-9f3a-2e4d7b8c9d32"
	closed  = "4daf6b85-6c4b-4dce-8a4b-3f5e8c9dae43"
)

func TestMain(m *testing.M) {
	if locks := os.Getenv("MAGI_TEST_HOLDS"); locks != "" {
		for _, lock := range filepath.SplitList(locks) {
			file, err := os.Open(lock)
			if err == nil {
				err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX)
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
		fmt.Println("held")
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestLiveReadsEachOpenConversationsStateFromAgysFiles(t *testing.T) {
	dir := home(t)
	pids := map[string]int{}
	cwds := map[string]string{}
	for _, id := range []string{busy, waiting, idle} {
		cwd, err := filepath.EvalSymlinks(t.TempDir())
		must(t, err)
		cwds[id] = cwd
		pids[id] = hold(t, cwd, filepath.Join(dir, "presence", id+".lock"))
	}
	write(t, filepath.Join(dir, "presence", closed+".lock"), "")
	sqlite(t, filepath.Join(dir, "conversation_summaries.db"), `
		create table conversation_summaries (conversation_id text primary key, status text, last_modified_time datetime, workspace_uris text not null default '', title text not null default '');
		insert into conversation_summaries values
			('`+busy+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:46:45.6467+00:00', '', ''),
			('`+waiting+`', 'CASCADE_RUN_STATUS_RUNNING', '0001-01-01 00:00:00+00:00', '', ''),
			('`+idle+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:48:00+00:00', '', ''),
			('`+closed+`', 'CASCADE_RUN_STATUS_IDLE', '2026-12-11 11:49:00+00:00', '', '');`)
	for id, step := range map[string]int{busy: 3, waiting: 9, idle: 9, closed: 3} {
		sqlite(t, filepath.Join(dir, "conversations", id+".db"), fmt.Sprintf("create table steps (idx integer, status integer); insert into steps values (0, 3), (1, %d);", step))
	}
	openWhileAgyRuns(t, filepath.Join(dir, "conversation_summaries.db"))

	sessions, err := H.Live(local(t))
	must(t, err)
	got := map[string]harness.Session{}
	for _, s := range sessions {
		got[s.ID] = s
	}
	want := map[string]string{busy: "busy", waiting: "waiting", idle: "idle"}
	if len(got) != len(want) {
		t.Fatalf("Live gave %+v, want only the conversations agy has open: %v", sessions, want)
	}
	for id, status := range want {
		s := got[id]
		if s.Harness != "agy" || s.Status != status || s.PID != pids[id] || s.Started == "" || s.Cwd != cwds[id] {
			t.Errorf("conversation %s gave %+v, want agy, %s, pid %d and folder %s", id, s, status, pids[id], cwds[id])
		}
	}
	if at := got[busy].StatusAt; at != time.Date(2026, 12, 11, 11, 46, 45, 646700000, time.UTC).UnixMilli() {
		t.Errorf("the busy conversation's state changed at %d", at)
	}
	if at := got[waiting].StatusAt; at != 0 {
		t.Errorf("a conversation agy gave no time to reads as changed at %d", at)
	}
}

func TestTheAntigravityAppsConversationsReadTheirFolderFromAgysSummary(t *testing.T) {
	cli := home(t)
	app := filepath.Join(filepath.Dir(cli), "antigravity")
	hold(t, t.TempDir(), filepath.Join(app, "presence", busy+".lock"), filepath.Join(app, "presence", waiting+".lock"))
	sqlite(t, filepath.Join(app, "conversation_summaries.db"), `
		create table conversation_summaries (conversation_id text primary key, status text, last_modified_time datetime, workspace_uris text not null default '', title text not null default '');
		insert into conversation_summaries values
			('`+busy+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:46:45+00:00', '["file:///Users/me/my%20proj","file:///Users/me/other"]', 'Fix the login | page' || char(9) || 'now' || char(10) || 'please'),
			('`+waiting+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:47:00+00:00', '["vscode-remote://ssh-remote%2Bbox/home/me/p"]', '');`)
	for id, step := range map[string]int{busy: 3, waiting: 9} {
		sqlite(t, filepath.Join(app, "conversations", id+".db"), fmt.Sprintf("create table steps (idx integer, status integer); insert into steps values (0, %d);", step))
	}
	m := local(t)

	sessions, err := H.Live(m)
	must(t, err)
	got := map[string]harness.Session{}
	for _, s := range sessions {
		got[s.ID] = s
	}
	if len(got) != 2 || got[busy].Status != "busy" || got[busy].PID != 0 || got[busy].Started != "" || got[busy].Cwd != "/Users/me/my proj" || got[busy].Name != "Fix the login | page now please" || got[waiting].Status != "waiting" || got[waiting].PID != 0 || got[waiting].Cwd != "" {
		t.Errorf("Live gave %+v, want the app's busy conversation, with its title, in /Users/me/my proj, its waiting one in no local folder, and no pid for either", sessions)
	}
	found, err := H.Find(m, busy)
	if err != nil || found.History != filepath.Join(app, "conversations", busy+".db") || found.Live == nil || found.Cwd != "/Users/me/my proj" {
		t.Errorf("Find gave %+v, %v", found, err)
	}
}

func TestFindTellsAnOpenConversationFromAClosedOne(t *testing.T) {
	dir := home(t)
	pid := hold(t, t.TempDir(), filepath.Join(dir, "presence", busy+".lock"))
	write(t, filepath.Join(dir, "presence", closed+".lock"), "")
	sqlite(t, filepath.Join(dir, "conversation_summaries.db"), `
		create table conversation_summaries (conversation_id text primary key, status text, last_modified_time datetime, workspace_uris text not null default '', title text not null default '');
		insert into conversation_summaries values ('`+busy+`', 'CASCADE_RUN_STATUS_RUNNING', '2026-12-11 11:46:45+00:00', '', '');`)
	for _, id := range []string{busy, closed} {
		sqlite(t, filepath.Join(dir, "conversations", id+".db"), "create table steps (idx integer, status integer);")
	}
	m := local(t)

	open, err := H.Find(m, busy)
	if err != nil || open.History != filepath.Join(dir, "conversations", busy+".db") || open.Live == nil || open.Live.PID != pid || open.Live.Status != "busy" {
		t.Errorf("the open conversation gave %+v, %v", open, err)
	}
	shut, err := H.Find(m, closed)
	if err != nil || shut.History == "" || shut.Live != nil {
		t.Errorf("the closed conversation gave %+v, %v", shut, err)
	}
	if _, err := H.Find(m, idle); !errors.Is(err, harness.ErrNoSession) {
		t.Errorf("a conversation agy doesn't have gave %v", err)
	}
}

func TestBothReadersReadAgysDatabasesTheSameWay(t *testing.T) {
	var readers []string
	for _, reader := range []string{"sqlite3", "python3"} {
		if _, err := exec.LookPath(reader); err == nil {
			readers = append(readers, reader)
		}
	}
	if len(readers) == 0 {
		t.Skip("this machine has neither sqlite3 nor python3")
	}
	db := filepath.Join(t.TempDir(), "summaries.db")
	sqlite(t, db, "create table t (a text, b integer); insert into t values ('x', 1), ('y', 2);")
	none := exec.Command("sh", "-c", sh.ProcScript+functions+`
agy_sql "$@"`, "sh", db, "select a from t")
	none.Env = append(os.Environ(), "PATH=/var/empty")
	if out, err := none.Output(); err != nil || len(out) != 0 {
		t.Errorf("with neither reader, agy_sql gave %q, %v, want nothing", out, err)
	}
	for _, reader := range readers {
		out, err := exec.Command("sh", "-c", sh.ProcScript+functions+"\nagy_"+reader+` "$@"`, "sh", "file:"+db+"?immutable=1", "select a, b from t order by b").Output()
		if err != nil || string(out) != "x|1\ny|2\n" {
			t.Errorf("%s read %q, %v", reader, out, err)
		}
	}
}

func home(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		if _, err := exec.LookPath("python3"); err != nil {
			t.Skip("this machine has neither sqlite3 nor python3 to read agy's state with")
		}
	}
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(os.Getenv("HOME"), ".gemini", "antigravity-cli")
	must(t, os.MkdirAll(filepath.Join(dir, "presence"), 0o755))
	return dir
}

func hold(t *testing.T, cwd string, locks ...string) int {
	t.Helper()
	for _, lock := range locks {
		write(t, lock, "")
	}
	self, err := os.Executable()
	must(t, err)
	cmd := exec.Command(self)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "MAGI_TEST_HOLDS="+strings.Join(locks, string(filepath.ListSeparator)))
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "held\n" {
		t.Fatalf("the holder didn't take %s: %q, %v", locks, line, err)
	}
	return cmd.Process.Pid
}

func sqlite(t *testing.T, db, sql string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(db), 0o755))
	sql = "pragma journal_mode = wal;" + sql
	cmd := exec.Command("sqlite3", db, sql)
	if _, err := exec.LookPath("sqlite3"); err != nil {
		cmd = exec.Command("python3", "-I", "-c", "import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); c.executescript(sys.argv[2]); c.commit()", db, sql)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("writing %s: %v: %s", db, err, out)
	}
	os.Remove(db + "-wal")
	os.Remove(db + "-shm")
}

func openWhileAgyRuns(t *testing.T, db string) {
	t.Helper()
	cmd := exec.Command("sqlite3", db)
	if _, err := exec.LookPath("sqlite3"); err != nil {
		cmd = exec.Command("python3", "-I", "-c", "import sqlite3, sys; c = sqlite3.connect(sys.argv[1]); c.execute('select 1 from sqlite_master').fetchall(); print('open', flush=True); sys.stdin.read()", db)
	}
	in, err := cmd.StdinPipe()
	must(t, err)
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { in.Close(); cmd.Wait() })
	fmt.Fprintln(in, "select 'open' from sqlite_master limit 1;")
	if line, err := bufio.NewReader(out).ReadString('\n'); line != "open\n" {
		t.Fatalf("holding %s open: %q, %v", db, line, err)
	}
	if _, err := os.Stat(db + "-shm"); err != nil {
		t.Fatalf("an open database has no shared memory file, so this doesn't test agy's open state: %v", err)
	}
}

func local(t *testing.T) *sh.Local {
	t.Helper()
	l, err := sh.NewLocal(context.Background())
	must(t, err)
	return l
}

func write(t *testing.T, path, content string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o644))
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestADelegatedAntigravityTakesItsTaskOnStdinAsOneMessage(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	seen := t.TempDir()
	write(t, filepath.Join(bin, "agy"), "#!/bin/sh\ncat > '"+seen+"/stdin'\nprintf '%s\\n' \"$@\" > '"+seen+"/args'\n")
	must(t, os.Chmod(filepath.Join(bin, "agy"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	task := "Fix \"the\" bug in C:\\src\\a.go\n\tthen say café ✓\x01\n"
	args, err := H.DelegateArgs(harness.Delegation{AllowedTools: []string{"command(go test)", " "}, Model: "gemini-4-hydrogen-low"}, `Work "here".`)
	must(t, err)
	for _, c := range []struct {
		name, session, addDir string
		texts, flags          []string
	}{
		{"a new task", "", "/srv/notes", []string{strings.TrimSuffix(task, "\n"), `Work "here". You may run these without approval: command(go test).`}, []string{"--add-dir", "/srv/notes"}},
		{"a reply", busy, "", []string{strings.TrimSuffix(task, "\n")}, []string{"--conversation", busy}},
	} {
		command := H.Delegate(local(t), c.session, c.addDir, args)
		run := exec.Command(command[0], command[1:]...)
		run.Stdin = strings.NewReader(task)
		if out, err := run.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v: %s", c.name, err, out)
		}
		stdin, err := os.ReadFile(filepath.Join(seen, "stdin"))
		must(t, err)
		var message struct {
			Event   string `json:"event"`
			Message struct {
				Content []struct{ Type, Text string } `json:"content"`
			} `json:"message"`
		}
		if lines := strings.Count(string(stdin), "\n"); lines != 1 || json.Unmarshal(stdin, &message) != nil || message.Event != "user" {
			t.Fatalf("%s: agy read %q, want one user message", c.name, stdin)
		}
		var texts []string
		for _, block := range message.Message.Content {
			if block.Type != "text" {
				t.Errorf("%s: a %q block", c.name, block.Type)
			}
			texts = append(texts, block.Text)
		}
		if !slices.Equal(texts, c.texts) {
			t.Errorf("%s: agy was told %q, want %q", c.name, texts, c.texts)
		}
		got, err := os.ReadFile(filepath.Join(seen, "args"))
		must(t, err)
		want := append([]string{"--input-format", "stream-json", "--output-format", "stream-json", "--mode", "accept-edits", "--settings", `{"permissions":{"allow":["command(go test)"]}}`, "--model", "gemini-4-hydrogen-low"}, c.flags...)
		if string(got) != strings.Join(want, "\n")+"\n" {
			t.Errorf("%s: agy ran with %q, want %q", c.name, got, want)
		}
	}
}

func TestADelegatedAntigravityRefusesWhatAgyCantHonour(t *testing.T) {
	for _, d := range []harness.Delegation{{PermissionMode: "acceptEdits"}, {PermissionMode: "dontAsk"}} {
		if _, err := H.DelegateArgs(d, ""); err == nil {
			t.Errorf("%+v was allowed", d)
		}
	}
	if _, err := H.DelegateArgs(harness.Delegation{PermissionMode: "auto"}, ""); err != nil {
		t.Errorf("agy's auto mode was refused: %v", err)
	}
}

func TestATaskResultIsTheConversationAndAgysResponse(t *testing.T) {
	started := `{"event":"init","conversation_id":"` + busy + `","init":{"cwd":"/srv/copy"}}` + "\n" + `{"event":"step_update","step_update":{"conversation_id":"` + busy + `","step_index":0,"state":"DONE","step_type":"user_input"}}` + "\n"
	for _, c := range []struct{ name, log, session, message string }{
		{"finished", started + `{"event":"result","result":{"conversation_id":"` + busy + `","status":"SUCCESS","response":"Fixed the test.\n","num_turns":1}}
`, busy, "Fixed the test."},
		{"denied", started + `{"event":"result","result":{"conversation_id":"` + busy + `","status":"SUCCESS","response":"I couldn't run the tests.","denied_actions":[{"action":"command","display_name":"Bash"},{"action":"write_file","display_name":"Edit"}]}}
`, busy, "I couldn't run the tests.\n\nagy denied, for want of approval: command, write_file."},
		{"denied with nothing said", started + `{"event":"result","result":{"conversation_id":"` + busy + `","status":"SUCCESS","response":"","denied_actions":[{"action":"write_file"}]}}
`, busy, "agy denied, for want of approval: write_file."},
		{"failed", `{"event":"result","result":{"conversation_id":"","status":"ERROR","response":"","error":"invalid model selection"}}
`, "", "Antigravity stopped: invalid model selection"},
		{"cut off", started, busy, ""},
		{"setup named another conversation", `{"event":"init","conversation_id":"` + closed + `"}` + "\n" + started + `{"event":"result","result":{"conversation_id":"` + busy + `","status":"SUCCESS","response":"Done."}}
`, busy, "Done."},
		{"never started", "magi: setting up: npm ci\nnpm ERR! missing script\n", "", ""},
	} {
		if session, message := H.TaskResult([]byte(c.log)); session != c.session || message != c.message {
			t.Errorf("%s: session %q, message %q; want %q, %q", c.name, session, message, c.session, c.message)
		}
	}
}

func TestCleaningATaskDeletesOnlyAConversationThatRanInItsCopy(t *testing.T) {
	dir := home(t)
	copy := t.TempDir()
	physical, err := filepath.EvalSymlinks(copy)
	must(t, err)
	sqlite(t, filepath.Join(dir, "conversation_summaries.db"), `
		create table conversation_summaries (conversation_id text primary key, workspace_uris text not null default '');
		insert into conversation_summaries values
			('`+busy+`', '["file:///Users/me/notes","`+(&url.URL{Scheme: "file", Path: physical + "/sub dir"}).String()+`"]'),
			('`+idle+`', '["file:///Users/me/project"]');`)
	for _, id := range []string{busy, idle} {
		must(t, os.MkdirAll(filepath.Join(dir, "brain", id), 0o755))
		write(t, filepath.Join(dir, "presence", id+".lock"), "")
	}
	bin := t.TempDir()
	calls := filepath.Join(t.TempDir(), "calls")
	write(t, filepath.Join(bin, "agy"), "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '"+calls+"'\n")
	must(t, os.Chmod(filepath.Join(bin, "agy"), 0o755))
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	for _, id := range []string{idle, waiting, "", busy} {
		must(t, H.CleanTask(local(t), copy, id))
	}
	if err := H.CleanTask(local(t), copy, "../brain"); err == nil {
		t.Error("a session that isn't a conversation id was cleaned")
	}
	got, _ := os.ReadFile(calls)
	if want := "conversations\nclean\n-y\n" + busy + "\n"; string(got) != want {
		t.Errorf("agy ran with %q, want only %q", got, want)
	}
	for _, kept := range []string{"brain/" + busy, "presence/" + busy + ".lock", "brain/" + idle, "presence/" + idle + ".lock"} {
		_, err := os.Stat(filepath.Join(dir, kept))
		if gone := os.IsNotExist(err); gone != strings.Contains(kept, busy) {
			t.Errorf("%s: %v, want only the task's conversation's files gone", kept, err)
		}
	}
}
