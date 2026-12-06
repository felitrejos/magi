# Roadmap

## Direction

- **Move a session, send work.** For Claude Code now, other coding
  agents [later](#later).
- **Ask, don't type.** After you install the plugin, you ask Claude.
- **Reliable before new.** A handoff should be boring.
- **Suggest, don't act.** magi never moves or starts anything by itself.
- **Leave it to the tools.** What Claude Code, Rex and SSH already do
  stays there.

## Still open

- A move between two other machines has run only in tests.
- No CI job moves a session between two real machines.

[Known limits](docs/support.md#known-limits) has the rest.

## Later

- **Codex and Gemini CLI.** Move their sessions, send them work, and
  show them in the menu bar app.

## Not planned

Moving cloud sessions, GitHub or pull request workflows, moving or
starting sessions by itself, native Windows and WSL, and new ways to
delegate work.

## Decided against

- **More actions in the menu bar.** Opening and moving are enough.
- **Typing into other sessions.** Remote Control already does that.
- **Private APIs.** The app uses public APIs only.
- **Moving Claude desktop app or `claude rc` sessions.** Start them in
  a Rex pane with `claude --remote-control` instead, and they move.
