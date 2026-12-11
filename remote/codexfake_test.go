package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type fakeCodex struct {
	home, dir string
}

func runFakeCodex(args []string) int {
	c := fakeCodex{home: os.Getenv("HOME"), dir: os.Getenv("CODEX_HOME")}
	if c.dir == "" {
		c.dir = filepath.Join(c.home, ".codex")
	}
	own := len(args) > 1 && args[0] == "-c"
	if own {
		args = args[2:]
	}
	if err := c.run(args, own); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (c fakeCodex) run(args []string, own bool) error {
	switch {
	case len(args) == 0:
		return errors.New("the fake codex takes a command")
	case len(args) == 3 && args[0] == "app-server" && args[1] == "daemon" && args[2] == "version":
		return c.daemonVersion()
	case slices.Contains(args, "app-server") && slices.Contains(args, "--managed-daemon"):
		return c.daemon(args[slices.Index(args, "--managed-daemon")+1:])
	case slices.Contains(args, "app-server"):
		return c.serve()
	case args[0] == "--no-daemon":
		return c.inItsOwnProcess(os.Getenv("MAGI_FAKE_CODEX_THREAD"))
	case args[0] == "plugin":
		return c.plugin(args[1:])
	case args[0] == "archive":
		c.logCall(args, own)
		return c.archive(args[1], own)
	case args[0] == "unarchive":
		c.logCall(args, own)
		return c.unarchive(args[1])
	case args[0] == "resume":
		c.logCall(args, own)
		return c.resume(args[1:])
	}
	fmt.Println("codex-cli " + os.Getenv("MAGI_FAKE_CODEX_VERSION"))
	return nil
}

func (c fakeCodex) logCall(args []string, own bool) {
	call := strings.Join(args, " ")
	if own {
		call = "-c " + call
	}
	if f, err := os.OpenFile(filepath.Join(c.home, "codex-calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintln(f, call)
		f.Close()
	}
}

func (c fakeCodex) rollout(folder, id string) string {
	var found string
	filepath.WalkDir(filepath.Join(c.dir, folder), func(path string, d fs.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, "-"+id+".jsonl") {
			found = path
		}
		return nil
	})
	return found
}

func (c fakeCodex) lockPath(id string) string {
	return filepath.Join(c.dir, "thread-writer-locks", id+".lock")
}

func (c fakeCodex) daemonVersion() error {
	if exists(c.dir, "fake-daemon-fails") {
		return errors.New("Error: timed out probing app-server control socket")
	}
	version, err := os.ReadFile(filepath.Join(c.dir, "fake-daemon-version"))
	if err != nil {
		daemons, _ := os.ReadDir(filepath.Join(c.dir, "fake-daemons"))
		if len(daemons) == 0 {
			return fmt.Errorf("Error: failed to connect to %s\n\nCaused by:\n    No such file or directory (os error 2)", filepath.Join(c.dir, "app-server-control", "app-server-control.sock"))
		}
		version = []byte(os.Getenv("MAGI_FAKE_CODEX_VERSION"))
	}
	managed, err := os.ReadFile(filepath.Join(c.dir, "fake-managed-version"))
	if err != nil {
		managed = version
	}
	fmt.Fprintln(os.Stderr, "WARNING: failed to clean up stale arg0 temp dirs")
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"status": "running", "appServerVersion": string(version) + "-alpha.2", "managedCodexVersion": string(managed)})
}

func (c fakeCodex) daemonPath(id string) string {
	return filepath.Join(c.dir, "fake-daemons", id)
}

func (c fakeCodex) hold(id string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(c.lockPath(id)), 0o755); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(c.lockPath(id), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("thread %s is held: %w", id, err)
	}
	return lock, nil
}

