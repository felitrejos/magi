package sh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func quoteAll(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = Quote(a)
	}
	return strings.Join(quoted, " ")
}

func command(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

type Error struct {
	What   string
	Stderr string
	Err    error
}

func (e *Error) Error() string {
	if e.Stderr == "" {
		return e.What + ": " + e.Err.Error()
	}
	var exit *exec.ExitError
	if errors.As(e.Err, &exit) && exit.ExitCode() >= 0 {
		return e.Stderr
	}
	return e.Stderr + " (" + e.Err.Error() + ")"
}

func (e *Error) Unwrap() error { return e.Err }

func output(cmd *exec.Cmd, what string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, &Error{What: what, Stderr: strings.TrimSpace(stderr.String()), Err: err}
	}
	return out, nil
}

const (
	ExitExists      = 7
	ExitConflicts   = 8
	ExitInProgress  = 9
	ExitBusy        = 10
	ExitNoRoom      = 11
	ExitUnreachable = 255
)

func ExitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

type Machine interface {
	Name() string
	Home() string
	// Program is the path of the named agent's program on the machine, such
	// as claude for Claude Code, or "" when the machine doesn't have it. On
	// this machine it is looked up in ProgramDirs; on a remote machine it is
	// the path setup_machine found there.
	Program(name string) string
	Context() context.Context
	With(context.Context) Machine
	Command(script string, args ...string) *exec.Cmd
}

// ProgramDirs lists the folders an agent's program is looked for in, in
// order. An empty entry stands for the folders on PATH.
var ProgramDirs = []string{"~/.local/bin", "", "/opt/homebrew/bin", "/usr/local/bin"}

// ProgramPath is a shell word for a PATH with ProgramDirs in their order as
// magi starts, for scripts that run a program magi looks for there, such
// as rex, over SSH, whose PATH may lack them.
var ProgramPath = programPath()

func programPath() string {
	dirs := make([]string, len(ProgramDirs))
	for i, dir := range ProgramDirs {
		switch rest, home := strings.CutPrefix(dir, "~/"); {
		case dir == "":
			dirs[i] = "$PATH"
		case home:
			dirs[i] = "$HOME/" + rest
		default:
			dirs[i] = dir
		}
	}
	return `"` + strings.Join(dirs, ":") + `"`
}

// FindProgram returns a script that prints where in ProgramDirs the program
// named $1 is, starting with ~/ when it's in the home folder, or nothing when
// it isn't there.
func FindProgram() string {
	candidates := make([]string, len(ProgramDirs))
	for i, dir := range ProgramDirs {
		switch rest, home := strings.CutPrefix(dir, "~/"); {
		case dir == "":
			candidates[i] = `"$(command -v "$1" 2>/dev/null)"`
		case home:
			candidates[i] = `"$HOME"/` + Quote(rest) + `/"$1"`
		default:
			candidates[i] = Quote(dir) + `/"$1"`
		}
	}
	return `for c in ` + strings.Join(candidates, " ") + `; do if [ -x "$c" ]; then printf '%s' "$c" | sed "s|^$HOME/|~/|"; break; fi; done`
}

func ExpandHome(path, home string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return home + "/" + rest
	}
	return path
}

func Run(m Machine, script string, args ...string) ([]byte, error) {
	return RunInput(m, script, nil, args...)
}

// RunJSON runs script on m like [Run] and decodes what it prints into v.
func RunJSON(m Machine, v any, script string, args ...string) error {
	out, err := Run(m, script, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("unexpected output %q on %s: %w", out, m.Name(), err)
	}
	return nil
}

func RunInput(m Machine, script string, input []byte, args ...string) ([]byte, error) {
	cmd := m.Command(script, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	out, err := output(cmd, "sh")
	if stopped(m, err) {
		return out, &stoppedError{host: m.Name(), err: err}
	}
	if err != nil {
		return out, fmt.Errorf("on %s: %w", m.Name(), err)
	}
	return out, nil
}

type stoppedError struct {
	host string
	err  error
}

func (e *stoppedError) Error() string { return e.host + " stopped answering" }
func (e *stoppedError) Unwrap() error { return e.err }

func stopped(m Machine, err error) bool {
	var exit *exec.ExitError
	_, remote := m.(*Remote)
	return remote && err != nil && (m.Context().Err() != nil || errors.As(err, &exit) && exit.ExitCode() == -1)
}

type Local struct {
	ctx  context.Context
	name string
	home string
}

func NewLocal(ctx context.Context) (*Local, error) {
	name, err := os.Hostname()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &Local{ctx: ctx, name: strings.TrimSuffix(name, ".local"), home: home}, nil
}

func (l *Local) Name() string { return l.name }
func (l *Local) Home() string { return l.home }
func (l *Local) Program(name string) string {
	for _, dir := range ProgramDirs {
		path := name
		if dir != "" {
			path = filepath.Join(ExpandHome(dir, l.home), name)
		}
		if found, err := exec.LookPath(path); err == nil {
			return found
		}
	}
	return ""
}
func (l *Local) Context() context.Context { return l.ctx }
func (l *Local) With(ctx context.Context) Machine {
	c := *l
	c.ctx = ctx
	return &c
}
func (l *Local) Command(script string, args ...string) *exec.Cmd {
	return command(l.ctx, "sh", append([]string{"-c", script, "magi"}, args...)...)
}

type Remote struct {
	ctx      context.Context
	host     string
	dest     string
	opts     []string
	home     string
	programs map[string]string
}

// NewRemote connects to the machine at ssh. programs maps each agent's
// name to its program there, which may start with ~/.
func NewRemote(ctx context.Context, ssh string, programs map[string]string) (*Remote, error) {
	sockets, err := store.Dir("ssh")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(sockets, 0o700); err != nil {
		return nil, err
	}
	r := &Remote{
		ctx:  ctx,
		host: ssh,
		opts: []string{
			"-o", "BatchMode=yes",
			"-o", "ConnectTimeout=10",
			"-o", "ControlMaster=auto",
			"-o", "ControlPath=" + filepath.Join(sockets, "%C"),
			"-o", "ControlPersist=60",
			"-o", "ServerAliveInterval=15",
			"-o", "ServerAliveCountMax=3",
		},
	}
	if i := strings.LastIndex(ssh, ":"); i > strings.LastIndex(ssh, "]") {
		r.host, r.opts = ssh[:i], append(r.opts, "-p", ssh[i+1:])
	}
	r.dest = strings.NewReplacer("[", "", "]", "").Replace(r.host)
	if strings.HasPrefix(r.dest, "-") {
		return nil, fmt.Errorf("the ssh destination %q starts with a dash, which ssh reads as an option", ssh)
	}
	home, err := Run(r, `printf '%s' "$HOME"`)
	if err != nil {
		return nil, errors.Join(err, deadAgent(ctx))
	}
	r.home, r.programs = string(home), map[string]string{}
	for name, program := range programs {
		r.programs[name] = ExpandHome(program, r.home)
	}
	return r, nil
}

func deadAgent(ctx context.Context) error {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var exit *exec.ExitError
	if err := exec.CommandContext(ctx, "ssh-add", "-l").Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
		return nil
	}
	return fmt.Errorf("the SSH agent at %s doesn't answer, so ssh can't use the keys it holds", sock)
}

