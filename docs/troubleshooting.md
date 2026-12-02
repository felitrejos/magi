# Troubleshooting

Each entry gives a message from magi, its cause, and what to ask Claude or
do. `homelab` and the paths stand for your own. A failed move leaves the
session running where it was. When you aren't sure what happened, ask
"what did magi do?".

**`homelab has Claude Code 2.1.340, which hasn't passed magi's nightly tests yet`**

magi only moves a session between Claude Code versions its tests passed
with, and a nightly job tests the newest one. Try again the next day. If
the nightly failed, an issue on the repository names the version. A move
from the menu bar app shows this message on its card.

**`older than magi supports`** or **`which fails magi's tests`**

Update Claude Code on that machine.

**`ssh homelab failed: ... Permission denied`**

magi can't type a password. Add your SSH key to that machine, check
that `ssh homelab true` returns without a prompt, then ask Claude to set
the machine up again.

**`ssh homelab failed: ... Host key verification failed`**

magi never accepts a host key for you. Run `ssh homelab` once in a
terminal, check the fingerprint and accept it.

**`Check that homelab is on and reachable from here`**

Check that the machine is on, awake and on your network or VPN.

**`homelab runs in WSL ... which magi doesn't support`**

Use macOS and Linux machines.

**`the new session was waiting for you to trust /home/you/projects/app`**

You never trusted that folder on the machine the session left, so its
copy isn't trusted either. Open Claude Code in the folder on the receiving
machine once and accept the dialog, then move again. If a move that
worked says `marking ... trusted there failed`, accept the dialog in the
session's Rex tab.

**`sync: homelab stopped answering`**

SSH to that machine died or ran out of time, in the step the first word
names. Check the connection, then ask "what did magi do?". If the machine
is gone for good, Claude gives you the path of the move's journal, and
you remove that file yourself.

The same message appears when a copy doesn't fit the 80 seconds a handoff
has. Move the large file out of the project, add its name to `exclude` in
`~/.config/magi/config.toml`, or delete build output. Bringing a session
to the machine you are on has three minutes, so "bring that session here"
can fit a copy a handoff can't.

**`Not armed: this copy needs the user's yes first`**

This isn't an error. The copy includes secret files, untracked files, or
50 MB or more, so Claude shows you the list. Say yes and the handoff
goes. Say no and nothing moves.

**`has uncommitted changes made on this machine; commit or stash them first`**

The checkout the session would land in has edits of its own. Commit or
stash them there. A checkout a session left is parked, and the returning
session replaces its uncommitted changes unless you edited them. To keep
working in one, say "unpark that checkout".

**`branch feature has commits this machine does not; pull them here first`**

Pull or push so the branch agrees on both machines. For
`branch feature is checked out in`, switch that git worktree on the
receiving machine to another branch. For `would be overwritten`, move
that ignored file away there.

**`the session did not come up with Remote Control on homelab in time`**

magi waits 45 seconds for the moved session to start. A handoff then
stops the new copy and the session carries on where it was. A session
brought to you has already moved, so it runs in its Rex tab without
a link. On the receiving machine, check that Claude Code is logged in
with a claude.ai account (`claude auth login`), that no trust dialog is
waiting, and that it reaches the internet.

**`This session moved to homelab, so this copy takes no more messages`**

You typed into the copy a session left. Continue it on the other machine,
or start a new Claude session here and ask it to bring that session back.

**`no machine called "mac" takes sessions back from this one`**

Hand back works when the machine you name was set up with this one. On
that machine, say "set up magi with" and this machine's name. If setup
warned that `magi watch isn't running here`, read the watcher's log,
`~/Library/Logs/magi-watch.log` on macOS or
`journalctl --user -u magi-watch` on Linux.

**`is in the middle of a turn or waiting on the user, so it wasn't moved`**

magi moves a session between turns. Let the turn finish or answer the
session. Claude can wait for it and then move it.

**`download doesn't match its checksum, so it wasn't installed`**