func (c fakeCodex) inItsOwnProcess(id string) error {
	lock, err := c.hold(id)
	if err != nil {
		return err
	}
	if peeked, err := os.ReadFile(filepath.Join(c.dir, "peeks-at")); err == nil {
		open, err := os.Open(c.lockPath(string(peeked)))
		if err != nil {
			return err
		}
		defer open.Close()
	}
	also, _ := os.ReadFile(filepath.Join(c.dir, "also-holds"))
	for _, other := range strings.Fields(string(also)) {
		lock, err := c.hold(other)
		if err != nil {
			return err
		}
		defer lock.Close()
	}
	if err := os.MkdirAll(filepath.Join(c.dir, "fake-tuis"), 0o755); err != nil {
		return err
	}
	rex, block := os.Getenv("MAGI_TEST_REX"), os.Getenv("REX_BLOCK")
	if block != "" {
		front := syscall.Getpgrp()
		if err := os.MkdirAll(filepath.Join(rex, "foreground"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(rex, "foreground", block), []byte(strconv.Itoa(front)), 0o644); err != nil {
			return err
		}
	}
	mcp := exec.Command("sleep", "600")
	if _, err := mcp.StdinPipe(); err != nil {
		return err
	}
	if err := mcp.Start(); err != nil {
		return err
	}
	defer mcp.Process.Kill()
	if exists(c.dir, "editor") {
		editor := exec.Command("sleep", "600")
		editor.Stdin = os.Stdin
		if err := editor.Start(); err != nil {
			return err
		}
		defer editor.Process.Kill()
	}
	if err := os.WriteFile(filepath.Join(c.dir, "fake-tuis", id), nil, 0o644); err != nil {
		return err
	}
	keys := filepath.Join(rex, "keys", block)
	draft := exists(c.dir, "draft")
	for pressed, quit := 0, false; !quit; time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(keys)
		for n := strings.Count(string(data), "ctrl+c\n"); pressed < n && !quit; pressed++ {
			first := pressed == 0
			if first && exists(c.dir, "turn-on-quit") {
				if err := c.appendToRollout(id, fakeStarted+fakeAborted); err != nil {
					return err
				}
				quit = true
				continue
			}
			if first && exists(c.dir, "turn-on-press") {
				if err := c.appendToRollout(id, fakeStarted); err != nil {
					return err
				}
			}
			rollout, err := os.ReadFile(c.rollout("sessions", id))
			if err != nil {
				return err
			}
			switch {
			case exists(c.dir, "ignores-ctrl-c"):
			case midTurn(rollout):
				if err := c.appendToRollout(id, fakeAborted); err != nil {
					return err
				}
			case draft:
				draft = false
			default:
				quit = true
			}
			if first && exists(c.dir, "turn-after-press") {
				if err := c.appendToRollout(id, fakeStarted); err != nil {
					return err
				}
			}
			if other, err := os.ReadFile(filepath.Join(c.dir, "opens-after-press")); first && err == nil {
				lock, err := c.hold(strings.TrimSpace(string(other)))
				if err != nil {
					return err
				}
				defer lock.Close()
			}
			if first && exists(c.dir, "front-after-press") {
				if err := os.WriteFile(filepath.Join(rex, "foreground", block), []byte("1"), 0o644); err != nil {
					return err
				}
			}
		}
	}
	if !exists(c.dir, "slow-exit") {
		return lock.Close()
	}
	time.Sleep(300 * time.Millisecond)
	if err := lock.Close(); err != nil {
		return err
	}
	time.Sleep(500 * time.Millisecond)
	return nil
}

func (c fakeCodex) untilGone(signals <-chan os.Signal) {
	for {
		select {
		case <-signals:
			return
		case <-time.After(200 * time.Millisecond):
			if _, err := os.Stat(c.dir); err != nil {
				return
			}
		}
	}
}

func midTurn(rollout []byte) bool {
	events := fakeTurnEvent.FindAllSubmatch(rollout, -1)
	return len(events) > 0 && string(events[len(events)-1][1]) == "task_started"
}

