# Changelog

What changed in each version of magi.
[docs/support.md](docs/support.md#versions) says what a version number
promises.

## Unreleased

- Welcome has checkmarks for picking machines instead of switches, and a long
  list fades out at the bottom, so you can tell that it scrolls.
- With four or more picked, it shows a shorter request. Copy still names them
  all. A machine that's been set up drops out of it.
- The Software Update window stays on the screen when it grows to show what's
  new.

## 3.3.1, 2026-12-24

- The menu bar panel keeps a gap from the right edge of the screen.

## 3.3.0, 2026-12-24

A new welcome for the menu bar app, and stats that stay in view.

- The first time you open this version, you throw a boomerang and it builds
  three machines on its way round, with music and sound. See it again from
  Welcome in Settings.
- Welcome lists the machines in your SSH config, ones on public domains
  last. Pick some and copy the request that has your coding agent set them up.
- It then shows the menu bar panel with example sessions: one that needs you,
  one moving to another machine, and a machine's stats.
- On a machine's page, only the sessions scroll. Its stats stay in view, unless
  fewer than four sessions would fit below them.

## 3.2.3, 2026-12-23

The menu bar panel stands out more from what's behind it, and opening a
machine is smoother.

- A list with more below fades out at the bottom edge of the menu bar
  panel, so you can tell that it scrolls.
- What's behind the menu bar panel is softly blurred, and a click between the
  panel and the machines no longer reaches the app behind it.
- Opening a machine from the sessions list no longer flashes. The two pages
  blur into each other.
- The first session you drag lifts from its row instead of sliding in from the
  corner.

## 3.2.2, 2026-12-23

Two small fixes to the menu bar app's look.

- Going from one machine to another no longer flashes. The page stays,
  and its stats change in place.
- Only the last row's bottom corners follow the panel's corners. Its top
  corners match the other rows.

## 3.2.1, 2026-12-23

Smoother movement in the menu bar app.

- Clicking a machine swaps the page in one piece. Session rows no longer
  slide across the stats.
- The Move card, and sessions trading places in the list, no longer draw
  text over other rows.

## 3.2.0, 2026-12-23

The menu bar app gets a new look and updates itself, Codex sessions show
when they wait on you, and setup is right about Antigravity with the
newest Rex.

Changes:

- magi has a new icon, a wooden boomerang, with its own light, dark,
  clear and tinted versions. The menu bar icon is a boomerang too: a dot
  under it means a session is waiting on you, and a line through it means
  no machine is answering.
- The panel is floating glass: the sessions on one piece, and each
  machine's tile on its own piece below.
- A machine's icon heads its page, with its name and stats beside it,
  and each session's status is centred on its row.
- Spacing is even across the panel: a session's time sits right beside
  its app's icon, and names, captions and symbols line up.
- Swipe right with two fingers on a CPU, memory, temperature, disk or
  network page to go back to the machine. The page follows your fingers
  and the trackpad taps halfway.
- A session you drag shrinks to a small glass pill that follows the
  pointer anywhere. The trackpad taps when it reaches a machine that can
  take it. Dragging takes about half the CPU it did.
- Settings is a new window with a sidebar and glass controls, and opens
  in front of other apps. Machines has its own tab, the menu bar icon is
  picked from two pictures, and About says which version you have and
  links to what's new.
- Dragging a stat in Settings, Monitor lifts its row on glass, and the
  other rows make room as you go. The trackpad taps at each place.
- Settings no longer shows each machine's Rex version, or has Restore
  Defaults for the monitor.
- The Welcome window has the same look, and says what magi is before it
  asks to open at login.
- Settings, Notifications shows what a notification looks like. Dismiss
  it and it turns to dust, then comes back.
- Setup no longer says Rex's skill and hook make Codex and Antigravity
  sessions come back after Rex restarts. It shows the resume rule for
  Antigravity whenever Rex lacks it, even a Rex that knows Antigravity.
- Before magi is set up, the panel shows what to ask your coding agent,
  with a button to copy it.
- A Codex session that asks for permission or an answer shows as waiting
  on you, with a notification, instead of working.
- The memory page no longer ends its stats with a stray dot.
- A machine's graphs no longer run past their card's left edge when it
  stops answering.
- The menu bar app updates itself. Once a day it looks for a new version,
  shows what's new and updates when you click Update. Settings, About has
  "Check now" and turns the daily check off. The plugin moves 3.1 and
  older apps to this version, then leaves updates to the app.
- New versions no longer get a release page each. One page always has the
  newest `magi.dmg`, and the files magi downloads by itself moved to a
  separate "Downloads" release.

## 3.1.0, 2026-12-12

magi copes better with machines that are down and with Rex, and setup
signs every agent in from your Mac.

Changes:

- Setup opens a login tab on the other machine for Codex and
  Antigravity too, not only Claude Code. Rex opens the sign-in page in
  your browser on your own computer.
- Setup checks Rex's resume rule for Antigravity, and when it's
  missing, shows the lines to add to Rex's `init.lua`. A conversation
  opened as `agy --conversation <id>`, as magi opens a moved one, then
  comes back after Rex restarts.
- `machines` answers at once for a machine magi's watcher failed to
  reach in the last two minutes, with the watcher's error, and
  `delegate` and `run_elsewhere` skip it when they pick a machine. The
  watcher logs each outage once instead of every retry.
- When `rex hosts` fails here, magi uses the Rex hosts it listed last
  instead of treating every machine as unusable.
- Setup updates a Rex older than API revision 31, which SSH-agent
  forwarding and the resume check need. Rex 1.0 and newer have it.
- Setup adds Claude Code's and Codex's marketplaces with only the
  plugin's folders, so installing and updating them downloads about
  1 MB instead of the whole repository.

## 3.0.0, 2026-12-12

magi works with Antigravity as well as Claude Code and Codex.

Breaking: live files no longer have a session's `entrypoint` field.
Nothing in magi read it. A session magi won't move has a `refusal`.

Changes:

- Antigravity can use magi's tools. Install magi's plugin with
  `agy plugin install https://github.com/felitrejos/magi/tree/main/plugin`.
  `setup_machine` installs or updates it on each machine that has `agy`,
  and the new `agy` config key holds its path.
- `sessions` and the menu bar app show `agy` sessions and the
  Antigravity app's conversations, busy, waiting on you or idle. Reading
  that needs `sqlite3` or `python3` on the machine. A conversation in
  the app opens in the app and doesn't move.
- `agy` conversations move between machines like Codex threads, with
  their folder's trust, and hand themselves off at the end of the turn
  that asked.
- `delegate` takes `agent: "agy"`. A delegated `agy` runs headless, and
  reads and edits files in its copy unless `permission_mode` says
  otherwise.
- `max_agents` counts every agent's busy sessions, not only Claude
  Code's.
- A Codex thread in use is no longer taken for free on a busy Linux
  machine, so magi doesn't move it from under Codex.
- A stale Claude Code session file whose process id was reused no
  longer counts as a running session.
- The watcher finds a session's Rex tab from its process, so the
  session start hook is gone and sessions started before magi show
  their tab too.
- magi restarts for an update as soon as no move is running, instead of
  stopping for a turn. A move request that can't be taken is kept and
  tried again, and magi's records are written whole before they replace
  the old ones.
- The menu bar app keeps a machine whose live file can't be read,
  showing what it last read. Settings opens in front of other apps, and
  the panel's shadow fades cleanly at the menu bar.
- Tested with Claude Code 2.1.319 to 2.1.340, Codex 0.174 to 0.175 and
  Antigravity 1.5.28 to 1.5.29.

## 2.1.0, 2026-12-08

magi works with Codex CLI 0.174 as well as Claude Code.

- Codex can use magi's tools through its plugin
  (`codex plugin marketplace add felitrejos/magi`, then
  `codex plugin add magi@magi`). `setup_machine` installs or updates it,
  and `uninstall` removes it.
- A machine needs Claude Code, Codex, or both. The `claude` key is
  optional and the new `codex` key holds Codex's path.
- `sessions` and the menu bar app show Codex threads. Threads in Codex's
  background server have no CPU or memory reading.
- Codex threads started in a terminal move between machines, with their
  name and folder trust. `codex exec` threads, forks, subagent threads
  and threads in the ChatGPT app stay where they are.
- `delegate` has an `agent` input, `claude` or `codex`, defaulting to
  the caller's agent.
- The new `handoff` tool replaces `magi arm`. A failed handoff or a
  refused hand-back shows in `status`.
- Live files gain `agents` per machine, and `harness`, `product`,
  `refusal` and `measured` per session.

## 2.0.0, 2026-12-03

Breaking:

- Rex is required on every machine, with API revision 24 or newer.
  tmux is no longer used.
- The config key `ssh` is gone. Each `[hosts.<name>]` is the label of a
  Rex host, reached at its `ssh://` endpoint.
- Live files lose `tmux` and `relayed`, and a session's `rex` field
  holds only its `block`.
- Records 1.1.1 left behind (an interrupted move, a port forward, an old
  tab record) aren't read. Settle them with 1.1.1 before updating.

Changes:

- Moved sessions, tasks and project services open in Rex tabs, one Rex
  session per project group. magi closes only the tabs it opened.
- `setup_machine` installs Rex on Linux without sudo, sets up Rex's
  resume rule, and no longer moves a throwaway session. When Claude
  Code isn't logged in there, it opens a login tab.
- Forwarded ports go through Rex, one forward per port on 127.0.0.1,
  following the ports the moved session's programs listen on.
- New `forward_ssh_agent` setting per machine, off by default.
- The menu bar app moves a session: drag its row onto a machine, use
  "Move to", or press ⌘M. A card lists what goes before you confirm,
  and the app writes a request file the watcher carries out.
- A session can move between two other machines through this Mac.
- Your yes is bound to a fingerprint of what goes, so a list that
  changed in between moves nothing.
- Git objects travel as one streamed pack in every move and task.
- A move is checked before the session stops, and only terminal
  `claude` sessions move.
- A session archived in the Claude app ends once it's idle.
- Settings lists your Rex hosts and whether they're reachable.
- magi no longer uses Tailscale.

## 1.1.1, 2026-11-23

- A card's list has a breadcrumb header, and the app uses less memory
  while you switch monitors.
- Stopping a session works on hosts that never reap exited processes.

## 1.1.0, 2026-11-23

- A click on a monitor card lists its processes, volumes, interfaces or
  sensors.
- A smaller menu bar icon, with a badge for waiting sessions.
- Disk usage matches the volume list, and opening a session no longer
  hangs on a busy Mac.

## 1.0.1, 2026-11-21

- A notification shows the app the session runs in.

## 1.0.0, 2026-11-21

The first stable release, with the menu bar app for macOS 26 and later.

- The app lists the sessions on all your machines, waiting ones first,
  opens each where it runs, notifies you when one waits, and shows a
  monitor per machine.
- magi installs as a Claude Code plugin, and its commands became tools:
  `setup_machine`, `move_session`, `status`, `unpark`, `allow_project`
  and `uninstall`.
- Before a move magi lists what goes, and asks first for secret files,
  untracked files or 50 MB or more.
- Every move keeps a journal, and magi settles one that was cut off.
- magi refuses Claude Code versions its tests haven't passed with.

## 0.9.1, 2026-11-18

Hand back finds the machine you meant from part of its name.

## 0.9.0, 2026-11-18

The program became `magi`, and a session can be handed back.

## 0.8.0, 2026-11-18

cielago, the handoff tool, became part of magi.

## 0.7.0 and 0.7.1, 2026-11-17

A command-line client and an MCP server.

## 0.1.0 to 0.5.0, 2026-11-14 and 2026-11-15

A live viewer of your machines and coding agents in a Rex pane.
