# Security

magi is one program, `magi`, that runs on your own machines. Its plugin
for your coding agent runs it, and you ask your agent for what you need.
It reaches your other machines through your own `ssh` and through `rex`,
the command of Rex, which must be installed on every machine. Its other
connections are HTTPS downloads from GitHub: the release binary, the
tested versions list and, on a Mac, the menu bar app. It opens no
network listener itself. The ports it forwards for a moved session are
opened by Rex's `forward`, and listen on `127.0.0.1`.

## What runs where

- **The machine you start from** runs `magi` from the plugin's three hooks,
  its MCP tools and its handoff skill, and as the `magi watch` background
  service once you set a machine up.
- **The other machine** runs short shell scripts magi sends over SSH, and
  the session or task in a Rex tab. Setup installs the plugin there.
- **Claude** runs two magi commands itself, `magi wait` and
  `magi tasks wait`. Everything else is a tool call.
- **Codex** runs `~/.magi/bin/magi mcp --harness codex` as an MCP server
  and only makes tool calls. Its sandboxed shell can't write magi's
  state or reach other machines, so it doesn't run magi. magi adds no
  hooks to Codex. When a Codex session hands itself off, magi's MCP
  server starts `magi handoff` in the background, which waits for that
  turn to end and then moves the session, as the Stop hook does for
  Claude Code.
- **Antigravity** runs the plugin's launcher with `mcp --harness agy` as
  an MCP server and only makes tool calls. magi adds no hooks to agy.
  When an Antigravity session hands itself off, magi's MCP server starts
  `magi handoff` in the background, as it does for Codex.

## The launcher's download

The plugin holds no binary. Its launcher, `plugin/bin/magi`, is a short
shell script every hook and tool goes through.

- It runs `~/.magi/bin/magi-<version>` for the plugin's version. If that
  is missing, it downloads `magi_<os>_<arch>.tar.gz` and `checksums.txt`
  from the GitHub release `v<version>` of `felitrejos/magi` over HTTPS.
- It installs nothing unless the archive's SHA-256 matches its line in
  `checksums.txt`.
- The checksum comes from the same release as the archive. It catches a
  damaged download, not a bad release. Releases aren't signed, so you
  trust GitHub's TLS and whoever can write releases to that repository.
- `MAGI_VERSION` and `MAGI_RELEASE_URL` in the environment change which
  version runs and where it and the menu bar app download from, `file://`
  included.
- Codex runs the same launcher from its copy of the plugin, in
  `$CODEX_HOME/plugins/cache/magi/magi/<version>/bin/magi`, and agy
  from its copy in `~/.gemini/config/plugins/magi`, so each plugin runs
  its own version. The launcher points `~/.magi/bin/magi`
  at each version it downloads, which is what magi's scripts on that
  machine run. Setup never passes `MAGI_RELEASE_URL` to another
  machine.

Release builds come from GitHub Actions, with actions pinned to commit
hashes, when a `v*` tag is pushed. A release publishes only after the
test suite passes on macOS, Ubuntu and Alpine.

## Setting up another machine

`setup_machine` runs after your agent says what it installs and you say
yes.

- It checks that `ssh` logs in. It never accepts a host key for you.
- It saves the machine and the project folders it found in
  `~/.config/magi/config.toml` here.
- On a Linux machine that isn't one of your Rex hosts yet, or whose Rex
  is older than API revision 31, it runs
  `rex server install ssh://HOST --label LABEL --yes` from here. That
  installs Rex for your user in `~/.local/bin` there, with no `sudo`,
  keeps its server running after you log out, and adds the machine to
  your Rex hosts. On a Mac you install Rex yourself.
- On the other machine it adds the marketplace `felitrejos/magi`,
  checking out only its `.claude-plugin` and `plugin` folders, installs
  or updates the plugin with the `claude plugin` commands, and runs the
  launcher once.
- Where Codex is installed on the other machine, it adds the same
  marketplace, checking out only its `.claude-plugin` and `plugin`
  folders, and installs or upgrades the plugin there with the
  `codex plugin` commands, as "magi inside Codex" below describes, and
  runs the plugin's launcher once.
- Where Antigravity's `agy` is installed on the other machine, it
  installs the plugin there with `agy plugin install` from
  `https://github.com/felitrejos/magi/tree/v<version>/plugin`, the
  plugin folder at the release tag of the magi that runs setup, which
  replaces an older copy, or at `main` from a dev build when the plugin
  isn't there yet. When you turned
  the plugin off, it turns it on with `agy plugin enable magi`. agy asks
  nothing before it installs, as "magi inside Antigravity" below
  describes, and setup runs the plugin's launcher once.
- On both machines it runs `rex skill setup --agent claude` and
  `rex skill setup --agent codex` for each agent there, which changes
  that agent's skills and hooks, so its sessions in Rex come back after
  Rex restarts. Codex asks before it first runs Rex's hook, and again if
  Rex changes it; magi never trusts it for you.
- It installs nothing else and uses no `sudo`.
- Here it installs the watcher service described below and, on a Mac,
  the menu bar app.
- It reads the tool versions and the claude.ai login on both machines,
  and the Codex login with `codex login status` where Codex is
  installed, the agy login with `agy login --status` where agy is
  installed, and asks Rex which programs it would start again after a
  restart, with `rex config check`.
- It runs the magi plugin there to read its version, with the
  `MAGI_VERSION` that Claude Code's user settings there set, if any.
  Only that value is read from the settings file, on that machine.
  When an agent on the other machine isn't logged in, it opens a Rex
  tab there running that agent's login (`claude auth login --claudeai`,
  `codex login` or `agy login`) for you to finish, and records that tab
  in `~/.magi/logins/` here until the login passes. Rex opens the
  sign-in page in your browser here and forwards its local callback.
  magi never reads the tab, so it never sees or stores your login.

