# Roadmap

## Direction

- **Move a session, send work.** magi does those two things, for Claude
  Code today and for other coding agents [later](#later).
- **Ask, don't type.** After you install the plugin, you ask Claude.
- **Reliable before new.** A handoff should be boring.
- **Suggest, don't act.** magi never moves or starts anything by itself.
  The watcher does two things you already asked for: it takes back a
  session you asked to hand back, and it ends an idle session you
  archived or deleted in the Claude app.
- **Leave it to the tools.** What Claude Code, Rex and the SSH under it
  already do stays there.

## 1.0

Done. magi moves sessions, sends work, and has a Mac menu bar app that
shows every machine and session, says what is waiting on you and opens a
session where it runs. The move to Rex ended some of what 1.x promised
to keep the same: the [CHANGELOG](CHANGELOG.md) lists what broke, and
[docs/support.md](docs/support.md#versions) lists what stays the same
from here.

## Moving from the menu bar

Built, tested in CI, and dragged both ways between a Mac and a Linux
server: drag a session's row onto another machine's tile in the menu
bar app. A move between two other machines goes through this Mac. The
[CHANGELOG](CHANGELOG.md) has the details.

## Still open

No new work is planned. These are checks magi still owes, and
[Known limits](docs/support.md#known-limits) has the rest.

- A move between two other machines has run only in tests, with three
  home folders on one machine.
- No CI job moves a session between two real machines.

## Later

- **Codex and Gemini CLI.** Move their sessions between machines, send
  them work, and show them in the menu bar app, as magi does for Claude
  Code. magi supported Codex before 1.0 and dropped it to focus on
  Claude Code.

## Not planned

Moving cloud sessions, GitHub or pull request workflows, moving or
starting sessions by itself, native Windows and WSL, and new ways to
delegate work.

## Decided against

- **Other actions in the menu bar.** Opening a session and moving it
  are enough.
- **Typing into other sessions.** Remote Control already does that.
- **Polling SSH from the app.** The watcher already holds a connection.
- **Private APIs.** The app uses public APIs only.
- **Moving sessions in the Claude desktop app or under `claude rc`.**
  Start sessions in a Rex pane with `claude --remote-control` instead:
  you still see and continue them in the Claude app and on your phone,
  and they move. The menu bar app still lists the others and opens
  them, and says they can't move.
