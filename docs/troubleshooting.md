# Troubleshooting

`homelab` and the paths stand for your own. A failed move leaves the
session where it was. If unsure what happened, ask "what did magi do?".
"Set the machine up again" means ask your agent to.

**`homelab has Claude Code 2.1.340, which hasn't passed magi's nightly tests yet`**

A nightly job tests each new agent version. Try again the next day. If
the nightly failed, an issue on the repository names the version.

**`older than magi supports`** or **`which fails magi's tests`**

Update the agent on that machine.

**`ssh homelab failed: ... Permission denied`**

magi can't type a password. Add your SSH key there, check that
`ssh homelab true` needs no prompt, then ask your agent to set the
machine up again.

**`ssh homelab failed: ... Host key verification failed`**

Run `ssh homelab` once in a terminal, check the fingerprint and accept it.

**`Check that homelab is on and reachable from here`**

Check the machine is on, awake and on your network or VPN.

**`homelab runs in WSL ... which magi doesn't support`**

Use macOS and Linux machines.

**`the new session was waiting for you to trust /home/you/projects/app`**

Open the agent in that folder on the receiving machine once, accept the
dialog, then move again. For `marking ... trusted there failed`, accept
the dialog in the session's Rex tab.

**`sync: homelab stopped answering`**

SSH failed in the step the first word names. Check the connection, then
ask "what did magi do?". If the machine is gone for good, remove the
move's journal file your agent names.

A handoff copy over 80 seconds shows this too. Move large files out of
the project, add them to `exclude` in `~/.config/magi/config.toml`, or
delete build output. "Bring that session here" allows three minutes.

**`Not armed: this copy needs the user's yes first`**

The copy has secret files, untracked files, or 50 MB or more. Say yes to
move, no to stop.

**`has uncommitted changes made on this machine; commit or stash them first`**

Commit or stash them there. A checkout a session left is parked, and a
returning session replaces its uncommitted changes unless you edited
them. To keep working in one, say "unpark that checkout".

**`branch feature has commits this machine does not; pull them here first`**

Pull or push so the branch matches on both machines. For
`branch feature is checked out in`, switch that worktree on the receiving
machine to another branch. For `would be overwritten`, move that ignored
file away there.

**`the session did not come up with Remote Control on homelab in time`**

After 45 seconds a handoff gives up and the session stays put. On the
receiving machine, check that Claude Code is logged in with claude.ai
(`claude auth login`), that no trust dialog is waiting, and that it
reaches the internet.

**`This session moved to homelab, so this copy takes no more messages`**

Continue on the other machine, or ask a new Claude session here to bring
that session back.

**`no machine called "mac" takes sessions back from this one`**

On that machine, say "set up magi with" and this machine's name. If setup
warned `magi watch isn't running here`, read
`~/Library/Logs/magi-watch.log` on macOS or
`journalctl --user -u magi-watch` on Linux.

**`is in the middle of a turn or waiting on the user, so it wasn't moved`**

Let the turn finish or answer the session. Your agent can wait and then
move it.

**`download doesn't match its checksum, so it wasn't installed`**

Try again, and report it if it repeats. `magi has no build for` means
your system isn't macOS or Linux on arm64 or amd64. A `curl` error means
GitHub's releases were unreachable or that version isn't released.

**`was interrupted, and both copies have new turns since`**

