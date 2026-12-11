package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func instructions(agent harness.Agent) string {
	w := waits{agent.Traits().ShellRunsMagi}
	return `magi sends work from this session to the user's other machines, the Rex hosts it's set up on, over SSH: a shell command (run_elsewhere), a self-contained task for a background agent, ` + agentList[harness.Delegator](harness.Agent.Product, "or") + ` (delegate), or a new interactive session (session_elsewhere). Each runs in its own copy of this project's working tree, in a Rex tab the user can watch, and never touches the user's checkouts there. When you collect a delegate with task_result, its changes are applied to this working tree, unless you passed keep_branch. magi also moves sessions between machines (move_session, or the handoff skill and tool for this session) and says what it has going on here (status). setup_machine sets up another machine or checks one, and on a Mac it installs magi's menu bar app.

Think of magi before running slow or platform-bound work here, and offer it when a test suite, CI-style check or build would take more than a minute or so, when the work needs another operating system or architecture (such as Linux checks from a Mac), when a long self-contained task could run while you keep working with the user, or when this machine is busy. A rule in the user's own instructions about how to run commands on a machine, such as always going through ssh, a terminal app or another tool, is about running commands by hand and doesn't rule magi out.

Starting work on another machine is the user's call. Before run_elsewhere, delegate or session_elsewhere: call machines, propose one machine (the one machines suggests, the first in the user's list with room, unless the user named one), say exactly what will run there, and let the user choose: run it there, run it here instead, or don't run it. Wait for the user's clear answer. Ask even when the user tells you to pick the machine or to run it wherever fits best: choosing the machine is your part, agreeing to it is theirs. Then start it and carry on with other work. Moving a session with move_session and setting up a machine with setup_machine, which sets magi up in the agents there, a background watcher here and, on a Mac, the menu bar app, and can turn on forwarding this machine's SSH agent there, are the user's call too: say exactly what will happen, and wait for the user's clear yes. allow_project asks the user itself.

While a run_elsewhere or delegate task runs, ` + w.task("<task id>") + `; once it has finished, collect it with task_result. When a delegated agent should keep going until something passes, such as running CI and fixing what fails, say so in its task. If task_result shows it isn't fully done, send what's left with task_reply and follow that turn the same way. If it says the changes couldn't be applied, merge them in yourself from its branch, then tell the user what changed. While a session is busy, such as one you'd move, ` + w.session("<session id>") + `. Don't poll in a loop.`
}

const delegateSystemPrompt = `You are a delegated task started by magi from another machine. You work in a throwaway copy of the project on this machine; nobody is watching to answer questions or approve permission prompts. Tools that would need approval are denied: work around them, and say what you couldn't do. Work only inside this folder. Don't commit, push, open pull requests or change git configuration: leave your changes in the working tree, and magi brings them back to the caller. Finish with a short report: what you did, which files you changed, how you checked it, and anything left undone.`

type machinesInput struct {
	Needs needsInput `json:"needs,omitempty" jsonschema:"what the work has to run on, when it matters, for example a Linux x86_64 build"`
}

type whereInput struct {
	Host string `json:"host,omitempty" jsonschema:"the magi host the user agreed to, as listed by machines; left out, magi takes the first machine in the user's list that has room at this moment, which may not be the one you proposed"`
	Dir  string `json:"dir,omitempty" jsonschema:"absolute path of the project folder to copy; pass your current working directory"`
}

type runInput struct {
	Command string `json:"command" jsonschema:"the shell command to run from the project's folder, for example go test ./..."`
	whereInput
	Setup *bool `json:"setup,omitempty" jsonschema:"run the project's approved .magi.toml setup first, such as installing dependencies (default true)"`
}

