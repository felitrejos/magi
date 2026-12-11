package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

type fakeRex struct {
	dir      string
	events   []map[string]any
	N        int
	Sessions []*fakeSession
	Windows  []*fakeWindow
	Blocks   []*fakeBlock
	Forwards []*fakeForward
}

type fakeSession struct{ ID, Label, Active string }

type fakeWindow struct{ ID, Session, Label string }

type fakeBlock struct {
	ID, Session, Window string
	PID                 int
}

type fakeForward struct {
	Server, Session string
	Listens         []string
	PID             int
	Away            bool
}

type rexCall struct {
	server, session, label, args, block, window, agent string
	json                                               bool
	listens, words                                     []string
}

type rexArgs struct {
	Op, Group, Label, Cwd, Session, Window, Block, Anchor string
	Command, Hosts                                        []string
	Commands                                              [][]string
	Focus, Created                                        bool
}

type rexExit struct {
	code int
	msg  string
}

func (e rexExit) Error() string { return e.msg }

func runFakeRex(args []string) int {
	dir := os.Getenv("MAGI_TEST_REX")
	if calls, err := os.OpenFile(filepath.Join(dir, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fmt.Fprintln(calls, strings.Join(args, " "))
		calls.Close()
	}
	if exists(dir, "quits-after-status") && strings.Contains(strings.Join(args, " "), "server status") {
		os.Remove(filepath.Join(dir, "quits-after-status"))
		defer os.WriteFile(filepath.Join(dir, "down"), nil, 0o644)
	}
	if exists(dir, "down") && slices.Contains(args, "--autostart=true") {
		os.Remove(filepath.Join(dir, "down"))
		os.WriteFile(filepath.Join(dir, "autostarted"), nil, 0o644)
	}
	err := error(rexExit{4, "the Rex server could not be reached"})
	if !exists(dir, "down") {
		err = rexCommand(dir, parseRexCall(args))
	}
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, "Error:", err)
	if exit, ok := errors.AsType[rexExit](err); ok {
		return exit.code
	}
	return 1
}

func parseRexCall(args []string) rexCall {
	var c rexCall
	values := map[string]*string{"-S": &c.server, "-s": &c.session, "-b": &c.block, "-w": &c.window, "--label": &c.label, "--args": &c.args, "--agent": &c.agent}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			c.json = true
		case a == "-L":
			i++
			c.listens = append(c.listens, args[i])
		case values[a] != nil:
			i++
			*values[a] = args[i]
		case a == "-" || !strings.HasPrefix(a, "-"):
			c.words = append(c.words, a)
		}
	}
	return c
}

