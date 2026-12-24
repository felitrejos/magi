# Security

magi is one program, `magi`, that runs on your own machines. Its plugin
for your coding agent runs it. It reaches your other machines through
your own `ssh` and through `rex`, the command of Rex, which must be
installed on every machine. Its only other connections are HTTPS
downloads from GitHub: the release binary, the tested versions list and,
on a Mac, the menu bar app and its updates. It opens no network listener. Ports it
forwards for a moved session are opened by Rex's `forward` and listen on
`127.0.0.1`.

## What runs where

- **The machine you start from** runs `magi` from the plugin's three
  hooks, its MCP tools and its handoff skill, and as the `magi watch`
  background service once you set a machine up.
- **The other machine** runs short shell scripts magi sends over SSH, and
  the session or task in a Rex tab.
- **Claude** runs `magi wait` and `magi tasks wait` itself. Everything
  else is a tool call.
- **Codex** runs `~/.magi/bin/magi mcp --harness codex` and **Antigravity**
  runs the launcher with `mcp --harness agy`, each as an MCP server that
  only makes tool calls. magi adds no hooks to either. When one hands
  itself off, magi's MCP server starts `magi handoff` in the background,
  which waits for the turn to end and moves the session.

## The launcher's download

The plugin holds no binary. Its launcher, `plugin/bin/magi`, is a shell
script every hook and tool goes through.

- It runs `~/.magi/bin/magi-<version>` for the plugin's version. If that
  is missing, it downloads `magi_<version>_<os>_<arch>.tar.gz` and
  `magi_<version>_checksums.txt` from the `downloads` release of
  `felitrejos/magi` on GitHub over HTTPS, and installs nothing unless the
  SHA-256 matches.
- The checksum comes from the same release, so it catches a damaged
  download, not a bad release. The binary isn't signed. You trust GitHub's
  TLS and whoever can write releases to that repository.
- `MAGI_VERSION` and `MAGI_RELEASE_URL` change which version runs and
  where it and the menu bar app download from, `file://` included. Setup
  never passes `MAGI_RELEASE_URL` to another machine.
- Codex and agy run the launcher from their own plugin copies
  (`$CODEX_HOME/plugins/cache/magi/magi/<version>/bin/magi` and
  `~/.gemini/config/plugins/magi`). The launcher points `~/.magi/bin/magi`
  at each version it downloads, and magi's scripts run that link.

Releases are built by GitHub Actions, with actions pinned to commit
hashes, when a `v*` tag is pushed. A release publishes only after the
test suite passes on macOS, Ubuntu and Alpine.

## Setting up another machine

`setup_machine` runs only after your agent says what it installs and you
say yes. It uses no `sudo` and installs nothing beyond this list.

- It checks that `ssh` logs in, never accepting a host key for you, and
  saves the machine and its project folders in
  `~/.config/magi/config.toml`.
- On a Linux machine that isn't a Rex host yet, or whose Rex is older
  than API revision 31, it runs
  `rex server install ssh://HOST --label LABEL --yes`. That installs Rex
  for your user in `~/.local/bin`, keeps it running after logout, and
  adds the host. On a Mac you install Rex yourself.
- For each agent there it installs or updates the plugin: with
  `claude plugin` and `codex plugin` from the marketplace
  `felitrejos/magi` (only its `.claude-plugin` and `plugin` folders), and
  with `agy plugin install` from
  `https://github.com/felitrejos/magi/tree/v<version>/plugin` (or `main`
  from a dev build when the plugin isn't there yet). agy asks nothing
  before it installs. Setup runs `agy plugin enable magi` if you turned
  it off, but never turns the Codex plugin on or off.
- On both machines it runs `rex skill setup --agent claude` and
  `rex skill setup --agent codex`, which changes that agent's skills and
  hooks so its Rex sessions survive a Rex restart. Codex asks before it
  first runs Rex's hook, and again if it changes. magi never trusts it
  for you.
- Here it installs the watcher service and, on a Mac, the menu bar app.
- It reads tool versions, logins (claude.ai, `codex login status`,
  `agy login --status`) and `rex config check`. From Claude Code's user
  settings there it reads only `MAGI_VERSION`.
- If an agent there isn't logged in, it opens a Rex tab there running
  `claude auth login --claudeai`, `codex login` or `agy login` for you to
  finish, tracked in `~/.magi/logins/`. Rex opens the sign-in page in
  your browser here and forwards its local callback. magi never reads
  that tab, so it never sees or stores your login.

`uninstall` removes the watcher service and `~/.magi/bin` here, removes
the plugin and marketplace from Codex (`codex plugin remove`,
`codex plugin marketplace remove`) and from agy
(`agy plugin uninstall magi`), and stops every port and SSH agent
forward. It keeps your config, the rest of `~/.magi` and the menu bar
app.

## SSH

magi's scripts, copies, git and the watcher's stream all travel over
`ssh`, to the `ssh://` endpoint of the machine's Rex host (a `:port`
becomes `-p`). A host without one can't be used.

