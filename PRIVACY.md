# Privacy

Last updated 23 December 2026.

magi is software you run on your own machines. It has no servers, no
telemetry, no analytics, no accounts and no crash reports. Nobody
collects anything from it.

## What magi copies

magi connects to machines you configured yourself: your Rex hosts that
you set magi up on, over SSH, with your own keys. To move a session or
send work it copies these to the machine you chose, and nowhere else.

- The session transcript, and for Claude Code the project's memory files.
- The project's working tree, with uncommitted and untracked files.
- The gitignored files that match your `secrets` patterns.

Before a move magi lists what goes, and your agent asks you first when
secret files, untracked files, or 50 MB or more would go. A move from
the menu bar app shows that list on a card every time and waits for your
click.
[SECURITY.md](SECURITY.md) has the exact rules, the defaults and what
stays behind.

## What magi reads and keeps

To list machines and sessions, magi reads each configured machine's
system, load, memory and disk, its process list (and, for a Codex that
runs a thread in its own terminal, that process's start-up environment,
of which it keeps only `REX_BLOCK`), and your coding agents' sessions
with their titles, folders and state. For an idle Claude Code session
with no Remote Control link, the watcher reads the last 256 KiB of its
transcript on that machine, to see whether you archived or deleted it in
the Claude app. The check runs on that machine, and only its yes or no
leaves it. The answers go to the agent session that asked and to files
in `~/.magi` on your own machine.

magi keeps its settings in `~/.config/magi/config.toml` and its state in
`~/.magi` on each machine. That includes a log of handoffs with session
ids, machine names and folder paths, and the output of tasks you sent.
None of it leaves your machines. [SECURITY.md](SECURITY.md) lists every
file.

A move from the menu bar app adds two things on the Mac. A request file
in `~/.magi/requests` holds its id, its kind, the session id, the two
machine names, the app's process id and a time, and a move request
holds a fingerprint of the list. It holds no file names or text, and is
removed after its move ends. `~/.magi/moves.json` holds the session's
id, the list, which names untracked, left-out and secret files, and
any error, which can quote paths and file names. It stays on this Mac.
An old entry is removed when the file is next written, at least a
minute after its move finished.
[SECURITY.md](SECURITY.md#moving-from-the-menu-bar-app) has the detail.

## Requests to GitHub

magi makes three kinds of web request, all plain HTTPS downloads from
GitHub. They send nothing about you, your machines or your sessions.
GitHub sees your IP address and a user agent.

- The plugin downloads the magi program for its version from the
  project's GitHub releases, on first run and after each plugin update.
- magi downloads the list of agent versions it was tested with, at
  most once an hour, when a session moves or you set up or check a
  machine.
- The menu bar app checks for a new version once a day, and downloads it
  when you click Update. You can turn the check off in Settings, About.

## Other services

Each agent talks to its own company's service: Claude Code to
Anthropic, Codex to OpenAI and Antigravity to Google. They, GitHub, Rex
(by Superlogical) and your SSH or VPN provider have their own privacy
policies. magi relies on Rex for tabs, forwarded ports and opening
sessions. A Claude Code session that moves runs with Remote Control,
which is Anthropic's service and shows the session in the Claude apps
on your account.

Questions go to the [issues](https://github.com/felitrejos/magi/issues).
