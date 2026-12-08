package codex

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

var (
	//go:embed scripts/move.sh
	moveFunctions string
	//go:embed scripts/resume.sh
	resumeScript string
	moves        = "PATH=" + sh.ProgramPath + "\n" + sh.ProcScript + ThreadFunctions + moveFunctions + "codex_rex_missing=" + strconv.Itoa(sh.RexNotFound) + `
op=$1
shift
case $op in
stop) codex_stop "$@" ;;
end) codex_end "$@" ;;
stopall) codex_end_tuis "$1" ;;
running) codex_running "$1" ;;
held) codex_free "$1" ;;
copy-of) codex_copy_of "$1" ;;
check) codex_check "$@" ;;
prefix) codex_prefix "$@" ;;
send) codex_send "$1" ;;
receive) codex_receive "$@" ;;
retire) codex_retire "$@" ;;
unretire) codex_unretire "$@" ;;
turns) codex_turns "$@" ;;
root) codex_root "$1" ;;
server-version) codex_server_version "$1" ;;
esac`
)

const (
	exitInApp           = 11
	exitTurnStarted     = 12
	exitArchiveFailed   = 13
	exitUnarchiveFailed = 14
	exitResumed         = 15
	exitStillHeld       = 16
	exitCompressed      = 17
	exitTurnCut         = 18
	exitOtherProgram    = 19
	exitOutsideRex      = 20
	exitDidntQuit       = 21
	exitNoRex           = 22
	exitSharesProcess   = 23
	exitSeveralOpen     = 24
	exitEditing         = 25
)

func quitError(m sh.Machine, err error) error {
	switch sh.ExitCode(err) {
	case exitInApp:
		return fmt.Errorf("the ChatGPT app has the thread open on %s; quit the app to move it", m.Name())
	case exitOtherProgram:
		return fmt.Errorf("another Codex program has the thread open on %s, such as an editor or codex exec; close it there first", m.Name())
	case exitOutsideRex:
		return fmt.Errorf("the thread runs in a Codex process of its own on %s that isn't the program in front of a Rex pane, so magi can't quit it; %w", m.Name(), harness.ErrQuitThere)
	case exitEditing:
		return fmt.Errorf("the Codex process that runs the thread on %s has an editor open in its Rex pane, so magi can't quit it; %w", m.Name(), harness.ErrQuitThere)
	case exitDidntQuit:
		return fmt.Errorf("the Codex process that runs the thread on %s didn't quit when magi pressed Ctrl-C in its Rex pane, so magi won't press there again; %w", m.Name(), harness.ErrQuitThere)
	case exitNoRex:
		return fmt.Errorf("magi couldn't reach the Rex pane of the Codex process that runs the thread on %s: %w", m.Name(), err)
	case exitSeveralOpen:
		return fmt.Errorf("more than one process on %s has the thread's lock open, so magi can't tell which Codex runs it; try again in a moment", m.Name())
	case exitSharesProcess:
		return fmt.Errorf("the Codex process that runs the thread on %s also has another of your threads open, which quitting it would close; quit it there first, or try again a minute after you switched threads", m.Name())
	}
	return err
}

// ServerVersions are the versions of Codex's daemon on m, which runs
// threads opened in Codex's terminal UI and updates itself apart from the
// codex command: the one running and the one it would restart into. There
// are none when no daemon runs there. Codex can't say which version a
// stopped daemon would start as without starting it.
func (Harness) ServerVersions(m sh.Machine) ([]string, error) {
	out, err := sh.Run(m, moves, "server-version", program(m))
	out = bytes.TrimSpace(out)
	if err != nil || len(out) == 0 {
		return nil, err
	}
	var daemon struct {
		AppServerVersion    string `json:"appServerVersion"`
		ManagedCodexVersion string `json:"managedCodexVersion"`
	}
	err = json.Unmarshal(out[bytes.LastIndexByte(out, '\n')+1:], &daemon)
	running := versionPattern.FindString(daemon.AppServerVersion)
	if err != nil || running == "" {
		return nil, fmt.Errorf("codex app-server daemon version printed no version: %q", out)
	}
	versions := []string{running}
	if next := versionPattern.FindString(daemon.ManagedCodexVersion); next != "" && next != running {
		versions = append(versions, next)
	}
	return versions, nil
}