- Every connection uses `BatchMode=yes`, so it never asks for a password.
- magi sets no host key options. Your SSH config and `known_hosts`
  decide trust, and an unknown host fails.
- Git objects travel as a pack (`git pack-objects` into
  `git index-pack`), files as a `tar` stream. A move between two other
  machines is piped through this Mac without touching its disk.

### SSH agent forwarding

magi forwards your SSH agent only if you set `forward_ssh_agent` for a
machine. Then, while a task or moved session magi started there runs, a
tab "ssh agent · <group>" in a `magi` Rex session here runs
`rex -S <label> forward ssh-agent -s <session> --agent $SSH_AUTH_SOCK`.

- **Risk:** every terminal in that Rex session, not only magi's, reaches
  your agent. Anyone who can act as that account there can use your
  keys, though not read them, as with `ssh -A`.
- The tab closes when the last such task is collected or cancelled and
  the last such session comes back or ends. A moved session has the
  agent only while magi follows its ports.
- A task waits up to 10 seconds for the forward before it starts. If Rex
  restarts here, the forward stays off until the next task or move.
- magi under Codex never forwards the agent, and a moved Codex thread
  never gets it, since Codex may hold an agent that isn't the session's.
- A shell profile there that sets `SSH_AUTH_SOCK` bypasses the forward.
- Rex keeps one agent forward per Rex session, and the newest wins.

## magi inside Codex

- **Plugin.** One MCP server, `magi`: `sh -c` running the launcher with
  `mcp --harness codex`, a 900-second timeout, and the names (never
  values) of the variables Codex passes. `hooks` is empty, so Codex
  doesn't run the Claude Code hooks. The handoff skill runs nothing.
- **Config writes.** magi writes only trust entries to Codex's config,
  through its own `codex app-server --listen stdio://` with
  `-c analytics.enabled=false`, never Codex's shared daemon, so Codex
  checks each write. That startup can reach OpenAI as any Codex start
  does. Codex has no cross-process lock on the file, so a simultaneous
  Codex change can be lost.
- **Environment.** Codex passes its basic variables plus `SSH_AUTH_SOCK`,
  `XDG_RUNTIME_DIR`, `MAGI_DELEGATE`, `MAGI_VERSION`, `CODEX_HOME`,
  `XDG_CONFIG_HOME`, `REX_RUNTIME_DIR`, `XDG_STATE_HOME` and
  `XDG_DATA_HOME`, from the process hosting the thread. For the terminal
  UI that is the shared daemon, which may have started days ago, so
  magi's `ssh` may use a different SSH agent than your current terminal.
- **Caller.** magi uses the `threadId` in each call only to name that
  thread's tabs and know which session is the caller's.
- **Approvals.** magi runs outside Codex's sandbox, with your rights,
  network and SSH. Codex runs the read-only `machines`, `sessions`,
  `diff` and `task_status` without asking, and by default asks before any
  other magi tool. With approval set to never, it refuses those tools in
  a sandbox and runs all of them without asking with full disk access.
- **Trust.** When magi collects a `session_elsewhere` task, it removes
  Codex's trust entries for that copy's folders, as given and with
  symlinks resolved, and no others.

## magi inside Antigravity

- **Plugin.** One MCP server, `magi`: `sh` running the launcher with
  `mcp --harness agy`, a 900-second timeout, in
  `~/.gemini/config/plugins/magi`, which the desktop app loads too. agy
  reads hooks only from a root `hooks.json`, so it doesn't run the
  Claude Code hooks. The handoff skill runs nothing.