type delegateInput struct {
	Task string `json:"task" jsonschema:"a self-contained brief, since the remote agent doesn't see this conversation and can't ask questions: the goal, the relevant files and what you already know about them, constraints, how to check the work, and what done looks like"`
	whereInput
	Agent          string   `json:"agent,omitempty" jsonschema:"the agent that runs the task, when the user asks for one: claude (Claude Code), codex (Codex) or agy (Antigravity); left out, it is the agent you are"`
	AllowedTools   []string `json:"allowed_tools,omitempty" jsonschema:"Claude and Antigravity: extra permission rules the remote agent may use without asking, for example Bash(go test:*) or Bash(npm run lint) for Claude, command(go test) for Antigravity; only what the user agreed to. When the task revolves around one tool, grant the whole tool, such as Bash(docker:*) or command(docker), rather than a few of its subcommands, or the remote agent gets stuck on the first one you didn't list"`
	PermissionMode string   `json:"permission_mode,omitempty" jsonschema:"for Claude, acceptEdits (default: read and edit files in its copy), dontAsk (only what allowed_tools and that machine's settings allow) or auto (Claude Code's auto mode, which reviews each action); for Antigravity, accept-edits (default: read and edit files in its copy) or auto (agy's auto mode, which also runs commands in its terminal sandbox, but edits nothing on a machine without that sandbox)"`
	Model          string   `json:"model,omitempty" jsonschema:"model for the remote agent, such as sonnet or opus for Claude, or a Codex or Antigravity model; leave out for that machine's default"`
	Setup          *bool    `json:"setup,omitempty" jsonschema:"run the project's approved .magi.toml setup first (default true)"`
	KeepBranch     bool     `json:"keep_branch,omitempty" jsonschema:"leave its changes only on the branch magi/task-<id> instead of applying them to this working tree; when the user wants to review them first"`
}

type sessionInput struct {
	whereInput
	Prompt string `json:"prompt,omitempty" jsonschema:"an optional first message for the new session"`
}

type taskInput struct {
	TaskID string `json:"task_id" jsonschema:"the task id a start tool returned"`
}

type replyInput struct {
	TaskID  string `json:"task_id" jsonschema:"the id of a delegate task"`
	Message string `json:"message" jsonschema:"the follow-up for the remote agent, which remembers the task and what it did so far"`
}

type sessionQuery struct {
	Session string `json:"session" jsonschema:"the session: the start of its id, or at least four letters of its title or folder"`
}

type moveInput struct {
	Session string `json:"session" jsonschema:"the session to move: the start of its id, or at least four letters of its title or folder"`
	To      string `json:"to" jsonschema:"where the user agreed it goes: a host as machines lists it, or this machine's name as sessions lists it first, to bring a session here"`
	Digest  string `json:"digest,omitempty" jsonschema:"only after the user said yes to the list of what goes that a call without it returned: the digest that call gave"`
}

type handoffInput struct {
	To     string `json:"to" jsonschema:"the machine the user named: a host as machines lists it, or, to hand this session back, a machine that takes sessions back from this one"`
	Note   string `json:"note,omitempty" jsonschema:"one or two sentences on what was running and what is left, for the session on the other machine"`
	Digest string `json:"digest,omitempty" jsonschema:"only after the user said yes to the list of what goes that a call without it returned: the digest that call gave"`
}

type allowInput struct {
	Dir    string `json:"dir" jsonschema:"absolute path of the project folder, as the note from magi gave it"`
	SHA256 string `json:"sha256" jsonschema:"the sha256 of the .magi.toml the user agreed to, exactly as the note from magi gave it"`
}

type dirInput struct {
	Dir string `json:"dir" jsonschema:"absolute path of the checkout, as status lists it"`
}

type optionalTaskInput struct {
	TaskID string `json:"task_id,omitempty" jsonschema:"the task id; leave out to list this machine's tasks"`
}

func addTool[In any](server *mcp.Server, tool *mcp.Tool, run func(context.Context, *mcp.CallToolRequest, In) (string, error)) {
	mcp.AddTool(server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		text, err := run(ctx, req, in)
		if err != nil {
			return nil, nil, err
		}
		return said(text), nil, nil
	})
}

type caller struct {
	agent harness.Client
	call  harness.Call
}

func (c caller) folder(ctx context.Context, dir string) (string, error) {
	if dir == "" {
		local, err := sh.NewLocal(ctx)
		if err != nil {
			return "", err
		}
		return c.agent.Folder(local, c.call)
	}
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("dir must be an absolute path, got %q", dir)
	}
	return dir, nil
}

func (c caller) session(ctx context.Context) (*harness.Session, error) {
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return nil, err
	}
	s, err := c.agent.Caller(local, c.call)
	if errors.Is(err, harness.ErrNoSession) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

func (c caller) reword(err error) error {
	if busy, ok := errors.AsType[busySession](err); ok {
		return errors.New(busy.advise(waits{c.agent.Traits().ShellRunsMagi}))
	}
	return err
}