// RunningThere reports whether a process on m holds thread id, or a
// codex resume of it is still starting there.
func (Harness) RunningThere(m sh.Machine, id string) (bool, error) {
	_, err := sh.Run(m, moves, "running", id)
	if sh.ExitCode(err) == sh.ExitBusy {
		return true, nil
	}
	return false, err
}

// StopIfIdle stops s unless its last turn is still running.
//
// A thread that a codex --no-daemon runs in a Rex pane is quit the way a
// person quits Codex: magi presses Ctrl-C in that pane, at most five times
// in one Codex process over every attempt, and before each press checks
// that Codex is the program in front of the pane with no editor open.
// When it can't press there, or five presses didn't quit Codex, the error
// wraps ErrQuitThere. A turn that began just before Codex quit leaves the
// thread stopped, with an error saying the turn was interrupted. A turn
// that began just before a press that didn't quit Codex was interrupted by
// that press, and Codex keeps the thread. It reports ErrBusy while a
// subagent of that Codex is in a turn, since Codex would ask whether to
// stop it instead of quitting. It refuses a thread whose Codex has another
// of the user's threads open, a thread another Codex program has open
// (an editor's Codex extension, codex exec or the ChatGPT app), and, on
// macOS, a thread whose lock file more than one process has open, since
// lsof can't tell which of them holds the lock.
//
// A thread Codex's daemon runs is archived through the daemon, which closes
// it there. A thread whose turn began as it was archived is unarchived so
// the user's Codex resumes it; when that unarchive fails, the thread is
// closed, so it reports stopped with the error. A failed archive still
// closed the thread, so it too reports stopped with the error. Unless a
// turn began, it then ends the codex resume processes that showed the
// thread.
func (Harness) StopIfIdle(m sh.Machine, s harness.Session) (stopped bool, err error) {
	out, err := sh.Run(m, moves, "stop", program(m), s.ID)
	switch sh.ExitCode(err) {
	case sh.ExitBusy:
		return false, harness.ErrBusy
	case exitTurnCut:
		return true, fmt.Errorf("a turn started on %s just as magi quit the Codex that ran the thread, so the turn was interrupted; send it again there", m.Name())
	case exitTurnStarted:
		return false, fmt.Errorf("a turn started on %s as magi stopped the thread, and was interrupted; send it again there", m.Name())
	case exitArchiveFailed:
		return true, fmt.Errorf("archiving the thread on %s failed (%w), though Codex closed it there first", m.Name(), err)
	case exitStillHeld:
		return false, fmt.Errorf("archiving the thread on %s failed (%w), and Codex still runs it there", m.Name(), err)
	case exitUnarchiveFailed:
		return true, fmt.Errorf("a turn started on %s as magi stopped the thread, and was interrupted; unarchiving it there failed (%w)", m.Name(), err)
	}
	return string(out) == "stopped\n", quitError(m, err)
}

// Stop ends each of sessions that the process it was listed with on m
// still holds, whatever turn it is in: it quits a codex --no-daemon as
// StopIfIdle does, and otherwise archives the thread. It refuses the
// threads StopIfIdle refuses for what holds them, and a codex --no-daemon
// one of whose subagents is in a turn, since Codex would ask whether to
// stop it instead of quitting. It also ends the codex resume processes
// that show each thread, and stops at the first thread it refuses.
func (Harness) Stop(m sh.Machine, sessions []harness.Session) error {
	args := []string{"end", program(m)}
	for _, s := range sessions {
		args = append(args, s.ID, strconv.Itoa(s.PID))
	}
	_, err := sh.Run(m, moves, args...)
	if sh.ExitCode(err) == sh.ExitBusy {
		return fmt.Errorf("a subagent of the Codex process that runs the thread on %s is in a turn, which quitting that Codex would stop", m.Name())
	}
	return quitError(m, err)
}

// StopAll sends TERM to every codex resume of thread id on m that doesn't
// hold a thread itself, so it only shows the thread from Codex's daemon. A
// codex --no-daemon that runs the thread is left to Stop.
func (Harness) StopAll(m sh.Machine, id string) error {
	_, err := sh.Run(m, moves, "stopall", id)
	return err
}

