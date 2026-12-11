package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/harness/codex"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fakeSSH = `#!/bin/sh
if [ "$1" = -G ]; then
  shift
  if [ "$1" = -- ]; then shift; fi
  name=$(awk -v h="$1" '$1 == h {print $2}' "$HOME/.fake-ssh-hosts" 2>/dev/null)
  echo "hostname ${name:-$1}"
  exit 0
fi
host= port=
while [ $# -gt 0 ]; do
  case "$1" in
    -o) shift 2 ;;
    -p) port=$2; shift 2 ;;
    --) shift; break ;;
    *) if [ -z "$host" ]; then host=$1; shift; else break; fi ;;
  esac
done
if [ -n "$port" ]; then echo "$host $port" >> "$HOME/ssh-ports"; fi
if [ -e "$HOME/ssh-down-$host" ]; then
  echo "ssh: connect to host $host port 22: Network is unreachable" >&2
  exit 255
fi
if [ -s "$HOME/ssh-down" ]; then
  cat "$HOME/ssh-down" >&2
  exit 255
fi
if [ -e "$HOME/ssh-down" ]; then
  echo "ssh: connect to host $host port 22: Network is unreachable" >&2
  exit 255
fi
own=$(awk -v h="$host" '$1 == h {print $2}' "$HOME/.fake-ssh-homes" 2>/dev/null)
if [ -n "$own" ]; then export HOME="$own"; elif [ -n "$MAGI_TEST_REMOTE_HOME" ]; then export HOME="$MAGI_TEST_REMOTE_HOME"; fi
exec "${MAGI_TEST_LOGIN_SHELL:-sh}" -c "$*"
`

type fixture struct {
	t      *testing.T
	home   string
	local  string
	remote string
	answer string
	asked  []string
	parent int
	agent  harness.Client
	meta   map[string]any
	armed  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	bin := filepath.Join(home, "bin")
	f := &fixture{t: t, home: home, local: filepath.Join(home, "laptop", "acme", "api"), remote: filepath.Join(home, "developer", "acme", "api")}
	f.write(bin, "ssh", fakeSSH)
	must(t, os.Chmod(filepath.Join(bin, "ssh"), 0o755))
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	programDirs := sh.ProgramDirs
	sh.ProgramDirs = []string{"~/.local/bin", bin}
	t.Cleanup(func() { sh.ProgramDirs = programDirs })
	t.Setenv("MAGI_TEST_REX", filepath.Join(home, "rex"))
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SERVER", "")
	t.Setenv("REX_CLIENT", "")
	t.Setenv("MAGI_RELEASE_URL", "file://"+t.TempDir())
	builtin, err := parseTested(builtinTested)
	must(t, err)
	t.Setenv("MAGI_FAKE_CLAUDE_VERSION", builtin["claude"].Max)
	t.Setenv("MAGI_FAKE_CODEX_VERSION", builtin["codex"].Max)
	f.write(filepath.Join(home, ".magi"), "tested.json", string(builtinTested))
	f.tool("claude", fakeClaude)
	f.installFakeCodex()
	f.tool("docker", "#!/bin/sh\nexit 1\n")
	f.tool("podman", "#!/bin/sh\nexit 1\n")
	self, err := os.Executable()
	must(t, err)
	must(t, os.Symlink(self, filepath.Join(bin, "rex")))
	f.installMagi(home)
	must(t, os.MkdirAll(f.rexState("hosts"), 0o755))
	t.Cleanup(f.endRex)
	t.Cleanup(f.awaitDetached)
	f.rexHost("server", "https://server.tail1.ts.net", "ssh://fakehost")
	f.tool("launchctl", launchctlFake)
	f.tool("systemctl", "#!/bin/sh\necho \"$*\" >> \"$HOME/service-calls\"\n")
	t.Setenv("MAGI_VERSION", "")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("CODEX_HOME", "")
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@t")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@t")

	f.git(home, "init", "-q", "-b", "main", f.local)
	f.git(f.local, "remote", "add", "origin", "git@github.com:acme/api.git")
	f.write(f.local, ".gitignore", ".env*\nnode_modules/\n")
	f.write(f.local, "kept.txt", "v1")
	f.write(f.local, "edited.txt", "v1")
	f.write(f.local, "gone.txt", "v1")
	f.write(f.local, "staged-gone.txt", "v1")
	f.git(f.local, "add", ".")
	f.git(f.local, "commit", "-q", "-m", "init")
	f.clone(f.remote)
	return f
}

func (f *fixture) clone(dir string) {
	f.t.Helper()
	f.git(f.home, "clone", "-q", f.local, dir)
	f.git(dir, "remote", "set-url", "origin", "https://github.com/acme/api")
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) write(dir, name, body string) {
	f.t.Helper()
	path := filepath.Join(dir, name)
	must(f.t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(f.t, os.WriteFile(path, []byte(body), 0o644))
}

func (f *fixture) read(dir, name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func (f *fixture) follow(w *watcher, me string) {
	ctx, cancel := context.WithCancel(context.Background())
	w.m = w.m.With(ctx)
	done := make(chan struct{})
	go func() { w.follow(me); close(done) }()
	f.t.Cleanup(func() { cancel(); <-done })
}

func (f *fixture) remoteHost() *sh.Remote {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.t.Cleanup(cancel)
	r, err := newRemote(ctx, Host{SSH: "fakehost", Claude: "claude"})
	must(f.t, err)
	return r
}

func (f *fixture) machine() *sh.Local {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.t.Cleanup(cancel)
	l, err := sh.NewLocal(ctx)
	must(f.t, err)
	return l
}

func (f *fixture) push(r *sh.Remote, ws Workspace, where Placement) error {
	l := f.machine()
	return syncProject(l, r, ws, where, nil, func() error { return sendGit(l, r, ws, where.Root, "apply") })
}

func (f *fixture) workspace(dir string) Workspace {
	f.t.Helper()
	ws, err := readWorkspace(f.machine(), dir, []string{".env", ".env.*"}, []string{"node_modules"})
	must(f.t, err)
	return ws
}

func (f *fixture) messUp(dir string) {
	f.t.Helper()
	f.write(dir, "committed.txt", "from a commit")
	f.git(dir, "add", "committed.txt")
	f.git(dir, "commit", "-q", "-m", "work")
	f.write(dir, "edited.txt", "staged")
	f.git(dir, "add", "edited.txt")
	f.write(dir, "edited.txt", "staged then edited")
	f.write(dir, "new-staged.txt", "new")
	f.git(dir, "add", "new-staged.txt")
	f.write(dir, "dir with space/untracked.bin", "\x00\x01binary")
	must(f.t, os.Remove(filepath.Join(dir, "gone.txt")))
	f.git(dir, "rm", "-q", "staged-gone.txt")
	f.write(dir, ".env", "SECRET=1")
	f.write(dir, "node_modules/pkg/.env", "not ours")
}

func reopenTaking(t *testing.T) {
	t.Helper()
	idle := eventually(5*time.Second, func() bool {
		taking.mu.Lock()
		defer taking.mu.Unlock()
		return taking.busy == 0
	})
	if !idle {
		t.Fatal("something still takes a session back or moves one")
	}
	taking.mu.Lock()
	taking.idle = nil
	taking.mu.Unlock()
}

func eventually(within time.Duration, done func() bool) bool {
	for deadline := time.Now().Add(within); !done(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

func waitForFile(t *testing.T, path string, within time.Duration) bool {
	t.Helper()
	return eventually(within, func() bool { _, err := os.Stat(path); return err == nil })
}

type sessionProc struct {
	pid    int
	exited <-chan struct{}
}

func startProcess(t *testing.T, cmd *exec.Cmd) sessionProc {
	t.Helper()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	must(t, cmd.Start())
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); <-exited })
	return sessionProc{cmd.Process.Pid, exited}
}

func sleeping(t *testing.T) int {
	t.Helper()
	return startProcess(t, exec.Command("sleep", "60")).pid
}

func inRexPane(t *testing.T, block string) int {
	t.Helper()
	self, err := os.Executable()
	must(t, err)
	cmd := exec.Command(self)
	cmd.Env = append(os.Environ(), "MAGI_TEST_SLEEP=1", "REX_BLOCK="+block)
	return startProcess(t, cmd).pid
}

func needsSQLite(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("sqlite3"); err != nil {
		if _, err := exec.LookPath("python3"); err != nil {
			t.Skip("this machine has neither sqlite3 nor python3 to read agy's state with")
		}
	}
}

func (f *fixture) agyConversation(folder, id, cwd, block, status string, step int) {
	f.t.Helper()
	dir := filepath.Join(f.home, ".gemini", folder)
	lock := filepath.Join(dir, "presence", id+".lock")
	f.write(dir, "presence/"+id+".lock", "")
	self, err := os.Executable()
	must(f.t, err)
	cmd := exec.Command(self)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), "MAGI_TEST_SLEEP=1", "MAGI_TEST_LOCK="+lock, "REX_BLOCK="+block)
	startProcess(f.t, cmd)
	probe, err := os.Open(lock)
	must(f.t, err)
	defer probe.Close()
	for deadline := time.Now().Add(10 * time.Second); syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil; time.Sleep(10 * time.Millisecond) {
		syscall.Flock(int(probe.Fd()), syscall.LOCK_UN)
		if time.Now().After(deadline) {
			f.t.Fatalf("agy's stand-in didn't take %s", lock)
		}
	}
	sqlite(f.t, filepath.Join(dir, "conversation_summaries.db"), "create table if not exists conversation_summaries (conversation_id text primary key, status text, last_modified_time datetime, workspace_uris text not null default '', title text not null default '', last_user_input_time datetime); insert into conversation_summaries values ('"+id+"', '"+status+"', '2026-12-11 11:46:45+00:00', '', '', '2026-12-11 11:46:45+00:00');")
	sqlite(f.t, filepath.Join(dir, "conversations", id+".db"), fmt.Sprintf("create table steps (idx integer, status integer); insert into steps values (0, %d);", step))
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

func running(t *testing.T, name string, args ...string) sessionProc {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	must(t, os.WriteFile(path, []byte("#!/bin/sh\nsleep 60\n"), 0o755))
	return startProcess(t, exec.Command(path, args...))
}

func stillOpen(exited <-chan struct{}) bool {
	select {
	case <-exited:
		return false
	default:
		return true
	}
}

type logged struct {
	sync.Mutex
	lines strings.Builder
}

func (l *logged) Write(p []byte) (int, error) {
	l.Lock()
	defer l.Unlock()
	return l.lines.Write(p)
}

func (l *logged) String() string {
	l.Lock()
	defer l.Unlock()
	return l.lines.String()
}

func (f *fixture) register(home string, pid int, fields string) {
	f.t.Helper()
	f.write(filepath.Join(home, ".claude", "sessions"), fmt.Sprint(pid, ".json"), fmt.Sprintf(`{"pid":%d,%s}`, pid, fields))
}

func (f *fixture) codexThread(home, id, cwd string, held bool) string {
	f.t.Helper()
	dir := filepath.Join(home, ".codex", "sessions", "2026", "12", "06")
	f.write(dir, "rollout-2026-12-06T23-41-43-"+id+".jsonl",
		`{"timestamp":"2026-12-06T22:41:43.511Z","type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`","originator":"codex-tui","source":"vscode","thread_source":"user"}}`+"\n"+
			`{"timestamp":"2026-12-06T22:41:44.119Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t1"}}`+"\n")
	if held {
		f.codexDaemon(home, id)
	}
	return filepath.Join(dir, "rollout-2026-12-06T23-41-43-"+id+".jsonl")
}

func (f *fixture) codexSubagent(home, id, cwd string) string {
	f.t.Helper()
	rollout := f.codexThread(home, id, cwd, false)
	f.write(filepath.Dir(rollout), filepath.Base(rollout), strings.Replace(f.read(filepath.Dir(rollout), filepath.Base(rollout)), `"thread_source":"user"`, `"thread_source":"subagent"`, 1))
	return rollout
}

func (f *fixture) codexDaemon(home, id string) {
	f.t.Helper()
	daemon := exec.Command(f.fakeCodex(), "app-server", "--managed-daemon", id)
	daemon.Env = append(os.Environ(), "HOME="+home)
	startProcess(f.t, daemon)
	if !waitForFile(f.t, filepath.Join(home, ".codex", "fake-daemons", id), 10*time.Second) {
		f.t.Fatalf("Codex's daemon didn't take thread %s", id)
	}
}

// codexInItsOwnProcess starts a fake codex --no-daemon that holds thread
// id, in Rex block block, as the leader of the pane's foreground process
// group, or underShell in the group of the shell that started it.
func (f *fixture) codexInItsOwnProcess(home, id, block string, underShell bool, args ...string) sessionProc {
	f.t.Helper()
	tui := exec.Command(f.fakeCodex(), append([]string{"--no-daemon"}, args...)...)
	tui.Env = append(os.Environ(), "HOME="+home, "MAGI_FAKE_CODEX_THREAD="+id, "REX_BLOCK="+block)
	if underShell {
		tui.Args = []string{"sh", "-c", `"$0" --no-daemon; :`, f.fakeCodex()}
		tui.Path = "/bin/sh"
	}
	terminal, keyboard, err := os.Pipe()
	must(f.t, err)
	f.t.Cleanup(func() { keyboard.Close() })
	tui.Stdin = terminal
	proc := startProcess(f.t, tui)
	terminal.Close()
	if !waitForFile(f.t, filepath.Join(home, ".codex", "fake-tuis", id), 10*time.Second) {
		f.t.Fatalf("codex --no-daemon didn't take thread %s", id)
	}
	return proc
}

const (
	codexTurnComplete = `{"timestamp":"2026-12-06T22:42:10.000Z","type":"event_msg","payload":{"type":"task_complete","turn_id":"t1"}}` + "\n"
	codexTurnAborted  = `{"timestamp":"2026-12-06T22:42:10.000Z","type":"event_msg","payload":{"type":"turn_aborted","turn_id":"t1","reason":"interrupted"}}` + "\n"
	codexNextTurn     = `{"timestamp":"2026-12-06T22:42:30.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t2"}}` + "\n"
)

func (f *fixture) codexQuits(home, id string) {
	f.t.Helper()
	daemons := filepath.Join(home, ".codex", "fake-daemons")
	pid, err := strconv.Atoi(f.read(daemons, id))
	if err != nil {
		f.t.Fatalf("no daemon holds thread %s: %v", id, err)
	}
	syscall.Kill(pid, syscall.SIGTERM)
	if !eventually(10*time.Second, func() bool { return f.read(daemons, id) == "<missing>" }) {
		f.t.Fatalf("Codex's daemon didn't let go of thread %s", id)
	}
}

func (f *fixture) codexTurnEnded(rollout string) {
	f.codexAppends(rollout, codexTurnComplete)
}

func (f *fixture) codexAppends(rollout, lines string) {
	f.t.Helper()
	dir := filepath.Dir(rollout)
	f.write(dir, ".next", f.read(dir, filepath.Base(rollout))+lines)
	must(f.t, os.Rename(filepath.Join(dir, ".next"), rollout))
}

func (f *fixture) fakeCodex() string {
	return filepath.Join(f.home, "fakes", "codex")
}

func (f *fixture) installFakeCodex() {
	f.t.Helper()
	self, err := os.Executable()
	must(f.t, err)
	must(f.t, os.MkdirAll(filepath.Dir(f.fakeCodex()), 0o755))
	must(f.t, os.Symlink(self, f.fakeCodex()))
	must(f.t, os.Symlink(f.fakeCodex(), filepath.Join(f.home, "bin", "codex")))
	f.t.Setenv("MAGI_TEST_FAKE_CODEX", f.fakeCodex())
}

var notInSlug = regexp.MustCompile(`[^A-Za-z0-9]`)

func (f *fixture) transcript(home, dir, id string) string {
	f.t.Helper()
	return filepath.Join(home, ".claude", "projects", notInSlug.ReplaceAllString(dir, "-"), id+".jsonl")
}

func (f *fixture) quitSession(home, dir, id string) string {
	f.t.Helper()
	path := f.transcript(home, dir, id)
	f.write(filepath.Dir(path), filepath.Base(path), `{"cwd":"`+dir+`","entrypoint":"cli"}`+"\n")
	return path
}

const fakeAgents = `if [ "$1" = --version ]; then echo "$MAGI_FAKE_CLAUDE_VERSION (Claude Code)"; exit; fi
if [ "$1 $2" = "agents --json" ]; then
  sep='['
  for f in "$HOME"/.claude/sessions/*.json; do
    pid=${f##*/}
    pid=${pid%.json}
    state=$(sed 's/.*) //' "/proc/$pid/stat" 2>/dev/null || ps -o stat= -p "$pid" 2>/dev/null)
    case $state in '' | Z*) continue ;; esac
    printf '%s\n  {\n    "pid": %s' "$sep" "$pid"
    for key in cwd startedAt sessionId name status waitingFor; do
      value=$(sed -nE 's/.*"'"$key"'":("[^"]*"|[0-9]+).*/\1/p' "$f")
      if [ -n "$value" ]; then printf ',\n    "%s": %s' "$key" "$value"; fi
    done
    printf '\n  }'
    sep=,
  done
  if [ "$sep" = '[' ]; then echo '[]'; else printf '\n]\n'; fi
  exit
