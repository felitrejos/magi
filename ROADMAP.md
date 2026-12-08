# Roadmap

## Direction

- **Move a session, send work.** For Claude Code and Codex now, other
  coding agents [later](#later).
- **Ask, don't type.** After you install the plugin, you ask your agent.
- **Reliable before new.** A handoff should be boring.
- **Suggest, don't act.** magi never moves or starts anything by itself.
- **Leave it to the tools.** What the agents, Rex and SSH already do
  stays there.

## Still open

- A move between two other machines has run only in tests.
- No CI job moves a session between two real machines.

[Known limits](docs/support.md#known-limits) has the rest.

## Later

- **Antigravity CLI.** Move its sessions, send it work, and show them
  in the menu bar app.

## Not planned

Moving cloud sessions, GitHub or pull request workflows, moving or
starting sessions by itself, native Windows and WSL, and new ways to
delegate work.

## Decided against

- **More actions in the menu bar.** Opening and moving are enough.
- **Typing into other sessions.** Remote Control already does that.
- **Private APIs.** The app uses public APIs only.
- **Moving Claude desktop app, `claude rc` or ChatGPT app sessions.**
  Start them in a Rex pane instead, with `claude --remote-control` or
  `codex`, and they move.
