<p align="center">
  <img src="assets/magi.png" alt="magi" width="80">
</p>

<h1 align="center">magi</h1>

<p align="center">
  <b>Move a live Claude Code session to another machine and back, and see every session from your menu bar.</b>
</p>

<p align="center">
  <img src="assets/handoff.gif" alt="A Claude Code session on a Mac runs a small server on localhost:3000. The user types hand this off to my homelab. When the turn ends, the session moves to the homelab with the server's uncommitted edit, and the Mac's localhost:3000 now answers from the homelab. Told to hand this back to the Mac, the session returns." width="820">
</p>

magi is a Claude Code plugin. You ask Claude, and there are no magi
commands to type. Your machines are your [Rex](https://superlogical.com/rex)
hosts, between macOS and Linux. Rex runs the tabs, forwards the ports
and opens sessions. magi's copies and git travel over your own SSH.

## The handoff

Say **"hand this off to my homelab"**. When the turn ends, the session
moves there with its conversation, its branch and your uncommitted work.
It keeps going in a Rex tab on the homelab, in the Rex session of its
project group, and in the Claude app through Remote Control. Say
**"hand this back to my Mac"** and it returns.

magi moves Claude Code sessions you start with `claude` in a terminal.
Start them in a Rex pane with `claude --remote-control`, and you can
also continue them in the Claude app and on your phone. Sessions in the
Claude desktop app or under `claude rc` stay where they are: the menu
bar app lists and opens them, but doesn't move them. A Codex thread
started in Codex's terminal UI hands itself off the same way, when you
ask it to, and also moves from the menu bar app or another session. It
has no Remote Control link there.

The agent asks first when secret files, untracked files or 50 MB or more
would go. Nothing that is running moves, and a handoff that fails leaves
the session running where it was.

You can also ask Claude to run a command, or a background Claude or
Codex, on another machine. It proposes a machine, waits for your yes,
and brings the changes back into your working tree.

## The menu bar app

<p align="center">
  <img src="assets/menubar-sessions.png" alt="magi's panel open under its menu bar icon on a Mac desktop. It lists the sessions on every machine, the ones waiting on you first, with a tile for each machine at the bottom." width="49%">
  <img src="assets/menubar-monitor.png" alt="The same panel after a click on a machine's tile. It shows that machine's monitor: CPU, memory, temperature and disk over the last hour, and what each session there uses." width="49%">
</p>

On a Mac with macOS 26 or later, magi adds a menu bar app.

- **Sessions.** It lists the sessions on all your machines, the ones
  waiting on you first. Click one to open it where it runs. With more
  than one machine, a row's grey line starts with its machine's icon, in
  colour when another machine has the same icon, then its agent's mark
  when your machines run both Claude Code and Codex.
- **Notifications.** You get one when a session starts waiting on you. A
  click on it opens that session.
- **Monitor.** Click a machine for its CPU, memory, temperature and disk
  over the last hour, and what each session there uses. Click a card for
  its list, such as the busiest processes.
- **Move.** Drag a session's row onto a machine's tile, or right-click
  it and choose Move to. A card lists what goes, and you click Move. A
  busy session moves when its turn ends.

To move a session, the app runs neither ssh nor magi: magi's watcher on
this Mac does the move. To open a session in Rex it runs `rex`. The app
never starts a session, and never types into one.

## Install

Run these in Claude Code on your laptop.

```text
/plugin marketplace add felitrejos/magi
/plugin install magi@magi
```

Then say **"set up magi with my homelab"**. Claude says what it will
install and waits for your yes. On a Mac, setup also installs the menu
bar app.

To use magi from Codex, run this on the machine you'll use Codex on,
with `VERSION` set to a magi release newer than 2.0.0, then start a new
Codex session and ask it to set up your other machines.

```sh
curl -fsSL "https://raw.githubusercontent.com/felitrejos/magi/v$VERSION/plugin/bin/magi" | MAGI_VERSION=$VERSION sh -s -- install codex
```

That downloads magi's binary to `~/.magi/bin`, adds magi to Codex's
MCP servers and its handoff skill to `~/.agents/skills`.
`setup_machine` does the same on each machine it sets up that has
Codex, this one included.

Each machine needs `curl`, git 2.31 or newer, `tar`, Rex and Claude Code
signed in with a claude.ai account, or Codex, or both. A session moves
only between machines that have its agent. Rex needs API revision 24 or newer
(preview.25 or newer) on every machine, your laptop included. Setup
installs it on a Linux machine after your yes. On a Mac you install it
yourself.

Each machine is a Rex host with an `ssh://` endpoint, and your laptop
needs SSH to it without a password prompt.

## More

The [tutorial](docs/tutorial.md) walks through all of it in five minutes.
See also [troubleshooting](docs/troubleshooting.md),
[support](docs/support.md) and [SECURITY.md](SECURITY.md).

Licensed [MIT](LICENSE).