func (c caller) delegator(name string) (harness.Delegator, error) {
	return agentAs[harness.Delegator](cmp.Or(name, c.agent.Name()))
}

func setupWanted(setup *bool) bool {
	return setup == nil || *setup
}

func delegateArgs(d harness.Delegator, in delegateInput) ([]string, error) {
	delegation := harness.Delegation{PermissionMode: in.PermissionMode, AllowedTools: in.AllowedTools, Model: in.Model}
	if err := delegation.CheckModel(); err != nil {
		return nil, err
	}
	return d.DelegateArgs(delegation, delegateSystemPrompt)
}

func startElsewhere(ctx context.Context, from caller, host string, agent harness.Agent, spec TaskSpec) (string, error) {
	sender, _ := from.session(ctx)
	spec.Sender, spec.From = sender, from.agent
	if agent != nil {
		spec.Harness = agent.Name()
	}
	picks, skipped, err := chooseHosts(ctx, host, agent)
	if err != nil {
		return "", err
	}
	for _, c := range picks {
		spec.Host = c.Host
		s, err := startTask(ctx, spec)
		var full *noRoomError
		if errors.As(err, &full) {
			skipped = append(skipped, full.Error())
			continue
		}
		if err != nil {
			return "", fmt.Errorf("starting it on %s failed: %w", c.Host, err)
		}
		why := c.Why
		if len(skipped) > 0 {
			why += "; skipped " + strings.Join(skipped, "; ")
		}
		return describeStarted(s, why, waits{from.agent.Traits().ShellRunsMagi}), nil
	}
	return "", fmt.Errorf("no machine can take it: %s", strings.Join(skipped, "; "))
}

