# Roadmap

## Direction

- **Move a session, send work.** For the coding agents you use.
- **Ask, don't type.** After you install the plugin, you ask your agent.
- **Reliable before new.** A handoff should be boring.
- **Suggest, don't act.** magi never moves or starts anything by itself.
- **Leave it to the tools.** What the agents, Rex and SSH already do
  stays there.

## Next

- **Antigravity comes back after Rex restarts.** Setup checks for a Rex
  resume rule for `agy`, as it does for Claude Code and Codex, and says
  what to add when it's missing.
- **Rex new enough for every feature.** Setup updates a Rex older than
  what SSH-agent forwarding and resume need. Rex joins the tested
  versions, and the nightly tests its stable and preview channels.
- **Offline machines don't slow magi down.** `machines` answers at once
  for a machine the watcher knows is down, the watcher logs only when a
  machine goes down or comes back, and a hiccup in the local Rex doesn't
  make every machine unusable.
- **Sign in on another machine from your Mac.** Setup opens a login tab
  there for every agent, and the sign-in page opens in your Mac's
  browser through Rex.
- **A smaller Claude Code install.** The plugin's marketplace downloads
  only the plugin folders, as Codex's does.

[Known limits](docs/support.md#known-limits) lists what magi doesn't do
yet.

## Not planned

Moving cloud sessions, GitHub or pull request workflows, moving or
starting sessions by itself, native Windows and WSL, and new ways to
delegate work.

## Decided against

- **More actions in the menu bar.** Opening and moving are enough.
- **Typing into other sessions.** Remote Control already does that.
- **Private APIs.** The app uses public APIs only.
- **Moving Claude desktop app, `claude rc`, ChatGPT app or Antigravity
  app sessions.** Start them in a Rex pane instead, with
  `claude --remote-control`, `codex` or `agy`, and they move.
