# Support

magi moves Claude Code and Codex sessions between machines that run
macOS or Linux, and Claude Code and Codex can both use its tools. The
machines are your Rex hosts, and the copies travel over your own SSH.

## What works

| From | To | Status | Tested by |
|---|---|---|---|
| macOS | Linux | Supported | CI suite, nightly, manual move |
| Linux | macOS | Supported | CI suite, nightly, manual move |
| Linux | Linux | Supported | CI suite on Ubuntu and Alpine, nightly on Ubuntu. No real two-machine run |
| macOS | macOS | Supported | CI suite and nightly on macOS. No real two-machine run |
| WSL or native Windows | any, or the reverse | Not supported. `setup_machine` refuses WSL | Not tested |

Release builds exist for macOS and Linux on arm64 and amd64. The
[README](../README.md#install) lists what each machine needs. Rex needs
API revision 24 or newer (preview.25 or newer) on every machine, your
laptop included, and Claude Code needs its claude.ai login. A session
moves only between machines that have its agent. magi accepts
the Claude Code versions in `remote/tested.json`, from the oldest
supported to the newest the nightly passed with, and the same for Codex
and Antigravity. The nightly has no Codex login, so it raises the Codex
range on the contract tests that need no model. They cover magi's Codex
plugin, how Codex starts magi, and how magi finds, archives, unarchives
and names a thread and carries its project's trust, not a delegate or a
thread in Codex's terminal UI. It has no Antigravity login either, so
the Antigravity range rests on two such tests: magi's queries run
against the summary database a logged-out `agy` creates, and `agy`
installs magi's plugin and finds its MCP server and skill and no hooks.
They don't cover a conversation's own database, whether agy holds its
lock while a conversation is open, a delegate or a move.
`TestCodexDelegateNamesItsThreadAndContinuesIt`
needs one and runs by hand with a logged-in Codex (`go test -tags
contract -run TestCodexDelegate` in `remote/`), and
`TestAntigravityDelegateNamesItsConversationAndContinuesIt` the same way
with a logged-in `agy` (`-run TestAntigravityDelegate`).
`setup_machine` warns about a Codex or Antigravity outside its range
without refusing it.

The menu bar app needs macOS 26 or later, on Apple silicon or Intel. It
is built and tested on macOS 27, and hasn't run on macOS 26. It opens a
session where it runs. A Claude desktop app session opens there. A
session in Rex, on this Mac or another machine, opens in Rex. A
session in another
terminal app on this Mac gets "Open in" with the app's name: Ghostty
and Terminal bring the session's window to the front, and other apps
come to the front as an app. Any other session opens through its Remote
Control link.

- **The CI suite** runs magi's Go tests on every push to `main`, every
  pull request and before a release, on macOS, Ubuntu and Alpine with
  BusyBox tools. The tests move sessions between two home folders on one
  machine with a stand-in for `ssh`, `claude`, `codex` and `rex`. They kill the hook at
  each step of a move and cut the connection. A macOS job builds the
  menu bar app and runs its tests.
- **The nightly** installs the newest Claude Code on an Ubuntu and a
  macOS runner and runs three contract tests against it. They check that
  Claude Code records a live session where magi reads it, resumes a
  transcript magi moved, and runs its hooks as magi expects. On Ubuntu
  it also installs the newest Rex preview and runs magi's Rex scripts
  against a throwaway Rex server, and installs the newest Codex. Codex's
  contract tests check, with no model call and no login, that Codex
  installs magi's plugin from this checkout with its handoff skill and
  none of the Claude Code plugin's hooks, that the plugin's launcher
  runs its own version from Codex's copy, and that Codex starts magi in
  the thread's folder with the variables the plugin lists, for a
  `codex exec` thread. With a `codex exec` thread whose turn can't
  reach a model, they also check that magi finds the thread and sees
  Codex hold it, that Codex refuses to archive it until it lets go, and
  that magi then archives, unarchives and names it, and finds the
  archived file where Codex says it is. A thread in Codex's terminal
  UI, under its shared daemon, isn't tested there. When
  both runners pass, it raises the newest tested versions. When one
  fails, it opens an issue.
- **The manual move** is moving a real terminal session from a Mac to
  a Linux server and back before a release.

## Measured

These are real runs on the owner's Mac and Linux server on 20 November
2026. They are one person's numbers on two machines, not a benchmark.
Everything in this section was measured before magi moved to Rex, and
none of it has been measured since.

| What | Result |
|---|---|
| Handoff, Mac to Linux, small project | 2.8 to 3.0 s |
| Hand back, Linux to Mac | 2.8 to 3.0 s |
| Stop hook killed with `SIGKILL` during the copy | The watcher settled the move within a minute. The session stayed live on the Mac |
| SSH frozen during the copy | The handoff gave up after about 100 s and the session kept running on the Mac. magi settled the move 40 s after the connection came back |
| A 300 MB untracked file over a 2.7 MB/s link | The copy didn't fit the 80 s budget, and the session stayed where it was |

Idle cost on the Mac, over five minutes on 21 November 2026 with the
menu bar app's panel closed, one other machine set up and Claude
sessions running on the Mac. CPU is seconds of CPU time in those 300 seconds, and memory is
the footprint macOS reports.

| What | CPU seconds | Of one core | Memory |
|---|---|---|---|
| The menu bar app | 0.054 | 0.018% | 46.1 MB |
| The `magi watch` program | 0.081 | 0.027% | 10.0 MB |
| The commands `magi watch` ran | 0.821 | 0.27% | |
| The watch loop for the Mac, with the commands it ran | 2.298 | 0.77% | 1.8 MB |
| The SSH connection to the other machine | 0.000 | 0% | 2.3 MB |

The watcher's parts add up to 3.2 CPU seconds, 1.07% of one core. The
numbers come from `proc_pid_rusage`, read every 30 seconds, which also
counts the commands a process ran and waited for. The app woke 133
times, about once every two seconds.

Since 1.1 the watch loop runs a few more short commands on each stats
tick, for the monitor's lists. Two ten-minute runs side by side on the
Mac measured the watcher at 0.88% of one core before and 0.90% after,
which is within noise. Each stats line grew from about 165 bytes to
about 1 KB, once every 32 seconds or so. The table above is from before
that change.

Since the move to Rex the watch loop also reads the end of a transcript
for an idle session with no Remote Control link. The watcher on the Mac
runs two kinds of `rex` command every minute, and keeps one
`rex events --all` running to re-open port forwards. Each moved
session's ports follower keeps one `rex events` for its session. None
of that is in the numbers above.

The watch loop on Linux used 0.24% of one core and 2.1 MB over ten
minutes on 20 November 2026, before it read CPU, temperature and
network, and before the lists. It hasn't been measured since.

## Known limits

- No CI job moves a session between two real machines, and Linux to Linux
  and Mac to Mac have never run that way.
- The `magi` program isn't signed. The launcher's checksum comes from
  the same release as the binary.
- The menu bar app is signed with magi's own certificate and isn't
  notarized. A copy downloaded with a browser is blocked by macOS, and
  some managed Macs block it however it arrives.
- Installing the app needs an administrator account. The install hasn't
  run on a new Mac account or a standard one, and no update has come
  through a published release yet.
- The app has no Time Sensitive notifications, so a Focus holds them
  back.
- Of Claude Code sessions, magi moves only those started with `claude`
  in a terminal, which report the `entrypoint` `cli`. A session that
  isn't running is judged by its transcript, and one with no
  `entrypoint` is refused too. magi refuses a session in the Claude
  desktop app and a child of `claude rc`, which reports `sdk-cli`, and
  it won't move them later either.
- A move between two other machines goes through this Mac. It doesn't
  run the project's `.magi.toml` setup. From a git repository it copies
  only the secret files whose pattern both machines list. A folder that
  isn't a git repository goes whole, and the list names every file
  either machine's patterns match.
- magi moves a Codex thread a person started in Codex's terminal UI and
  kept in one rollout file. It refuses a fork, a rewind, a compressed
  history, a thread from `codex exec`, an editor or the ChatGPT app,
  and one Codex started itself, such as a subagent. A thread the ChatGPT
  app, an editor or `codex exec` has open moves only once it's closed
  there.
- magi moves an Antigravity conversation only while agy has it open in a
  terminal, since agy doesn't record which folder a conversation last
  ran in. It doesn't move a conversation in the Antigravity desktop app,
  which magi can't quit. Rex has no resume rule for agy, so a moved
  conversation doesn't come back after Rex restarts: run
  `agy --conversation <id>` in its folder there.
- Codex's terminal UI runs threads in a background server it shares
  between windows, so nothing tells magi which terminal shows a thread,
  unless magi opened that tab when it moved the thread. A click on such
  a thread on this Mac opens it in the ChatGPT app, when that app is
  installed. The app shows its history but can't continue it while
  Codex runs it elsewhere. Started with `codex --no-daemon`, or
  with options that keep Codex out of its background server, such as
  `--profile`, a thread runs in its terminal's own process, as a Claude
  Code session does: the menu bar app shows its terminal and opens it. Once the
  turn is over, a move quits that Codex the way you would, by pressing
  Ctrl-C in its Rex pane until it exits, at most five times in all. The
  first press clears an unsent draft, which Codex keeps in its message
  history there, so Up brings it back. Codex doesn't handle signals, so
  magi doesn't offer to move such a thread when its Codex runs outside
  Rex, and stops when another program is in front of its pane, such as
  tmux, when its pane is gone, or when that Codex also has another of
  your threads open, which quitting it would close; quit it there first.
  Codex keeps a thread you switched away from open for about a minute. A
  request to take such a thread back is dropped when another program or
  an editor is in front, its pane is gone or it doesn't quit, and tried
  again a minute later otherwise. magi doesn't press while you edit a
  message in an external editor, and asks you to quit Codex yourself. It
  waits while one of that Codex's subagents is in a turn. A side
  conversation that is running on screen has its turn interrupted by the
  first press, and the next quits Codex; one running out of sight makes
  Codex ask whether to stop it instead of quitting, and magi's presses
  open and close that question until it gives up after five; answer it
  there. A prompt given on the command line without `--` before it,
  whose first word is a Codex command, such as `codex "review this"`,
  makes magi take that Codex for `codex review`.
- A Codex thread hands itself off when the turn that armed the handoff
  ends. magi adds no hooks to Codex, so it waits for that turn itself,
  checking every 2 seconds. If you interrupt that turn, start another
  before it moves, or quit the thread while the turn runs, the handoff
  is dropped, and so is a request to be taken back. A handoff whose turn
  runs past 30 minutes is dropped too. A dropped handoff, one that fails
  after the turn, and a hand-back the other machine refused show in
  `status` here or in the other machine's watcher log, rather than in
  the thread, and the thread keeps running where it was.
- A moved Codex thread has no Remote Control link. Its goals, pins,
  queued messages and drafts stay behind, and so do its subagents'
  threads, archived.
- Where a Codex thread leaves, magi ends every `codex resume` of that
  thread there. A Codex window that shows the thread some other way,
  such as the one it was started in, stays open saying the thread was
  archived. Don't press U there: that unarchives the old copy.
- The menu bar app opens a moved Codex thread in the Rex tab magi
  started for it. A thread you resumed yourself has nowhere to open, and
  if you close magi's tab and resume the thread in another terminal on
  that machine, the app still points at the closed tab until the thread
  moves again.
- If Codex on the other machine hasn't trusted Rex's hook yet, a moved
  thread waits in its tab for you to review it ("Hooks need review"),
  and the move can time out waiting for it to start. Codex asks once.
- If you set `CODEX_HOME`, set it where magi's SSH commands read it:
  `~/.zshenv` for zsh, or `~/.bashrc` before its interactive guard for
  bash. Otherwise magi looks in `~/.codex`.
- When Codex on the other machine still records the thread but its
  rollout file is gone, magi can't check that copy for turns the moving
  one lacks, and writes the moving thread in its place.
- magi never writes over a copy of a Codex thread that has turns the
  moving one lacks, such as the copy left on a machine after a move
  there was undone, or one Codex compressed. If you don't need those
  turns, `codex delete <thread id>` on that machine removes that copy.
- A Codex session can take a little over 30 seconds to show after it
  starts or to go after it ends, and one waiting on the user shows as
  busy until its turn ends. On a Mac, a thread counts as running while
  any process has its lock file open, since macOS doesn't say who holds
  a lock.
- A machine needs at least one of Claude Code, Codex and Antigravity,
  and the config keys `claude`, `codex` and `agy` are each optional. A
  delegate runs Codex only on a machine where `setup_machine` found it,
  so a machine set up before Codex was installed needs `setup_machine`
  again. A delegated Codex
  there has magi's read-only tools only once `setup_machine` has run
  with this release.
- Codex upgrades magi's plugin from its marketplace on its own when it
  starts, and `setup_machine` upgrades it on the machine it sets up.
  On a machine with only Codex, magi's binary in `~/.magi/bin` changes
  only when that plugin does.
- Codex's shell can't run `magi wait` or `magi tasks wait`, so a Codex
  session checks on tasks with `task_status` and on sessions with
  `sessions`.
- For a thread in Codex's terminal UI, magi runs under Codex's shared
  daemon and gets the environment of the terminal that started it
  (under `codex --no-daemon`, the environment of its own terminal). An
  SSH agent from a terminal that's gone doesn't answer, and magi says so
  when `ssh` fails; `codex app-server daemon stop`, then starting Codex
  from a terminal whose agent works, fixes it. magi under Codex never
  forwards this machine's SSH agent, for work it sends or sessions it
  moves, even with `forward_ssh_agent`.
- A session `session_elsewhere` starts from Codex has no Remote Control
  link, and asks once to trust each new copy of the project. It may not
  come back after Rex restarts. A delegated Codex's commands have no network
  access, and `permission_mode` and `allowed_tools` are refused for it.
- For a busy session moved from the app, the watcher waits up to 30
  minutes for its turn to end.
- If the session on the other machine starts a turn just before a move
  to this Mac stops it, the stop waits for that turn to end, up to
  another 30 minutes.
- A queued move can be overtaken by a newer one.
- Moving from the app has run between a Mac and a Linux server, in both
  directions. A drag between two other machines has run only in the CI
  suite.
- iTerm2 and other terminal apps get "Open in" with the app's name, and
  come to the front as an app, not at the session's window.
- A new tab from a move or task shows in your Rex app only when Remote
  Control is on in Rex's settings. A click on the session in the menu
  bar app opens it either way. If Rex no longer has that tab, or Rex on
  that machine can't be reached, the click opens the session the way it
  would without Rex: its Remote Control link, or the terminal app it
  runs in.
- On a Mac, magi doesn't install Rex. You do.
- The nightly depends on one Claude account, and only raises the newest
  tested version. The list of failing versions is edited by hand.
- On macOS, per-session CPU misses a child process that started and
  exited between two samples. Linux counts it.
- The monitor's lists refresh about every 30 seconds, and a process's
  CPU is its average over that time. On a Mac the CPU card's figure is a
  1-second sample, so the two can differ during a burst.
- On Linux a process's name is the kernel's, cut at 15 characters.
- On Linux the volume list leaves out network and FUSE filesystems. It
  keeps `fuseblk`, such as an NTFS disk. It leaves out squashfs, which
  snaps use, and overlay. It keeps one mount per device, so a btrfs
  subvolume such as `/home` shows as `/`.
- Disk temperatures from `drivetemp` aren't read, so disks can spin
  down.
- The temperature list is Linux only. macOS gives no sensor readings
  without root, so on a Mac that card opens no list.
- If the watcher is killed outright, the files in `~/.magi/live` keep
  their last content. A reader treats a `heard` time older than about 40
  seconds as the machine not answering.

## Versions

The plugin's version is the version of everything, and a release tag
must match it. Until 1.0, any release can change anything. 1.x promised
to keep the config key `ssh` and the live file's `tmux` and `relayed`
fields, and the `ssh` input of `setup_machine` as it was. Those promises
ended with the release that moved magi to Rex, and the
[CHANGELOG](../CHANGELOG.md) lists what broke. A 2.x release keeps these
the same, and breaking one needs the major version after it.

- What you ask for. "Hand this off to" and "hand this back" move the
  session you are in, a failed move leaves it running where it was, and
  the copy it left refuses new messages. The agent still asks first,
  and a `.magi.toml` runs nothing until you approve it.
- The tools' names and existing inputs. A delegated Claude or Codex
  keeps getting only `machines`, `sessions`, `diff` and `task_status`.
- The magi plugin for Codex, and the `magi mcp --harness codex` server
  it declares. The `ssh` input
  of `setup_machine` is only used for a machine that isn't one of your
  Rex hosts yet.
- The config keys `local_roots`, `exclude`, `claude`, `codex`,
  `roots`, `secrets`, `max_agents`, `min_free_memory`, `quiet_hours`
  and `forward_ssh_agent`, and
  `setup`, `services` and `ports` in `.magi.toml`. Each `[hosts.<name>]`
  is the label of a Rex host. A key magi no longer uses is ignored.
- The fields of `~/.magi/live/<machine>.json`, which can gain new ones.
  `ssh` is the SSH destination from the Rex host's endpoint. A
  session's `rex` field holds its Rex `block` id. Its
  `entrypoint` field is how Claude Code says the session was
  started, such as `cli` for the `claude` command. Its `refusal`
  field, when present, says why magi won't move the session. Its
  `harness` field names the agent, `claude` or `codex`, and `product`
  is that agent's name to show. `measured` is false for a session magi
  reads no process for, such as a thread Codex's background server runs
  or a subagent Codex started, whose `cpu` and `memoryMB` are then 0.
- The lines of `~/.magi/handoffs.jsonl`, which can gain new fields and
  new kinds, such as `failed` for a handoff that didn't happen.

Anything else can change in any release. That includes message wording,
time budgets, the magi program's own arguments, the menu bar app's look
and settings, the other files in `~/.magi`, the default `exclude` and `secrets`, and which Claude Code
versions magi accepts. Run the same magi version on machines that work
together. Claude Code's session files and hooks aren't documented
interfaces, so a new Claude Code can break a move. magi then refuses that
version until a fix is out.
