# Tutorial

This takes about five minutes. You start with Claude Code on one machine
and end with a session that moves to a second machine and back. The
examples call them your Mac and `homelab`. You never type a magi command.

You need two machines that run macOS or Linux, with the tools the
[README](../README.md#install) lists, and `ssh homelab` from your Mac has
to log in without a password prompt. Your Mac needs Rex, the app and its
`rex` command. Setup installs Rex on a Linux `homelab`. On a Mac
`homelab` you install it first.

## 1. Install and set up

Run these in a terminal on your Mac, then start Claude Code.

```sh
claude plugin marketplace add felitrejos/magi --sparse .claude-plugin plugin
claude plugin install magi@magi
```

Then say "set up magi with my homelab". Your agent tells you what it
will install and waits for your yes. Setup installs or updates Rex on a
Linux `homelab` and adds it to your Rex hosts, installs the plugin
there, and runs `rex skill setup --agent claude` on both machines, so a
Claude session in Rex comes back after Rex restarts. It starts a
background watcher on your Mac, installs the menu bar app there, and
checks both machines. When no check fails, the result ends with a line
that starts "No check failed". If Claude Code isn't logged in to
claude.ai on `homelab`, setup opens a "claude login" tab there instead.
Finish the sign-in in that tab, then say "set up magi with my homelab"
again.

If a check fails, your agent says what to fix.
[Troubleshooting](troubleshooting.md) covers each message.

## 2. Hand a session off

Open Claude Code in a project on your Mac, leave an edit uncommitted, and
say "hand this off to my homelab".

Your agent stops anything it has running in the background, because
nothing that is running moves. It shows you what goes across and may ask
first.

The move starts when your agent's turn ends. The result gives each step's
time and the session's Remote Control link. Open the link to continue in
the Claude app, or use the session's tab in Rex. magi shows that tab in
your Rex app when Remote Control is on in Rex's Settings, under General.
The copy on your Mac refuses new messages.

## 3. Hand it back

In the session on `homelab`, say "hand this back to my Mac". Your Mac
doesn't need to accept SSH. Its watcher sees the request and pulls the
session over its own connection when the turn ends. Your uncommitted edit
is back in the checkout you left.

## 4. Move another session

Ask "does anything need me?" and your agent lists the sessions on all
your machines. Then say "move the billing session to the homelab" or
"bring the billing session here". Your agent says which session goes
where and waits for your yes. A session in the middle of a turn, or
waiting on you, isn't moved. A session you quit moves too, by its full
id. On a Mac, the menu bar app in step 6 moves a session too, without
your agent.

## 5. Approve a project's setup

A project can say what to run after it arrives. Put a `.magi.toml` in its
root.

```toml
setup = "pnpm install"
services = ["pnpm dev"]
ports = [3000]
```

Say "let this project's setup run". Your agent shows a dialog with the
exact commands and ports, which it can't answer for you. Any edit to
the file needs a new yes.

After that, each move runs `setup` and each service in a Rex split of
the session's tab: the first below it, the next ones to its right.

After a handoff, the machine you left forwards every port a program in
the session's tab listens on, other than the agent's own, as Rex sees
them, so `localhost:3000` there reaches the session's server until the
session comes back. That needs no `.magi.toml`. Rex usually reports a
new port within seconds, and can take a few minutes in a tab that has
been idle a while. List `ports` only for a server Rex can't see in the
tab, such as one in a container. Rex sees a program's ports on Linux
only, so for a session moved to a Mac, only the `ports` in `.magi.toml`
are forwarded. A port that something on the machine you left already
listens on isn't forwarded, and `status` says so.

## 6. Use the menu bar app

Setup put magi's app in `/Applications` and opened it. It needs macOS 26
or later. The first time, a window checks that your machines answer and
offers to open magi at login. You can skip both steps. The app's icon in
the menu bar gets a badge when a session is waiting on you.

- **Click the icon.** The panel lists the sessions on all your machines,
  the waiting ones first. Click a session to open it where it runs. A
  session in Rex opens in Rex, on this Mac or another machine. A Codex
  thread on this Mac opens in the ChatGPT app, when that app is
  installed, if the app has it open or magi doesn't know its terminal.
  With more than one machine, a row's grey line starts with its
  machine's icon. Machines of the same kind, such as two servers, get
  their own colour, up to four, which their tiles at the bottom of the
  panel show too. When your machines run more than one agent, the
  agent's mark follows. A
  notification names the agent too, unless the notification already
  shows that agent's app.
  The first time, macOS asks whether magi may control Rex, or Ghostty or
  Terminal for a session in one of their windows. Allow it, then click
  again if nothing came to the front.
- **Click a machine's tile** at the bottom for its CPU, memory,
  temperature and disk. Click it again to go back.
- **Click a card** for its list: the busiest processes for CPU and
  memory, the volumes for disk, the interfaces for network, and on
  Linux the sensors for temperature. A process that belongs to a session
  shows the session's title, and a click opens it. The header reads
  machine › card: click the machine's name or press Escape to step back
  one level.
- **Move a session.** Drag its row onto another machine's tile. Or
  right-click the row and choose Move to, or press ⌘M on the highlighted
  row. The row becomes a card that lists what goes: the branch, its
  commits and changed files, new files and secret files by name, and the
  conversation. Click Move, or Cancel to leave the session where it is.
  Return and Escape do the same when the card is highlighted: the
  pointer is on it, or you reached it with the arrow keys. A busy
  session waits for its turn to end, then moves. Cancel is offered
  while magi checks, on the list, and while the move waits. Once the
  card says it's moving, it goes on. The row then reappears under its
  new machine. A tile that can't take the session is dimmed, and
  [Troubleshooting](troubleshooting.md) lists the reasons.
- **Notifications.** The first time a session starts waiting, macOS asks
  whether magi may send notifications. After that you get one per wait,
  and a click on it opens the session.
- **Settings.** Right-click the icon and choose Settings. General has
  Open at Login, which is off until you turn it on. Its Machines
  section lists your Rex hosts, each as Reachable or Unreachable with
  its Rex version, and says how to set magi up on one that isn't.

The app updates by itself when the plugin does.

## 7. Set limits and leave files behind

Setup wrote `~/.config/magi/config.toml` on the machine that sends the
work. Each machine is a table there, such as `[hosts.homelab]`, and
already has the lines setup wrote. The name must be the label of one of
your Rex hosts, in any letter case. There is no `ssh` key: magi takes
the SSH destination from the Rex host. Add the limits below them. `exclude`
goes at the top, before the first table.

```toml
exclude = ["node_modules", ".venv"]

[hosts.homelab]
max_agents = 2
min_free_memory = "4G"
quiet_hours = "22:00-07:00"
```

- **`max_agents`.** magi won't start a delegate or a new session there
  while that many agents already work there. Every agent's sessions in a
  turn count, and so do magi's delegates and sessions. A Codex thread
  counts while it waits on you too, since Codex records it as working,
  and so does each subagent thread Codex starts. Shell commands sent
  with "run the tests on my homelab" don't.
- **`min_free_memory`.** magi starts no new work there when less memory
  than that is free. Units are K, M, G and T, like `"512M"`.
- **`quiet_hours`.** magi starts no new work there in that window, by
  the clock of the machine sending the work. It may cross midnight.
- **`forward_ssh_agent`.** Set it to `true` under a machine, or ask
  your agent to turn it on there, and the tasks and moved sessions magi
  starts on that machine get this machine's SSH agent, so `git` and
  `ssh` there can use your keys without copying them. It needs Rex
  preview.27 (API revision 31) or newer on both machines, and keys in your agent:
  on a Mac, add one with `ssh-add --apple-use-keychain ~/.ssh/<key>`.
  While it's on, anyone using that account there can use your agent,
  as with `ssh -A`. A task keeps it until you collect or cancel it,
  and a moved session until it comes back. If Rex restarts here, the
  next task or move into that project on that machine starts it again.
- **`exclude`.** File and folder names, without slashes, that stay
  behind when magi copies a project to another machine. A name matches
  at any depth. In a git repo this applies to untracked files. In a
  plain folder it applies to everything by that name. Without
  `exclude`, magi leaves behind `node_modules`, `.venv`, `dist`, `build`
  and `target`. Setting it replaces that list.

A limit you leave out doesn't apply. magi also holds off a machine that
is 90% busy, with no setting. When a limit stops new work, your agent
says the machine has no room and why, so you can pick another machine or
run it here. Moving a session isn't limited.

If the file has a mistake, magi names the key and what it expected.

"Run the tests on my homelab" sends work there and brings the result
back.
