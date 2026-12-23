// Package harness describes the coding agents whose sessions magi shows
// and moves, such as Claude Code and Codex, and what magi needs from each.
//
// Each agent is an [Agent]. Its package knows where the agent keeps its
// sessions, how to tell whether one is running, how to stop, copy and
// resume one, how to run a task headless, and how to run magi's tools.
package harness

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
)

// ErrNoSession is wrapped by [Agent.Find] when a machine has no session
// with the id it was given.
var ErrNoSession = errors.New("no session")

// ErrBusy is returned by [Agent.StopIfIdle] when the session is in a turn
// or waiting on the user.
var ErrBusy = errors.New("busy")

// ErrQuitThere is wrapped by [Agent.StopIfIdle] and [Agent.Stop] when
// magi would quit the program that runs the session by pressing keys in
// its terminal but can't, or pressed and it didn't quit. The user has to
// quit it there: trying again could press keys in their terminal at a
// moment they don't expect.
var ErrQuitThere = errors.New("quit it there first")

// ErrResumed is wrapped by [Agent.Retire] when the copy it would set aside
// was resumed during the move, so the move gives way to that copy.
var ErrResumed = errors.New("resumed during the move")

// HandoffMarker starts the prompt magi sends a session it just moved, so
// a harness can leave that prompt out when it counts the user's turns.
const HandoffMarker = "[magi] This session was just handed off"

// A Session is a session that is running on a machine, as its harness
// reports it.
type Session struct {
	// Harness is the Name of the harness that runs the session.
	Harness string
	ID      string
	// Name is the title the user or the agent gave the session, if any.
	Name string
	Cwd  string
	// Status is "busy" while the agent works on a turn, "waiting" while it
	// waits on the user, and "idle" while it waits for the next prompt. A
	// Codex thread outside both Codex's shared server and a Rex pane reads
	// as busy until its turn ends, since nothing says when it waits.
	Status string
	// Interrupted says the session's last turn was aborted, such as by the
	// user interrupting it, for an agent that records it, such as Codex.
	// Status is then "idle".
	Interrupted bool
	// WaitingFor says what a waiting session waits on, such as a
	// permission prompt, when the agent says so.
	WaitingFor string
	// StatusAt is when Status last changed, in Unix milliseconds.
	StatusAt int64
	// TurnAt is when the session's latest turn started, in Unix
	// milliseconds, for an agent that records it, such as Codex, or 0.
	TurnAt int64
	// StartedAt is when the agent started serving the session, in Unix
	// milliseconds.
	StartedAt int64
	// Link opens the session from another device, such as a Remote
	// Control URL, when the agent has one.
	Link string
	// HostSession is the id a desktop app gave the session, when one
	// hosts it.
	HostSession string
	// Refusal says why magi won't move the session, or is empty when it
	// may.
	Refusal string
	// PID is the process that runs the session, when magi would stop the
	// session by stopping that process. Started is that process's start
	// time, which tells it apart from a later process with the same id;
	// it's empty when the harness doesn't read it. PID is 0 otherwise,
	// such as for a Codex thread its shared daemon runs, one another Codex
	// program has open, or a Codex subagent.
	PID     int
	Started string
}

// Title is the session's name, or its folder's name when it has none.
func (s Session) Title() string {
	if s.Name != "" {
		return s.Name
	}
	return s.Cwd[strings.LastIndex(s.Cwd, "/")+1:]
}

// Found is a session found on a machine, running or not.
type Found struct {
	// Harness is the Name of the harness the session belongs to.
	Harness string
	ID      string
	// History is the file the agent keeps the conversation in.
	History string
	// Cwd is the folder the session runs in.
	Cwd string
	// Name is the title the user gave the session, for an agent that keeps
	// it apart from History, or "".
	Name string
	// Live is the running session, or nil when nothing runs it.
	Live *Session
	// Recorded is the session as its history last recorded it, for an
	// agent whose history says whether a turn ended, such as Codex.
	// Status is "busy" there when the last turn never ended.
	Recorded Session
	// Copied is how many bytes of History [Agent.CopyHistory] carried to
	// another machine, for an agent whose history it copies as one file,
	// or 0. Retire then knows the session took a turn after the copy.
	Copied int64
}