func exists(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func rexCommand(dir string, c rexCall) error {
	switch command := strings.Join(c.words[:min(2, len(c.words))], " "); command {
	case "do -":
		var a rexArgs
		if err := json.Unmarshal([]byte(c.args), &a); err != nil {
			return err
		}
		script, err := io.ReadAll(os.Stdin)
		if err != nil || !strings.HasPrefix(string(script), "local a = rex.args\n") {
			return errors.Join(err, fmt.Errorf("rex do - read no magi script for %q", a.Op))
		}
		result, err := rexOp(dir, a)
		if err != nil || result == nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "block ls":
		return withFakeRex(func(r *fakeRex) error {
			s, err := r.session(c.session)
			if err != nil {
				return err
			}
			if c.window != "" {
				if _, err := r.window(s.ID, c.window); err != nil {
					return err
				}
			}
			listed := []map[string]string{}
			for _, b := range r.Blocks {
				if b.Session != s.ID || c.window != "" && b.Window != c.window {
					continue
				}
				if !c.json {
					fmt.Println(b.ID)
				}
				listed = append(listed, map[string]string{"block_id": b.ID, "window_id": b.Window, "flavor": "com.superlogical.terminal.shell"})
			}
			if c.json {
				return json.NewEncoder(os.Stdout).Encode(map[string]any{"blocks": listed})
			}
			return nil
		})
	case "block call":
		if len(c.words) == 3 && c.words[2] == "process" {
			if exists(dir, "unreachable") {
				return rexExit{4, "rex server is unreachable"}
			}
			pid, err := os.ReadFile(filepath.Join(dir, "foreground", c.block))
			if err != nil {
				return rexExit{3, fmt.Sprintf("block target %q not found", c.block)}
			}
			_, err = fmt.Printf(`{"foreground":{"pid":%s,"name":"codex"}}`+"\n", pid)
			return err
		}
		if len(c.words) < 3 || c.words[2] != "ports" {
			return fmt.Errorf("unknown block method %q", c.words[2:])
		}
		return withFakeRex(func(r *fakeRex) error {
			b, err := r.block(c.session, c.block)
			if err != nil {
				return err
			}
			if exists(filepath.Join(dir, "blocks", b.ID), "ports-fail") {
				return rexExit{1, "the ports of " + b.ID + " couldn't be read"}
			}
			result := readOr(filepath.Join(dir, "blocks", b.ID, "ports.json"), `{"status":"ok","ports":[],"processes":[]}`)
			_, err = os.Stdout.WriteString(result + "\n")
			return err
		})
	case "events":
		return eventsFake(dir, c.session)
	case "block send-key":
		keys := filepath.Join(dir, "keys", c.block)
		if err := os.MkdirAll(filepath.Dir(keys), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(keys, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprintln(f, strings.Join(c.words[2:], " "))
		return err
	case "block close":
		return withFakeRex(func(r *fakeRex) error {
			b, err := r.block("", c.words[2])
			if err == nil {
				r.end(b)
			}
			return err
		})
	case "window close":
		return withFakeRex(func(r *fakeRex) error {
			s, err := r.session(c.session)
			if err != nil {
				return err
			}
			for _, id := range c.words[2:] {
				w, err := r.window(s.ID, id)
				if err != nil {
					return err
				}
				r.closeWindow(w)
			}
			return nil
		})
	case "forward new", "forward ssh-agent":
		return forwardFake(c)
	case "forward ls":
		return withFakeRex(func(r *fakeRex) error {
			s, err := r.session(c.session)
			if err != nil {
				return err
			}
			listed := []map[string]string{}
			for _, f := range r.Forwards {
				if f.Session != s.ID {
					continue
				}
				direction, state, connect := "local", "orphaned", ""
				if agent, ok := strings.CutPrefix(f.Listens[0], "ssh-agent "); ok {
					direction, connect = "remote", agent
				}
				if alive(f.PID) {
					state = "active"
				}
				if connect != "" && exists(dir, "agent-connecting") {
					state = "connecting"
				}
				listed = append(listed, map[string]string{"direction": direction, "state": state, "connect": connect})
			}
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"forwards": listed})
		})
	case "forward close":
		return withFakeRex(func(r *fakeRex) error {
			s, err := r.session(c.session)
			if err != nil {
				return err
			}
			r.Forwards = slices.DeleteFunc(r.Forwards, func(f *fakeForward) bool {
				return f.Server == c.server && f.Session == s.ID && !f.Away && !alive(f.PID)
			})
			return nil
		})
	case "server status":
		if exists(os.Getenv("HOME"), "rex-status-fails") {
			return errors.New("server status failed")
		}
		api := readOr(filepath.Join(os.Getenv("HOME"), "rex-api"), "24")
		if c.server != "" {
			api = readOr(filepath.Join(dir, "api-"+c.server), "24")
		}
		fmt.Printf("{\"rex_version\": \"0.1.0-preview.25\", \"api_revision\": %s, \"instance_id\": %q}\n", api, readOr(filepath.Join(dir, "instance"), "first"))
		return nil
	case "hosts", "hosts check":
		listed := []map[string]any{}
		for _, label := range fakeHosts(dir) {
			if command == "hosts" {
				listed = append(listed, map[string]any{"host": map[string]any{"label": label, "endpoints": strings.Fields(readOr(filepath.Join(dir, "hosts", label), ""))}})
			} else if exists(dir, filepath.Join("unreachable", label)) {
				listed = append(listed, map[string]any{"label": label, "status": "unreachable"})
			} else {
				listed = append(listed, map[string]any{"label": label, "status": "reachable"})
			}
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"hosts": listed})
	case "server install":
		return os.WriteFile(filepath.Join(dir, "hosts", c.label), []byte(c.words[2]+"\n"), 0o644)
	case "config check":
		rules := []map[string]any{}
		for _, agent := range []string{"claude", "codex"} {
			if !exists(os.Getenv("HOME"), "rex-"+agent+"-rule-off") {
				rules = append(rules, map[string]any{"name": agent, "built_in": true})
			}
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"resume_rules": rules, "resume_rules_omitted": []any{}})
	case "skill status":
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"harnesses": []map[string]any{{"id": "claude"}, {"id": "codex"}, {"id": "opencode"}}})
	case "skill setup":
		if c.agent != "claude" && c.agent != "codex" {
			return fmt.Errorf("unknown agent %q", c.agent)
		}
		f, err := os.OpenFile(filepath.Join(os.Getenv("HOME"), "rex-skill"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = fmt.Fprintln(f, c.agent)
		return err
	default:
		return fmt.Errorf("unknown command %q", command)
	}
}

