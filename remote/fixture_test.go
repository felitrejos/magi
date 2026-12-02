package main

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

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
if [ -s "$HOME/ssh-down" ]; then
  cat "$HOME/ssh-down" >&2
  exit 255
fi
if [ -e "$HOME/ssh-down" ]; then
  echo "ssh: connect to host $host port 22: Network is unreachable" >&2
  exit 255
fi
if [ -n "$MAGI_TEST_REMOTE_HOME" ]; then export HOME="$MAGI_TEST_REMOTE_HOME"; fi
exec "${MAGI_TEST_LOGIN_SHELL:-sh}" -c "$*"
`

const fakeRex = `#!/bin/sh
state=$MAGI_TEST_REX
mkdir -p "$state/sessions" "$state/windows" "$state/blocks" "$state/exited" "$state/forwards" "$state/hosts"
printf '%s\n' "$*" >> "$state/calls"
if [ -e "$state/down" ]; then
  echo "Error: the Rex server could not be reached" >&2
  exit 4
fi
client= server=
while :; do
  case $1 in
    --autostart=*) shift ;;
    --timeout) shift 2 ;;
    -C) client=$2; shift 2 ;;
    -S) server=$2; shift 2 ;;
    *) break ;;
  esac
done
command=$1
case $command in
  window | block | client | server | forward | skill) command="$1 $2"; shift ;;
  hosts) case $2 in -* | '') ;; *) command="$1 $2"; shift ;; esac ;;
esac
shift
session= window= block= cwd=$PWD focus=true pos= quiet= limit= listens= label=
while [ $# -gt 0 ]; do
  case $1 in
    --) shift; break ;;
    -s | --session) session=$2; shift 2 ;;
    -w | --window) window=$2; shift 2 ;;
    -b | --block) block=$2; shift 2 ;;
    -c | --cwd) cwd=$2; shift 2 ;;
    --split | --ratio | --agent) shift 2 ;;
    --label) label=$2; shift 2 ;;
    --focus=*) focus=${1#--focus=}; shift ;;
    -q) quiet=1; shift ;;
    --for) limit=${2%s}; shift 2 ;;
    -L) listens="$listens $2"; shift 2 ;;
    --json | --short=false | -A | --orphaned | --yes) shift ;;
    *) pos="$pos$1
"; shift ;;
  esac
done
str() { printf '"%s"' "$(printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g')"; }
next() {
  n=$(($(cat "$state/n" 2>/dev/null || echo 0) + 1))
  echo "$n" > "$state/n"
  printf '%s:fake-%06d-%s' "$1" "$n" "$$"
}
missing() {
  echo "Error: $1 target \"$2\" not found" >&2
  exit 3
}
prune() {
  for b in "$state"/blocks/*; do
    if [ -e "$state/exited/${b##*/}" ]; then rm -rf "$b"; fi
  done
  for w in "$state"/windows/*; do
    if [ -d "$w" ] && ! cat "$state"/blocks/*/window 2>/dev/null | grep -qxF "${w##*/}"; then rm -rf "$w"; fi
  done
}
tree() {
  ps -A -o pid= -o ppid= | awk -v root="$1" '{ parent[$1] = $2 } END { for (p in parent) { for (q = p + 0; q > 1 && q != root + 0; q = parent[q] + 0) continue; if (q == root + 0) print p } }'
}
end() {
  pid=$(cat "$1/pid")
  rm -rf "$1"
  kill -HUP $(tree "$pid") 2>/dev/null
}
start() {
  b=$1 s=$2 w=$3
  shift 3
  mkdir -p "$state/blocks/.$b"
  printf '%s\n' "$s" > "$state/blocks/.$b/session"
  printf '%s\n' "$w" > "$state/blocks/.$b/window"
  mkfifo "$state/blocks/.$b/input"
  exec 3<>"$state/blocks/.$b/input" 4>"$state/blocks/.$b/log"
  (cd "$cwd" && REX_BLOCK=$b && export REX_BLOCK && "$@"; : > "$state/exited/$b") <&3 >&4 2>&1 3<&- 4>&- &
  echo $! > "$state/blocks/.$b/pid"
  exec 3<&- 4>&-
  mv "$state/blocks/.$b" "$state/blocks/$b"
}
open_window() {
  mkdir -p "$state/windows/$2"
  printf '%s\n' "$1" > "$state/windows/$2/session"
  printf '%s\n' "$3" > "$state/windows/$2/label"
  if [ "$focus" = true ] || [ ! -s "$state/sessions/$1/active" ]; then printf '%s\n' "$2" > "$state/sessions/$1/active"; fi
}
find_session() {
  for s in "$state"/sessions/*; do
    if [ "${s##*/}" = "$1" ] || [ "$(cat "$s/label" 2>/dev/null)" = "$1" ]; then
      echo "${s##*/}"
      return
    fi
  done
  missing session "$1"
}
in_scope() { [ -d "$1" ] && { [ -z "$scope" ] || [ "$(cat "$1/session")" = "$scope" ]; }; }
first=${pos%%
*}
scope=
if [ -n "$session" ]; then
  scope=$(find_session "$session") || exit