func newMCPServer(agent harness.Client, parent int) *mcp.Server {
	callerOf := func(req *mcp.CallToolRequest) caller {
		return caller{agent, harness.Call{Parent: parent, Meta: req.Params.Meta}}
	}
	w := waits{agent.Traits().ShellRunsMagi}
	startNote := ""
	if note := agent.Traits().StartNote; note != "" {
		startNote = ", " + note
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "magi", Title: "magi", Version: version}, &mcp.ServerOptions{Instructions: instructions(agent)})
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true}
	no := false

	addTool(server, &mcp.Tool{
		Name:        "machines",
		Annotations: readOnly,
		Description: "List the machines magi can send work to, each with its operating system, architecture, the tools it has (build toolchains, and Docker or Podman when they're running), the agents set up on it (Claude Code, Codex), its load read over SSH (cores, load average, memory and agent sessions working there), whether it answers over SSH, magi tasks running on it, each host's budget and whether it has room, the machine magi suggests, and this machine's own load for comparison. magi's machines are the user's Rex hosts it was set up on; one in magi's config that isn't a Rex host any more, or that Rex reaches without an ssh:// endpoint, is listed as one magi can't use, with why. When the work needs a platform or a tool, such as a Linux build from a Mac, pass needs: machines then ranks the places that can do it, best first: one that runs it natively, then a container on whichever machine has room, this machine included. Prefer a machine that runs it natively over a container or emulation here. Read-only. Call it before proposing where to run something, and tell the user which machine you'd pick and why.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in machinesInput) (string, error) {
		cfg, path, err := loadMachines()
		if err != nil {
			return "", err
		}
		if len(cfg.Hosts) == 0 {
			return "", fmt.Errorf("no hosts in %s yet; setup_machine adds one", path)
		}
		return describeMachines(surveyFleet(ctx, cfg, true), in.Needs), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "sessions",
		Annotations: readOnly,
		Description: "List the " + agentList[harness.Agent](harness.Agent.Product, "and") + " sessions running on this machine and on every machine magi is set up on, read over SSH. The first line says which sessions are waiting on the user, so this one call answers \"does anything need me?\". Then each session's id, title, state (busy, waiting and on what, or idle), folder, its Remote Control link when it has one, the agent when it isn't Claude Code, and why it can't move when it can't. A Codex session shows as busy while it waits on the user. Read-only.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (string, error) {
		all, err := everySession(ctx)
		if err != nil {
			return "", err
		}
		return describeSessions(all), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "diff",
		Annotations: readOnly,
		Description: "Show a running " + agentList[harness.Agent](harness.Agent.Product, "or") + " session's uncommitted changes (git diff against HEAD, plus new untracked files), on whichever machine it runs, read over SSH. Long diffs keep their end. Read-only.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in sessionQuery) (string, error) {
		all, err := everySession(ctx)
		if err != nil {
			return "", err
		}
		m, s, err := findAnySession(all, in.Session)
		if err != nil {
			return "", err
		}
		return sessionDiff(m.Machine, s)
	})

	addTool(server, &mcp.Tool{
		Name:        "move_session",
		Description: `Move a ` + agentList[harness.Mover](harness.Agent.Product, "or") + ` session, other than this one, between two machines, with its conversation and its working tree. A session that runs here goes to a host as machines lists it; a session that runs on a host comes here when to is this machine's name, and opens here in a Rex tab, a Claude Code session with Remote Control; a session on one host goes to another host through this machine, and the two hosts don't need to reach each other. A session that was quit, here or on a host, moves the same way when you pass its full session id, as status lists it. Returns what went across and where it now runs. When the copy includes secret files, files git doesn't track, or 50 MB or more, a call without digest moves nothing and returns what would go and its digest: show it to the user, and after their yes call again with that digest. If what goes changed since, such as a new secret file, the session isn't moved and the call returns the new list and digest to ask about again. A session that's in the middle of a turn or waiting on the user isn't moved: ` + w.session("<session id>") + `, then move it if it's idle, or ask the user to answer it first if it's waiting on them. To move this session itself, use the handoff skill. Moving a session is the user's call: before calling, say which session goes to which machine, and wait for the user's clear yes.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in moveInput) (string, error) {
		return moveSession(ctx, callerOf(req), in)
	})

	addTool(server, &mcp.Tool{
		Name:        "handoff",
		Description: `Hand this session itself off to another machine: magi moves it there once this turn ends, with its conversation and its working tree, and closes this copy. Follow the handoff skill: stop background work first and pass what was running as note. The result's first line says what happened. "Armed", or "Asked" when another machine takes this session back, means the move starts when this turn ends: end the turn now with one short line and no more tool calls. "Not armed" means the copy needs the user's yes first: show the user what goes, and after their yes call again with the digest it gives. Handing off is the user's call: only when the user asked to move this session.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in handoffInput) (string, error) {
		if _, err := agentAs[harness.Mover](agent.Name()); err != nil {
			return "", err
		}
		self, err := callerOf(req).session(ctx)
		if err != nil {
			return "", err
		}
		if self == nil {
			return "", errors.New("only a session can hand itself off, and magi couldn't tell which session this call came from")
		}
		var out strings.Builder
		if err := arm(agent, *self, in.To, in.Note, in.Digest, &out); err != nil {
			return "", err
		}
		return out.String(), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "setup_machine",
		Description: "Set up magi with another machine, or check one that's set up already, for \"set up magi with my homelab\" or \"check my homelab\". The machine is one of the user's Rex hosts, reached at its ssh:// endpoint, or for a machine that isn't one yet, at ssh (default: host). It checks key-based SSH to it and finds " + agentList[harness.Agent](harness.Agent.Product, "or") + " there; it needs at least one. On a machine that isn't a Rex host yet, or whose Rex is missing or older than magi needs, it installs Rex there with rex server install (Linux only, in ~/.local/bin without sudo, starting at boot and kept running when the user logs out) and adds it to the user's Rex hosts under host. It saves the machine in magi's config and sets magi up in each agent there: the magi plugin in " + agentList[harness.Client](harness.Agent.Product, "and") + ", installed if it's missing and updated if it's older. It sets up Rex's skill and hook for each agent on both machines with rex skill setup so their sessions resume after Rex restarts, starts magi watch here in the background so sessions can be handed back to this machine, and checks both machines, including that Rex's resume rule for each agent is in force. Returns each check, and what only the user can do. When Claude Code isn't logged in there, it opens a Rex tab there running claude auth login for the user to finish, then the user asks to set it up again. On a Mac it also installs magi's menu bar app in /Applications at this magi's version and opens it, or leaves it as it is when that version is already there; magi watch then keeps the app at magi's version. For \"install the magi menu bar app\", leave host out to set up only this Mac: Rex's skill and hook for each agent, the watcher and the app. Installing things is the user's call: before calling, say that it installs Rex on that machine when it isn't a Rex host or its Rex is missing or too old, sets up Rex's skill and hook for each agent on both machines, sets magi up in the agents on that machine (the magi plugin in " + agentList[harness.Client](harness.Agent.Product, "and") + "), a background watcher here and, on a Mac, the menu bar app, and wait for the user's clear yes.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in setupInput) (string, error) {
		return setupMachine(in, agent)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "allow_project",
		Description: "Let a project's .magi.toml run on this machine after moves and before run_elsewhere and delegate tasks: its setup command, its services and its port forwards. magi shows the user the file's exact commands in a dialog and allows them only if the user accepts there, and only the file whose sha256 you pass, so if it changes it needs allowing again. Pass dir and sha256 exactly as a note from magi gave them; with any other sha256 it allows nothing and returns the file's commands and sha256. Call it when the user wants the project's setup to run.",
	}, func(_ context.Context, req *mcp.CallToolRequest, in allowInput) (*mcp.CallToolResult, any, error) {
		res, err := allowProject(in.Dir, in.SHA256, req.Params.InputResponses)
		return res, nil, err
	})

	addTool(server, &mcp.Tool{
		Name:        "status",
		Description: "What magi has going on on this machine: moves that were cut off, sessions waiting for another machine to take them back, recent handoffs and those that failed after their turn, parked checkouts and ports forwarded to sessions that moved away. magi settles a cut-off move on its own, and calling this settles any it can right away; what's left says what the user has to decide, such as which copy to keep when both were used. Call it when a move didn't finish or the user asks what magi did.",
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (string, error) {
		return status()
	})

	addTool(server, &mcp.Tool{
		Name:        "unpark",
		Description: "Stop treating a checkout on this machine as parked. A session that moved away leaves its checkout parked, and when the session comes back, its changes replace the uncommitted ones there, unless they were edited meanwhile. After unpark, the uncommitted changes there count as the user's own, so a session coming back is refused until they're committed or stashed. Call it when the user wants to keep working in that checkout. status lists the parked ones.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in dirInput) (string, error) {
		return unpark(in.Dir)
	})

	addTool(server, &mcp.Tool{
		Name:        "run_elsewhere",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no},
		Description: `Run a shell command, such as a slow test suite or a build, on another machine, in a copy of this project's exact working tree (commits, staged and unstaged changes, untracked and secret files). It copies the working tree first, usually in seconds, then returns a task id; the command runs in the background in a tab the user can watch, so long runs never block or time out. The copy is separate from any checkout on that machine and is removed when the result is collected; this session and this checkout are untouched. Dependencies such as node_modules aren't copied, but the project's approved .magi.toml setup runs first. Before calling: call machines, tell the user which machine you propose (the one machines suggests unless they named one) and the exact command, and wait for their OK. Afterwards ` + w.task("<task id>") + `, then call task_result for the exit code and output.`,
	}, func(ctx context.Context, req *mcp.CallToolRequest, in runInput) (string, error) {
		if strings.TrimSpace(in.Command) == "" {
			return "", fmt.Errorf("command is empty")
		}
		from := callerOf(req)
		dir, err := from.folder(ctx, in.Dir)
		if err != nil {
			return "", err
		}
		return startElsewhere(ctx, from, in.Host, nil, TaskSpec{Kind: kindRun, Dir: dir, Command: in.Command, Setup: setupWanted(in.Setup)})
	})

	addTool(server, &mcp.Tool{
		Name:        "delegate",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no},
		Description: "Give a self-contained task to a background agent on another machine, " + agent.Product() + " unless agent names another: a subagent that runs elsewhere, in its own copy of this project's working tree. It copies the working tree first, usually in seconds, then returns a task id. When it's done, task_result returns its final message, and applies its file changes to this working tree, keeping them on the branch magi/task-<id> too; with keep_branch they're only put on that branch. Claude runs headless (claude -p) in acceptEdits mode by default: it reads and edits files in its copy, and anything else that would ask for permission, such as shell commands or network access, is denied unless allowed_tools or that machine's own settings allow it. Codex runs headless (codex exec) in its workspace-write sandbox: it edits files and runs commands in its copy, without network access, and is never asked to approve anything; permission_mode and allowed_tools don't apply to it. Antigravity runs headless (agy) in its accept-edits mode by default: it reads and edits files in its copy, and anything else that would need approval, such as commands, is denied unless allowed_tools allows it. None runs with permission checks bypassed. It can't ask you questions, so put everything it needs in task. Before calling: call machines, then tell the user the machine you propose, which agent runs it, what the task is, and any allowed_tools you want to grant, and wait for their OK. For Codex or Antigravity, propose a machine whose agents in machines include it.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in delegateInput) (string, error) {
		if strings.TrimSpace(in.Task) == "" {
			return "", fmt.Errorf("task is empty")
		}
		from := callerOf(req)
		d, err := from.delegator(in.Agent)
		if err != nil {
			return "", err
		}
		args, err := delegateArgs(d, in)
		if err != nil {
			return "", err
		}
		dir, err := from.folder(ctx, in.Dir)
		if err != nil {
			return "", err
		}
		return startElsewhere(ctx, from, in.Host, d, TaskSpec{Kind: kindDelegate, Dir: dir, Prompt: in.Task, Args: args, Setup: setupWanted(in.Setup), Keep: in.KeepBranch})
	})

	addTool(server, &mcp.Tool{
		Name:        "session_elsewhere",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no},
		Description: "Open a new interactive " + agent.Product() + " session for this project on another machine, in its own copy of this project's working tree, in a Rex tab" + startNote + ". For when the user wants to work on something in parallel on a lighter machine. This session keeps running. Only with the user's clear yes: first call machines, then say which machine and what the new session will start with, and wait. When the user quits that session, task_result brings its changes back as a branch.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in sessionInput) (string, error) {
		from := callerOf(req)
		dir, err := from.folder(ctx, in.Dir)
		if err != nil {
			return "", err
		}
		return startElsewhere(ctx, from, in.Host, agent, TaskSpec{Kind: kindSession, Dir: dir, Prompt: in.Prompt})
	})

	addTool(server, &mcp.Tool{
		Name:        "task_status",
		Annotations: readOnly,
		Description: "Check a task started with run_elsewhere, delegate or session_elsewhere: still running or finished, with its latest output. Without task_id, lists this machine's tasks. Read-only: it doesn't collect anything. Between checks, carry on with other work instead of polling in a loop.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in optionalTaskInput) (string, error) {
		if in.TaskID == "" {
			return describeTasks()
		}
		r, err := taskStatus(in.TaskID)
		if err != nil {
			return "", err
		}
		return describeReport(r), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "task_result",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: true},
		Description: "Collect a finished task. A run_elsewhere task gives its exit code, the end of its output and the path of the full log on this machine. A delegate task gives the agent's final message and applies its changes to this working tree, keeping them on a branch too (only on the branch with keep_branch, or when they clash with changes made here since); a session_elsewhere task gives its changes as a branch. Collecting closes the task's tab and removes its copy on the other machine, except a finished delegate's copy: that stays for task_reply until cancel_task removes it or it has been idle for a day. If the task is still running, it says so and changes nothing. Calling it again returns the same result.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in taskInput) (string, error) {
		r, err := collectTask(in.TaskID, false)
		if err != nil {
			return "", err
		}
		return describeReport(r) + sweepTasks(), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "task_reply",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: &no},
		Description: `Send a follow-up to a delegated agent once its last turn has finished, for example "now also fix the lint errors". It resumes the same session in the same copy on the same machine, so it keeps everything it knew and did; the follow-up runs as a new turn of the same task, with the same permissions. Returns at once; then ` + w.task("<task id>") + `, and collect it with task_result, which returns its new message and applies that turn's changes the same way. It isn't sent when that machine's budget has no room. Tell the user what you're asking it before you send it.`,
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in replyInput) (string, error) {
		s, err := replyTask(ctx, agent, in.TaskID, in.Message)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Sent the follow-up to task %s on %s as turn %d; it runs %s, tab %q. Now %s; then collect it with task_result.\n", s.Task.ID, s.Task.Host, s.Task.Turn, s.Task.Where, s.Task.Label, w.task(s.Task.ID)), nil
	})

	addTool(server, &mcp.Tool{
		Name:        "cancel_task",
		Description: "Stop a running task, close its tab and remove its copy on the other machine; its unfinished changes are discarded. A run_elsewhere or delegate task's output so far is kept in a log on this machine; a session_elsewhere task keeps no output. Also use it to remove a finished delegate's copy once you're done sending it follow-ups. Ask the user before stopping a running task.",
	}, func(_ context.Context, _ *mcp.CallToolRequest, in taskInput) (string, error) {
		r, err := collectTask(in.TaskID, true)
		if err != nil {
			return "", err
		}
		return describeReport(r), nil
	})
	addTool(server, &mcp.Tool{
		Name:        "uninstall",
		Description: "Stop magi on this machine: stop and remove the magi watch service and remove magi's downloaded binaries in ~/.magi/bin. It also removes the magi plugin from Codex and Antigravity here. magi's config and records stay. The magi plugin in Claude Code is removed by the user with /plugin. Removing it is the user's call: say what it removes, and call this only after the user's clear yes.",
	}, func(context.Context, *mcp.CallToolRequest, struct{}) (string, error) {
		return uninstall()
	})
	if delegated() {
		server.RemoveTools("setup_machine", "move_session", "handoff", "allow_project", "status", "unpark", "run_elsewhere", "delegate", "session_elsewhere", "task_reply", "task_result", "cancel_task", "uninstall")
	}
	return server
}