`uninstall` removes the watcher service here and `~/.magi/bin`, removes
magi's plugin and its marketplace from Codex here with
`codex plugin remove` and `codex plugin marketplace remove`, removes
the plugin from agy here with `agy plugin uninstall magi`, and stops
every forwarded port. When Codex can't remove them, such as when its
config doesn't parse, uninstall does the rest and says so. It keeps
your config, the rest of `~/.magi` and the menu bar app.

## SSH

magi's scripts, copies, git and the watcher's stream travel over `ssh`.
The destination comes from the `ssh://` endpoint of the machine's Rex
host, and a `:port` there is passed to `ssh` as `-p`. A Rex host with no
`ssh://` endpoint can't be used. Every connection has
`BatchMode=yes`, so it never asks for a password. magi sets no host key
options, so your SSH config and `known_hosts` decide which hosts are
trusted, and an unknown host fails to connect. Git objects travel as a
pack, from `git pack-objects` on the machine they leave into
`git index-pack` on the one they reach, and files as a `tar` stream.
A move between two other machines passes through this Mac: both are
piped from one machine's `ssh` into the other's without being written
to disk here.

magi never forwards your SSH agent unless you set `forward_ssh_agent`
for a machine. Then, while a task or moved session magi started there
runs, a tab "ssh agent · <group>" in a `magi` Rex session here runs
`rex -S <label> forward ssh-agent -s <session> --agent $SSH_AUTH_SOCK`
for that machine's Rex session. Every terminal in that Rex session,
not only magi's, then reaches your agent, and anyone who can act as
that account there can use your keys, though not read them, as with
`ssh -A`. The tab closes when the last of those tasks is collected or
cancelled and the last of those sessions comes back, is handed back
or ends there. A moved session gets the agent only while magi follows
its ports there, since that is what notices it ended. A task waits up
to 10 seconds for the forward to connect before it starts. If Rex
restarts here, the forward stops until the next task or move into
that project's Rex session there starts it again; magi doesn't
restart it on its own. `uninstall` stops every agent forward.
magi under Codex never forwards the agent, for work it sends or
sessions it moves, even with `forward_ssh_agent` on, since it may hold
an agent that isn't the session's, as "magi inside Codex" below
explains.
A shell profile there that sets `SSH_AUTH_SOCK` itself bypasses the
forward. Rex holds one agent forward per Rex session there, and the
newest wins, so two machines forwarding their agents into the same
project group replace each other's.

## magi inside Codex

- **Codex's plugin.** It declares one MCP server, `magi`: `sh -c`
  running the plugin's own launcher with `mcp --harness codex`, a
  900-second tool timeout and the names of the variables Codex passes
  to it, never their values. It sets `hooks` to nothing, so Codex
  doesn't run the Claude Code plugin's hooks, which sit in the same
  folder. Its handoff skill is instructions Codex reads, and runs
  nothing. Setup installs or updates the plugin and never turns it on
  or off.
- **Codex's config.** magi writes there only the trust answers below,
  through a `codex app-server --listen stdio://` it starts itself with
  `-c analytics.enabled=false`, never through Codex's shared daemon, so
  Codex checks each write. That app server runs for about a second. It
  says it is `magi`, which only that process sees, and Codex's own
  startup there can reach OpenAI's servers the way any Codex start
  does. Codex has no lock across its processes for that file, so a
  change Codex makes at the same instant can be lost.
- **Whose environment.** Codex starts magi with only its basic
  variables plus the ones the plugin lists: `SSH_AUTH_SOCK`,
  `XDG_RUNTIME_DIR`, `MAGI_DELEGATE`, `MAGI_VERSION`, `CODEX_HOME`,
  `XDG_CONFIG_HOME`, `REX_RUNTIME_DIR`, `XDG_STATE_HOME` and `XDG_DATA_HOME`. It takes them
  from the process that hosts the thread: for a thread in Codex's
  terminal UI that is Codex's shared daemon, which got them from the
  terminal that started it, maybe days ago; for `codex --no-daemon` it
  is that Codex in its own terminal; for a delegated task it is
  `codex exec`. magi's own `ssh` uses that agent, which may not be the
  one your current terminal has, and magi never forwards it.
- **Which session called.** magi takes the calling thread from the
  `threadId` Codex puts in each tool call, and uses it only to name the
  tab of work that thread sends and to know which session is the
  caller's own.
- **Approvals.** magi runs outside Codex's sandbox, with your rights,
  your network and your SSH. Codex runs `machines`, `sessions`, `diff`
  and `task_status` without asking, since magi marks them read-only, and
  by default asks before every other magi tool. With approval set to
  never, Codex refuses those other tools inside a sandbox, and runs
  every magi tool without asking when it has full access to your disk.
  A delegated Codex gets only the four
  read-only tools, and they still reach your other machines over SSH
  although its own commands have no network.
- **Trusting a task's copy.** A session `session_elsewhere` starts in
  Codex asks you to trust its copy of the project, and Codex saves your
  answer in its config, keyed by the copy's folder. magi removes the
  entries for that copy's folders, under their path as given and with
  symlinks resolved, when it collects the task, and no others.

## magi inside Antigravity

- **agy's plugin.** It declares one MCP server, `magi`: `sh` running the
  plugin's own launcher with `mcp --harness agy`, with a 900-second
  tool timeout. agy keeps its copy in `~/.gemini/config/plugins/magi`,
  which the Antigravity desktop app loads too. It has no hooks: agy
  reads plugin hooks only from a `hooks.json` at the plugin's root, so
  it doesn't run the Claude Code plugin's `hooks/hooks.json`. Its
  handoff skill is instructions agy reads, and runs nothing.
