# Tutorial

This takes about five minutes. You start with Claude Code on your Mac
and end with a session that moves to a second machine and back. The
examples call it `homelab`. You never type a magi command.

You need two machines that run macOS or Linux, with the tools the
[README](../README.md#install) lists. `ssh homelab` from your Mac has to
log in without a password prompt. Your Mac needs Rex, the app and its
`rex` command. Setup installs Rex on a Linux `homelab`. On a Mac
`homelab` you install it first.

## 1. Install and set up

Run these in a terminal on your Mac, then start Claude Code.

```sh
claude plugin marketplace add felitrejos/magi --sparse .claude-plugin plugin
claude plugin install magi@magi
```

Then say "set up magi with my homelab". Your agent tells you what it
will install and waits for your yes. Setup installs the plugin on
`homelab`, and Rex too if it runs Linux. It adds `homelab` to your Rex
hosts and starts a background watcher
and the menu bar app on your Mac. Then it checks both machines. When all
is well, the result ends with a line that starts "No check failed".

If an agent isn't logged in on `homelab`, setup opens a login tab for it
there and the sign-in page opens in your Mac's browser. Sign in, then
ask again.

If a check fails, your agent says what to fix.
[Troubleshooting](troubleshooting.md) covers each message.

## 2. Hand a session off

Open Claude Code in a project on your Mac, leave an edit uncommitted, and
say "hand this off to my homelab".

Your agent stops anything it has running in the background, because
running programs don't move. It shows you what goes across, and asks
first when secret files, untracked files or 50 MB or more would go. The
move starts when its turn ends.

The result gives the session's Remote Control link. Open it to continue
in the Claude app, or use the session's tab in Rex. That tab shows up in
your Rex app when Remote Control is on in Rex's Settings, under General.
The copy on your Mac refuses new messages.

## 3. Hand it back

In the session on `homelab`, say "hand this back to my Mac". Your Mac's
watcher pulls the session over when the turn ends, so your Mac doesn't
need to accept SSH. Your uncommitted edit is back in the checkout you
left.

## 4. Move another session

Ask "does anything need me?" and your agent lists the sessions on all
your machines. Then say "move the billing session to the homelab" or
"bring the billing session here". Your agent says which session goes
where and waits for your yes. A session in the middle of a turn, or
waiting on you, isn't moved. You can also move sessions from the menu
bar app in step 6.

## 5. Approve a project's setup

A project can say what to run after it arrives. Put a `.magi.toml` in its
root.

```toml
setup = "pnpm install"
services = ["pnpm dev"]
ports = [3000]
```

Say "let this project's setup run". Your agent shows a dialog with the
exact commands and ports. Only you can answer it. Any edit to the file
needs a new yes. After that, each move runs `setup` and each service in
a Rex split of the session's tab.

After a handoff, the machine you left forwards the ports the session's
tab listens on, so `localhost:3000` there still reaches the session's
server. List `ports` only for a server Rex can't see, such as one in a
container, or for a session moved to a Mac, since Rex sees ports on
Linux only. [Support](support.md#known-limits) covers the other limits.

## 6. Use the menu bar app

Setup put magi's app in `/Applications` and opened it. It needs macOS 26
or later. Its icon is a boomerang. A dot on it means a session is waiting
on you, and a line through it means no machine is answering.

- **Open a session.** Click the icon to list the sessions on all your
  machines, the waiting ones first. Click a session to open it where it
  runs, in Rex on this Mac or another machine. The first time, macOS
  asks whether magi may control Rex. Allow it, then click again if
  nothing came to the front.
- **Check a machine.** Click a machine's tile at the bottom for its CPU,
  memory, temperature and disk. Click a card for its list, such as the
  busiest processes. A process that belongs to a session shows the
  session's title, and a click opens it. Swipe right with two fingers,
  click the machine's icon or press Escape to go back.
- **Move a session.** Drag its row onto another machine's tile. Or
  right-click the row and choose Move to, or press ⌘M. A card lists what
  goes: the branch, its commits and changed files, new files and secret
  files by name, and the conversation. Click Move or Cancel. A busy
  session waits for its turn to end, then moves. A dimmed tile can't
  take the session, and
  [Troubleshooting](troubleshooting.md) lists the reasons.
- **Notifications.** Allow them when macOS asks. You get one each time
  a session starts waiting.
- **Settings.** Right-click the icon and choose Settings. General has
  "Open at login" and the menu bar icon's color. Machines lists this Mac
  and your Rex hosts, whether each is reachable, and how to set magi up
  on one that isn't. Notifications has the sound, and Monitor has the
  stats every machine shows: drag them into the order you want.

The app checks for a new version once a day and asks before it updates.
To check now, or turn that off, open Settings, About.

## 7. Set limits and leave files behind

Setup wrote `~/.config/magi/config.toml` on the machine that sends the
work. Each machine is a table there, such as `[hosts.homelab]`, named
after one of your Rex hosts. Add limits under it. `exclude` goes at the
top, before the first table.

```toml
exclude = ["node_modules", ".venv"]

[hosts.homelab]
max_agents = 2
min_free_memory = "4G"
quiet_hours = "22:00-07:00"
```

- **`max_agents`.** magi won't start a delegate or a new session there
  while that many agents already work there. Shell commands, such as
  "run the tests on my homelab", don't count.
- **`min_free_memory`.** magi starts no new work there when less memory
  than that is free. Units are K, M, G and T, like `"512M"`.
- **`quiet_hours`.** magi starts no new work there in that window, by
  the clock of the machine sending the work. It may cross midnight.
- **`forward_ssh_agent`.** Set it to `true` under a machine, or ask
  your agent to turn it on. Work magi starts there can then use this
  machine's SSH keys without copying them. On a Mac, add a key with
  `ssh-add --apple-use-keychain ~/.ssh/<key>`. While it's on, anyone
  using that account there can use your agent, as with `ssh -A`.
- **`exclude`.** File and folder names, without slashes, that stay
  behind when magi copies a project. A name matches at any depth. In a
  git repo this applies to untracked files. Without `exclude`, magi
  leaves behind `node_modules`, `.venv`, `dist`, `build` and `target`.
  Setting it replaces that list.

A limit you leave out doesn't apply. magi also holds off a machine that
is 90% busy. When a limit stops new work, your agent says why, so you
can pick another machine or run it here. Moving a session isn't limited.
