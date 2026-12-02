# Roadmap

## Direction

- **Move a session, send work.** magi does those two things for Claude
  Code and nothing else.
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

Built, and tested in CI: drag a session's row onto another machine's
tile in the menu bar app. The [CHANGELOG](CHANGELOG.md) has the
details.

## Next

Moving the sessions the app refuses today: sessions in the Claude
desktop app or under `claude rc`, and moves between two other machines
through this Mac.

## Still open

[Next](#next) is the only new work planned. These are checks magi
still owes, and [Known limits](docs/support.md#known-limits) has the
rest.

- Moving from the menu bar has run in CI only. The hand test on a real
  Mac and real moves in both directions haven't happened yet.
- The menu bar app was built and used on macOS 27 only. It hasn't run
  on macOS 26.
- Its install hasn't run on a new Mac account or a standard account. It
  has updated itself through the 1.1.0 and 1.1.1 releases.
- No CI job moves a session between two real machines.
- The app isn't notarized, so a copy downloaded with a browser is
  blocked. Notarizing stays possible without changing the app.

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