- **Whose environment.** agy starts magi with its whole environment:
  for a conversation in the CLI, that of the terminal agy started in;
  for one in the desktop app, the app's, shared by every conversation
  there. magi's own `ssh` uses the SSH agent it finds there, and magi
  never forwards it.
- **Which session called.** magi takes the calling conversation from the
  `antigravity.google/root_conversation_id` agy puts in each tool call,
  the conversation you see even when one of its subagents calls, and
  uses it only to name the tab of work that conversation sends and to
  know which session is the caller's own.
- **Approvals.** agy asks before each magi tool unless your permission
  rules there allow it. A delegated Antigravity gets only magi's
  `machines`, `sessions`, `diff` and `task_status`, and agy denies even
  those unless `allowed_tools` allows them, since nobody is there to
  approve them.
- **Trusting a task's copy.** A session `session_elsewhere` starts in
  agy asks you to trust its copy of the project, and agy saves your
  answer in `trustedWorkspaces` in `~/.gemini/antigravity-cli/settings.json`,
  keyed by the copy's folder. magi doesn't remove it, so the answer
  stays after the copy is gone.

## What a move copies

- The branch, commits, staged and unstaged changes, the transcript with
  anything pasted into the chat, and for Claude Code its project memory.
- Files git doesn't track and doesn't ignore, unless their name is in
  `exclude`. Without an `exclude` of your own the names are
  `node_modules`, `.venv`, `dist`, `build` and `target`.
- Of the files git ignores, only those matching your `secrets` patterns,
  which are `.env` and `.env.*` unless you set others. magi doesn't print
  their contents. Logins, SSH keys and credential stores never move. A
  move between two other machines copies only those matching a pattern
  both machines list.
- A folder that isn't a git repository, whole, without the names in
  `exclude`. Between two other machines, the list you say yes to names
  every file either machine's `secrets` patterns match.

Nothing that is running moves. The receiving machine refuses the move if
its checkout has work or commits of its own. A move that fails stops the
new copy and leaves the session running where it was. If you trust the
project's folder in Claude Code where the session leaves, magi marks its
copy as trusted in `~/.claude.json` where it arrives. The Stop hook runs
the handoff, with a limit of 200 seconds. The prompt hook refuses new
input in the copy a session left, and contacts nothing.

A Codex thread moves as its rollout, the file Codex keeps the thread in,
and its name. Codex keeps no project memory. Where the thread leaves,
magi archives it with `codex archive`, through your running Codex there
when one runs, and ends every `codex resume` of that thread there. A
thread that runs in a Codex process of its own, such as a `codex
--no-daemon`, in a Rex pane is quit once its turn is over, or mid-turn
when recovery ends a copy that has to stop. magi reads that process's
`REX_BLOCK`. It checks with `/proc` or `lsof` that no program Codex
started, such as an editor, reads from that terminal, and that the
pane's foreground process group, from `rex block call process`, is
Codex's, read from `/proc` on Linux or `ps` on macOS. Only then does it
press Ctrl-C there with `rex block send-key`. It checks again before
each press and presses at most five times in one Codex process: if that
Codex doesn't quit, magi doesn't press there again. It counts the
presses in `~/.magi/codex-quit/<pid>`, next to that process's start
time, and removes the file the next time it quits a Codex there after
that process is gone. Once a turn is over, it stops if a new turn
starts, though a turn that starts just before a press is interrupted by
it; mid-turn, its first press interrupts the turn. It sends nothing
else. When another program is in front, the Codex has no Rex pane or its
pane is gone, it didn't quit, or it also has another of your threads
open, magi asks you to quit it yourself. It doesn't press while one of
that Codex's subagents is in a turn. A side conversation Codex keeps
only in memory is out of its sight: if one is on screen mid-turn, the
first press interrupts it. Where it arrives, magi writes the rollout
over Codex's copy only when that copy is the start of the one that
moves, byte for byte. If Codex had archived its copy there, magi
unarchives it with `codex unarchive` in a server of its own, so Codex
windows there aren't told. It names the thread through a short-lived
`codex app-server` of its own. If you trust the project's folder in
Codex where the thread leaves, magi writes a `trust_level = "trusted"`
entry for its copy in Codex's `config.toml` where it arrives. A moved
Codex thread never gets this machine's SSH agent, since Codex runs it in
a background server shared with other threads.

An Antigravity conversation moves as its database,
`~/.gemini/antigravity-cli/conversations/<id>.db`, with the write-ahead
log agy left beside it, if any, and its folder under `brain`. agy keeps
no project memory. Where it leaves, once the turn is over, magi sends
TERM to the agy that has it open, after checking that agy records it as
idle and that the process is still the one it listed, and renames the
database with `.handed-off-to-<machine>` after it, so agy neither lists
nor resumes that copy. Where it arrives, magi removes the write-ahead log
and shared-memory files an earlier copy left there, then resumes it with
`agy --conversation`. If the move fails after that, magi sends TERM to
each `agy --conversation <id>` there and puts the copy where it left back
as it was.
If agy trusts the folder the conversation leaves, magi adds the copy's
folder to `trustedWorkspaces` in agy's `settings.json` where it arrives,
leaving the rest of the file as it was.

## When your agent asks you first

Before a move copies anything, magi lists what goes. That is the branch
and its changed files, untracked and secret files by name, the size, what
`exclude` leaves out, and whether the project's `.magi.toml` would run.
The menu bar app's card leaves out that last one. `.magi.toml` runs
nothing until you approve it, on any move.
When the list holds a secret file, an untracked file, or 50 MB or more,
the `handoff` tool arms nothing and `move_session` moves nothing. They
return the list and its fingerprint, and the agent calls again with
your yes.

