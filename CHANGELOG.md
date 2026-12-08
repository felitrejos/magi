# Changelog

What changed in each version of magi.
[docs/support.md](docs/support.md#versions) says what a version number
promises.

## 2.1.1, 2026-12-08

- The menu bar panel's shadow fades out instead of stopping in a
  straight line. Its window has room for the shadow on every side, the
  shadow beside the card fades out at the menu bar, and the card's
  top edge has its outline like the sides.

## 2.1.0, 2026-12-08

magi works with Codex CLI 0.174 as well as Claude Code.

- Codex can use magi's tools. Add magi's plugin in Codex with
  `codex plugin marketplace add felitrejos/magi` and
  `codex plugin add magi@magi`. `setup_machine` installs or updates it
  on each machine that has Codex, and `uninstall` removes it here.
- A machine needs Claude Code, Codex, or both. The `claude` config key
  is optional, and the new `codex` key holds Codex's path. Setup checks
  each agent a machine has, and sets up Rex's resume rule for each with
  `rex skill setup --agent`.
- `sessions` and the menu bar app show Codex threads next to Claude
  Code sessions. Busy and idle come from the thread's history. Threads
  in Codex's background server have no CPU or memory reading.
- Codex threads move between machines with `move_session`, the app's
  Move menu, and "hand this off to". magi archives the thread on the
  machine it leaves and resumes it with `codex resume` in a Rex tab on
  the other, with its name and its folder's trust. Only threads started
  in a terminal move: not `codex exec` threads, forks, subagent threads
  or threads open in the ChatGPT app. A thread running in a
  `codex --no-daemon` tab magi knows is quit there first.
- `delegate` has an `agent` input, `claude` or `codex`, which defaults
  to the calling session's agent. `session_elsewhere` starts the
  caller's agent.
- A handoff is armed with the new `handoff` tool. The `magi arm` command
  is gone. A Codex thread hands itself off at the end of the turn that
  armed it, and a handoff that fails then, or a hand-back the other
  machine refused, shows in `status`.
- Pulling a session that already runs here is refused, and undoing a
  move brings back a Claude transcript that was already set aside.
- In the menu bar app, each row shows its machine as a device icon, and
  its agent's mark once your machines run more than one agent. A Codex
  thread magi knows no other place for opens in the ChatGPT app. A row
  no longer shows the question its session waits on. The Settings
  window takes focus when it opens.
- Live files gain `agents` per machine, and `harness`, `product`,
  `refusal` and `measured` per session.
- A machine that was renamed or removed leaves the app once the
  watcher restarts.

## 2.0.0, 2026-12-03

Breaking, against what 1.x promised to keep:

- Rex is required on every machine, this Mac included, with API
  revision 24 or newer (preview.25 or newer). tmux is no longer used.
- The config key `ssh` is gone. Each `[hosts.<name>]` must be the label
  of one of your Rex hosts, and magi reaches it at that host's `ssh://`
  endpoint. An old `ssh` key is ignored and dropped the next time magi
  writes the file.
- Live files lose the `tmux` and `relayed` fields, and a session's `rex`
  field holds only its `block`, not its Rex `session`. `ssh` now holds
  the SSH destination from the Rex endpoint.
- The `ssh` input of `setup_machine` is only used for a machine that
  isn't one of your Rex hosts yet.
- magi no longer understands the records 1.1.1 leaves behind: a move
  it was interrupted in, a port forward it started, and a tab record
  without the line that says whether magi created the Rex session.
  Settle interrupted moves and close forwards with 1.1.1 before
  updating. Otherwise magi refuses to move that session again until you
  remove its file from `~/.magi/moves`, opens a "ports" tab for that
  forward that can't follow it until you remove its file from
  `~/.magi/forwards`, and leaves that tab open when the session moves
  away.

Changes:

- magi runs on Rex. A moved session, a task and a project's services
  open in Rex: one Rex session per project group, with a tab per session
  or task named "<project> · claude" or "<project> · <kind> <id>".
  Services are splits of that tab. magi shows a new tab in your Rex
  app, which needs Remote Control turned on in Rex's Settings, under
  General. magi closes only the tabs it opened, and ends a Rex session
  it created only when that tab is its last.
- Machines are your Rex hosts. magi's scripts, copies, git and the
  watcher's stream still travel over key-based SSH, to the host's
  `ssh://` endpoint. A `:port` in it is passed to ssh as `-p`. A host
  without one can't be used, and magi points to `rex hosts edit`.
- `setup_machine` installs or updates Rex on a Linux machine after your
  yes, with `rex server install`: in `~/.local/bin`, with no sudo, kept
  running after you log out. On both machines it runs
  `rex skill setup --agent claude`, so a Claude session in Rex comes
  back after Rex restarts. On a Mac you install Rex yourself.
- Forwarded ports go through Rex. A session that moves away gets a tab
  "ports · <project>" in a `magi` Rex session on the machine it left.
  It forwards the ports in `.magi.toml` plus every port a program in the
  session's tab listens on, including servers Claude's tools start but
  not Claude Code's own, as Rex reports them: usually within seconds,
  up to a few minutes in an idle tab. Rex sees a program's ports on
  Linux only. Each port has its own Rex
  forward, listening on 127.0.0.1 only, so a new port doesn't interrupt
  the others. A port something here already accepts connections on at
  127.0.0.1 or ::1, including a server listening on every address, is
  skipped and checked again every 30 seconds. Rex only reports ports for
  programs it can see in the tab; a pane with no program reports none.
  The tab ends when the session's tab there closes or the session comes
  back. The watcher re-opens it as soon as Rex says it closed, waiting
  out the rest of 30 seconds when it re-opened a ports tab more recently
  than that, and within 30 seconds of Rex coming back after a restart,
  instead of checking every minute. It leaves it alone while Rex is
  quit here, and doesn't start Rex for it: a move made then forwards no
  ports, and says so. `uninstall` stops every forward.
- New `forward_ssh_agent` setting per machine, off by default: the
  tasks and moved sessions magi starts there get this machine's SSH
  agent through Rex (`rex forward ssh-agent`), so `git` and `ssh` there
  can use your keys without copying them. It needs Rex API revision 31
  there, which setup checks, and setup warns when the agent has no
  keys or there is none. A task waits up to 10 seconds for it before it
  starts; a moved session gets it a few seconds after its tab opens,
  and only while magi follows its ports there, since that is what
  notices the session ended.
- `setup_machine` checks that Rex's `claude` resume rule is in force on
  each machine. It only warns, and needs Rex preview.27 (API revision
  31) or newer, saying so when it's older.
- `setup_machine` no longer moves a throwaway session there and back,
  so it uses no Claude turns. It ends after its checks. That trial ran
  `claude -p`, which Claude Code records as a non-terminal session,
  and magi now moves only terminal sessions.
- When Claude Code isn't logged in to claude.ai on the other machine,
  `setup_machine` opens a "claude login" tab in a `magi` Rex session
  there, running `claude auth login --claudeai`, and shows it in your
  Rex app. Finish the sign-in in that tab, then ask Claude to set the
  machine up again, which removes the tab. Asking again before that
  shows the same tab. When an API key or another provider takes the
  place of the claude.ai login there, setup says what to remove.
- magi no longer uses Tailscale. The "relayed" badge is gone.
- A new session start hook records the Rex block a Claude session runs
  in, in `~/.magi/rex/<pid>`, and the watcher reads it instead of
  asking Rex about every pane every 30 seconds. The hook only reads
  `$REX_BLOCK` and doesn't call Rex, so it adds about 5 ms to a session's
  start. A session started before this version shows without its Rex
  tab until it is restarted.
- Opening, splitting, showing and closing Rex tabs each take one `rex`
  process instead of two to four. Two tabs this machine opens at once
  in a new project group share one Rex session.
- A session you archive or delete in the Claude app is ended once it is
  idle. Before, only its Remote Control link was dropped and the process
  kept running. A session you typed into afterwards stays. The watcher
  logs each one it ends.
- Sessions that ended but weren't reaped no longer stay in the list.
- In the menu bar app, a session in Rex opens in Rex, on this Mac or
  another machine, through Rex's AppleScript, so it doesn't need Rex's
  Remote Control setting. If macOS doesn't let magi control the app,
  an alert says where to allow it. A session in another terminal app
  on this Mac, such as
  iTerm, gets "Open in" with the app's name.
- Settings, General has a Machines section. It lists each Rex host as
  Reachable or Unreachable with its Rex version, and says how to set
  magi up on one that isn't. It reads `~/.magi/machines.json`, which the
  watcher writes every minute.
- The Settings window always opens in front.
- In `~/.magi`, `machines.json`, `forwards.lock`, `rex/` and `starts/`
  are new,
  `forwards/` and `tabs/` hold Rex ids, and forward records from 1.x
  are deleted when read. `moves.json` entries no longer hold the title,
  the step times or where the session runs.
- The menu bar app moves a session. Drag its row onto another machine's
  tile, or right-click the row and pick "Move to", or press ⌘M on the
  highlighted row. VoiceOver has a "Move to" action per machine. A tile
  that can't take the session is dimmed while you drag, and the menu
  gives the reason.
  It moves sessions started with `claude` in a terminal, Remote Control
  on or off, between any two of your machines. The app lists sessions
  in the Claude desktop app and children of `claude rc`, and opens
  them, but says they can't move.
- A session moves between two other machines through this Mac, from
  the app or with `move_session`. Neither machine needs SSH to the
  other, git objects and files pass through this Mac, and this Mac's
  checkout isn't touched. Such a move doesn't run the project's
  `.magi.toml` setup, since that is allowed per checkout on this Mac,
  but its forwarded ports follow it. From a git repository it copies
  only the secret files whose pattern both machines list in `secrets`.
  A folder that isn't a git repository goes whole, and the list names
  every file either machine's patterns match.
- Git objects go the same way in every move, task copy and task
  result: a pack streamed from `git pack-objects` on one machine into
  `git index-pack` on the other, with the refs written in one
  transaction. Before, a move used `git push` or `git fetch` over SSH,
  or a git bundle between two other machines, and a task's result came
  back with `git fetch`. A first copy of a repository is about 5%
  faster, a copy onto existing history about 10%. A shallow clone on
  either side gets only the history it lacks, and a full clone stays
  full when a shallow one is moved into it. A task's result still isn't
  written into a task branch you have checked out.
- `move_session` and the handoff skill refuse a session that isn't a
  terminal `claude` session, such as one in the Claude desktop app or a
  child of `claude rc`, or one whose Claude Code didn't record how it
  was started. Before, they moved it as a terminal session and its
  conversation went on in two places.
- After a drop the row becomes a card that lists what goes, with Cancel
  and Move. It shows on every move. A busy session moves when its turn
  ends, and Cancel is offered until the card says it's moving.
- Your yes is now bound to a fingerprint of the list. It covers the
  target, the session, the branch, the names of secret and untracked
  files, and whether the copy is 50 MB or more. If one of those changed
  between the list and the yes, such as a new secret file, nothing
  moves and you get the new list. Claude's yes is bound the same
  way: `move_session` returns a `digest` with the list and takes it back
  to move, and the handoff skill passes it as `magi arm --digest`.
- To move a session the app runs no ssh and no magi. It writes a
  request file to `~/.magi/requests`, and the watcher on this Mac reads it and does the
  move with the same code as `move_session`. A request holds no file
  names or text. If the app quits mid-move, the move goes on.
- The app picks up moves in progress after it relaunches.
- A move cut off by a watcher restart shows as interrupted until magi
  settles it.
- Live files gain `entrypoint`, how Claude Code says a session was
  started.
- The watcher log no longer names files when it takes a session back.
- Secret file names in the list are sorted, so the list reads the same
  on every machine.
- A move to another machine is checked before the session is stopped:
  tested Claude Code versions on both machines, where it goes, and that
  a checkout already there accepts the changes. Before, the session was
  stopped first, so a failure magi could have predicted cost it a turn.
- `setup_machine` waits for the old watcher to exit before it starts the
  new one. Before, launchd could refuse the start and leave the watcher
  stopped.
- `setup_machine` checks the magi plugin on the other machine with the
  `MAGI_VERSION` that Claude Code's user settings there set, if any.
  Before, the check could download a release there and point
  `~/.magi/bin/magi` at it.
- A move that was cut off and finished after this Mac was renamed now
  labels the other machine's copy with the new name. Before, its
  transcript and marker there kept the old one.
- A move refused before it starts, such as for a session that doesn't
  exist, no longer starts its message with `inspect:`.
- A root that is itself a symlink, such as `~/code` pointing at
  `~/Developer`, now finds the clones under it. Before, magi found none
  there and made a new clone.

## 1.1.1, 2026-11-23

- A card's list now has a breadcrumb for a header, such as
  "Felipes-MacBook-Pro › Memory". A click on the machine's name goes
  back to its monitor, and Escape still steps back one level. The back
  button is gone.
- The app uses less memory while you switch between monitors: the
  cards' small charts are drawn without Swift Charts and look the same.
- Stopping a session no longer fails with `the session on this machine
  didn't stop` on a host that never reaps exited processes, such as a
  container started without `--init`. That error made a move or its
  cleanup fail.

## 1.1.0, 2026-11-23

- In a machine's monitor, a click on a card opens its list: processes
  for CPU and for memory, volumes for disk, interfaces with their rates
  for network, and sensors for temperature on Linux. Each list shows up
  to 8, the busiest, largest or hottest first. A process that belongs
  to a session shows the session's title, and a click opens it. Memory
  also shows a bar split into its parts. The back button or Escape
  steps back one level.
- The menu bar icon is smaller. The Show Waiting Count setting is gone:
  a waiting session shows as the icon's badge, an orange dot with Color
  the Badge on.
- The Disk card's used space is now the disk's size minus what's
  available, so it counts space the system reserves and matches the
  volume list.
- Opening a session no longer hangs when the Mac is busy.
- Releases are signed from a GitHub environment that only `v*` tags can
  use.

## 1.0.1, 2026-11-21

- A notification now shows the app the session runs in as its picture:
  the Claude desktop app, Rex or Ghostty, or a terminal symbol for
  anything else. A session magi can't open shows none.

## 1.0.0, 2026-11-21

The first stable release. [docs/support.md](docs/support.md#versions)
lists what now stays the same until 2.0. No 0.10.0 was published.

The menu bar app, new, for macOS 26 and later.

- It lists the sessions on all your machines, the ones waiting on you
  first, each with Claude's question. A click on a row opens the session
  where it runs: the Claude desktop app, Rex, Ghostty, Terminal, a tmux
  pane, or its Remote Control link.
- A notification when a session starts waiting on you. A click on it
  opens the session. An optional sound.
- A monitor per machine: CPU, memory, temperature, disk and network over
  the last hour, each session's CPU and memory, uptime, and whether the
  machine is on battery or reached through a Tailscale relay.
- Settings has General, Notifications and Monitor tabs, with Open at
  Login, a waiting count next to the icon, and the monitor's modules and
  their order.
- "Set up magi" on a Mac installs it in `/Applications`, and
  `setup_machine` without a machine sets up only this Mac. The watcher
  keeps the app at magi's version. It is signed with magi's own
  certificate and isn't notarized.

The plugin.

- You install magi by adding the plugin in Claude Code. Its launcher
  downloads the release binary for its version and checks its SHA-256.
  The install script is gone.
- Nobody types magi commands. `init`, `try`, `doctor`, `move`, `pull` and
  `status` became the tools `setup_machine`, `move_session`, `status`,
  `unpark`, `allow_project` and `uninstall`.
- `move_session` moves another session in either direction, a quit one
  included. A pull now carries folder trust and runs the project's setup
  and services, as a push does.
- A session can be handed back to a laptop that takes no incoming SSH,
  through `magi watch` on the laptop.
- Before a move, magi lists what goes across. Claude asks you first when
  secret files, untracked files, or 50 MB or more would go.
- `exclude` now applies to untracked files in a git repository. The
  default `exclude` and `secrets` apply when the config has none.
- You approve a project's `.magi.toml` in a dialog Claude Code shows, for
  that file's SHA-256 only.
- A delegated Claude doesn't get the tools that are your call.
- magi refuses to move a session when Claude Code on either machine is a
  version its tests haven't passed with.
- Every move writes a journal, and magi settles a move that was cut off
  on its own. It never deletes a folder or a transcript.
- `magi watch` writes each machine's load, CPU, memory, disk,
  temperature and network, and each session's state, CPU, memory and
  where it runs, to `~/.magi/live/<machine>.json`, with the last hour of
  readings.
- Claude offers magi by itself for slow builds and tests, and for work
  that needs another operating system.
- A move's result gives the Remote Control link and each step's time.
  `sessions` opens with the sessions waiting on you.
- The nightly is a GitHub Actions workflow on Ubuntu and macOS runners. A
  release publishes only after CI passes on macOS, Ubuntu and Alpine,
  and it builds and signs the menu bar app.
- Removed Codex support, Rex and the `magi-overview` program. magi moves
  Claude Code sessions only, and tmux is the only launcher. An old config
  with a `codex` key still loads.

Fixed.

- Stopping a session could take the whole tmux server down, and on macOS
  could stop nothing.
- A busy session never moved, because the move held the lock the Stop
  hook needed.
- `magi arm` armed the move even when it couldn't read what goes.
- A pull failed after the session had already moved when its Remote
  Control link was slow.
- An edit made in the same second as the last git index write could be
  left out of a copy.
- Unpacking a copy could write through a symlinked folder or stop
  halfway.
- The `diff` tool failed for sessions on other machines, and an orphaned
  watch loop could be left running.

## 0.9.1, 2026-11-18

Hand back finds the machine you meant from part of its name. A delegated
Claude keeps going after one denied command.

## 0.9.0, 2026-11-18

The program became `magi`. A session can be handed back from the machine
it moved to, and handoffs work in tmux as well as in Rex.

## 0.8.0, 2026-11-18

cielago, the handoff tool, became part of magi. A background Claude's
changes are applied to your working tree when it comes back.

## 0.7.0 and 0.7.1, 2026-11-17

magi got a command-line client and an MCP server, and Claude can send
work to the machine that fits. 0.7.1 was tested with Claude Code 2.1.326.

## 0.1.0 to 0.5.0, 2026-11-14 and 2026-11-15

The first releases were a live viewer of your machines and coding agents
in a Rex pane.