- **Environment.** agy passes its whole environment, the terminal's or
  the desktop app's. magi's `ssh` uses the SSH agent found there.
- **Caller.** magi uses `antigravity.google/root_conversation_id` only to
  name that conversation's tabs and know which session is the caller's.
- **Approvals.** agy asks before each magi tool unless your rules allow
  it.
- **Trust.** agy saves your trust answer for a `session_elsewhere` copy
  in `trustedWorkspaces` in `~/.gemini/antigravity-cli/settings.json`.
  magi doesn't remove it after the copy is gone.

## What a move copies

- The branch, commits, staged and unstaged changes, the transcript with
  anything pasted into it, and for Claude Code its project memory.
- Untracked files git doesn't ignore, except names in `exclude`
  (default `node_modules`, `.venv`, `dist`, `build`, `target`).
- Ignored files only if they match `secrets` (default `.env`, `.env.*`).
  magi never prints their contents. Between two other machines, only
  files matching a pattern both machines list are copied.
- A folder that isn't a git repository is copied whole, minus `exclude`.
  Between two other machines, the list you approve names every file
  either machine's `secrets` match.
- Logins, SSH keys, credential stores and running processes never move.

Every move follows these rules:

- The receiving machine refuses the move if its checkout has work or
  commits of its own.
- A failed move stops the new copy and leaves the session running where
  it was.
- If you trust the folder where the session leaves, magi trusts the copy
  where it arrives: in `~/.claude.json`, as `trust_level = "trusted"` in
  Codex's `config.toml`, or in `trustedWorkspaces` in agy's
  `settings.json` (changing nothing else).
- The Stop hook runs the handoff, limited to 200 seconds. The prompt
  hook refuses new input in the copy left behind and contacts nothing.

**Codex** threads move as the rollout file and name. Where it leaves,
magi runs `codex archive` and ends every `codex resume` of the thread. A
thread in its own process, such as `codex --no-daemon`, is quit with
Ctrl-C via `rex block send-key`, at most five presses per process,
counted in `~/.magi/codex-quit/<pid>`. Before each press magi checks the
process's `REX_BLOCK`, that no program Codex started reads that terminal,
and that Codex owns the pane's foreground. It sends no other keys. A
press interrupts a running turn, including an in-memory side
conversation on screen. magi won't press while a Codex subagent is in a
turn, and otherwise asks you to quit Codex yourself. Where it arrives,
magi overwrites Codex's rollout only if that copy is a byte-for-byte
prefix of the moving one, and unarchives and names the thread through a
short-lived `codex app-server` of its own.

**Antigravity** conversations move as
`~/.gemini/antigravity-cli/conversations/<id>.db`, its write-ahead log
and its `brain` folder. Where it leaves, once agy records it idle and
the process is still the one listed, magi sends TERM and renames the
database with `.handed-off-to-<machine>` so agy won't resume it. Where it
arrives, magi clears stale write-ahead and shared-memory files and runs
`agy --conversation`. If the move then fails, it sends TERM to each
`agy --conversation <id>` there and restores the original.

## When your agent asks you first