func readOr(path, otherwise string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return otherwise
	}
	return strings.TrimSpace(string(data))
}

func rexOp(dir string, a rexArgs) (any, error) {
	switch a.Op {
	case "start":
		return startFake(dir, a)
	case "split":
		return nil, withFakeRex(func(r *fakeRex) error {
			anchor, err := r.block(a.Session, a.Anchor)
			for _, command := range a.Commands {
				if err == nil {
					_, err = r.start(anchor.Session, anchor.Window, a.Cwd, command)
				}
			}
			return err
		})
	case "show":
		return showFake(dir)
	case "discard":
		return nil, withFakeRex(func(r *fakeRex) error { return r.discard(a) })
	case "stop":
		var stopping *fakeBlock
		if err := withFakeRex(func(r *fakeRex) error {
			if _, err := r.session(a.Session); err != nil {
				return err
			}
			if b, err := r.block(a.Session, a.Block); err == nil {
				stopping = b
				return syscall.Kill(-b.PID, syscall.SIGINT)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		eventually(3*time.Second, func() bool { return stopping == nil || exists(dir, filepath.Join("blocks", stopping.ID, "exited")) })
		return nil, withFakeRex(func(r *fakeRex) error { return r.discard(a) })
	case "versions":
		versions := map[string]string{}
		for _, label := range fakeHosts(dir) {
			if slices.Contains(a.Hosts, label) && !exists(dir, filepath.Join("unreachable", label)) {
				versions[label] = "0.1.0-preview.25"
			}
		}
		return versions, nil
	default:
		return nil, fmt.Errorf("unknown op %q", a.Op)
	}
}

func startFake(dir string, a rexArgs) (map[string]any, error) {
	found := ""
	if err := withFakeRex(func(r *fakeRex) error {
		if i := slices.IndexFunc(r.Sessions, func(s *fakeSession) bool { return strings.EqualFold(s.Label, a.Group) }); i >= 0 {
			found = r.Sessions[i].ID
		}
		return nil
	}); err != nil {
		return nil, err
	}
	if exists(dir, "slow-start") {
		time.Sleep(300 * time.Millisecond)
	}
	if failing := readOr(filepath.Join(dir, "start-fails"), ""); failing != "" && strings.Contains(a.Label, failing) {
		os.WriteFile(filepath.Join(dir, "failed-starts"), []byte(a.Label), 0o644)
		return nil, rexExit{1, "Rex couldn't start " + a.Label}
	}
	result := map[string]any{}
	return result, withFakeRex(func(r *fakeRex) error {
		s, err := r.session(found)
		if found == "" {
			s, err = &fakeSession{ID: r.next("session"), Label: a.Group}, nil
			r.Sessions = append(r.Sessions, s)
			result["created"] = true
		}
		if err != nil {
			return err
		}
		w := &fakeWindow{ID: r.next("window"), Session: s.ID, Label: a.Label}
		r.Windows = append(r.Windows, w)
		block, err := r.start(s.ID, w.ID, a.Cwd, a.Command)
		if a.Focus || s.Active == "" {
			s.Active = w.ID
		}
		result["session"], result["window"], result["block"] = s.ID, w.ID, block
		return err
	})
}

func showFake(dir string) (map[string]any, error) {
	var listed struct {
		Clients []struct {
			ID    string `json:"client_id"`
			State string `json:"connection_state"`
			Info  struct {
				Kind string `json:"kind"`
			} `json:"info"`
		} `json:"clients"`
	}
	if data, err := os.ReadFile(filepath.Join(dir, "clients.json")); err == nil {
		if err := json.Unmarshal(data, &listed); err != nil {
			return nil, err
		}
	}
	shown, errs := 0, []string{}
	for _, c := range listed.Clients {
		switch {
		case c.Info.Kind != "app" || c.State == "lost":
		case exists(dir, "remote-control-off"):
			errs = append(errs, "client "+c.ID+" doesn't allow actions: Remote Control is off")
		default:
			shown++
		}
	}
	if len(errs) == 0 {
		return map[string]any{"shown": shown}, nil
	}
	return map[string]any{"shown": shown, "errors": errs}, nil
}

func forwardFake(c rexCall) error {
	if c.words[1] == "ssh-agent" {
		c.listens = []string{"ssh-agent " + c.agent}
		up := filepath.Join(os.Getenv("MAGI_TEST_REX"), "agent-up")
		if err := os.WriteFile(up, nil, 0o644); err != nil {
			return err
		}
		defer os.Remove(up)
	}
	pid := os.Getpid()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	if err := withFakeRex(func(r *fakeRex) error {
		s, err := r.session(c.session)
		if err != nil {
			return err
		}
		r.Forwards = slices.DeleteFunc(r.Forwards, func(f *fakeForward) bool {
			return f.Server == c.server && f.Session == s.ID && slices.Equal(f.Listens, c.listens)
		})
		r.Forwards = append(r.Forwards, &fakeForward{Server: c.server, Session: s.ID, Listens: c.listens, PID: pid})
		return nil
	}); err != nil {
		return err
	}
	hungUp := <-signals == syscall.SIGHUP
	if err := withFakeRex(func(r *fakeRex) error {
		r.Forwards = slices.DeleteFunc(r.Forwards, func(f *fakeForward) bool {
			f.Away = f.Away || f.PID == pid
			return f.PID == pid && !hungUp
		})
		return nil
	}); err != nil || !hungUp {
		return err
	}
	return rexExit{1, "hung up"}
}

func fakeHosts(dir string) []string {
	paths, _ := filepath.Glob(filepath.Join(dir, "hosts", "*"))
	labels := make([]string, len(paths))
	for i, path := range paths {
		labels[i] = filepath.Base(path)
	}
	return labels
}

func withFakeRex(fn func(*fakeRex) error) error {
	dir := os.Getenv("MAGI_TEST_REX")
	lock, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	r, err := loadFakeRex(dir)
	if err != nil {
		return err
	}
	if err := fn(r); err != nil {
		return err
	}
	if err := store.WriteJSON(filepath.Join(dir, "state.json"), r); err != nil {
		return err
	}
	return r.flushEvents()
}

func (r *fakeRex) emit(session, kind string, payload map[string]any) {
	if session == "" {
		r.events = append(r.events, map[string]any{"type": kind, "payload": payload})
		return
	}
	r.events = append(r.events, map[string]any{"type": "session_event", "payload": map[string]any{"session_id": session, "event": map[string]any{"type": kind, "payload": payload}}})
}

func (r *fakeRex) flushEvents() error {
	if len(r.events) == 0 {
		return nil
	}
	log, err := os.OpenFile(filepath.Join(r.dir, "events.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	for _, e := range r.events {
		line, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err := log.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	r.events = nil
	return nil
}

func eventsFake(dir, session string) error {
	log, err := os.OpenFile(filepath.Join(dir, "events.jsonl"), os.O_CREATE|os.O_RDONLY, 0o644)
	if err != nil {
		return err
	}
	defer log.Close()
	if _, err := log.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	if session != "" {
		r, err := loadFakeRex(dir)
		if err != nil {
			return err
		}
		if _, err := r.session(session); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "subscribed"), 0o755); err != nil {
		return err
	}
	marker := filepath.Join(dir, "subscribed", cmp.Or(session, "all")+"-"+strconv.Itoa(os.Getpid()))
	if err := os.WriteFile(marker, nil, 0o644); err != nil {
		return err
	}
	defer os.Remove(marker)
	pending := ""
	for buf := make([]byte, 4096); ; time.Sleep(20 * time.Millisecond) {
		if exists(dir, "down") {
			return rexExit{4, "the Rex server could not be reached"}
		}
		if err := withFakeRex(func(*fakeRex) error { return nil }); err != nil {
			return err
		}
		for n, _ := log.Read(buf); n > 0; n, _ = log.Read(buf) {
			pending += string(buf[:n])
		}
		for {
			line, rest, found := strings.Cut(pending, "\n")
			if !found {
				break
			}
			pending = rest
			var e struct {
				Payload struct {
					SessionID string `json:"session_id"`
				} `json:"payload"`
			}
			if json.Unmarshal([]byte(line), &e) == nil && (session == "" || e.Payload.SessionID == session) {
				fmt.Println(line)
			}
		}
	}
}

func loadFakeRex(dir string) (*fakeRex, error) {
	r := &fakeRex{dir: dir}
	if err := store.ReadJSON(filepath.Join(dir, "state.json"), r); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	r.Blocks = slices.DeleteFunc(r.Blocks, func(b *fakeBlock) bool {
		if !exists(dir, filepath.Join("blocks", b.ID, "exited")) {
			return false
		}
		r.emit(b.Session, "block_closed", map[string]any{"block_id": b.ID})
		return true
	})
	r.Windows = slices.DeleteFunc(r.Windows, func(w *fakeWindow) bool {
		if slices.ContainsFunc(r.Blocks, func(b *fakeBlock) bool { return b.Window == w.ID }) {
			return false
		}
		r.emit(w.Session, "window_closed", map[string]any{"window_id": w.ID})
		r.emit(w.Session, "session_view_changed", map[string]any{"revision": len(r.Blocks)})
		return true
	})
	return r, nil
}

func (r *fakeRex) next(kind string) string {
	r.N++
	return fmt.Sprintf("%s:fake-%06d", kind, r.N)
}

func find[T any](items []*T, kind, id string, match func(*T) bool) (*T, error) {
	if i := slices.IndexFunc(items, match); i >= 0 {
		return items[i], nil
	}
	return nil, rexExit{3, fmt.Sprintf("%s %q not found", kind, id)}
}

func (r *fakeRex) session(name string) (*fakeSession, error) {
	return find(r.Sessions, "session", name, func(s *fakeSession) bool { return s.ID == name || s.Label == name })
}

func (r *fakeRex) window(session, id string) (*fakeWindow, error) {
	return find(r.Windows, "window", id, func(w *fakeWindow) bool { return w.Session == session && w.ID == id })
}

func (r *fakeRex) block(session, id string) (*fakeBlock, error) {
	return find(r.Blocks, "block", id, func(b *fakeBlock) bool { return b.ID == id && (session == "" || b.Session == session) })
}

func (r *fakeRex) start(session, window, cwd string, command []string) (string, error) {
	id := r.next("block")
	dir := filepath.Join(r.dir, "blocks", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "input"), 0o600); err != nil {
		return "", err
	}
	input, err := os.OpenFile(filepath.Join(dir, "input"), os.O_RDWR, 0)
	if err != nil {
		return "", err
	}
	defer input.Close()
	log, err := os.Create(filepath.Join(dir, "log"))
	if err != nil {
		return "", err
	}
	defer log.Close()
	cmd := exec.Command("sh", append([]string{"-c", `trap : INT; "$@"; : > "$0"`, filepath.Join(dir, "exited")}, command...)...)
	cmd.Dir, cmd.Env, cmd.Stdin, cmd.Stdout, cmd.Stderr = cwd, append(os.Environ(), "REX_BLOCK="+id), input, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	r.Blocks = append(r.Blocks, &fakeBlock{ID: id, Session: session, Window: window, PID: cmd.Process.Pid})
	r.emit(session, "session_view_changed", map[string]any{"revision": len(r.Blocks)})
	return id, cmd.Process.Release()
}

func (r *fakeRex) end(b *fakeBlock) {
	syscall.Kill(-b.PID, syscall.SIGHUP)
	r.Blocks = slices.DeleteFunc(r.Blocks, func(o *fakeBlock) bool { return o == b })
	r.emit(b.Session, "block_closed", map[string]any{"block_id": b.ID})
}

func (r *fakeRex) closeWindow(w *fakeWindow) {
	r.Windows = slices.DeleteFunc(r.Windows, func(o *fakeWindow) bool { return o == w })
	r.emit(w.Session, "window_closed", map[string]any{"window_id": w.ID})
	r.emit(w.Session, "session_view_changed", map[string]any{"revision": len(r.Blocks)})
	for _, b := range slices.Clone(r.Blocks) {
		if b.Window == w.ID {
			r.end(b)
		}
	}
}

func (r *fakeRex) discard(a rexArgs) error {
	s, err := r.session(a.Session)
	if err != nil {
		return err
	}
	if a.Created && !slices.ContainsFunc(r.Windows, func(w *fakeWindow) bool { return w.Session == s.ID && w.ID != a.Window }) {
		for _, w := range slices.Clone(r.Windows) {
			if w.Session == s.ID {
				r.closeWindow(w)
			}
		}
		r.Sessions = slices.DeleteFunc(r.Sessions, func(o *fakeSession) bool { return o == s })
		r.emit("", "session_destroyed", map[string]any{"session_id": s.ID})
		return nil
	}
	w, err := r.window(s.ID, a.Window)
	if err == nil {
		r.closeWindow(w)
	}
	return err
}
