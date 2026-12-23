# Support

magi moves your coding agent's sessions between machines that run
macOS or Linux, and your agent can use its tools. The machines are
your Rex hosts, and the copies travel over your own SSH.

## What works

| From | To | Status | Tested by |
|---|---|---|---|
| macOS | Linux | Supported | CI suite, nightly, manual move |
| Linux | macOS | Supported | CI suite, nightly, manual move |
| Linux | Linux | Supported | CI suite on Ubuntu and Alpine, nightly on Ubuntu. No real two-machine run |
| macOS | macOS | Supported | CI suite and nightly on macOS. No real two-machine run |
| WSL or native Windows | any, or the reverse | Not supported. `setup_machine` refuses WSL | Not tested |

Release builds exist for macOS and Linux on arm64 and amd64. The
[README](../README.md#install) lists what each machine needs. Every
machine, your laptop included, needs Rex 1.0 or newer (API revision 31),
and Claude Code needs its claude.ai login. A session moves only between
machines that have its agent. magi accepts the agent versions in
`remote/tested.json`. `setup_machine` warns about a Codex or Antigravity
outside its range but doesn't refuse it.

The menu bar app needs macOS 26 or later, on Apple silicon or Intel. It
is built and tested on macOS 27, and hasn't run on macOS 26. It opens a
Claude desktop app session in that app, and a Rex session in Rex. For a
session in another terminal app on this Mac it shows "Open in" with the
app's name: Ghostty and Terminal bring the session's window to the
front, and other apps such as iTerm2 come to the front as an app. Any
other session opens through its Remote Control link.

- **The CI suite** runs magi's Go tests on every push to `main`, every
  pull request and before a release, on macOS, Ubuntu and Alpine with
  BusyBox tools. The tests move sessions between two home folders on one
  machine, with stand-ins for `ssh`, `claude`, `codex` and `rex`. They
  kill the hook at each step of a move and cut the connection. A macOS
  job builds and tests the menu bar app.
- **The nightly** checks the newest Claude Code on Ubuntu and macOS, and
  on Ubuntu the newest Rex preview and Codex. When both pass, it raises
  the newest tested versions. When one fails, it opens an issue. It uses
  one Claude account, and failing versions are listed by hand.
- **Codex and Antigravity** have no login in the nightly, so their
  tests call no model of theirs. They don't cover a delegate, or a move
  of a thread in Codex's terminal UI or of an Antigravity conversation.
  The delegate tests run by hand with a logged-in agent:
  `go test -tags contract -run TestCodexDelegate` or
  `-run TestAntigravityDelegate` in `remote/`.
- **The manual move** is moving a real terminal session from a Mac to
  a Linux server and back before a release.

## Which sessions move

magi moves the sessions you start in a terminal: `claude` for Claude
Code, `codex` for Codex, `agy` for Antigravity. Start Claude Code in a
Rex pane with `claude --remote-control`, and you can also continue it in
the Claude app and on your phone. Codex and Antigravity have no such
link.

Sessions in the Claude desktop app, under `claude rc`, in the ChatGPT
app or in the Antigravity app stay where they are: the menu bar app
lists and opens them, but doesn't move them.

## Measured

Real runs on the owner's Mac and Linux server on 20 November 2026,
before magi moved to Rex. One person's numbers, not a benchmark.

| What | Result |
|---|---|
| Handoff, Mac to Linux, small project | 2.8 to 3.0 s |
| Hand back, Linux to Mac | 2.8 to 3.0 s |
| Stop hook killed with `SIGKILL` during the copy | The watcher settled the move within a minute. The session stayed live on the Mac |
| SSH frozen during the copy | The handoff gave up after about 100 s and the session kept running on the Mac. magi settled the move 40 s after the connection came back |
| A 300 MB untracked file over a 2.7 MB/s link | The copy didn't fit the 80 s budget, and the session stayed where it was |

Idle cost on the Mac over five minutes on 21 November 2026, with the
menu bar app's panel closed, one other machine set up and Claude
sessions running. Memory is the footprint macOS reports.

| What | CPU seconds of 300 | Of one core | Memory |
|---|---|---|---|
| The menu bar app | 0.054 | 0.018% | 46.1 MB |
| The `magi watch` program | 0.081 | 0.027% | 10.0 MB |
| The commands `magi watch` ran | 0.821 | 0.27% | |
| The watch loop for the Mac, with the commands it ran | 2.298 | 0.77% | 1.8 MB |
| The SSH connection to the other machine | 0.000 | 0% | 2.3 MB |

The watcher's parts add up to 3.2 CPU seconds, 1.07% of one core. The
app woke 133 times, about once every two seconds.

The monitor's lists, added in 1.1, moved the watcher from 0.88% to 0.90%
of one core, within noise. The `rex` commands and `rex events`
followers the watcher runs since the move to Rex haven't been measured.

On Linux the watch loop used 0.24% of one core and 2.1 MB over ten
minutes on 20 November 2026, before the monitor's lists and readings.

## Known limits

- The `magi` program isn't signed. The launcher's checksum comes from
  the same place as the binary. The menu bar app is signed with magi's
  own certificate and isn't notarized. macOS blocks a copy downloaded
  with a browser until you click Open Anyway in System Settings, Privacy
  & Security, and some managed Macs block it however it arrives.
- Installing the app needs an administrator account. The install hasn't
  run on a new Mac account or a standard one. On a Mac, magi doesn't
  install Rex. You do.
- The app has no Time Sensitive notifications, so a Focus holds them
  back.
- magi moves only Claude Code sessions started with `claude` in a
  terminal, never one in the Claude desktop app or a child of
  `claude rc`.
- A move between two other machines goes through this Mac and doesn't
  run the project's `.magi.toml` setup. From a git repository it copies
  only the secret files whose pattern both machines list. A folder that
  isn't a git repository goes whole.
- magi moves a Codex thread a person started in Codex's terminal UI. It
  refuses a fork, a rewind, a compressed history, a subagent, and a
  thread from `codex exec`, an editor or the ChatGPT app. A thread one
  of those has open moves once it's closed there.
- magi moves an Antigravity conversation only while agy has it open in a
  terminal, not in the Antigravity desktop app. A moved conversation
  comes back after Rex restarts if you added the resume rule setup
  shows. One started as plain `agy` doesn't.
- Codex's terminal UI runs threads in a shared background server, so
  magi can't tell which terminal shows a thread it didn't open itself.
  A click on one opens the ChatGPT app, if installed, which can't
  continue it while Codex runs it elsewhere.
- A thread started with `codex --no-daemon` or `--profile` runs in its
  own terminal. A move quits it with Ctrl-C in its Rex pane after the
  turn, and Up brings back an unsent draft. magi won't move it outside
  Rex, behind another program such as tmux, or while that Codex has
  another of your threads open. If Codex is in an external editor or
  asking about a side conversation, finish there first.
- A prompt such as `codex "review this"`, whose first word is a Codex
  command and has no `--` before it, makes magi take that Codex for
  `codex review`.
- A Codex handoff happens when the turn that asked for it ends. If you
  interrupt or quit that turn, start another, or it runs past 30
  minutes, the handoff is dropped. A dropped or failed handoff shows in
  `status` or the other machine's watcher log, and the thread keeps
  running where it was.
- A moved Codex thread has no Remote Control link. Its goals, pins,
  queued messages, drafts and subagents stay behind. A Codex window
  still showing it there says it was archived. Don't press U there: that
  unarchives the old copy.
- The first time Codex on a machine sees Rex's hook, a moved thread
  waits for you to review it ("Hooks need review"), and the move can
  time out.
- If you set `CODEX_HOME`, set it where magi's SSH commands read it:
  `~/.zshenv` for zsh, or `~/.bashrc` before its interactive guard for
  bash. Otherwise magi looks in `~/.codex`.
- magi never writes over a copy of a Codex thread that has turns the
  moving one lacks. If you don't need those turns, `codex delete
  <thread id>` on that machine removes that copy.
- A Codex session can take a little over 30 seconds to show up or go
  away. One in the ChatGPT app, an editor or `codex exec`, or started
  with `codex --no-daemon` outside a Rex pane, shows as busy while it
  waits on you, until its turn ends.
- A machine needs at least one of Claude Code, Codex and Antigravity.
  Run `setup_machine` again on a machine set up before Codex was
  installed, or before this release, so delegates can run Codex there
  with magi's read-only tools.
- magi under Codex uses the SSH agent of the terminal that started
  Codex. If that terminal is gone, `ssh` fails and magi says so. Run
  `codex app-server daemon stop`, then start Codex from a working
  terminal. magi under Codex never forwards this machine's SSH agent,
  even with `forward_ssh_agent`.
- A session `session_elsewhere` starts from Codex has no Remote Control
  link, asks once to trust each new copy of the project, and may not
  come back after Rex restarts. A delegated Codex has no network
  access, and `permission_mode` and `allowed_tools` are refused for it.
- A move of a busy session waits up to 30 minutes for its turn to end.
  A session that starts a turn just as a move to this Mac stops it can
  add another 30. A queued move can be overtaken by a newer one.
- Moving from the app has run between a Mac and a Linux server, both
  ways. A drag between two other machines has run only in the CI suite.
- A new tab from a move or task shows in your Rex app only when Remote
  Control is on in Rex's settings.
- The monitor's lists show 30-second CPU averages, while a Mac's CPU
  card shows a 1-second sample. On macOS, per-session CPU misses
  short-lived child processes.
- On Linux, process names are cut at 15 characters. The volume list
  skips network, FUSE (except `fuseblk`), squashfs and overlay mounts,
  and shows a btrfs subvolume such as `/home` as `/`. The temperature
  list is Linux only, and skips `drivetemp` disks so they can spin down.
- If the watcher is killed, `~/.magi/live` keeps its last content. Treat
  a `heard` time older than about 40 seconds as the machine not
  answering.

## Versions

The plugin's version is the version of everything, and a release tag
must match it. The menu bar app updates on its own, so for a while it
can be on another version than the plugin. An app and a plugin of the
same major version, from 3.2 on, work together. Before 1.0, any release
could change anything. 1.x promised the config key `ssh`, the live
file's `tmux` and `relayed` fields, and the `ssh` input of
`setup_machine`. Those promises ended when magi moved to Rex, and the
[CHANGELOG](../CHANGELOG.md) lists what broke. 3.0 dropped the live
file's `entrypoint` field. A 3.x release keeps these the same, and
breaking one needs the next major version.

- What you ask for. "Hand this off to" and "hand this back" move the
  session you are in. A failed move leaves it running where it was, and
  the copy it left refuses new messages. The agent still asks first,
  and a `.magi.toml` runs nothing until you approve it.
- The tools' names and existing inputs. A delegated agent keeps getting
  only `machines`, `sessions`, `diff` and `task_status`.
- The magi plugins for Codex and Antigravity, and the
  `magi mcp --harness codex` and `magi mcp --harness agy` servers they
  declare. The `ssh` input of `setup_machine` is only used for a machine
  that isn't one of your Rex hosts yet.
- The config keys `local_roots`, `exclude`, `claude`, `codex`, `agy`,
  `roots`, `secrets`, `max_agents`, `min_free_memory`, `quiet_hours`
  and `forward_ssh_agent`, and `setup`, `services` and `ports` in
  `.magi.toml`. Each `[hosts.<name>]` is the label of a Rex host. A key
  magi no longer uses is ignored.
- The fields of `~/.magi/live/<machine>.json`, which can gain new ones.
  `ssh` is the SSH destination from the Rex host's endpoint. A session's
  `rex` field holds its Rex `block` id, and `refusal`, when present,
  says why magi won't move it. `harness` names the agent, `claude`,
  `codex` or `agy`, and `product` is its name to show. `measured` is
  false for a session magi reads no process for, such as a thread
  Codex's background server runs or a subagent Codex started, whose
  `cpu` and `memoryMB` are then 0.
- The lines of `~/.magi/handoffs.jsonl`, which can gain new fields and
  new kinds, such as `failed` for a handoff that didn't happen.

Anything else can change in any release, including message wording,
time budgets, the magi program's own arguments, the menu bar app's look
and settings, the other files in `~/.magi`, the default `exclude` and
`secrets`, and which agent versions magi accepts. Run the same magi
version on machines that work together. The files where each agent keeps
its sessions aren't documented interfaces, so a new agent version can
break a move. magi then refuses that version until a fix is out.