- The fingerprint is a SHA-256 over the target machine, the session id,
  the branch, the sorted secret file names, the sorted untracked file
  names, and whether the copy is 50 MB or more. It doesn't cover the
  names of changed files, the files `exclude` leaves out, the Git LFS
  count, the file count, the exact size, or whether `.magi.toml` would
  run.
- The yes carries the fingerprint: the `digest` input of `move_session`
  or of the `handoff` tool, which the handoff skill calls.
- magi works out the list again and moves only when the fingerprint
  matches. Otherwise nothing moves, and it returns the new list and its
  fingerprint.

The rule lives in magi, so the agent can't skip the first answer. The yes
itself still passes through the agent, and magi can't check that you gave
it, as with every tool the agent calls for you. What magi checks is that
the yes is for the list it returned, as far as the fingerprint covers
it. In the menu bar app the yes is your click, and magi can't check
that one either:
[Moving from the menu bar app](#moving-from-the-menu-bar-app) says why.

## A move that was cut off

- Every move writes a journal, `~/.magi/moves/<session-id>.json`, before
  it changes anything and removes it as its last step.
- magi settles a leftover journal on its own, when a Claude Code session
  starts, once a minute from the watcher, on that session's next move and
  when you ask what magi did.
- The live copy is the one that took new prompts since the move started.
  If both did, it is the one still running. If neither did, it is the
  copy the session was leaving, unless the move had reached its last step.
- Recovery stops the other copy's Claude process, closes the Rex window
  the move opened, and renames that copy's transcript so its turns are
  kept. For a Codex thread it archives the other copy, and unarchives
  the live one if the move had archived it. It ends the Rex session too
  when magi created it and that window is its last. It never deletes a
  folder or a transcript.
- If both copies took new prompts and both or neither is running, magi
  stops nothing and leaves the choice to you.
- If the other machine doesn't answer, magi changes nothing there and
  tries again on each check.

## The watcher

`magi watch` lets a laptop that takes no incoming SSH take sessions back.
It also does the moves the menu bar app asks for, re-opens a port
forward as soon as Rex says its tab closed (waiting out the rest of 30
seconds when it re-opened one more recently than that), or within 30
seconds of Rex coming back after a restart (it follows
`rex events --all --json` for that), and ends an idle session you
archived or deleted in the Claude app.
`setup_machine` installs it as a launchd agent on macOS or a systemd user
unit on Linux. It runs as you, never as root, and starts at login.

- It keeps one outgoing SSH connection to each machine in your config
  that is one of your Rex hosts, and runs a small loop there. The loop refreshes
  `~/.magi/watchers/<laptop name>`, which holds the laptop's `secrets` and
  `exclude` lists, and reports hand-back requests.
- A request is the file `~/.magi/wanted/<session-id>.json` that the
  `handoff` tool writes on the far machine. It can only make the laptop
  pull a session from the machine the request is on.
- Every 2 seconds the loop reads Claude Code's own record of each live
  session in `~/.claude/sessions`, on the laptop too. When that changes,
  and every 30 seconds, it works out where each session runs: it lists
  every process's number and parent, and reads `REX_BLOCK` from the
  environment of each session's process, for the Rex block of a session
  in Rex. It runs no `rex` command for this. On macOS it also
  lists every process's tty, follows the
  parent chain of each session with `ps`, and runs `plutil` on the
  `Info.plist` of the app bundle at the top of that chain to read its
  bundle id. When a session is waiting, it runs `claude agents --json`
  once to learn on what.
- For an interactive session that is idle and has no Remote Control
  link (`bridgeSessionId` is null), the loop reads the last 256 KiB of
  its transcript. When the last conversational entry is Claude Code's
  "Remote Control disconnected ... from another device or app (code
  4090)" message, you archived or deleted the session in the Claude
  app, and magi ends it. It closes the Rex window it opened for it. A
  session in your own Rex pane is stopped, and the pane returns to its
  shell. A session you typed into afterwards stays, and a busy one is
  ended once it is idle. The transcript's text stays on that machine.
- If you use Codex CLI, every 30 seconds the loop lists the lock files
  in `thread-writer-locks` under `$CODEX_HOME` (`~/.codex` by default)
  and which of them a process holds. On Linux it reads the `lock:` lines
  in `/proc/<pid>/fdinfo` of every process of yours and matches them to
  those files by inode with `stat`; it doesn't see Codex run as another
  user. On macOS it runs `lsof` on those files. It reads each holder's
  command line to tell Codex's shared background server, an editor,
  `codex exec` and a terminal UI of its own apart, and for a
  holder inside an app bundle, it runs `plutil` on that app's
  `Info.plist` to read its bundle id. It finds each held
  thread's rollout under `$CODEX_HOME/sessions` with `find`. Every 2
  seconds it runs `ls -ln` on those rollouts and on
  `session_index.jsonl`. When a rollout grew it reads what was added,
  or the first time its last 256 KiB (the whole file when that holds no
  turn or no folder), for the lines that start or end a turn and give
  its folder. From those it keeps the folder, whether a turn is
  running, when that last changed, when the latest turn started and
  whether it was aborted, and it reads the thread's name from
  `session_index.jsonl`. For a thread magi moved there, it reads the
  Rex block from `~/.magi/tabs/<thread id>.block`, which magi wrote
  when it opened the tab. For a thread that runs in a terminal UI of its
  own, such as `codex --no-daemon`, it reads that process's
  `REX_BLOCK` from the environment the process started with, from
  `/proc/<pid>/environ` on Linux and `ps -E` on macOS, and keeps nothing
  else from it. It locates that process as it does a Claude session's,
  and counts its CPU and memory. While a thread waits to be taken back by
  another machine, it checks every 2 seconds whether a process still
  holds that thread. The rollout's text stays on that machine.