// HistoryPath is the rollout's place under to's sessions folder, by the
// date in its name. It fails when to has a copy of the thread that the
// rollout on from doesn't extend byte for byte, since Codex keeps an index
// of where each turn starts in the file.
func (Harness) HistoryPath(from, to sh.Machine, f harness.Found, _ string) (string, error) {
	out, err := sh.Run(to, moves, "copy-of", f.History)
	if sh.ExitCode(err) == exitCompressed {
		return "", fmt.Errorf("the copy of the session on %s is one Codex compressed, which magi can't add to", to.Name())
	}
	if err != nil {
		return "", err
	}
	path, theirs, _ := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
	return path, extends(from, to, f, theirs)
}

func extends(from, to sh.Machine, f harness.Found, theirs string) error {
	if theirs == "" {
		return nil
	}
	fields := strings.Fields(theirs)
	if len(fields) != 2 {
		return fmt.Errorf("unexpected checksum %q from %s", theirs, to.Name())
	}
	ours, err := sh.Run(from, moves, "prefix", f.History, fields[1])
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(ours)) != theirs {
		return fmt.Errorf("the copy of the session on %s has turns this one doesn't; if they aren't needed, codex delete %s there removes that copy, and the session can move", to.Name(), f.ID)
	}
	return nil
}

// CopyHistory writes the rollout on from, up to its last complete line,
// over the file Codex on to records for the thread, or into to's sessions
// folder when it has none, and unarchives a copy that was archived there
// without telling the daemon's clients. It refuses when a process holds
// the thread on to, checked before the copy and again just before the
// file is replaced, or when the rollout doesn't extend to's copy. It sets
// f.Copied, and carries no project memory.
func (Harness) CopyHistory(from sh.Machine, f *harness.Found, _ string, to sh.Machine, _, _ string) (string, error) {
	recorded, err := recordedPath(to, f.ID)
	if err != nil {
		return "", err
	}
	out, err := sh.Run(to, moves, "check", f.ID, f.History, recorded)
	if sh.ExitCode(err) == sh.ExitBusy {
		return "", startedRunning(f.ID, to)
	}
	if err != nil {
		return "", err
	}
	target, theirs, _ := strings.Cut(strings.TrimSuffix(string(out), "\n"), "\n")
	if err := extends(from, to, *f, theirs); err != nil {
		return "", err
	}
	receive := to.Command(moves, "receive", program(to), f.ID, target)
	var received bytes.Buffer
	receive.Stdout = &received
	err = sh.Pipe("rollout", from, from.Command(moves, "send", f.History), to, receive)
	if sh.ExitCode(err) == sh.ExitBusy {
		return "", startedRunning(f.ID, to)
	}
	if err != nil {
		return "", err
	}
	f.Copied, err = strconv.ParseInt(strings.TrimSpace(received.String()), 10, 64)
	return "", err
}

func startedRunning(id string, m sh.Machine) error {
	return fmt.Errorf("session %s started running on %s", id, m.Name())
}

func recordedPath(m sh.Machine, id string) (string, error) {
	var read struct {
		Thread struct {
			Path string `json:"path"`
		} `json:"thread"`
	}
	err := withAppServer(m, func(rpc *appServer) error {
		return rpc.call("thread/read", map[string]any{"threadId": id}, &read)
	})
	if e, ok := errors.AsType[rpcError](err); ok && e.message == "thread not loaded: "+id {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("reading thread %s from Codex on %s failed: %w", id, m.Name(), err)
	}
	return read.Thread.Path, nil
}

// KeepsMemory is false: Codex keeps no memory per project.
func (Harness) KeepsMemory() bool { return false }

// Resume is the command that resumes thread id in Codex's daemon on m in
// dir and sends it prompt. Codex can't name a thread as it resumes it. It
// leaves out an SSH_AUTH_SOCK that leads to an agent Rex forwards from
// another machine, so a daemon it starts never holds that agent.
func (Harness) Resume(m sh.Machine, id, _, dir, prompt string) []string {
	return []string{"sh", "-c", resumeScript, "sh", program(m), "resume", id, "-C", dir, prompt}
}