fi
`

const fakeClaude = "#!/bin/sh\n" + fakeAgents

const fakeStart = `mkdir -p "$HOME/.claude/sessions"
printf '{"pid":%s,"sessionId":"%s","cwd":"%s","startedAt":%s000,"bridgeSessionId":"bridge","entrypoint":"cli"}' $$ "$2" "$PWD" "$(date +%s)" > "$HOME/.claude/sessions/$$.json"
`

const fakeClaudeThatStarts = "#!/bin/sh\n" + fakeAgents + fakeStart + "exec sleep 60\n"

const fakeClaudeThatAnswers = "#!/bin/sh\n" + fakeAgents + fakeStart + `sleep 1
printf '%s\n' '{"type":"user","message":{"content":"[magi] This session was just handed off"}}' '{"type":"assistant","message":{"content":"on server"}}' >> "$HOME/.claude/projects/$(printf '%s' "$PWD" | sed 's/[^A-Za-z0-9]/-/g')/$2.jsonl"
exec sleep 60
`

func (f *fixture) installMagi(home string) {
	f.t.Helper()
	self, err := os.Executable()
	must(f.t, err)
	f.write(filepath.Join(home, ".magi", "bin"), "magi", "#!/bin/sh\nMAGI_TEST_RUN=\"$*\" exec "+sh.Quote(self)+"\n")
	must(f.t, os.Chmod(filepath.Join(home, ".magi", "bin", "magi"), 0o755))
}

func (f *fixture) tool(name, body string) string {
	f.t.Helper()
	path := filepath.Join(f.home, "bin", name)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		f.t.Fatal(err)
	}
	f.write(filepath.Dir(path), name, body)
	must(f.t, os.Chmod(path, 0o755))
	return path
}

func (f *fixture) config(body string) {
	f.t.Helper()
	f.write(filepath.Join(f.home, ".config", "magi"), "config.toml", body)
}

func (f *fixture) addConfig(more string) {
	f.t.Helper()
	f.config(f.read(filepath.Join(f.home, ".config", "magi"), "config.toml") + more)
}

func (f *fixture) rexStart(group, label string, command ...string) sh.Tab {
	f.t.Helper()
	tab, err := sh.Rex{Machine: f.machine()}.Start(group, label, f.home, command, true)
	must(f.t, err)
	return tab
}

func (f *fixture) rexFake() *fakeRex {
	f.t.Helper()
	var r *fakeRex
	must(f.t, withFakeRex(func(state *fakeRex) error { r = state; return nil }))
	return r
}

func (f *fixture) rexSession(label string) *fakeSession {
	f.t.Helper()
	s, err := f.rexFake().session(label)
	must(f.t, err)
	return s
}

func (f *fixture) rexBlocks(session string) []string {
	f.t.Helper()
	r := f.rexFake()
	s, err := r.session(session)
	var blocks []string
	for _, b := range r.Blocks {
		if err == nil && b.Session == s.ID {
			blocks = append(blocks, b.ID)
		}
	}
	return blocks
}

func (f *fixture) rexHost(label string, endpoints ...string) {
	f.t.Helper()
	f.write(f.rexState("hosts"), label, strings.Join(endpoints, "\n")+"\n")
}

func (f *fixture) rexState(parts ...string) string {
	return filepath.Join(append([]string{f.home, "rex"}, parts...)...)
}

func (f *fixture) rexWindows() string {
	f.t.Helper()
	r := f.rexFake()
	var lines []string
	for _, w := range r.Windows {
		s, _ := r.session(w.Session)
		lines = append(lines, s.Label+" "+w.Label)
	}
	return strings.Join(lines, "\n")
}

func (f *fixture) endRex() {
	os.Remove(f.rexState("down"))
	r, err := loadFakeRex(f.rexState())
	if err != nil {
		f.t.Error(err)
		return
	}
	for _, b := range r.Blocks {
		syscall.Kill(-b.PID, syscall.SIGHUP)
	}
	running := func(b *fakeBlock) bool { return syscall.Kill(-b.PID, 0) == nil }
	if eventually(5*time.Second, func() bool { return !slices.ContainsFunc(r.Blocks, running) }) {
		return
	}
	for _, b := range r.Blocks {
		if running(b) {
			f.t.Errorf("a process in Rex tab %s outlived its hang-up", b.ID)
			syscall.Kill(-b.PID, syscall.SIGKILL)
		}
	}
}

func processesMatching(match func(args string) bool) []int {
	var pids []int
	if cmdlines, _ := filepath.Glob("/proc/[0-9]*/cmdline"); len(cmdlines) > 0 {
		for _, path := range cmdlines {
			if args, err := os.ReadFile(path); err == nil && match(strings.ReplaceAll(string(args), "\x00", " ")) {
				pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(path)))
				pids = append(pids, pid)
			}
		}
		return pids
	}
	out, _ := exec.Command("ps", "-axo", "pid=,args=").Output()
	for line := range strings.Lines(string(out)) {
		pid, args, _ := strings.Cut(strings.TrimSpace(line), " ")
		if match(strings.TrimSpace(args)) {
			n, _ := strconv.Atoi(pid)
			pids = append(pids, n)
		}
	}
	return pids
}

func handoffWaiters(id string) []int {
	self, _ := os.Executable()
	return processesMatching(func(args string) bool { return strings.HasPrefix(args, self+" handoff "+id) })
}

func (f *fixture) awaitDetached() {
	moves := filepath.Join(f.home, ".magi", "moves") + "/"
	detached := func() []int {
		pids := processesMatching(func(args string) bool { return strings.Contains(args, moves) })
		for _, id := range f.armed {
			pids = append(pids, handoffWaiters(id)...)
		}
		return pids
	}
	if eventually(10*time.Second, func() bool { return len(detached()) == 0 }) {
		return
	}
	for _, pid := range detached() {
		f.t.Errorf("magi's retirer or handoff waiter %d outlived the test", pid)
		syscall.Kill(-pid, syscall.SIGKILL)
	}
}

func alive(pid int) bool {
	if runtime.GOOS == "linux" {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		state := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		return err == nil && len(state) > 0 && state[0] != "Z"
	}
	state, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	return err == nil && !strings.HasPrefix(strings.TrimSpace(string(state)), "Z")
}

func (f *fixture) allow(dir string) {
	f.t.Helper()
	p, err := readProject(dir)
	must(f.t, err)
	if text, failed := f.call("allow_project", map[string]any{"dir": dir, "sha256": p.Hash}); failed {
		f.t.Fatal(text)
	}
}

func (f *fixture) call(tool string, args map[string]any) (string, bool) {
	f.t.Helper()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	ctx := context.Background()
	agent := f.agent
	if agent == nil {
		agent = claude.H
	}
	if _, err := newMCPServer(agent, f.parent).Connect(ctx, serverSide, nil); err != nil {
		f.t.Fatal(err)
	}
	ask := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		f.asked = append(f.asked, req.Params.Message)
		return &mcp.ElicitResult{Action: cmp.Or(f.answer, "accept")}, nil
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{ElicitationHandler: ask}).Connect(ctx, clientSide, nil)
	must(f.t, err)
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Meta: f.meta, Name: tool, Arguments: args})
	must(f.t, err)
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func (f *fixture) serverHome() string {
	f.t.Helper()
	server := filepath.Join(f.home, "server")
	f.t.Setenv("MAGI_TEST_REMOTE_HOME", server)
	f.installMagi(server)
	f.remote = filepath.Join(server, "developer", "acme", "api")
	return server
}

func serverHost(claude string) Host {
	return Host{SSH: "fakehost", Claude: claude, Roots: []string{"~/developer"}, Secrets: []string{".env"}, LocalRoots: []string{"~/laptop"}}
}

func (f *fixture) handoffToServer(id string) Move {
	f.t.Helper()
	f.serverHome()
	f.clone(f.remote)
	return Move{
		Kind:     "push",
		HostName: "server",
		Host:     serverHost(f.tool("claude", fakeClaudeThatStarts)),
		Session:  harness.Found{Harness: claude.H.Name(), ID: id, History: f.quitSession(f.home, f.local, id), Cwd: f.local},
	}
}

func takeBack(id string, host Host) Move {
	return Move{Kind: "pull", HostName: "server", Host: host, Session: harness.Found{ID: id}, Out: io.Discard}
}

func (f *fixture) moved(m Move) Result {
	f.t.Helper()
	res, err := agreed(f.t, runMove, m).Run(context.Background())
	if err != nil {
		f.t.Fatalf("the move failed after %s: %v", res.Summary(), err)
	}
	return res
}

func agreed(t *testing.T, run func(Move) (Result, error), m Move) Move {
	t.Helper()
	preview := m
	preview.Preview = true
	_, err := run(preview)
	yes, ok := errors.AsType[needsYes](err)
	if !ok {
		t.Fatalf("previewing the move: %v", err)
	}
	m.Digest = yes.Copy.Digest()
	return m
}

func runMove(m Move) (Result, error) {
	return m.Run(context.Background())
}

func (f *fixture) handoff(to, note, digest string) (string, error) {
	f.t.Helper()
	if id, ok := f.meta["threadId"].(string); ok {
		f.armed = append(f.armed, id)
	}
	text, failed := f.call("handoff", map[string]any{"to": to, "note": note, "digest": digest})
	if failed {
		return text, errors.New(text)
	}
	return text, nil
}

func digestIn(t *testing.T, text string) string {
	t.Helper()
	found := regexp.MustCompile(`digest ([0-9a-f]{64})`).FindStringSubmatch(text)
	if found == nil {
		t.Fatalf("no digest in\n%s", text)
	}
	return found[1]
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "rex" {
		os.Exit(runFakeRex(os.Args[1:]))
	}
	if filepath.Base(os.Args[0]) == "codex" {
		os.Exit(runFakeCodex(os.Args[1:]))
	}
	if os.Getenv("MAGI_TEST_SLEEP") != "" {
		if lock := os.Getenv("MAGI_TEST_LOCK"); lock != "" {
			file, err := os.Open(lock)
			if err != nil || syscall.Flock(int(file.Fd()), syscall.LOCK_EX) != nil {
				os.Exit(1)
			}
		}
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	retireDelay, turnEndPoll = 0, 50*time.Millisecond
	codex.Patience = 1
	if len(os.Args) > 1 && (os.Args[1] == "retire" || os.Args[1] == "handoff") {
		main()
		os.Exit(0)
	}
	forwardSubscribing, forwardRecheck = 200*time.Millisecond, 300*time.Millisecond
	if os.Getenv("MAGI_TEST_EVENTS_ONLY") != "" {
		forwardSubscribing, forwardRecheck = time.Hour, time.Hour
	}
	if args := os.Getenv("MAGI_TEST_RUN"); args != "" {
		if hold := os.Getenv("MAGI_TEST_HOLD_AT"); hold != "" {
			os.Unsetenv("MAGI_TEST_HOLD_AT")
			reachedStep = func(step string) {
				if step == hold {
					syscall.Kill(os.Getpid(), syscall.SIGSTOP)
				}
			}
		}
		os.Args = append([]string{"magi"}, strings.Fields(args)...)
		switch os.Args[1] {
		case "pull":
			pullHere(Move{HostName: os.Args[2], Session: harness.Found{ID: os.Args[3]}, Digest: os.Args[4], Out: os.Stdout})
		case "relay":
			local, _ := sh.NewLocal(context.Background())
			moveBetween(local.Name(), os.Args[3], os.Args[4], Move{Session: harness.Found{ID: os.Args[2]}, Digest: os.Args[5], Out: os.Stdout})
		case "move":
			pushHere(Move{HostName: os.Args[3], Session: harness.Found{ID: os.Args[2]}, Out: os.Stdout})
		default:
			main()
		}
		os.Exit(0)
	}
	os.Exit(runIsolated(m))
}

const launchctlFake = `#!/bin/sh
echo "$*" >> "$HOME/service-calls"
state="$HOME/launchd-state"
case $1 in
bootstrap)
  if [ -f "$state" ]; then echo "Bootstrap failed: 5: Input/output error" >&2; exit 5; fi
  echo loaded > "$state" ;;
bootout)
  [ -f "$state" ] || exit 3
  echo 3 > "$state" ;;
print)
  [ -f "$state" ] || exit 113
  left=$(cat "$state")
  [ "$left" = loaded ] && exit 0
  if [ "$left" -le 0 ]; then rm "$state"; exit 113; fi
  echo $((left - 1)) > "$state" ;;
esac
`

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