Before a move copies anything, magi lists what goes: the branch and
changed files, untracked and secret files by name, the size, what
`exclude` leaves out, and whether `.magi.toml` would run (not shown on
the menu bar app's card). `.magi.toml` never runs until you approve it.

If the list holds a secret file, an untracked file, or 50 MB or more,
`handoff` arms nothing and `move_session` moves nothing. They return the
list and a fingerprint, and the agent must call again with your yes, the
fingerprint passed as `digest`. magi recomputes the list and moves only
if it still matches.

The fingerprint is a SHA-256 over the target machine, session id,
branch, sorted secret file names, sorted untracked file names, and
whether the copy is 50 MB or more. It doesn't cover changed file names,
excluded files, the Git LFS count, the file count, the exact size, or
whether `.magi.toml` would run.

The rule lives in magi, so the agent can't skip the first answer. But the
yes passes through the agent, and magi can't check that you gave it, as
with every tool call. In the menu bar app the yes is your click, and magi
can't verify that either:
[Moving from the menu bar app](#moving-from-the-menu-bar-app) says why.

## A move that was cut off

- Every move writes a journal, `~/.magi/moves/<session-id>.json`, before
  it changes anything, and removes it as its last step.
- magi settles a leftover journal when a Claude Code session starts,
  every minute from the watcher, on that session's next move, and when
  you ask what magi did.
- The live copy is the one that took new prompts since the move started.
  If both did, it is the one still running. If neither did, it is the
  one being left, unless the move reached its last step.
- Recovery stops the other copy's Claude process, closes the Rex window
  the move opened (and the Rex session, if magi created it and that was
  its last window), and renames that copy's transcript so its turns are
  kept. For Codex it archives the other copy and unarchives the live one
  if needed. It never deletes a folder or transcript.
- If both copies took prompts and both or neither is running, magi stops
  nothing and leaves the choice to you.
- If the other machine doesn't answer, magi changes nothing there and
  retries on each check.

## The watcher

`magi watch` lets a laptop with no incoming SSH take sessions back. It
also runs the menu bar app's moves, re-opens port forwards, and ends an
idle session you archived or deleted in the Claude app. It is a launchd
agent on macOS or a systemd user unit on Linux, runs as you, never as
root, and starts at login.

- It keeps one outgoing SSH connection to each configured Rex host and
  runs a small loop there. The loop refreshes
  `~/.magi/watchers/<laptop name>` (the laptop's `secrets` and `exclude`
  lists) and reports hand-back requests.
- A hand-back request, `~/.magi/wanted/<session-id>.json`, is written by
  the `handoff` tool on the far machine. It can only make the laptop
  pull a session from that machine.
- On start, a loop lists every process with its command line once, to
  stop stale copies of itself.

What the loop reads on each machine, every 2 to 30 seconds:

- **Claude Code:** `~/.claude/sessions`, process numbers and parents,
  and `REX_BLOCK` from each session's environment. On macOS also ttys
  and the bundle id of the app a session runs in. `claude agents --json`
  when a session waits.
- **Archived sessions:** for an idle interactive session with no Remote
  Control link, the last 256 KiB of its transcript. If it ends with
  Claude Code's "Remote Control disconnected ... (code 4090)" message,
  magi ends the session, unless you typed into it afterwards.
- **Codex CLI:** which of your processes hold `thread-writer-locks`
  under `$CODEX_HOME`, their command lines, and from each rollout only
  the lines that start or end a turn and give its folder, plus the name
  from `session_index.jsonl`. For `codex --no-daemon`, only `REX_BLOCK`.
- **Antigravity:** which processes hold the `presence` lock files and
  their folders, and read-only from `conversation_summaries.db` each open
  conversation's status, change time, title (made from your first prompt)
  and folders. From `conversations/<id>.db`, only whether a step waits
  for approval. Apart from the title it reads no messages or code. It
  reads these with `sqlite3`, or else Python's `sqlite3` module.
- **System stats:** load, memory, swap, boot time, disks, battery, CPU,
  network counters, temperature, and every process's number, parent, CPU,
  memory and name (never arguments or command lines).

Transcript and rollout text never leaves the machine it was read on.

Every minute the watcher runs `rex hosts check --json` and writes the
results to `~/.magi/machines.json`.

`~/.magi/live/<machine>.json` is readable only by you. It holds the
machine's reachability, SSH destination, agents, the stats above, and
the top processes, volumes, interfaces and sensors. Per session it holds
id, agent, title, folder, state, why magi won't move it, what it waits
on, CPU, memory, Remote Control link, Claude desktop session id, Rex ids,
and on macOS app bundle id and tty. It holds no conversation text beyond
what a session waits on, no file contents, and no process arguments.

The watcher's log holds machine names, short session ids, move steps and
reports, folder paths, Remote Control links and ports, refused requests
with reasons, and sessions it ended. Errors are logged in full and can
quote a branch, a changed, untracked or ignored file name (`.env`
included) or a transcript path. A not-yet-allowed `.magi.toml` has its
setup and service commands quoted. An unparseable stats line is logged
whole, which can name processes, volumes, mount points, interfaces and
sensors. Otherwise the log holds no file contents, no conversation text,
and for app moves no file list, secret file names, replies or prompts.

## The menu bar app

`setup_machine` on a Mac installs the app, which then updates itself.

- Setup downloads `magi_<version>.dmg` from the `downloads` release and
  copies the app out of it. The app's signature, not a checksum, says
  whether it's magi's.
- It is signed with magi's own certificate, the same every release, so
  macOS keeps its permissions. The private key is in this repository's
  `release` environment on GitHub, usable only by `v*` tags, and in the
  owner's copy on their Mac.
- It isn't notarized. `curl` marks nothing as quarantined, so Gatekeeper
  doesn't check it.
- magi installs it only if `magi.app` is a folder, not a link, its
  version is magi's, and `codesign` verifies it against
  `remote/app.requirement`, which pins the bundle id and certificate
  SHA-1. The `magi` binary itself is checksummed but not signed.
- Once a day, unless you turn off "Check automatically" in Settings,
  About, the app reads `appcast.xml` from the `downloads` release with
  the [Sparkle](https://sparkle-project.org) framework. It sends no
  system profile, and downloads an update only when you click Update.
- It installs an update only if it's signed with magi's Ed25519 update
  key, whose public half is in the app, checked before the disk image is
  opened, and the new app's code signature is intact. Sparkle doesn't
  compare certificates, so whoever holds the private half can sign an
  update. It's a secret of the same `release` environment.
- The app is signed with the hardened runtime and
  `com.apple.security.cs.disable-library-validation`. Without that, macOS
  won't load Sparkle in an app signed with a certificate that isn't from
  Apple.
- The watcher updates only an app from before it could update itself
  (3.1 and older), in the same way as setup.
- It replaces `/Applications/magi.app` only if that is magi's app by
  bundle id, in one rename, then quits running copies and unregisters
  others from LaunchServices. This needs an administrator account, and
  magi refuses before changing anything if this account isn't one.

The app reads `~/.magi/live`, `~/.magi/moves.json` and
`~/.magi/machines.json`. It runs `osascript`, `rex` and, to install
an update, Sparkle's own helpers, never `ssh` or `magi`.

- The Welcome window reads `~/.ssh/config`, and the files it includes, for
  the names and addresses of your machines. It lists the names, except for
  code hosts such as GitHub, and connects to none of them.
- Welcome's example sessions are files in a `magi-sample-<uuid>` folder in
  the temporary directory, deleted when the window closes or the app quits.
- It finds `rex` with `command -v rex` in your login shell, and opens a
  Rex session with `rex do` (with `-S <label>` for another machine), then
  `osascript` to show it. Apple Events to Rex, Terminal or Ghostty need
  your one-time macOS approval per app.
- A failed open writes the route, command, exit status and error output
  to the macOS system log, unredacted.
- Notifications show the session's title, machine, folder and question,
  and may appear on the lock screen.
- Besides its settings and creating `~/.magi/live` and `~/.magi/requests`,
  it writes only request files, one notification icon each,
  `magi-<uuid>.png` in its temporary folder, holding the icon only,
  Welcome's example folder there, and updates: the download under
  `~/Library/Caches/io.github.felitrejos.magi` and the app it replaces.

## Moving from the menu bar app

Dragging a session onto a machine writes a request file. The watcher on
this Mac does the move with the same code as `move_session`, and goes on
if the app quits.

- The app creates `~/.magi/requests` with mode 0700, writes
  `<uuid>.tmp` with mode 0600 (refusing an existing name), and renames it
  to `<uuid>.json`.
- A request holds only `v`, `id`, `kind` (`preview` or `move`),
  `session`, `from`, `to`, the app's `pid`, `created` and, for a move,
  `digest`. No file names and no text.
- The watcher opens `~/.magi` with Go's `os.Root`, so no path can leave
  it. `requests` and `requests/taken` must be real folders owned by you,
  with no group or other permission bits, unchanged while opened.
- It renames a request into `requests/taken/` before reading it, so each
  runs at most once. A reused id within 2 minutes, even across a
  restart, is deleted and logged.
- It refuses a request unless, in this order:
  - it is a regular file, not a link, owned by you, with no group or
    other permission bits, and the same file after opening;
  - it is at most 4096 bytes of JSON with only known fields and nothing
    after;
  - `v` is 1, `id` is the file name, and `kind` is `preview` or `move`;
  - `session` looks like a session id;
  - `from` and `to` are different machines from your config or this one;
  - `created` is at most 2 minutes old and not in the future;
  - `pid` is a running process;
  - a move has a 64-hex-character `digest` and a preview has none.
- A refused request is deleted, logged with the reason, and shown as
  failed.
- A preview returns the list and fingerprint, shown on every drop. Your
  click on Move sends a move with that fingerprint as `digest`. The
  watcher, not the app, recomputes the list and moves only if it
  matches, and checks again after the session stops. A change then fails
  the move and reopens the session in a Rex tab where it was.
- Below the thresholds (no secret file, no untracked file, under 50 MB)
  magi doesn't require the fingerprint. The app sends one anyway.
- Before stopping the session, the watcher refuses one waiting on you,
  and any that isn't a terminal `claude` session (`entrypoint` `cli`),
  which rules out the Claude desktop app and `claude rc` children. It
  then runs every move check: tested Claude Code versions on both
  machines, the destination, and that a checkout there accepts the
  changes. The app's dimmed tiles are advisory only.
- Moves run one at a time. To cancel, the app deletes its request file.
  The watcher checks for it before stopping the session, including while
  it waits up to 30 minutes for a turn to end.

The watcher trusts any process running as you, as it trusts the rest of
`~/.magi`. `pid` can be any running process, and the fingerprint is a
plain SHA-256 anyone can compute. So anything running as your user, your
agent through a shell included, could write a preview and then a move.
A request doesn't prove a click happened.

`~/.magi/moves.json` is written in one rename, readable only by you, and
stays on this Mac. Each entry holds the ids, machines, state, the list
of what goes (secret file names included), its fingerprint, and any
error (which can quote paths and file names). A finished entry is
removed at the next write, at least a minute later, so a cancelled
preview's list can stay until the next move.

When magi updates or its machines change, the watcher restarts once no
move is under way. A move still waiting for a turn fails with
`magi's watcher restarted` before anything moved. After a mid-move
restart, a move with a journal shows `interrupted` until settled. One
without a journal shows `failed`.

## Sending work

- `run_elsewhere`, `delegate` and `session_elsewhere` work in a fresh copy
  under `~/.magi/tasks` on the other machine and never write to your
  checkouts there. You approve the machine and the work.
- A delegated agent gets only the magi tools `machines`, `sessions`,
  `diff` and `task_status`. It can't send work on, move a session, set up
  a machine or approve a project. These tools reach your other machines
  over SSH even when the agent's own commands have no network. Codex runs
  them without asking. agy denies them unless `allowed_tools` allows
  them.
- **Claude** runs headless in `acceptEdits` mode, or `dontAsk` or `auto`
  if the agent asks, never with permission checks bypassed.
- **Codex** runs `codex exec` in the `workspace-write` sandbox with
  network and approvals off. Its commands run without asking and can read
  any file your account can (such as `~/.ssh`), but write only in its
  copy and temporary folders, and can't reach the network or local
  sockets such as Docker's. Whatever needs approval fails. magi never
  bypasses the sandbox, but Codex's settings on that machine still apply:
  MCP servers, hooks, plugins, `notify` programs and commands allowed in
  `~/.codex/rules` run outside the sandbox, and added writable folders
  and `allow_unix_sockets` still apply. magi's instructions replace any
  `developer_instructions`. Its thread is removed with `codex delete`
  along with its copy, only if it ran there.
- **Antigravity** runs `agy` in `accept-edits` mode, editing files in its
  copy, or `auto` mode if the agent asks, which also runs commands in
  agy's terminal sandbox and edits nothing without one. `allowed_tools`
  rules such as `command(go test)` are passed with `--settings` for that
  run only. Anything else needing approval is denied and reported. It
  never bypasses permission checks, but agy's settings there still apply.
  Its conversation, `brain` folder and lock file are removed with
  `agy conversations clean` along with its copy, only if agy records one
  of its folders there.
- Codex and agy talk to OpenAI and Google with your login on that
  machine.
- Collected changes are written into your working tree and kept as the
  branch `magi/task-<id>`. If they clash with newer edits, nothing is
  applied and they stay on the branch.

## Tested versions and the nightly

- Before a move, magi runs `claude --version`, `codex --version` or
  `agy --version` on both machines and refuses a version older than
  supported, known to fail, or newer than the newest tested. It also
  checks a running Codex background server, and the version it would
  restart into, with `codex app-server daemon version`, which starts no
  server. A stopped server isn't checked, and the move may start it.
- `setup_machine` only warns about Codex or agy versions out of range.
- The list is `remote/tested.json` on `main`, downloaded over HTTPS when
  the copy in `~/.magi` is over an hour old. Someone who could change it
  could only block your moves or let an untested version through. magi
  runs nothing from it.
- A nightly GitHub Actions workflow runs the contract tests with the
  newest Claude Code, Codex and Antigravity, and raises the tested
  versions on `main` when they pass. It checks Antigravity's download
  against the SHA-512 in Google's installer manifest.
  [docs/support.md](docs/support.md) says what it tests.
- The nightly uses the repository secret `CLAUDE_CODE_OAUTH_TOKEN` to run
  Claude Code turns on the project's account. Test jobs can only read the
  repository. Only the job that commits the list can write.

## Project files and ports

- A project's `.magi.toml` runs nothing until you approve that exact file
  on that machine. Then its `setup`, `services` and `ports` run after
  moves and before `run_elsewhere` and `delegate` tasks.
- Your agent calls `allow_project` with the SHA-256 magi gave. If the
  file changed, nothing is allowed. You then see a dialog with the path,
  machine, exact commands and ports. The agent can't answer it.
- The approval is the path and SHA-256 in `~/.magi/allowed`, so any edit
  needs a new one. Unknown keys, or control or format characters in a
  command, are refused.

Rex forwards to the machine a session left the `ports` in `.magi.toml`
and, without approval, every port a program in the session's tab listens
on, such as a test server or debugger the agent starts. While the
session is away, any program on that machine can reach them on
`127.0.0.1`.

- A `ports · <project>` window in a `magi` Rex session runs
  `magi forwards follow`, which runs one `rex -S <label> forward new`
  per port, on `127.0.0.1` only.
- It skips a port already accepting on `127.0.0.1` or `::1` there, so a
  local server isn't shadowed.
- It ends when the session's remote tab closes or the session comes
  back, then closes leftover tunnel blocks.
- A stopped forward is restarted within 30 seconds, and the watcher
  re-opens a closed window, including after a Rex restart.

## Files magi writes

Settings are in `~/.config/magi/config.toml`, or under `XDG_CONFIG_HOME`.
State is in `~/.magi`.

| Path in `~/.magi` | What it holds |
|---|---|
| `bin/` | Downloaded binaries and the `magi` link |
| `armed/`, `wanted/` | Sessions armed to move, and hand-back requests |
| `watchers/`, `watch.lock`, `app.lock` | Laptops watching this machine, watcher lock, app install lock |
| `live/` | One status file per machine |
| `machines.json` | Rex hosts, reachability, magi setup |
| `rex-hosts.json` | Last `rex hosts` list, used when it fails |
| `moved/`, `handoffs.jsonl` | Where sessions went, and a handoff log |
| `moves/` | Journals of unfinished moves |
| `requests/` | Menu bar app requests, and `taken/` |
| `moves.json` | Menu bar app move state |
| `forwards/`, `forwards.lock`, `tabs/`, `setup/` | Port forwards, Rex ids and setup state of moved sessions |
| `agents/`, `agents.lock` | SSH agent forwards and their users |
| `logins/`, `logins.lock` | Pending login tabs from setup |
| `tasks/` | Task records and logs here, task copies there |
| `allowed`, `folders` | Approved `.magi.toml` hashes, copied non-git folders |
| `ssh/`, `tested.json` | SSH control sockets, tested versions list |
| `starts/` | Per-machine locks for opening Rex tabs |
| `codex-quit/` | Ctrl-C counts per `codex --no-daemon` pid |

Outside `~/.magi`, magi writes the project and session files it moves,
the trust entries described above, the watcher's service file and log,
and on a Mac `/Applications/magi.app`.

## Reporting a problem

Report security issues privately through GitHub's "Report a
vulnerability" on this repository, not in a public issue.