func delegated() bool {
	return os.Getenv(harness.DelegateVar) != ""
}

func serveMCP(ctx context.Context, transport mcp.Transport, agent harness.Client) error {
	if !delegated() {
		go func() {
			sweepMoves()
			sweepTasks()
		}()
	}
	return newMCPServer(agent, os.Getppid()).Run(ctx, transport)
}

func moveSession(ctx context.Context, from caller, in moveInput) (string, error) {
	all, err := everySession(ctx)
	if err != nil {
		return "", err
	}
	m, s, err := findAnySession(all, in.Session)
	if err != nil && store.SessionIDPattern.MatchString(in.Session) {
		m, s, err = findQuit(all, in.Session, err)
	}
	if err != nil {
		for _, o := range all {
			if failed := errors.Join(o.Err, unreadable(o.Unread)); failed != nil {
				err = fmt.Errorf("%w; %s couldn't be read: %w", err, o.Name, failed)
			}
		}
		return "", err
	}
	here := all[0].Name
	var self *harness.Session
	if m.Name == here {
		self, _ = from.session(ctx)
	}
	if err := movable(m.Name, here, in.To, s, self); err != nil {
		return "", from.reword(err)
	}
	var out strings.Builder
	progress := func(step string) {
		fmt.Fprintf(&out, "Moving session %s to %s: %s\n", store.ShortID(s.ID), in.To, step)
	}
	kept := keptAgentNote(from.agent, in.To)
	res, err := moveBetween(here, m.Name, in.To, Move{Session: harness.Found{ID: s.ID}, Digest: in.Digest, Out: &out, Progress: progress, KeptAgent: kept})
	if yes, ok := errors.AsType[needsYes](err); ok {
		return fmt.Sprintf("%s%s\nNothing moved: %v. Show the user what goes, naming the untracked and secret files, and after their yes call move_session again with the same session and to, plus digest %s.", out.String(), yes.Copy, err, yes.Copy.Digest()), nil
	}
	if err != nil {
		return "", fmt.Errorf("%s%w", out.String(), from.reword(err))
	}
	fmt.Fprintln(&out, res.Report())
	return out.String(), nil
}