The launcher installs nothing when the SHA-256 differs. Try again, and
report it if it repeats. `magi has no build for` means your system isn't
macOS or Linux on arm64 or amd64. A `curl` error means the machine
couldn't reach GitHub's releases, or the plugin's version has no release.

**`was interrupted, and both copies have new turns since`**

magi settles a move that was cut off by itself, and
[SECURITY.md](../SECURITY.md#a-move-that-was-cut-off) says how. Here both
copies were used after the cut, so magi stops neither. Claude tells you
where each one is, and you choose.

## Rex

**`homelab isn't a machine magi can reach: it isn't one of your Rex hosts`**

magi's machines are your Rex hosts, and `rex hosts` lists them. Say "set
up magi with my homelab", which adds a Linux machine to them. If the
name in `~/.config/magi/config.toml` differs from the Rex label, change
it to the label.

**`homelab has no ssh:// endpoint in Rex, only ...`**

Rex reaches that host another way, and magi needs SSH for its copies,
git and watcher. Run `rex hosts edit homelab` and give it every endpoint
it has plus `ssh://USER@HOST`. Then ask again.

**`Rex isn't answering on this machine`**

Rex isn't installed on the machine you are on, or it isn't running.
Install Rex or start it, check that `rex hosts` answers in a terminal,
then ask Claude to set the machine up again. The same message with
another machine's name means Rex there: on Linux, setting the machine up
again installs it.

**`Rex ... on homelab has API revision 23, and magi needs 24 or newer`**

Rex on that machine is too old. On a Linux machine, ask Claude to set it
up again, which updates Rex there. On a Mac, update Rex yourself to
preview.25 or newer.

**`rex server install ssh://homelab failed`**

magi installs and updates Rex only on Linux, and this install failed, or
the machine isn't Linux. The message holds Rex's error. On a Mac,
install Rex there yourself and add the machine with
`rex hosts add homelab ssh://USER@HOST`. Then ask Claude to set it up
again.

**`Rex's skill and hook for Claude Code weren't set up on homelab`**

Setup went on without them. Sessions still move. After Rex restarts on
that machine, a Claude session in a Rex tab may not come back by itself.
Ask Claude to set the machine up again, and the note holds Rex's error
if it repeats.

**`magi can't check that Rex on homelab resumes Claude sessions after it restarts`**

magi checks this only with Rex preview.27 (API revision 31) or newer,
and Rex there is older. Sessions still move. Update Rex there to have
setup check it.

**`Rex on homelab has no resume rule for Claude Code in force`**

Sessions still move, but after Rex restarts there, a Claude session in
a Rex tab doesn't come back by itself. Rex starts one again only by its
built-in `claude` rule, and Rex's config on homelab leaves it out. Run
`rex config check` there: it lists the rules not in force last, each
with the line of `init.lua` that left it out. Change that line if you
want sessions to come back.

**`couldn't read Rex's resume rules on homelab`**

`rex config check --json` there printed nothing magi could read, and
the message holds what it said. Run `rex config check` there.

**`Rex on homelab wouldn't resume the moved session after it restarts`**

The round trip still ran. It asked Rex on homelab whether it would
start the moved session again after a restart, and Rex said no:

- "no resume record for it reached Rex there" means Rex's hook for
  Claude Code didn't report the session, or not within 5 seconds.
  `rex skill status` there says whether the hook is installed, and
  `rex skill setup --agent claude` there installs it.
- "doesn't trust its command" gives Rex's reason, such as a flag its
  `claude` rule doesn't allow. `rex config check` there shows the rule.
- "would resume another program in its tab" means something else in
  that tab reported itself after Claude.

**`magi couldn't ask Rex on homelab whether it would resume the moved session`**

The round trip still ran, but Rex's answer didn't come back, and the
message holds Rex's error. magi asks through this machine's Rex with
`rex -S homelab`, so check that `rex -S homelab ls` answers here.

**`couldn't tell whether Claude Code is logged in on homelab`**

`claude auth status` there failed or printed something other than its
usual JSON, and the message says what. Run `claude auth status` on
homelab to see it, fix what it reports, then ask Claude to set up
homelab again.

**`Claude Code isn't logged in to claude.ai on homelab`**

Setup opened a "claude login" tab in the `magi` Rex session on
homelab, running `claude auth login --claudeai`. Finish the sign-in
there: open the link it prints, and paste the code back if it asks.
The tab closes when the login is done. Then ask Claude to set up
homelab again, which also removes the `magi` Rex session if setup
created it for that tab. Asking again before you finish shows the same
tab instead of opening another, or a new one if you closed it.

**`Claude Code on homelab uses … authentication instead of its claude.ai login`**

Remote Control needs the claude.ai login, and an API key or token
takes its place there. Remove what sets it, such as
`ANTHROPIC_API_KEY` in a shell profile or an `apiKeyHelper` in
Claude Code's settings.

**`Claude Code on homelab uses bedrock`**

Claude Code there talks to Bedrock, Vertex or another provider instead
of Anthropic, and Remote Control needs the claude.ai login. Turn off
the setting that selects that provider there, such as
`CLAUDE_CODE_USE_BEDROCK`, then ask Claude to set up homelab again.

**`homelab: CAN'T BE USED: ...`**

This line is in Claude's list of machines. The machine is in your config
but magi can't reach it, and the rest of the line says why: it isn't one
of your Rex hosts, or it has no `ssh://` endpoint. See those entries
above.

**`the Rex app connected to homelab didn't show it; it needs Remote Control turned on`**

The session or task runs in its Rex tab, but your Rex app didn't switch
to it. Open Rex's Settings, General, and turn on Remote Control, or
click the session in the menu bar app, which opens it without. The tab
is in the Rex session of its project group.

**A session closed after you archived it in the Claude app**

That is magi. When you archive or delete a session in the Claude app,
Claude Code only drops its Remote Control link and the process keeps
running, so the watcher ends it once it is idle. Its log says
`ended session ...: it was archived in the Claude app and idle`. A
session you typed into after archiving stays.

## The menu bar app

**The app's icon isn't in the menu bar**

Ask Claude to "set up magi on this Mac". Setup installs the app when it
is missing and opens it when it isn't running, and its result says which.
The app needs macOS 26 or later. On a MacBook with many menu bar icons,
macOS hides the ones that don't fit beside the notch, so quit another
menu bar app to make room. After you quit magi's app yourself, open it
again from `/Applications`.

**`installing the menu bar app needs an administrator account`**

Only an administrator can write to `/Applications`. Log in to an
administrator account on the Mac, open Claude Code and ask it to set up
magi there. The rest of magi works without the app.

**`/Applications/magi.app isn't magi's menu bar app, so magi leaves it alone`**

Another app with that name is in `/Applications`. Move it somewhere else
and ask Claude to set up magi again.

**`magi.app.zip doesn't match its checksum`** or **`isn't signed by magi's certificate`**

magi installed nothing. Ask again, and report it if it repeats.

**macOS says the app can't be opened or that Apple can't check it**

That copy came from a browser download, which macOS blocks because the
app isn't notarized. Delete it and ask Claude to set up magi, which
installs the same app without that block.

**No notification when a session starts waiting**

In the app's Settings, Notifications, check that Notify When a Session
Waits is on. If it says notifications for magi are off in System
Settings, click Open Notification Settings and allow them. macOS asks
for this permission the first time a session starts waiting, and
quitting the app while it asks counts as a no. A Focus still holds
notifications back. Sessions already waiting when the app starts get no
notification.

**`Allow magi to control Rex`** (or Ghostty, or Terminal)

macOS asked whether magi may control that app, and the answer was no.
Turn it on under System Settings, Privacy & Security, Automation, magi,
then click the session again.

**A click on a session does nothing, or beeps**

A session in Rex needs `rex` on your `PATH` and the Rex app on this
Mac. The first time a session opens in Rex, Ghostty or Terminal, macOS
asks whether magi may control that app. Allow it and click again. A row
with no app icon has nowhere to open: the
session isn't in a terminal the app can reach and has no Remote Control
link. When a click beeps, Console shows the reason under the subsystem
`io.github.felitrejos.magi`.

**Open at Login is on but the app didn't start**

Open Settings, General. If it says macOS needs your approval, click
Open Login Items and allow magi. If the switch is on and it still
doesn't start, turn it off and on again.

**A machine is missing, or says Unreachable in Settings**

Settings, General, Machines lists your Rex hosts, as the watcher last
checked them within the minute. Unreachable means Rex on this Mac can't
reach that host: check that the machine is on and that `rex hosts check`
reaches it. A host with a line that says to ask Claude isn't set up
with magi yet. The section is hidden when there are no Rex hosts to
list.

**A machine says `not answering`**

The app shows what the watcher last heard. Check that the machine is on
and reachable, then ask "check magi on my homelab". If every machine
says it, the watcher on this Mac isn't running: ask Claude to set up
magi again, and read `~/Library/Logs/magi-watch.log`.

**A machine's tile is dimmed while you drag a session**

That machine can't take the session. The tile shows a short reason, such
as "can't move" or "waiting on you". For the full reason,
right-click the session and choose Move to: it is under the machine's
name.

- `Already here`: the session runs on that machine.
- `Can't move: it runs in the Claude app`: magi doesn't move Claude
  desktop app sessions. Start the session in a Rex pane with
  `claude --remote-control` instead: you still see it in the Claude app,
  and it moves.
- `Waiting on your answer`: answer the session, then move it.
- `Can't move: it isn't a terminal claude session`: the session was
  started another way, such as by `claude rc`, the IDE or the SDK. Use
  `claude --remote-control` in a Rex pane, as above.
- `homelab runs an older magi; update it first`: this names the machine
  the session runs on, and every tile is dimmed. The magi there doesn't
  say how its sessions were started. Update magi there.
- `homelab isn't answering`: this names the machine that isn't
  answering, the session's own or the tile's. See the entry above.

**`This list changed since you said yes.`**

What goes changed after the card listed it, for example a new secret
file appeared. Nothing moved. The card shows the new list. Read it and
click Move again, or Cancel.

**`was still in its turn after 30m0s.`**

The card shows the session's name before this. The watcher waits up to
30 minutes for a session's turn to end. This turn took longer, so the
session stays where it is. Click OK and move it again when the turn
ends. A session that starts a new turn just as it is about to move stays
too, and the card says so.

**`is waiting on you`**

The card shows the session's name before this. The watcher doesn't move
a session that waits on your answer. Answer it, then move it again.

**`isn't a terminal claude session, and magi only moves those`**

magi refused the session. It was started another way, such as by
`claude rc` or in the Claude app. Start sessions you may move in a Rex
pane with `claude --remote-control`.

**`magi on homelab is older and doesn't say how ... was started; update it`**

The magi on the machine the session runs on is too old for a move from
the app. Update magi there, then move the session again.

**`magi didn't answer, so nothing moved`**

The watcher on this Mac didn't answer the app within about 2 minutes.
Check that it runs: see the entry for a machine that says
`not answering`.

**`magi's watcher restarted`**

The watcher on this Mac restarted before the move began. Nothing moved.
Move the session again.

**A move shows as interrupted**

The watcher on this Mac restarted during the move. The card shows the
message with an OK button, and OK dismisses it. magi settles the move on
its own. If the session moved, its row moves to the new machine. If the
card says `status says where the session carries on`, ask Claude "what
did magi do?".

## Still stuck

Ask "check magi on my homelab". Claude runs every check and the round
trip again and marks what fails. Then open an issue at
[github.com/felitrejos/magi](https://github.com/felitrejos/magi/issues)
with the message you got.