// WaitStarted waits until a process on m holds thread id. Codex has no
// link to a thread from another device. It gives up when m's context
// ends.
func (Harness) WaitStarted(m sh.Machine, id string, _ time.Time) (string, error) {
	for {
		_, err := sh.Run(m, moves, "held", id)
		switch {
		case sh.ExitCode(err) == sh.ExitBusy:
			return "", nil
		case err != nil && m.Context().Err() == nil:
			return "", err
		}
		select {
		case <-m.Context().Done():
			return "", fmt.Errorf("the session did not start on %s in time", m.Name())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// Trusted reports whether Codex's config on m trusts dir or the project
// Codex keys it by: the main checkout of dir's git repository, with
// symlinks resolved.
func (Harness) Trusted(m sh.Machine, dir string) (bool, error) {
	root, err := trustRoot(m, dir)
	if err != nil {
		return false, err
	}
	var read struct {
		Config struct {
			Projects map[string]struct {
				TrustLevel string `json:"trust_level"`
			} `json:"projects"`
		} `json:"config"`
	}
	err = withAppServer(m, func(rpc *appServer) error {
		return rpc.call("config/read", map[string]any{"includeLayers": false}, &read)
	})
	if err != nil {
		return false, fmt.Errorf("reading Codex's config on %s failed: %w", m.Name(), err)
	}
	project, ok := read.Config.Projects[dir]
	if !ok {
		project = read.Config.Projects[root]
	}
	return project.TrustLevel == "trusted", nil
}

func trustRoot(m sh.Machine, dir string) (string, error) {
	out, err := sh.Run(m, moves, "root", dir)
	return strings.TrimSuffix(string(out), "\n"), err
}

// CarryName names f's thread on to as it is named where f was found,
// through an app server of its own, so Codex's daemon there and the apps
// it serves show the new name only once they list the thread again.
func (Harness) CarryName(to sh.Machine, f harness.Found) error {
	if strings.TrimSpace(f.Name) == "" {
		return nil
	}
	err := withAppServer(to, func(rpc *appServer) error {
		return rpc.call("thread/name/set", map[string]any{"threadId": f.ID, "name": f.Name}, nil)
	})
	if err != nil {
		return fmt.Errorf("naming thread %s on %s failed: %w", f.ID, to.Name(), err)
	}
	return nil
}

// CarryTrust trusts toDir's project in Codex's config on to when Codex on
// from trusts fromDir.
func (h Harness) CarryTrust(from, to sh.Machine, fromDir, toDir string) error {
	trustedHere, err := h.Trusted(from, fromDir)
	if err != nil || !trustedHere {
		return err
	}
	if trustedThere, err := h.Trusted(to, toDir); err != nil || trustedThere {
		return err
	}
	root, err := trustRoot(to, toDir)
	if err == nil {
		err = writeConfig(to, configEdit{KeyPath: projectKey(root) + ".trust_level", Value: "trusted", MergeStrategy: "upsert"})
	}
	if err != nil {
		return fmt.Errorf("marking %s trusted there failed, so Codex may ask you to trust it first: %w", toDir, err)
	}
	return nil
}

// Retire archives f's thread on m unless it is archived already or m
// never had it. When f.Copied is set, m is where the session moved from,
// and a thread that a process holds again or whose rollout grew past what
// was copied was resumed during the move: Retire refuses with
// [harness.ErrResumed], leaving it to the user.
func (Harness) Retire(m sh.Machine, f harness.Found, _ string) error {
	_, err := sh.Run(m, moves, "retire", program(m), f.ID, f.History, strconv.FormatInt(f.Copied, 10))
	if sh.ExitCode(err) == exitResumed {
		return fmt.Errorf("the session on %s was %w, so magi left it as it is", m.Name(), harness.ErrResumed)
	}
	return err
}

// Unretire unarchives f's thread through Codex's daemon on m when m has
// only an archived copy, so a Codex still showing the thread resumes it.
func (Harness) Unretire(m sh.Machine, f harness.Found, _ string) error {
	_, err := sh.Run(m, moves, "unretire", program(m), f.ID, f.History)
	return err
}

// RetiredAs is where Codex keeps f's rollout once it is archived, or ""
// when f.History isn't in a Codex sessions folder.
func (Harness) RetiredAs(f harness.Found, _ string) string {
	home := strings.LastIndex(f.History, "/sessions/")
	if home < 0 {
		return ""
	}
	return f.History[:home] + "/archived_sessions/" + path.Base(f.History)
}

// Turns counts the user's messages in the rollout named like history on
// m, in its sessions or archived_sessions folder, leaving out magi's own
// handoff prompt. A missing rollout has none.
func (Harness) Turns(m sh.Machine, history string) (int, error) {
	out, err := sh.Run(m, moves, "turns", history, harness.HandoffMarker)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected turn count %q from %s", out, m.Name())
	}
	return n, nil
}

var (
	_ harness.Mover     = H
	_ harness.Delegator = H
)