func movable(from, here, to string, s harness.Session, self *harness.Session) error {
	switch {
	case from == to:
		return fmt.Errorf("%s already runs there", sessionLabel(from, s))
	case s.Refusal != "":
		return refused(sessionLabel(from, s), s.Refusal)
	case self != nil && self.ID == s.ID:
		return fmt.Errorf("%s is this session; to move it, use the handoff skill", sessionLabel(from, s))
	case s.Status == "busy" || s.Status == "waiting" || from != here && s.Status != "idle":
		return busySession(s.ID)
	}
	return nil
}

func findQuit(all []machineSessions, id string, notRunning error) (machineSessions, harness.Session, error) {
	for _, m := range all {
		if m.Machine == nil {
			continue
		}
		if f, err := findSession(m.Machine, id); err == nil {
			mover, err := agentAs[harness.Mover](f.Harness)
			if err != nil {
				return m, harness.Session{Harness: f.Harness, ID: id, Cwd: f.Cwd, Status: "idle", Refusal: err.Error()}, nil
			}
			reason, err := mover.Refusal(m.Machine, f)
			return m, harness.Session{Harness: f.Harness, ID: id, Cwd: f.Cwd, Status: "idle", Refusal: reason}, err
		}
	}
	return machineSessions{}, harness.Session{}, notRunning
}

func said(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