- If you use Antigravity, its CLI `agy` or its desktop app, every 30
  seconds and whenever a file is added to or removed from a `presence`
  folder (which it checks with `ls` every 2 seconds), the loop lists the
  lock files in `~/.gemini/antigravity-cli/presence` and
  `~/.gemini/antigravity/presence` and which of them a process holds,
  the same way as Codex's. For each conversation `agy` holds open, it
  reads the folder from the process (`/proc/<pid>/cwd` on Linux, `lsof`
  on macOS). From `conversation_summaries.db` it reads, read-only, each
  open conversation's run status, last change time and title, which
  Antigravity makes from your first prompt, and for a conversation the
  desktop app has open, the folders the app records for it. From
  `conversations/<id>.db` it reads whether one of the conversation's
  steps waits for your approval. It reads them with `sqlite3`, or else
  Python's `sqlite3` module, and only again when `stat` shows a different
  size or modification time for one of those databases or its write-ahead
  log. On a machine with neither, the conversations show without a state.
  Apart from the title, it reads no messages or code from them.
- About every 30 seconds it reads load, memory, memory pressure, swap,
  the boot time, the disk your home folder is on, the battery's charge
  and whether the machine runs on it, and every process's number,
  parent, CPU time and memory. It also samples CPU use, the network
  interface of the default route and its byte counters, and the
  temperature. On macOS that's `sysctl`, `pmset -g batt`, `iostat`,
  `notifyutil -g com.apple.system.thermalpressurelevel`,
  `route -n get default` and `netstat -ibn`; on Linux, files in `/proc`
  (`/proc/stat`, `/proc/net/route` and `/proc/net/dev` among them),
  `/sys/class/power_supply`, and the temperature sensors below.
- On the same tick it reads what the monitor's lists show.
  - Every process's name. On macOS that's `ps`'s `ucomm`. For the
    processes it lists, 16 at most, it also runs `ps -o comm` for the
    program's path, and checks that the file exists when the name was
    cut short. On Linux it's the name in `/proc/<pid>/stat`. A name
    never includes arguments or a command line.
  - Memory's parts, from `vm_stat` and `sysctl hw.memsize` on macOS and
    `/proc/meminfo` on Linux.
  - The real volumes, from `mount` on macOS or `/proc/mounts` on Linux,
    and `df` for their sizes. On macOS it runs `diskutil info /` once,
    when the loop starts, for the startup volume's name.
  - Every network interface's byte counters, from the same `netstat -ibn`
    or `/proc/net/dev`.
  - On Linux, every temperature sensor in `/sys/class/hwmon`, except
    the `drivetemp` disks, so a disk can spin down: its chip's name, its
    label, its reading and its critical value. The CPU's temperature
    comes from these. It also reads each zone's type in
    `/sys/class/thermal`, and when none of the sensors is the CPU's, the
    temperature of the zone it picks.
- On the laptop, the watcher runs `rex hosts check --json` every
  minute, and one `rex do` script that asks each host that answers for
  its version. It writes the result to `~/.magi/machines.json`: each Rex
  host's label, whether it is reachable, its Rex version, and whether
  magi is set up on it.
- When a loop starts, it lists every process with its command line once,
  to stop older copies of itself that lost their connection.