func (c fakeCodex) appendToRollout(id, lines string) error {
	f, err := os.OpenFile(c.rollout("sessions", id), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(lines)
	return err
}

func (c fakeCodex) daemon(args []string) error {
	id := args[0]
	lock, err := c.hold(id)
	if err != nil {
		return err
	}
	defer lock.Close()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	if len(args) == 3 {
		if err := c.appendTurn(id, args[1], args[2]); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(c.daemonPath(id)), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(c.daemonPath(id), []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		return err
	}
	c.untilGone(signals)
	os.Remove(c.daemonPath(id))
	return os.Remove(c.lockPath(id))
}

func (c fakeCodex) appendTurn(id, cwd, prompt string) error {
	path := c.rollout("sessions", id)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	at := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	message, err := json.Marshal(prompt)
	if err != nil {
		return err
	}
	where, err := json.Marshal(cwd)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(f, `{"timestamp":"%[1]s","type":"event_msg","payload":{"type":"task_started","turn_id":"t9"}}
{"timestamp":"%[1]s","type":"turn_context","payload":{"cwd":%[3]s}}
{"timestamp":"%[1]s","type":"event_msg","payload":{"type":"item_completed","thread_id":%[4]q,"turn_id":"t9","item":{"type":"UserMessage","id":"u9","content":[{"type":"text","text":%[2]s}]}}}
{"timestamp":"%[1]s","type":"event_msg","payload":{"type":"task_complete","turn_id":"t9"}}
`, at, message, where, id)
	return err
}

func (c fakeCodex) held(id string) bool {
	lock, err := os.Open(c.lockPath(id))
	if err != nil {
		return false
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return true
	}
	syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return false
}

func (c fakeCodex) archive(id string, own bool) error {
	path := c.rollout("sessions", id)
	if path == "" {
		return fmt.Errorf("no thread %s", id)
	}
	if exists(c.dir, "archive-refused") {
		return errors.New("failed to archive session")
	}
	if c.held(id) {
		if err := c.unload(id, path, own); err != nil {
			return err
		}
	}
	if exists(c.dir, "archive-fails") {
		return errors.New("failed to archive session")
	}
	archived := filepath.Join(c.dir, "archived_sessions", filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(archived), 0o755); err != nil {
		return err
	}
	return os.Rename(path, archived)
}

const fakeStarted = `{"timestamp":"2026-12-07T10:00:00.000Z","type":"event_msg","payload":{"type":"task_started","turn_id":"t8"}}` + "\n"

const fakeAborted = `{"timestamp":"2026-12-07T10:00:01.000Z","type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}` + "\n"

var fakeTurnEvent = regexp.MustCompile(`"payload":\{"type":"(task_started|task_complete|turn_aborted)"`)

func (c fakeCodex) unload(id, path string, own bool) error {
	data, err := os.ReadFile(c.daemonPath(id))
	pid, _ := strconv.Atoi(string(data))
	if own || err != nil || pid == 0 {
		return errors.New("failed to archive session")
	}
	rollout, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var appended string
	if exists(c.dir, "turn-on-archive") {
		os.Remove(filepath.Join(c.dir, "turn-on-archive"))
		appended = fakeStarted + fakeAborted
	} else if midTurn(rollout) {
		appended = fakeAborted
	}
	if err := os.WriteFile(path, append(rollout, appended...), 0o644); err != nil {
		return err
	}
	syscall.Kill(pid, syscall.SIGTERM)
	for c.held(id) {
		time.Sleep(20 * time.Millisecond)
	}
	return nil
}

var rolloutDay = regexp.MustCompile(`^rollout-(\d+)-(\d+)-(\d+)T`)

func (c fakeCodex) unarchive(id string) error {
	if exists(c.dir, "unarchive-fails") {
		os.Remove(filepath.Join(c.dir, "unarchive-fails"))
		return errors.New("failed to unarchive session")
	}
	path := c.rollout("archived_sessions", id)
	if path == "" {
		return fmt.Errorf("no archived thread %s", id)
	}
	day := rolloutDay.FindStringSubmatch(filepath.Base(path))
	live := filepath.Join(c.dir, "sessions", day[1], day[2], day[3], filepath.Base(path))
	if err := os.MkdirAll(filepath.Dir(live), 0o755); err != nil {
		return err
	}
	return os.Rename(path, live)
}

func (c fakeCodex) resume(args []string) error {
	id, cwd, prompt := args[0], args[2], args[3]
	if c.rollout("sessions", id) != "" {
		daemon := exec.Command(os.Args[0], "app-server", "--managed-daemon", id, cwd, prompt)
		if err := daemon.Start(); err != nil {
			return err
		}
		daemon.Process.Release()
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	c.untilGone(signals)
	return nil
}

type fakeRequest struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func (c fakeCodex) serve() error {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var req fakeRequest
		if err := json.Unmarshal(in.Bytes(), &req); err != nil {
			return err
		}
		if req.Method == "initialize" {
			out.Encode(map[string]any{"method": "remoteControl/status/changed", "params": map[string]any{}})
		}
		result, err := c.answer(req, in.Bytes())
		if err != nil {
			out.Encode(map[string]any{"id": req.ID, "error": map[string]string{"message": err.Error()}})
			continue
		}
		out.Encode(map[string]any{"id": req.ID, "result": result})
	}
	return in.Err()
}

func (c fakeCodex) answer(req fakeRequest, line []byte) (any, error) {
	switch req.Method {
	case "initialize":
		return map[string]any{}, nil
	case "config/batchWrite":
		return map[string]string{"status": "ok"}, c.write(req.Params, line)
	case "config/read":
		trust, err := c.trust()
		projects := map[string]map[string]string{}
		for dir, level := range trust {
			projects[dir] = map[string]string{"trust_level": level}
		}
		return map[string]any{"config": map[string]any{"projects": projects}}, err
	case "thread/read":
		var params struct {
			ThreadID string `json:"threadId"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, err
		}
		if exists(c.dir, "thread-read-fails") {
			return nil, errors.New("failed to read thread: the state database is locked")
		}
		path := cmp.Or(c.rollout("sessions", params.ThreadID), c.rollout("archived_sessions", params.ThreadID))
		if path == "" {
			return nil, fmt.Errorf("thread not loaded: %s", params.ThreadID)
		}
		return map[string]any{"thread": map[string]string{"id": params.ThreadID, "path": path}}, nil
	case "thread/name/set":
		var params struct {
			ThreadID string `json:"threadId"`
			Name     string `json:"name"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return nil, err
		}
		if strings.TrimSpace(params.Name) == "" {
			return nil, errors.New("thread name must not be empty")
		}
		if exists(c.dir, "thread-name-fails") {
			return nil, errors.New("failed to update thread metadata: the state database is locked")
		}
		if c.rollout("sessions", params.ThreadID) == "" {
			return nil, fmt.Errorf("thread not found: %s", params.ThreadID)
		}
		entry, err := json.Marshal(map[string]string{"id": params.ThreadID, "thread_name": params.Name})
		if err != nil {
			return nil, err
		}
		index, err := os.OpenFile(filepath.Join(c.dir, "session_index.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		defer index.Close()
		_, err = index.Write(append(entry, '\n'))
		return map[string]any{}, err
	}
	return nil, fmt.Errorf("the fake codex doesn't answer %s", req.Method)
}

func (c fakeCodex) trustPath() string {
	return filepath.Join(c.dir, "fake-trust.json")
}

func (c fakeCodex) trust() (map[string]string, error) {
	trust := map[string]string{}
	data, err := os.ReadFile(c.trustPath())
	if errors.Is(err, fs.ErrNotExist) {
		return trust, nil
	}
	if err != nil {
		return nil, err
	}
	return trust, json.Unmarshal(data, &trust)
}

var projectKeyPath = regexp.MustCompile(`^projects\."((?:[^"\\]|\\.)*)"(\.trust_level)?$`)

func (c fakeCodex) write(params json.RawMessage, line []byte) error {
	if f, err := os.OpenFile(filepath.Join(c.home, "codex-writes"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintf(f, "%s\n", line)
		f.Close()
	}
	var batch struct {
		Edits []struct {
			KeyPath string          `json:"keyPath"`
			Value   json.RawMessage `json:"value"`
		} `json:"edits"`
	}
	if err := json.Unmarshal(params, &batch); err != nil {
		return err
	}
	trust, err := c.trust()
	if err != nil {
		return err
	}
	for _, e := range batch.Edits {
		key := projectKeyPath.FindStringSubmatch(e.KeyPath)
		if key == nil {
			return fmt.Errorf("the fake codex doesn't write %s", e.KeyPath)
		}
		dir := strings.NewReplacer(`\\`, `\`, `\"`, `"`).Replace(key[1])
		var level string
		if key[2] == "" || json.Unmarshal(e.Value, &level) != nil {
			delete(trust, dir)
			continue
		}
		trust[dir] = level
	}
	data, err := json.Marshal(trust)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(c.trustPath(), data, 0o644)
}

// plugin keeps magi's plugin as one installed version in
// $CODEX_HOME/plugins/cache, with a launcher that reports MAGI_VERSION or
// 9.9.9, and records the commands that change it in ~/codex-calls. A file
// named off in the version's folder turns it off; add turns it on again,
// as Codex's does, and a marketplace upgrade keeps it.
func (c fakeCodex) plugin(args []string) error {
	cache := filepath.Join(c.dir, "plugins", "cache", "magi", "magi")
	installed, _ := filepath.Glob(filepath.Join(cache, "*"))
	marketplace := filepath.Join(c.dir, "fake-marketplace")
	command := strings.Join(slices.DeleteFunc(slices.Clone(args), func(a string) bool { return a == "--json" }), " ")
	switch command {
	case "list":
		var listed []string
		for _, dir := range installed {
			_, off := os.Stat(filepath.Join(dir, "off"))
			listed = append(listed, fmt.Sprintf(`{"pluginId":"magi@magi","version":%q,"enabled":%t}`, filepath.Base(dir), off != nil))
		}
		fmt.Printf(`{"installed":[%s],"available":[]}`+"\n", strings.Join(listed, ","))
		return nil
	case "marketplace list":
		if _, err := os.Stat(marketplace); err == nil {
			fmt.Println(`{"marketplaces":[{"name":"magi"}]}`)
		} else {
			fmt.Println(`{"marketplaces":[]}`)
		}
		return nil
	}
	f, err := os.OpenFile(filepath.Join(c.home, "codex-calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	fmt.Fprintln(f, "plugin "+command)
	f.Close()
	switch command {
	case "marketplace add felitrejos/magi":
		if err := os.MkdirAll(c.dir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(marketplace, nil, 0o644)
	case "marketplace upgrade magi":
		upgraded := filepath.Join(cache, cmp.Or(os.Getenv("MAGI_FAKE_CODEX_PLUGIN"), "1.0.0"))
		for _, dir := range installed {
			if err := os.Rename(dir, upgraded); err != nil {
				return err
			}
		}
		return nil
	case "marketplace remove magi":
		return os.Remove(marketplace)
	case "add magi@magi":
		for _, dir := range installed {
			if err := os.RemoveAll(dir); err != nil {
				return err
			}
		}
		bin := filepath.Join(cache, cmp.Or(os.Getenv("MAGI_FAKE_CODEX_PLUGIN"), "1.0.0"), "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(bin, "magi"), []byte("#!/bin/sh\necho magi ${MAGI_VERSION:-9.9.9}\n"), 0o755)
	case "remove magi@magi":
		return os.RemoveAll(cache)
	}
	return fmt.Errorf("the fake codex doesn't run plugin %s", command)
}