elif [ -n "$REX_BLOCK" ] && [ -d "$state/blocks/$REX_BLOCK" ]; then
  scope=$(cat "$state/blocks/$REX_BLOCK/session")
fi
prune
case $command in
  ls)
    printf '{\n  "sessions": ['
    sep=
    for s in "$state"/sessions/*; do
      [ -d "$s" ] || continue
      printf '%s\n    {\n      "session_id": "%s",\n      "label": %s\n    }' "$sep" "${s##*/}" "$(str "$(cat "$s/label")")"
      sep=,
    done
    printf '\n  ]\n}\n'
    ;;
  new)
    s=$(next session) w=$(next window) b=$(next block)
    mkdir -p "$state/sessions/$s"
    printf '%s\n' "$first" > "$state/sessions/$s/label"
    start "$b" "$s" "$w" "$@"
    open_window "$s" "$w" "$window"
    printf '{\n  "session_id": "%s",\n  "initial_windows": [\n    {\n      "window_id": "%s",\n      "block_ids": [\n        "%s"\n      ],\n      "revision": 1\n    }\n  ]\n}\n' "$s" "$w" "$b"
    ;;
  "window new")
    w=$(next window) b=$(next block)
    start "$b" "$scope" "$w" "$@"
    open_window "$scope" "$w" "$first"
    printf '{\n  "window_id": "%s",\n  "block_ids": [\n    "%s"\n  ],\n  "revision": 2\n}\n' "$w" "$b"
    ;;
  split)
    in_scope "$state/blocks/$block" || missing block "$block"
    w=$(cat "$state/blocks/$block/window")
    b=$(next block)
    start "$b" "$(cat "$state/blocks/$block/session")" "$w" "$@"
    printf '{\n  "anchor_id": "%s",\n  "block_ids": [\n    "%s"\n  ],\n  "split_ids": [\n    "%s"\n  ],\n  "revision": 3\n}\n' "$block" "$b" "$(next split)"
    ;;
  "window ls")
    for w in "$state"/windows/*; do
      if [ -d "$w" ] && [ "$(cat "$w/session")" = "$scope" ]; then echo "${w##*/}"; fi
    done
    ;;
  "block ls")
    if [ -n "$quiet" ]; then
      for b in "$state"/blocks/*; do
        if [ -d "$b" ] && [ "$(cat "$b/session")" = "$scope" ]; then echo "${b##*/}"; fi
      done
      exit
    fi
    printf '{\n  "blocks": ['
    sep=
    for b in "$state"/blocks/*; do
      if [ -d "$b" ] && [ "$(cat "$b/session")" = "$scope" ]; then
        printf '%s\n    {\n      "block_id": "%s",\n      "label": "shell",\n      "window_id": "%s"\n    }' "$sep" "${b##*/}" "$(cat "$b/window")"
        sep=,
      fi
    done
    printf '\n  ]\n}\n'
    ;;
  "block call")
    in_scope "$state/blocks/$block" || missing block "$block"
    printf '{"last_exit":null,"child":{"pid":%s,"name":"sh"}}\n' "$(cat "$state/blocks/$block/pid")"
    ;;
  "block close")
    printf '%s' "$pos" | while read -r b; do
      in_scope "$state/blocks/$b" || missing block "$b"
      end "$state/blocks/$b"
    done || exit
    prune
    ;;
  "window close")
    printf '%s' "$pos" | while read -r w; do
      in_scope "$state/windows/$w" || missing window "$w"
      for b in "$state"/blocks/*; do
        if [ -d "$b" ] && [ "$(cat "$b/window")" = "$w" ]; then end "$b"; fi
      done
      rm -rf "$state/windows/$w"
    done
    ;;
  kill)
    printf '%s' "$pos" | while read -r s; do
      [ -d "$state/sessions/$s" ] || missing session "$s"
      for b in "$state"/blocks/*; do
        if [ -d "$b" ] && [ "$(cat "$b/session")" = "$s" ]; then end "$b"; fi
      done
      for w in "$state"/windows/*; do
        if [ -d "$w" ] && [ "$(cat "$w/session")" = "$s" ]; then rm -rf "$w"; fi
      done
      rm -rf "$state/sessions/$s"
    done
    ;;
  send-key)
    in_scope "$state/blocks/$block" || missing block "$block"
    pid=$(cat "$state/blocks/$block/pid")
    kill -TERM $(tree "$pid" | grep -vx "$pid") 2>/dev/null
    ;;
  wait)
    in_scope "$state/blocks/$first" || missing block "$first"
    n=$((${limit:-60} * 10))
    while [ ! -e "$state/exited/$first" ] && [ "$n" -gt 0 ]; do
      sleep 0.1
      n=$((n - 1))
    done
    [ -e "$state/exited/$first" ] || { echo "Error: wait timed out after ${limit}s" >&2; exit 1; }
    ;;
  "forward new")
    f="$state/forwards/$(printf '%s %s%s' "$server" "$scope" "$listens" | cksum | cut -d' ' -f1)"
    mkdir -p "$f"
    printf '%s\n%s\n%s\n' "$server" "$scope" "${listens# }" > "$f/forward"
    echo $$ > "$f/pid"
    rm -f "$f/away"
    trap 'kill $! 2>/dev/null; rm -rf "$f"; exit 0' TERM
    trap 'kill $! 2>/dev/null; : > "$f/away"; exit 1' HUP
    while :; do
      sleep 1 &
      wait $!
    done
    ;;
  "forward close")
    for f in "$state"/forwards/*; do
      if [ -d "$f" ] && [ "$(sed -n 1,2p "$f/forward")" = "$server
$scope" ] && [ ! -e "$f/away" ] && ! kill -0 "$(cat "$f/pid")" 2>/dev/null; then rm -rf "$f"; fi
    done
    ;;
  "client ls")
    cat "$state/clients.json" 2>/dev/null || printf '{\n  "clients": []\n}\n'
    ;;
  do)
    if [ -e "$state/remote-control-off" ]; then
      echo "Error: client $client doesn't allow actions: Remote Control is off" >&2
      exit 1
    fi
    ;;
  "server status")
    printf '{\n  "rex_version": "0.1.0-preview.25",\n  "api_revision": %s,\n  "instance_id": "%s"\n}\n' "$(cat "$HOME/rex-api" 2>/dev/null || echo 24)" "$(cat "$state/instance" 2>/dev/null || echo first)"
    ;;
  hosts)
    printf '{\n  "home": {\n    "label": "",\n    "endpoint": "unix:///fake/server.sock",\n    "this_machine": true,\n    "reached": true\n  },\n  "hosts": ['
    sep=
    for h in "$state"/hosts/*; do
      [ -f "$h" ] || continue
      printf '%s\n    {\n      "host": {\n        "id": "host:%s",\n        "label": %s,\n        "endpoints": [%s]\n      },\n      "from": "home",\n      "held": false\n    }' "$sep" "${h##*/}" "$(str "${h##*/}")" "$(sed 's/.*/"&"/' "$h" | paste -sd, -)"
      sep=,
    done
    printf '\n  ],\n  "warnings": []\n}\n'
    ;;
  "hosts check")
    printf '{\n  "hosts": ['
    sep=
    for h in "$state"/hosts/*; do
      [ -f "$h" ] || continue
      status=reachable
      if [ -e "$state/unreachable/${h##*/}" ]; then status=unreachable; fi
      printf '%s\n    {\n      "label": %s,\n      "id": "host:%s",\n      "status": "%s",\n      "endpoint": "%s"\n    }' "$sep" "$(str "${h##*/}")" "${h##*/}" "$status" "$(head -n 1 "$h")"
      sep=,
    done
    printf '\n  ]\n}\n'
    ;;
  "server install")
    printf '%s\n' "$first" > "$state/hosts/$label"
    ;;
  "skill setup")
    : > "$HOME/rex-skill"
    ;;
  *)
    echo "Error: unknown command $command" >&2
    exit 2
    ;;