magi settles a cut-off move by itself
([SECURITY.md](../SECURITY.md#a-move-that-was-cut-off)), but both copies
were used since, so it stops neither. Your agent says where each is, and
you choose.

## Rex

**`homelab isn't a machine magi can reach: it isn't one of your Rex hosts`**

`rex hosts` lists magi's machines. Say "set up magi with my homelab" to
add a Linux machine. If the name in `~/.config/magi/config.toml` differs
from the Rex label, use the label.

**`homelab has no ssh:// endpoint in Rex, only ...`**

Run `rex hosts edit homelab`, keep its endpoints and add
`ssh://USER@HOST`.

**`homelab: CAN'T BE USED: ...`**

The rest of the line says why. See the two entries above.

**`Rex isn't answering on this machine`**

Install or start Rex, check that `rex hosts` answers, then set the
machine up again. On a Linux machine, setting it up installs Rex.

**`Rex ... on homelab has API revision 30, and magi needs 31 or newer`**

On Linux, set the machine up again to update Rex. On a Mac, update Rex
yourself to 1.0 or newer.

**`rex server install ssh://homelab failed`**

magi installs Rex only on Linux, and the message holds Rex's error. On a
Mac, install Rex yourself, run `rex hosts add homelab ssh://USER@HOST`,
then set the machine up again.

**`Rex's skill and hook for Claude Code weren't set up on homelab`**

Sessions still move, but may not come back after Rex restarts there. Set
the machine up again.

**`Rex on homelab has no resume rule for Claude Code in force`**

Rex's config there leaves out its built-in rule (here `claude`), so
sessions don't come back after Rex restarts. Run `rex config check`
there: it shows the line of `init.lua` that left the rule out. Change it.

**`Rex on homelab has no resume rule for Antigravity in force`**

Add the lines setup shows to Rex's `init.lua` on homelab, usually
`~/.config/rex/init.lua` (`rex config check` prints the path). Run
`rex config reload` there, then set the machine up again. Conversations
started as plain `agy` still don't come back.

**`couldn't read Rex's resume rules on homelab`**

Run `rex config check` there to see what `rex config check --json` said.

**`couldn't tell whether Claude Code is logged in on homelab`**

Run `claude auth status` on homelab, fix what it reports, then set the
machine up again.

**`Claude Code isn't logged in to claude.ai on homelab`**, **`Codex on homelab isn't logged in`** or **`Antigravity on homelab isn't logged in`**

Setup opened a login tab in the `magi` Rex session on homelab. For
Claude Code it runs `claude auth login --claudeai`: open the link and
paste the code back if asked. For Codex and agy, Rex opens the sign-in
page in your Mac's browser. Finish the sign-in, then set the machine up
again. That also removes the `magi` Rex session if setup created it for
the Claude Code login tab. Until you sign in, tasks delegated to that
agent there fail.

**`Claude Code on homelab uses … authentication instead of its claude.ai login`** or **`Claude Code on homelab uses bedrock`**

Remote Control needs the claude.ai login. Remove what replaces it, such
as `ANTHROPIC_API_KEY` in a shell profile, an `apiKeyHelper` in Claude
Code's settings, or `CLAUDE_CODE_USE_BEDROCK`. Then set the machine up
again.

**`the Rex app connected to homelab didn't show it; it needs Remote Control turned on`**

Turn on Remote Control in Rex's Settings, General, or click the session
in the menu bar app. The tab is in the Rex session of its project group.

**A session closed after you archived it in the Claude app**

That is magi: archiving leaves the process running, so the watcher ends
it once idle. A session you typed into after archiving stays.

## The menu bar app

**The app's icon isn't in the menu bar**

Ask your agent to "set up magi on this Mac". The app needs macOS 26 or
later. On a MacBook, icons that don't fit beside the notch are hidden,
so quit another menu bar app. If you quit magi's app, open it from
`/Applications`.

**`installing the menu bar app needs an administrator account`**

Ask your agent to set up magi from an administrator account. The rest of
magi works without the app.

**`/Applications/magi.app isn't magi's menu bar app, so magi leaves it alone`**

Move the other app away and set up magi again.

**`opening magi_<version>.dmg failed`** or **`isn't signed by magi's certificate`**

Ask again, and report it if it repeats.

**macOS says the app can't be opened or that Apple can't check it**

That copy came from a browser download, and magi isn't notarized. Click
Open Anyway in System Settings, Privacy & Security, or delete it and ask
your agent to set up magi.

**The app says `magi couldn't update`**

Try again from Settings, About. If it repeats, update magi's plugin, then
ask your agent to set up magi on this Mac.

**No notification when a session starts waiting**

Turn on "Notify when a session waits" in the app's Settings,
Notifications. If notifications are off in System Settings, click Open
Notification Settings and allow them. Quitting the app while macOS asks
for permission counts as a no. A Focus can hold them back.

**`Allow magi to control Rex`** (or Ghostty, or Terminal), or a click on a session does nothing or beeps

Allow magi under System Settings, Privacy & Security, Automation, then
click again. Sessions in Rex need `rex` on your `PATH` and the Rex app.
A row with no app icon has nowhere to open. Console shows why a click
beeped under the subsystem `io.github.felitrejos.magi`.

**"Open at login" is on but the app didn't start**

In Settings, General, click Open Login Items and allow magi if asked.
Otherwise turn the switch off and on again.

**A machine is missing, or says Unreachable in Settings**

Check the machine is on and that `rex hosts check` reaches it. A host
that says Not set up doesn't have magi yet: ask your coding agent, as
the line under its name says.

**A machine says `not answering`**

Check the machine is on, then ask "check magi on my homelab". If every
machine says it, the watcher on this Mac is down: set up magi again and
read `~/Library/Logs/magi-watch.log`.

**A machine's tile is dimmed while you drag a session**

That machine can't take it. Right-click the session and choose Move to
for the reason. `Already here` means the session runs there. For
`Waiting on your answer`, answer it first. The other reasons have their
own entries.

**`can't move: it isn't a terminal claude session`**

The session runs in the Claude desktop app, or started another way
(`claude rc`, the IDE or the SDK). Start sessions you may move in a Rex
pane with `claude --remote-control`. They still show in the Claude app.

**`This list changed since you said yes.`**

Nothing moved. Read the new list and click Move again, or Cancel.

**`was still in its turn after 30m0s.`** or **`is waiting on you`**

Click OK. Let the turn finish or answer the session, then move it again.

**`magi didn't answer, so nothing moved`**

The watcher on this Mac didn't answer. See `not answering` above.

**`magi's watcher restarted`**

Nothing moved. Move the session again.

**A move shows as interrupted**

magi settles it on its own. Click OK. If the card says
`status says where the session carries on`, ask "what did magi do?".

## Still stuck

Ask "check magi on my homelab" to rerun every check, then open an issue
at [github.com/felitrejos/magi](https://github.com/felitrejos/magi/issues)
with the message you got.