- The watcher writes what it hears to `~/.magi/live/<machine>.json` on the
  laptop, readable only by you. That is whether the machine answers, or
  why the watcher couldn't reach it and when it last tried, its
  SSH destination (`ssh`, taken from the Rex host's endpoint), the
  agents magi knows it has (`agents`), load,
  memory, memory pressure, swap, disk, boot time,
  battery, the last hour of CPU,
  temperature, thermal level and network traffic, and each session's id,
  agent (`harness` and `product`), title, folder, state, why magi won't
  move it (`refusal`), what it waits on,
  CPU and its last hour, memory, whether magi could measure those
  (`measured`),
  Remote Control link, Claude desktop session id (`hostSession`), Rex
  session and block ids (`rex`), and on macOS the bundle id of the app
  it runs in (`app`) and its terminal device (`tty`). For the monitor's
  lists it also holds the 8 processes that use the most CPU and the 8
  that use the most memory, each with its process number, name, CPU or
  memory, and the session it belongs to, if any; memory's parts; and up to
  8 each of volumes, with name, mount point, used and total size,
  network interfaces, with name and rates, and sensors, with name,
  temperature and critical value. The file holds no conversation text beyond what a
  session waits on, no file contents, and no process arguments or
  command lines.
- Its log holds machine names, short session ids, the steps of each
  move, folder paths, and the Remote Control link and ports of a
  session the watcher took back. It holds errors in full. An error can
  quote output from magi's scripts or git, so it can name a branch, a
  changed, untracked or ignored file, a secret file such as `.env`
  included, or a transcript path. When a project's `.magi.toml` isn't
  allowed yet, the log quotes its setup and service commands. It holds
  no other file contents and no conversation text. In the lines about
  taking a session back, line breaks inside an error or report are
  replaced, so each of those entries stays on one line. Other lines
  print errors as they are. Taking a session back logs its steps and
  its report, not the list of what it copied. Lines about moves from
  the menu bar app start with `app:`. They hold each step, and then
  the move's report on one line: the short session id, the target, the
  time each step took, where the session runs, its Remote Control
  link, the folder if it is new, forwarded ports and notes. A move
  that fails logs its full error on one line. The log also says when a
  request is refused, with the reason, when a request was taken before
  and removed, when a request can't be taken and stays for the next
  try, when the requests folder
  can't be read, once per new reason, and when `moves.json` can't be
  written. For app moves it never holds the list of what goes, secret
  file names, replies or prompts, except where an error quotes them.
  When it can't read a stats line it logs
  the whole line, which can hold process names, volume names and mount
  points, interface names and sensor names. It logs when it ends a
  session you archived, as `<machine>: ended session <id>: it was
  archived in the Claude app and idle`, or that ending it failed, with
  the error. It also logs when checking the Rex hosts fails and when
  restoring forwarded ports fails.

## The menu bar app

`setup_machine` on a Mac installs the app, and the watcher keeps it at
magi's version when magi updates.

- It downloads `magi.app.zip` and `checksums.txt` from the same release
  as the binary, and installs nothing unless the zip's SHA-256 matches.
- The app is signed with magi's own certificate, the same for every
  release, so macOS keeps its permissions across updates. Its private
  key is in this repository's `release` environment on GitHub, which
  only `v*` tags can use, for the release workflow, and in the owner's
  copy on their Mac. The app isn't notarized:
  magi downloads it with `curl`, which marks nothing as quarantined, so
  Gatekeeper doesn't check it.
- magi installs nothing unless `magi.app` in the zip is a folder, not a
  link, its version is magi's, and `codesign` verifies it against the
  requirement pinned in magi, `remote/app.requirement`, which names the
  bundle id and the certificate's SHA-1. The pin covers the app only:
  the `magi` binary is checked against its checksum but isn't signed.
- It replaces `/Applications/magi.app` only when that is magi's app, by
  its bundle id. Writing to `/Applications` needs an administrator
  account, and magi refuses before it changes anything when this
  account can't.
- It swaps `/Applications/magi.app` for the new one in a single rename,
  then quits every running app with magi's bundle id and unregisters
  other copies of it from LaunchServices. `setup_machine` opens the
  app. The watcher reopens it only if it was running, and if an update
  fails it tries again once an hour.
- When the app is already installed at magi's version and passes the
  pinned requirement, `setup_machine` leaves it as it is and only opens
  it if it isn't running.

The macOS menu bar app reads `~/.magi/live`, `~/.magi/moves.json` and
`~/.magi/machines.json` and shows what is in them. To open a session
where it runs, it opens apps and links through macOS and runs
`osascript` and `rex` itself, never `ssh` or `magi`.

- It runs your login shell with `command -v rex` to find `rex` on your
  `PATH`, once per launch, and again after a lookup that failed.
- A session in Rex opens in two steps: `rex do`, with `-S <label>` for
  another machine, runs a script that finds the Rex session holding the
  session's block, attaches to it and focuses that block; then
  `osascript` tells the Rex app to show that Rex session.
- When opening a session fails, it writes the route (the link, Rex
  label, Rex ids or tty), the command, its exit status and its
  error output to the macOS system log, where they are not redacted.
- A notification shows the session's title, machine, folder and the
  question it waits on, and macOS may show it on the lock screen.
- `osascript` sends Apple Events to Rex, Terminal or Ghostty, which
  macOS asks you to allow once per app: it shows the session in Rex,
  or brings the window holding the session's terminal to the front.
  Another terminal app on this Mac
  comes to the front as an app, without `osascript`.
- To move a session it writes a request file in `~/.magi/requests/`,
  and deletes that file to cancel. The next section says what the
  watcher does with it.
- Apart from its own settings, and creating the `~/.magi/live` and
  `~/.magi/requests` folders when they are missing, the app writes two
  kinds of file: the request files, and one icon per notification. For
  a notification about a session it can open, it draws the icon of the
  app the session opens in to `magi-<uuid>.png` in its temporary
  folder and attaches it. The file holds the icon only. The app doesn't
  delete it: macOS moves an attached file into its own notification
  store.

## Moving from the menu bar app

Dragging a session onto a machine in the app moves it. The app writes a
request file, and the watcher on this Mac does the move with the same
code as `move_session`. If the app quits mid-move, the move goes on.

- The app creates `~/.magi/requests` with mode 0700. It writes
  `<uuid>.tmp` there with mode 0600, refusing a name that exists, then
  renames it to `<uuid>.json`.
- A request holds only its version `v`, its `id`, its `kind` (`preview`
  or `move`), the `session` id, the `from` and `to` machine names, the
  app's `pid`, the `created` time and, for a move, the `digest`. It
  holds no file names and no text.
- The watcher reads the folder every second. It opens `~/.magi` with
  Go's `os.Root`, so no path can leave it. `requests` and
  `requests/taken` must be real folders, not links, owned by you, with
  no group or other permission bits, and unchanged while opened.
- It renames a request into `requests/taken/` before it reads it, so
  each request runs at most once. It remembers the ids it took for 2
  minutes, and on start it reads them from `taken/`. A request whose id
  it took before is deleted and logged, not run. A taken request stays
  in `taken/` until its move ends, because the cancel check needs it.
  It is removed then, and no sooner than about 2 minutes after it was
  taken.
- It refuses a request unless all of this holds, checked in this order:
  - The file is a regular file, not a link, owned by you, with no group
    or other permission bits, and is the same file after opening.
  - It is at most 4096 bytes of JSON, with only the known fields and
    nothing after it.
  - `v` is 1, `id` is the file's name, and `kind` is `preview` or
    `move`.
  - `session` has the form of a session id.
  - `from` and `to` are machines in your config or this machine, and
    aren't the same machine.
  - `created` is at most 2 minutes old and not in the future.
  - `pid` is a running process.
  - A move carries a `digest` of 64 hex characters, and a preview
    carries none.
- A refused request is deleted, logged with the reason, and shown in
  the app as failed.
- A preview returns the list of what goes and its fingerprint, and the
  app shows the list on every drop. Your click on Move is the yes: it
  sends a move request with that fingerprint as its `digest`.
- The watcher works out the list again and moves only when the
  fingerprint matches. Otherwise nothing moves, and the app shows the
  new list to say yes to again. The watcher enforces this, not the
  app.
- It checks again after the session has stopped, and a change found
  then fails the move. The session is already stopped, so magi reopens
  it in a Rex tab on the machine it was leaving. If that fails, the
  error says where to resume it. The app then shows the new list, as
  for any changed list.
- When the list holds no secret file, no untracked file and less than
  50 MB, magi doesn't require the fingerprint. The app sends one
  anyway.
- Before it stops the session, the watcher refuses two kinds of
  session itself: one that isn't a terminal `claude` session, and one
  waiting on you. A terminal `claude` session has the `entrypoint`
  `cli`. Any other value, or none, is refused, which covers the
  Claude desktop app and the children of `claude rc`.
- Then, still before it stops the session, it runs every check of any
  move: tested Claude Code versions on both machines, where the session
  goes, and that a checkout already there accepts the changes.
- The app checks the same things and dims the tile, but only the
  watcher's check counts.
- App moves run one at a time. A later one waits, and a newer request
  can take the turn before an older one that waits.
- To cancel, the app deletes its request file, in `requests/` or
  `requests/taken/`. The watcher checks that the file is still there
  before it stops the session, every second while it waits for a busy
  session's turn to end, and every 2 seconds while a move to this Mac
  waits for a turn the session on the other machine started just
  before the stop, up to another 30 minutes. The app offers Cancel
  while the watcher checks, on the list, while the move waits for the
  turn and while it is queued. It doesn't once the card says the
  session is moving.

The watcher trusts any process running as you, as it trusts the other
files in `~/.magi`.

- `pid` only has to be some running process, checked when the request
  is read. It doesn't have to be the app.
- The fingerprint is a plain SHA-256 that anyone can compute. It isn't
  a secret.
- So anything running as your user could write a preview and then a
  move. That includes your agent, through a shell command.
- In the app your click is the yes, but a request doesn't prove that a
  click happened.

The watcher writes `~/.magi/moves.json` for the app to read, in one
rename, readable only by you.

- Each entry holds the request id, the session id, the two machines,
  the move's state and step, the list of what goes, its fingerprint,
  the error if it failed, and when it finished.
- The list holds file names, secret file names included, for the app to
  show. The error text can quote folder paths and file names. Both stay
  on this Mac.
- A finished entry is removed when the file is next written, at least a
  minute after it finished. So the list from a cancelled preview can
  stay until the next move.
- When magi is updated or its machines change, the watcher restarts
  once no move is under way. A move still waiting for a turn to end
  fails with `magi's watcher restarted` before anything moved, and a
  request to take a session back waits for the restarted watcher. A
  request the app makes meanwhile waits for the restarted watcher too.
- If the watcher restarts mid-move, a move with a journal is marked
  `interrupted` until magi settles it, then `moved` or `failed`. A move
  without one is marked `failed`.

## Sending work

- `run_elsewhere`, `delegate` and `session_elsewhere` work in a fresh copy
  under `~/.magi/tasks` on the other machine and never write to your
  checkouts there. Your agent proposes the machine and the work, and
  you approve both.
- A delegated Claude runs headless in `acceptEdits` mode by default, or
  `dontAsk` or `auto` when the agent asks for one, never with permission
  checks bypassed.
- A delegated Codex runs headless (`codex exec`) in Codex's
  `workspace-write` sandbox, with network access and approvals off. It
  runs commands without asking. They can read any file your account
  there can read, such as `~/.ssh`, but write only in its copy and the
  temporary folders, and can't reach the network or local sockets, such
  as Docker's. Whatever would need approval fails. magi never asks Codex
  to bypass the sandbox, but Codex's own settings on that machine still
  apply. For example:
  - MCP servers, hooks, plugins and a `notify` program set up there run
    outside the sandbox.
  - A command that rules in `~/.codex/rules` allow runs outside the
    sandbox.
  - Writable folders added there stay writable, and an
    `allow_unix_sockets` setting opens those sockets to commands.
  - magi's instructions take the place of any `developer_instructions`
    set there.

  Codex itself talks to OpenAI with your login there. Its thread is
  deleted from that machine with `codex delete` when its copy is
  removed, and only if it ran in that copy.
- A delegated Antigravity runs headless (`agy`) in agy's `accept-edits`
  mode by default, where it reads and edits files in its copy, or in
  agy's `auto` mode when the agent asks for it, which also runs commands
  in agy's terminal sandbox and edits nothing on a machine without one.
  The `allowed_tools` rules, such as `command(go test)`, are passed with
  `--settings` and allow those for that run only; whatever else would
  need approval is denied, and the result says what was. It never runs
  with permission checks bypassed, but agy's own settings on that machine
  still apply. magi's instructions reach agy after the task, in the same
  message, since agy has no option for them. agy itself talks to Google
  with your login there. Its conversation is deleted from that machine
  with `agy conversations clean`, along with the `brain` folder and lock
  file agy leaves beside it, when its copy is removed, and only if agy
  records one of the conversation's folders in that copy.
- A delegated Claude gets only the magi tools `machines`, `sessions`,
  `diff` and `task_status`. It can't send work on, move a session, set up
  a machine or approve a project. A delegated Codex gets the same four,
  which it runs without asking since magi marks them read-only. A
  delegated Antigravity gets the same four too, which agy denies unless
  `allowed_tools` allows them.
- A collected delegate's changes are written into your working tree and
  kept as the branch `magi/task-<id>`. If they clash with edits made
  since, nothing is applied and they stay on the branch.

## Tested versions and the nightly

- Before a move, magi runs `claude --version`, `codex --version` or
  `agy --version`, for the session's agent, on both machines and refuses a version that is
  older than it supports, known to fail, or newer than the newest its
  tests passed with. Where Codex's background server runs, magi also
  checks its version and the version it would restart into, with
  `codex app-server daemon version`, which starts no server. A stopped
  server isn't checked, and the move may start it.
  `setup_machine` also runs `codex --version` and `agy --version` where
  Codex and Antigravity are installed, and only warns about a version
  outside its range.
- The list is `remote/tested.json` on `main`. magi downloads it over HTTPS
  when its copy in `~/.magi` is more than an hour old.
- Someone who could change the list could block your moves or let an
  untested version through, and nothing else. magi runs nothing from it.
- A nightly GitHub Actions workflow runs the contract tests with the
  newest Claude Code, Codex and Antigravity on GitHub's runners and
  raises the newest tested versions on `main` when they pass. It
  downloads Antigravity from the address Google's installer reads and
  checks the SHA-512 its manifest gives. [docs/support.md](docs/support.md)
  says what it tests.
- The nightly uses the repository secret `CLAUDE_CODE_OAUTH_TOKEN` to run
  Claude Code turns on the project's account. The test jobs can only read
  the repository. Only the job that commits the list can write to it.

## Project files and ports

- A project's `.magi.toml` runs nothing until you approve that exact file
  on that machine. Then its `setup`, `services` and `ports` run after
  moves and before `run_elsewhere` and `delegate` tasks.
- Your agent calls `allow_project` with the file's SHA-256 as magi gave
  it.
  If the file changed since, it allows nothing.
- Then your agent shows you a dialog with the file's path, the machine
  and the exact commands and ports. The agent can't answer it, and magi
  records the approval only when you accept.
- The approval is the file's path and SHA-256 in `~/.magi/allowed`, so any
  edit needs a new one. A file with unknown keys, or control or format
  characters in a command, is refused.
- Ports are forwarded to the machine a session left by Rex: the
  `ports` in `.magi.toml`, and every port a program in the session's
  tab listens on, which needs no approval. That includes programs
  the agent's tools start, such as a test server or a debugger port.
  While the session is away, any program on that machine can reach
  those ports on `127.0.0.1`. A window named `ports · <project>` in a
  Rex session named `magi` there runs `magi forwards follow`. It asks
  Rex which ports the tab's programs other than the agent listen on
  (`rex block call … ports`), follows `rex -S <label> events -s
  <session>` for changes, and runs one `rex -S <label> forward new`
  per port, which listens on `127.0.0.1` only. It skips a port that
  something there already accepts connections on at `127.0.0.1` or
  `::1`, so a local server listening on every address isn't shadowed.
  It ends when the session's tab on the other machine closes or the
  session comes back. Rex reconnects a forward, the follower restarts
  a stopped one within 30 seconds, and the watcher re-opens the window
  as soon as Rex says it closed, waiting out the rest of 30 seconds
  when it re-opened one more recently than that.
  Closing one sends Ctrl-C, closes the
  window, then closes tunnel blocks left on the other machine.

## Files magi writes

Settings are in `~/.config/magi/config.toml`, or under `XDG_CONFIG_HOME`.
State is in `~/.magi`.

| Path in `~/.magi` | What it holds |
|---|---|
| `bin/` | The downloaded magi binaries and the link `magi` to the current one |
| `armed/`, `wanted/` | A session set to move when its turn ends, and hand-back requests |
| `watchers/`, `watch.lock`, `app.lock` | One file per laptop watching this machine, the watcher's lock, and the menu bar app's install lock |
| `live/` | One file per machine, written by `magi watch` |
| `machines.json` | Your Rex hosts, whether each is reachable, its Rex version and whether magi is set up on it, written by `magi watch` every minute |
| `rex-hosts.json` | The Rex hosts `rex hosts` listed last, with their endpoints, used when `rex hosts` fails here |
| `moved/`, `handoffs.jsonl` | Where each session went, and a log of handoffs and settled moves |
| `moves/` | One journal per move in progress or cut off |
| `requests/` | Move requests from the menu bar app, and in `taken/` the ones the watcher took |
| `moves.json` | The state of the menu bar app's moves, written by `magi watch` |
| `forwards/`, `forwards.lock`, `tabs/`, `setup/` | Forwarded sessions with the Rex ids of their window, in `.ports` files the ports forwarded or busy, the lock for opening and closing them, and a moved session's Rex session, window and block ids and setup state |
| `agents/`, `agents.lock` | One record per SSH agent forward, with its tab and the tasks and sessions using it, and the lock for opening and closing them |
| `logins/`, `logins.lock` | The login tab setup opened for each agent on a machine, until the login passes, and the lock for opening and closing it |
| `tasks/` | Task records and logs here, working tree copies on the other machine |
| `allowed`, `folders` | Approved `.magi.toml` hashes, and folders copied here that aren't git repositories |
| `ssh/`, `tested.json` | SSH control sockets, and the downloaded tested versions list |
| `starts/` | One lock per machine for opening Rex tabs |
| `codex-quit/` | The Ctrl-C presses magi sent to a `codex --no-daemon`, by its pid, next to that process's start time |

Outside those, magi writes the project and session files it moves, the
trust entry in `~/.claude.json`, the watcher's service file and log, and
on a Mac `/Applications/magi.app`.


## Reporting a problem

Report security issues privately through GitHub's "Report a
vulnerability" on this repository, not in a public issue.