esac
`

type fixture struct {
	t      *testing.T
	home   string
	local  string
	remote string
	answer string
	asked  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, "bin")
	f := &fixture{t: t, home: home, local: filepath.Join(home, "laptop", "acme", "api"), remote: filepath.Join(home, "developer", "acme", "api")}
	f.write(bin, "ssh", fakeSSH)
	if err := os.Chmod(filepath.Join(bin, "ssh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("MAGI_TEST_REX", filepath.Join(home, "rex"))
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SERVER", "")
	t.Setenv("REX_CLIENT", "")
	t.Setenv("MAGI_RELEASE_URL", "file://"+t.TempDir())
	builtin, err := parseTested(builtinTested)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MAGI_FAKE_CLAUDE_VERSION", builtin.Max)
	f.write(filepath.Join(home, ".magi"), "tested.json", string(builtinTested))
	f.tool("claude", fakeClaude)
	f.tool("docker", "#!/bin/sh\nexit 1\n")
	f.tool("podman", "#!/bin/sh\nexit 1\n")
	f.tool("rex", fakeRex)
	t.Cleanup(f.endRex)
	f.rexHost("server", "https://server.tail1.ts.net", "ssh://fakehost")
	f.tool("launchctl", "#!/bin/sh\necho \"$*\" >> \"$HOME/service-calls\"\n")
	f.tool("systemctl", "#!/bin/sh\necho \"$*\" >> \"$HOME/service-calls\"\n")
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", "")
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
	f.git(home, "clone", "-q", f.local, f.remote)
	f.git(f.remote, "remote", "set-url", "origin", "https://github.com/acme/api")
	return f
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
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) read(dir, name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "<missing>"
	}
	return string(data)
}

func (f *fixture) remoteHost() *sh.Remote {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.t.Cleanup(cancel)
	r, err := newRemote(ctx, Host{SSH: "fakehost", Claude: "claude"})
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *fixture) machine() *sh.Local {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	f.t.Cleanup(cancel)
	l, err := sh.NewLocal(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	return l
}

func (f *fixture) push(r *sh.Remote, ws Workspace, where Placement) error {
	l := f.machine()
	return syncProject(l, r, ws, where, nil, func() error { return pushGit(l, r, ws, where.Root) })
}

func (f *fixture) workspace(dir string) Workspace {
	f.t.Helper()
	ws, err := readWorkspace(f.machine(), dir, []string{".env", ".env.*"}, []string{"node_modules"})
	if err != nil {
		f.t.Fatal(err)
	}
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
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		f.t.Fatal(err)
	}
	f.git(dir, "rm", "-q", "staged-gone.txt")
	f.write(dir, ".env", "SECRET=1")
	f.write(dir, "node_modules/pkg/.env", "not ours")
}

func waitForFile(t *testing.T, path string, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

func startFakeClaude(t *testing.T, seconds string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", seconds)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go cmd.Wait()
	t.Cleanup(func() { cmd.Process.Kill() })
	return cmd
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
printf '{"pid":%s,"sessionId":"%s","cwd":"%s","startedAt":%s000,"bridgeSessionId":"bridge"}' $$ "$2" "$PWD" "$(date +%s)" > "$HOME/.claude/sessions/$$.json"
`