// A Delegation says how a delegated task may run.
type Delegation struct {
	// PermissionMode is how the agent handles what would need approval,
	// or "" for the harness's default.
	PermissionMode string
	// AllowedTools are permission rules for what the task may do without
	// approval.
	AllowedTools []string
	// Model is the model to run, or "" for the agent's default.
	Model string
}

var modelPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/\[\]-]*$`)

// CheckModel reports an error when d's model isn't a model name, so
// that the agent can't read it as one of its options.
func (d Delegation) CheckModel() error {
	if d.Model != "" && !modelPattern.MatchString(d.Model) {
		return fmt.Errorf("model %q isn't a model name", d.Model)
	}
	return nil
}

// LiveCaller is the first of a's sessions running on m for which isCaller
// is true. When none is, it returns an error that wraps ErrNoSession and
// names the session as which, or the error from [Agent.Live] when Live
// couldn't read every session there.
func LiveCaller(m sh.Machine, a Agent, isCaller func(Session) bool, which string) (Session, error) {
	sessions, err := a.Live(m)
	if i := slices.IndexFunc(sessions, isCaller); i >= 0 {
		return sessions[i], nil
	}
	if err != nil {
		return Session{}, err
	}
	return Session{}, fmt.Errorf("%w: %s isn't running on %s", ErrNoSession, which, m.Name())
}

// HandedOffTo is history with ".handed-off-to-" and host after it, where an
// agent sets a session's history file aside once the session moved to
// host.
func HandedOffTo(history, host string) string {
	return history + ".handed-off-to-" + host
}

// SetAside renames history on m to [HandedOffTo] host, so the agent no
// longer finds the session there. Setting it aside twice is harmless.
func SetAside(m sh.Machine, history, host string) error {
	_, err := sh.Run(m, `[ ! -e "$1" ] || mv -- "$1" "$2" || [ ! -e "$1" ]`, history, HandedOffTo(history, host))
	return err
}

// TakeBack renames history on m back from [HandedOffTo] host when history
// itself is missing, so a copy set aside on an earlier trip never replaces
// a newer one.
func TakeBack(m sh.Machine, history, host string) error {
	_, err := sh.Run(m, `[ -e "$1" ] || [ ! -e "$2" ] || mv -- "$2" "$1"`, history, HandedOffTo(history, host))
	return err
}

// An Agent is one coding agent magi supports: it shows the agent's
// sessions, moves and resumes them, delegates tasks to it, and runs its
// tools in it.
type Agent interface {
	// Name is the agent's short name, such as "claude". magi finds the
	// agent's program on a machine by it.
	Name() string
	// Product is the agent's name as people know it, such as "Claude
	// Code".
	Product() string
	// Live lists the sessions running on m. When it can read only some of
	// them, it returns those along with an error for the rest.
	Live(m sh.Machine) ([]Session, error)
	// Decode reads one session from a line the watcher printed for this
	// harness, after the harness's name.
	Decode(line []byte) (Session, error)
	// IsAgent reports whether a process started as argv0, running script
	// when argv0 is an interpreter, is the agent itself. magi doesn't
	// forward the ports the agent listens on.
	IsAgent(argv0, script string) bool
	// Find finds session id on m, running or not. It wraps ErrNoSession
	// when m has no such session.
	Find(m sh.Machine, id string) (Found, error)
	// Traits are what the agent does that magi works around.
	Traits() Traits
	// WatchScript defines the shell functions the watcher calls for the
	// agent, each named after it, such as claude_watch. They run in the
	// watcher's own shell, so every variable they set is named after the
	// agent too, such as claude_pids, apart from $live and $roots. They can
	// use the functions of [sh.ProcScript]. Every agent defines
	// NAME_watch TICK, called every tick, which adds a line for each running
	// session to $live, the agent's name and then what Decode reads, and the
	// process ids that run them to $roots, each after a space. The watcher
	// reads which Rex pane each of those processes runs in from its
	// REX_BLOCK environment variable.
	// Every agent also defines NAME_holders ID PID, called for each
	// request to take session ID back, which prints the processes that
	// still hold it, given the process id that held it when the request
	// was made. The watcher also calls these when they're defined:
	//   - NAME_places, called when the sessions change and every 15 ticks,
	//     which prints "place KEY rex BLOCK" for each session in a Rex pane
	//     that the watcher can't tell from a process in $roots, where KEY is
	//     its process id or its session id;
	//   - NAME_report, called with NAME_places, which prints a line for
	//     each session the agent says something about, such as "archived"
	//     and the session's line;
	//   - NAME_extra, called when the sessions or their places changed,
	//     which adds lines to $live.
	// $NAME_program is the agent's program on the machine, or "".
	WatchScript() string

	// Refusal says why magi won't move f, or returns "" when it may.
	Refusal(m sh.Machine, f Found) (string, error)
	// ServerVersions are the versions of the background server that runs
	// the agent's sessions on m, which can update itself apart from the
	// agent's command: the one running and the one it would restart into.
	// There are none when the agent has no such server or none runs there.
	ServerVersions(m sh.Machine) ([]string, error)
	// RunningThere reports whether anything on m runs session id,
	// including a process that is still starting it.
	RunningThere(m sh.Machine, id string) (bool, error)
	// StopIfIdle stops s unless it is in a turn or waiting on the user, in
	// which case it returns ErrBusy and leaves s running. It reports
	// whether it stopped anything: a process that already ended is left
	// alone.
	StopIfIdle(m sh.Machine, s Session) (stopped bool, err error)
	// Stop stops each of sessions that still runs as the process it was
	// listed with, whatever turn it is in. It stops at the first session
	// it can't stop and returns why.
	Stop(m sh.Machine, sessions []Session) error
	// StopAll ends the processes on m that were started to resume session
	// id, whatever turn it is in, such as a launch that hasn't shown up in
	// Live yet. It needn't end a process that Stop would quit another way.
	StopAll(m sh.Machine, id string) error
	// HistoryPath is where f's history goes on to, when f moves there from
	// from and runs in toDir. An agent that can't merge two histories
	// fails when to already has a copy of the session with turns f's
	// doesn't.
	HistoryPath(from, to sh.Machine, f Found, toDir string) (string, error)
	// CopyHistory copies f's history from one machine to another, where
	// the session will run in toDir. fromRoot and toRoot are the project's
	// root on each machine, for what the agent keeps per project. It
	// returns a folder on to that the session should be told about, or "",
	// and sets f.Copied when the agent counts what it copied.
	CopyHistory(from sh.Machine, f *Found, fromRoot string, to sh.Machine, toRoot, toDir string) (sidecar string, err error)
	// Resume is the command that resumes session id on m in dir, gives it
	// name where the agent shows one, and sends it prompt.
	Resume(m sh.Machine, id, name, dir, prompt string) []string
	// WaitStarted waits until the Resume command run on m at since serves
	// session id. It returns a link that opens the session from another
	// device, or "" when the agent has none. It gives up when m's context
	// ends.
	WaitStarted(m sh.Machine, id string, since time.Time) (link string, err error)
	// Trusted reports whether the agent on m trusts dir, so it starts
	// there without asking the user first.
	Trusted(m sh.Machine, dir string) (bool, error)
	// Trust makes the agent on m trust dir, so a session starts there
	// without asking the user first.
	Trust(m sh.Machine, dir string) error
	// CarryName gives f's copy on to the session's name, for an agent that
	// keeps names apart from the history it copies.
	CarryName(to sh.Machine, f Found) error
	// Retire sets f's copy on m aside once the session has moved to host,
	// so nothing resumes that copy again. Retiring a copy twice is
	// harmless. It fails with [ErrResumed] when the agent can tell that
	// the copy was resumed during the move.
	Retire(m sh.Machine, f Found, host string) error
	// Unretire undoes Retire(m, f, host), or a stop that set m's copy
	// aside, so the session resumes on m again. It does nothing when m
	// already has a current copy.
	Unretire(m sh.Machine, f Found, host string) error
	// RetiredAs is where Retire keeps the history of f's copy once the
	// session has moved to host.
	RetiredAs(f Found, host string) string
	// Turns counts the turns the user started in the history file.
	Turns(m sh.Machine, history string) (int, error)

	// DelegateArgs checks d, whose model the caller checked with
	// d.CheckModel, and returns the arguments that run a delegated task
	// headless with it, with systemPrompt added to the agent's
	// instructions.
	DelegateArgs(d Delegation, systemPrompt string) ([]string, error)
	// Delegate is the command that runs a delegated task headless on m
	// with args from DelegateArgs. The command reads the task from its
	// standard input and logs what the agent does to its standard output.
	// It starts a new session when session is "", and otherwise continues
	// that session. addDir is another folder the task may use, or "".
	Delegate(m sh.Machine, session, addDir string, args []string) []string
	// TaskResult reads the log a delegated task wrote: the session it ran
	// in, and the agent's final message. Each is "" when the log doesn't
	// say, such as when the agent stopped before it started a session.
	TaskResult(log []byte) (session, message string)
	// View is a jq filter that turns one event $m of the log Delegate
	// writes into the text the task's tab shows, or into empty when the
	// event shows nothing.
	View() string
	// CleanTask removes what the agent kept on m about session, which a
	// delegated task ran in runDir. The caller makes sure runDir is a
	// task's copy.
	CleanTask(m sh.Machine, runDir, session string) error

	// Install sets magi up in the agent on m, for magi at version. It
	// returns what it changed, or "" when nothing needed changing.
	Install(m sh.Machine, version string) (string, error)
	// Check says which magi the agent runs on m, such as "magi 1.4.0
	// through its plugin", or returns an error saying what isn't set up.
	Check(m sh.Machine) (string, error)
	// Uninstall removes magi from the agent on m as far as magi can, and
	// says what is left for the user to do.
	Uninstall(m sh.Machine) (string, error)
	// Caller is the session on m that made the call c, even when other
	// sessions there can't be read. It wraps ErrNoSession when the call
	// doesn't say which session made it, or that session isn't running.
	Caller(m sh.Machine, c Call) (Session, error)
	// Folder is the project folder of the session on m that made the call
	// c, for tools given no folder.
	Folder(m sh.Machine, c Call) (string, error)
	// Start is the command that opens a new interactive session named
	// name in the current folder, starting with prompt when it isn't "".
	Start(m sh.Machine, name, prompt string) []string
	// TrustNote is what to tell the user about the agent asking to trust
	// dir, a fresh copy of a project on m, when a session starts there. It
	// is "" when the agent won't ask.
	TrustNote(m sh.Machine, dir string) (string, error)
	// ForgetCopy removes what the agent keeps on m about dirs, the folders
	// of the copy of a project a session started by Start ran in, before
	// magi removes that copy or after it's gone.
	ForgetCopy(m sh.Machine, dirs ...string) error
}

// Traits are what an agent does that magi works around rather than calls.
type Traits struct {
	// AsksToTrustHooks says the agent asks the user once before it runs a
	// hook someone else installed, such as Rex's.
	AsksToTrustHooks bool
	// SessionEnv says the agent runs each session in its own terminal's
	// environment, which magi's MCP server under it then gets too. It is
	// false for an agent that runs sessions in a background server shared
	// with others: magi uses the SSH agent it finds there but never
	// forwards it to another machine, since it may not be the session's.
	SessionEnv bool
	// UntestedFailsSetup says setup fails, rather than warns, when the
	// agent's version on a machine isn't one magi was tested with or
	// doesn't say which it is.
	UntestedFailsSetup bool
	// KeepsMemory says [Agent.CopyHistory] also carries the memory the
	// agent keeps for the project.
	KeepsMemory bool
	// ShellRunsMagi says the agent's sessions can run magi from their
	// shell tool, so magi tells them to wait on a task or a session with
	// magi wait as a background command rather than checking back later.
	ShellRunsMagi bool
	// StopHook says the agent runs magi's Stop hook when a turn ends, and
	// the hook moves a session the handoff tool armed. When it's false,
	// magi waits for the end of the turn itself, and drops the move, or
	// the request to be taken back, when the turn is interrupted or
	// another one starts. An agent without the hook must then fill in
	// [Session.TurnAt] and [Session.Interrupted] from what it records,
	// and set [Found.Recorded] in Find even while nothing holds the
	// session.
	StopHook bool
	// LoginCheck is the arguments, after the agent's program, of a
	// command that fails while the agent isn't logged in, such as
	// "login status". Setup warns when it fails. It is "" for Claude Code:
	// setup checks its claude.ai login separately, since Remote Control
	// needs it.
	LoginCheck string
	// Login is the arguments, after the agent's program, of the command
	// that logs the agent in, such as "login". Where the agent isn't
	// logged in on another machine, setup runs it there in a Rex tab,
	// whose browser is the Rex app's, so the sign-in page opens on the
	// user's own computer.
	Login string
	// ResumeRule is the init.lua code that lets Rex start the agent's
	// sessions again after Rex restarts, for an agent Rex has no rule for
	// built in. Setup shows it when Rex on a machine has no rule for the
	// agent in force. It is "" for an agent whose rule Rex has built in.
	ResumeRule string
	// StartNote says where else a session [Client.Start] opens shows up
	// besides its Rex tab, such as "with Remote Control so it's also in
	// every Claude app on their account", or is "" when nowhere. Only a
	// Client sets it.
	StartNote string
}

// Call is what magi's MCP server knows about one tool call.
type Call struct {
	// Parent is the process that started the MCP server.
	Parent int
	// Meta is the call's _meta, which some agents fill in with the
	// calling session.
	Meta map[string]any
}

// DelegateVar is the environment variable magi sets for an agent it runs
// as a delegated task. magi's MCP server under that agent offers only its
// read-only tools.
const DelegateVar = "MAGI_DELEGATE"

var versionPattern = regexp.MustCompile(`[0-9]+\.[0-9]+\.[0-9]+`)

// Version is h's version on m: the first version number its program
// prints for --version. It fails when m doesn't have the agent or its
// program prints no version.
func Version(h Agent, m sh.Machine) (string, error) {
	program := m.Program(h.Name())
	if program == "" {
		return "", fmt.Errorf("%s isn't installed on %s", h.Product(), m.Name())
	}
	out, err := sh.Run(m, `"$1" --version`, program)
	if err != nil {
		return "", err
	}
	if v := versionPattern.FindString(string(out)); v != "" {
		return v, nil
	}
	return "", fmt.Errorf("%s --version on %s printed no version: %q", program, m.Name(), out)
}

// Live runs script's live command on m and decodes each line it prints
// with decode. It returns the sessions it could read, and an error naming
// each line it couldn't, calling a session noun, such as "thread".
func Live(m sh.Machine, script string, decode func([]byte) (Session, error), noun string) ([]Session, error) {
	out, err := sh.Run(m, script, "live")
	if err != nil {
		return nil, err
	}
	var sessions []Session
	var unreadable []error
	for line := range bytes.Lines(out) {
		s, err := decode(line)
		if err != nil {
			unreadable = append(unreadable, fmt.Errorf("unreadable %s %q: %w", noun, bytes.TrimSpace(line), err))
			continue
		}
		sessions = append(sessions, s)
	}
	return sessions, errors.Join(unreadable...)
}

// RunningThere runs script's running command on m, which exits with
// [sh.ExitBusy] when something there runs session id.
func RunningThere(m sh.Machine, script, id string) (bool, error) {
	_, err := sh.Run(m, script, "running", id)
	if sh.ExitCode(err) == sh.ExitBusy {
		return true, nil
	}
	return false, err
}

// Stop runs script's end command on m with the process id and start time
// of each of sessions, so it ends only processes that are still the ones
// listed.
func Stop(m sh.Machine, script string, sessions []Session) error {
	args := []string{"end"}
	for _, s := range sessions {
		args = append(args, strconv.Itoa(s.PID), s.Started)
	}
	_, err := sh.Run(m, script, args...)
	return err
}

// Turns runs script's turns command on m, which counts the prompts the
// user sent in history, leaving out magi's own handoff prompt.
func Turns(m sh.Machine, script, history string) (int, error) {
	out, err := sh.Run(m, script, "turns", history, HandoffMarker)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected turn count %q from %s", out, m.Name())
	}
	return n, nil
}