func (r *Remote) Name() string               { return r.host }
func (r *Remote) Home() string               { return r.home }
func (r *Remote) Program(name string) string { return r.programs[name] }
func (r *Remote) Context() context.Context   { return r.ctx }
func (r *Remote) With(ctx context.Context) Machine {
	c := *r
	c.ctx = ctx
	return &c
}
func (r *Remote) Command(script string, args ...string) *exec.Cmd {
	payload := "set -- " + quoteAll(args) + "\n" + script
	line := `sh -c 'eval "$(LC_ALL=C printf "$1")"' magi '` + printfEscape(payload) + `'`
	return command(r.ctx, "ssh", append(append([]string{}, r.opts...), r.dest, "--", line)...)
}

func printfEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c >= 0x7f || strings.IndexByte(`'\%!`, c) >= 0 {
			fmt.Fprintf(&b, `\%03o`, c)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

type Archive struct {
	Paths     []string
	Exclude   []string
	KeepNewer bool
	Follow    bool
}

func Transfer(from Machine, fromDir string, a Archive, to Machine, toDir string) error {
	if len(a.Paths) == 0 {
		return nil
	}
	follow := "0"
	if a.Follow {
		follow = "1"
	}
	pack := from.Command(transferScript, append([]string{"pack", fromDir, follow}, a.Exclude...)...)
	pack.Stdin = strings.NewReader(strings.Join(a.Paths, "\x00") + "\x00")
	keep := "0"
	if a.KeepNewer {
		keep = "1"
	}
	return Pipe("tar", from, pack, to, to.Command(transferScript, "unpack", toDir, keep))
}

func Pipe(what string, from Machine, send *exec.Cmd, to Machine, receive *exec.Cmd) error {
	read, write, err := os.Pipe()
	if err != nil {
		return err
	}
	send.Stdout, receive.Stdin = write, read
	var sendErr, receiveErr bytes.Buffer
	send.Stderr, receive.Stderr = &sendErr, &receiveErr
	startErr := send.Start()
	if startErr == nil {
		startErr = receive.Start()
	}
	read.Close()
	write.Close()
	if startErr != nil {
		if send.Process != nil {
			send.Wait()
		}
		return startErr
	}
	received, sent := receive.Wait(), send.Wait()
	for _, side := range []struct {
		m   Machine
		err error
	}{{to, received}, {from, sent}} {
		if stopped(side.m, side.err) {
			return &stoppedError{host: side.m.Name(), err: side.err}
		}
	}
	var errs []error
	if received != nil {
		errs = append(errs, fmt.Errorf("receiving on %s: %w", to.Name(), &Error{What: what, Stderr: strings.TrimSpace(receiveErr.String()), Err: received}))
	}
	if sent != nil {
		errs = append(errs, fmt.Errorf("sending from %s: %w", from.Name(), &Error{What: what, Stderr: strings.TrimSpace(sendErr.String()), Err: sent}))
	}
	return errors.Join(errs...)
}

// EditFile replaces the file at path, relative to the user's home on m,
// with what edit returns given its contents, which are empty when the file
// is missing. It refuses to write when the file changed while edit ran.
func EditFile(m Machine, path string, edit func([]byte) ([]byte, error)) error {
	out, err := Run(m, editScript, path, "read")
	if err != nil {
		return err
	}
	sum, body, _ := bytes.Cut(out, []byte("\n"))
	updated, err := edit(body)
	if err != nil {
		return err
	}
	if _, err := RunInput(m, editScript, updated, path, "write", string(sum)); err != nil {
		return fmt.Errorf("writing ~/%s on %s failed: %w", path, m.Name(), err)
	}
	return nil
}

// SplitNull splits out at NUL bytes, leaving out empty items.
func SplitNull(out []byte) []string {
	var items []string
	for _, item := range strings.Split(string(out), "\x00") {
		if item != "" {
			items = append(items, item)
		}
	}
	return items
}