const fakeClaudeThatStarts = "#!/bin/sh\n" + fakeAgents + fakeStart + "exec sleep 60\n"

const fakeClaudeThatAnswers = "#!/bin/sh\n" + fakeAgents + fakeStart + `sleep 1
printf '%s\n' '{"type":"user","message":{"content":"[magi] This session was just handed off"}}' '{"type":"assistant","message":{"content":"on server"}}' >> "$HOME/.claude/projects/$(printf '%s' "$PWD" | sed 's/[^A-Za-z0-9]/-/g')/$2.jsonl"
exec sleep 60
`

func (f *fixture) tool(name, body string) string {
	f.t.Helper()
	path := filepath.Join(f.home, "bin", name)
	f.write(filepath.Dir(path), name, body)
	if err := os.Chmod(path, 0o755); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *fixture) config(body string) {
	f.t.Helper()
	f.write(filepath.Join(f.home, ".config", "magi"), "config.toml", body)
}

func (f *fixture) rex(args ...string) string {
	f.t.Helper()
	var stderr strings.Builder
	cmd := exec.Command(filepath.Join(f.home, "bin", "rex"), args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || stderr.Len() > 0 {
		f.t.Fatalf("rex %v: %v\n%s%s", args, err, out, stderr.String())
	}
	return string(out)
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
	f.rex("ls")
	windows, _ := filepath.Glob(f.rexState("windows", "*"))
	var lines []string
	for _, w := range windows {
		session := strings.TrimSpace(f.read(f.rexState("sessions", strings.TrimSpace(f.read(w, "session"))), "label"))
		lines = append(lines, session+" "+strings.TrimSpace(f.read(w, "label")))
	}
	return strings.Join(lines, "\n")
}

func (f *fixture) endRex() {
	os.Remove(f.rexState("down"))
	sessions, _ := filepath.Glob(f.rexState("sessions", "*"))
	pids, _ := filepath.Glob(f.rexState("blocks", "*", "pid"))
	if len(sessions) == 0 {
		return
	}
	for i, s := range sessions {
		sessions[i] = filepath.Base(s)
	}
	f.rex(append([]string{"kill"}, sessions...)...)
	deadline := time.Now().Add(5 * time.Second)
	for _, path := range pids {
		pid, _ := strconv.Atoi(strings.TrimSpace(f.read(filepath.Dir(path), "pid")))
		for alive(pid) && time.Now().Before(deadline) {
			time.Sleep(50 * time.Millisecond)
		}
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
	if err != nil {
		f.t.Fatal(err)
	}
	if text, failed := f.call("allow_project", map[string]any{"dir": dir, "sha256": p.Hash}); failed {
		f.t.Fatal(text)
	}
}

func (f *fixture) call(tool string, args map[string]any) (string, bool) {
	f.t.Helper()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	ctx := context.Background()
	if _, err := newMCPServer().Connect(ctx, serverSide, nil); err != nil {
		f.t.Fatal(err)
	}
	ask := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		f.asked = append(f.asked, req.Params.Message)
		return &mcp.ElicitResult{Action: cmp.Or(f.answer, "accept")}, nil
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, &mcp.ClientOptions{ElicitationHandler: ask}).Connect(ctx, clientSide, nil)
	if err != nil {
		f.t.Fatal(err)
	}
	defer session.Close()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError
}

func (f *fixture) serverHome() string {
	f.t.Helper()
	server := filepath.Join(f.home, "server")
	f.t.Setenv("MAGI_TEST_REMOTE_HOME", server)
	f.remote = filepath.Join(server, "developer", "acme", "api")
	return server
}

func (f *fixture) handoffToServer(id string) Move {
	f.t.Helper()
	claude := f.tool("claude", fakeClaudeThatStarts)
	slug, err := projectSlug(f.local)
	if err != nil {
		f.t.Fatal(err)
	}
	transcript := filepath.Join(f.home, ".claude", "projects", slug, id+".jsonl")
	f.write(filepath.Dir(transcript), id+".jsonl", `{"cwd":"`+f.local+`"}`+"\n")
	return Move{
		Kind:     "push",
		HostName: "server",
		Host:     Host{SSH: "fakehost", Claude: claude, Roots: []string{"~/developer"}, Secrets: []string{".env"}, LocalRoots: []string{"~/laptop"}},
		Session:  remoteSession{ID: id, Transcript: transcript, Cwd: f.local},
		Retire:   func() (int, error) { return 0, nil },
	}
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

func digestIn(t *testing.T, text string) string {
	t.Helper()
	found := regexp.MustCompile(`digest ([0-9a-f]{64})`).FindStringSubmatch(text)
	if found == nil {
		t.Fatalf("no digest in\n%s", text)
	}
	return found[1]
}

func runProgram(t *testing.T, name string, args ...string) <-chan error {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, args...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	t.Cleanup(func() { cmd.Process.Kill(); <-done })
	return done
}

func TestMain(m *testing.M) {
	retireDelay = 0
	if args := os.Getenv("MAGI_TEST_RUN"); args != "" {
		os.Args = append([]string{"magi"}, strings.Fields(args)...)
		switch os.Args[1] {
		case "pull":
			pullHere(Move{HostName: os.Args[2], Session: remoteSession{ID: os.Args[3]}, Digest: os.Args[4], Out: os.Stdout, NoTab: true})
		case "move":
			pushHere(Move{HostName: os.Args[3], Session: remoteSession{ID: os.Args[2]}, Out: os.Stdout})
		default:
			main()
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
