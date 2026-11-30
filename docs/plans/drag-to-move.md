# Plan: drag a session onto a machine to move it

Researched by an Opus council of three (the move pipeline, the UI APIs, the channel and its security), all with file:line evidence, on 2026-11-30. Decided:
- **Busy sessions:** move when the turn ends.
- **The confirm card:** shown on every drop.
- **The Claude desktop app and `claude rc` sessions:** refused in v1, then a later phase.
- **Host to host:** "Move it to this Mac first". This only matters once a third machine exists.

This reverses ROADMAP's "Decided against: actions in the menu bar" and README's "the app never moves or starts anything". The app still never runs ssh or magi.

## Architecture (additive, so 1.2, not 2.0)

1. **Channel: request files run by the existing watcher.**
   - **The request.** The app writes `~/.magi/requests/<uuid>.json` (0600 in a 0700 folder, atomic rename): `{v, id, kind: preview|move, session, from, to, pid, created, digest?}`. It never holds file lists or text.
   - **Pickup.** A Go goroutine in `magi watch` picks requests up next to `heartbeat` (kqueue or a 1 s poll).
   - **Validation, once, in `readRequest`:**
     - the folder and file are owned by us, with no group or other bits, opened with O_NOFOLLOW, 4 KB at most;
     - `DisallowUnknownFields`;
     - the session matches the id pattern;
     - from and to are configured machines and exactly one is this Mac;
     - the TTL is about 2 min and the app's pid is alive;
     - a digest is 64 hex characters.
   - **Running at most once.** A request is claimed by renaming it into `requests/taken/`. App moves run one at a time.
   - Moves already run inside the watcher (`take`), so this reuses `lockMove`, the journal, `sweepMoves` and `taking`. The app quitting mid-move doesn't matter.
2. **One shared move core.**
   - Extract `moveSession`'s checks (mcp.go:388-415) into a `movable(...)` that MCP and the request handler both use.
   - `describeCopy` returns a struct, with text rendered from it.
   - `mover.run` and `pullHere` take a progress func and return `Result`.
   - Use `context.Background()` for `Move.Run`, since a cancelled parent undoes a finished launch.
3. **A dry run and a preflight before anything stops.**
   - A preview gives the structured list (branch, changed files, size, secret and untracked names, ≥50 MB) plus a digest. The digest is sha256 over to, the session, the sorted secrets, the sorted untracked files and the size flag.
   - The preflight runs inspect's checks (refuseUntested, place, runningThere, checkoutAccepts) so predictable failures show before a push kills the session. This also fixes today's push path, which kills the session first and then reopens it in tmux at the cost of a turn.
4. **The confirm rule is enforced in the watcher.** A move request must carry the digest of what magi computes at move time. If it changed (say a new secret file appeared), the move is refused and a fresh preview comes back. Optionally, add the same digest input to MCP `move_session`, so Claude's yes is bound to its list too.
5. **Busy sessions: move when the turn ends.**
   - The watcher waits on its own live state, with no SSH, for up to 30 min. The app cancels by deleting the request, honoured only before stop.
   - Once the session is idle: preview again; if the digest is unchanged, move; if it changed, confirm again.
   - Sessions waiting on you can't be dropped.
6. **Reporting.**
   - A new top-level `moves[]` in this Mac's own live file: `request, session, title, from, to, state (checking|confirm|waiting|moving|moved|failed|cancelled), step, steps[{name,seconds}], list, digest, where, error`. It's written read-modify-write under `liveFiles`, and finished entries are kept about a minute.
   - A new `entrypoint` on session entries, already parsed and one line to emit.
   - `handoffs.jsonl` gains `via:"app"`.
7. **Which sessions can move**, as the app's predicate (S source, T target, L this Mac):
   - The app refuses when:
     - S == T;
     - either machine isn't answering;
     - neither end is L;
     - it's in the Claude desktop app (`hostSession`);
     - it's not plain Claude Code (`entrypoint != cli`, which covers `claude rc` children);
     - it's waiting on you.
   - A busy session queues until its turn ends.
   - The dry run covers the rest (no transcript yet, `local_roots` unset, an untested Claude Code version, clashes).
8. **Privacy fix on the way.** `take()` logs the copy block, secret file names included, to the watcher log. Give app moves and takes a progress-only writer, and never log file lists, reply contents or prompts.

## UI (macOS 26 SwiftUI drag-session APIs; verified to compile and run in a prototype panel matching ours)

- **Drag.**
  - The row uses `.draggable(session.id) { preview }` plus `.dragConfiguration`, allowing moves within the app and nothing outside it.
  - `.onDragSessionUpdated` sets `moving` in panel state, and the tiles read that.
  - The source row fades to about 0.4. The preview is the row on a quaternary card with a shadow, with no glass inside a drag image.
- **Tiles**, following the HIG:
  - Invalid tiles dim and their caption shows the reason ("Already here", "Move it to this Mac first", "Not answering", "Waiting on you", "Runs in the Claude app", "Runs under Remote Control").
  - Only the valid tile under the pointer gets the full highlight.
  - `.dropConfiguration` returns `.forbidden` on invalid tiles, which gives the system "not allowed" cursor.
  - `.dropDestination(for:isEnabled:action:)` takes the drop.
- **Confirm, inline.** The dragged row expands in place, so one place carries the whole flow:
  1. "Checking what goes across…"
  2. The list, with Move and Cancel.
  3. "Moves when this turn ends" for a busy session.
  4. "Moving to homelab… <step>".
  5. The row reappears under its new machine. Errors show inline.

  Rejected: a popover (it steals key and the HIG advises against it) and an overlay card (it overflows the Cap glass and hides the row).
- **Row identity.**
  - Key the list by `session.id` and pin a moving row to its source until the target's live file lists it, so a move doesn't render as a delete followed by an insert.
  - Freeze the row order while a drag or move is in flight; `Rows.task` currently unfreezes mid-drag.
- **Without dragging.**
  - A right-click "Move to ▸ <machine>" menu, plus VoiceOver actions "Move to <machine>" in `choice`.
  - `accessibilityDragPoint` and `accessibilityDropPoint` with descriptions.
  - Results announced with the existing announcement post.
  - A keyboard key opening the "Move to ▸" menu on the highlighted row; which key is still to decide.
- **Reduce Motion:** opacity only.

## Build order (engineering standards: tests first, measured, council each step)

1. **Watcher:**
   - the shared move core and refactors (no behaviour change, proved by the existing ~68 move tests);
   - a preflight before stop;
   - the privacy fix to the log.
2. **Channel:** `readRequest` validation, preview, move, wait-for-turn, `moves[]` reporting, `entrypoint`. Go tests drive `handleRequest` through the existing two-home fixture.
3. **App:** the store's move state, the drag and drop, tile feedback, the inline card, the menu and accessibility. Snapshots of every state.
4. **Docs (Fable):** SECURITY.md (what the app writes, the click as the yes, the watcher's checks, the files table), PRIVACY.md, support.md (fields, known limits), README, ROADMAP.
5. **Opus council rounds** until they're satisfied; homelab CI through magi.
6. **Hand test on the real Mac** (the things only real input can show):
   - that a drag starts in the panel and the forbidden cursor appears;
   - that Finder and TextEdit refuse the drop;
   - the context menu;
   - whether macOS 27's menu bar session survives a drag.
7. **A real move both ways between this Mac and homelab:** idle, busy, a session with secret files, and a cancel. Measure each step's time against today's ~3 s.

## Later (not v1)

- Desktop app sessions: what the app does when its child moves.
- `claude rc` sessions: stopping the rc server from respawning them.
- Host to host through the Mac.
- Signing the magi binary with the pinned certificate, so the watcher has a stable TCC identity for pushes from protected folders.
- Tidying the 0755/0644 modes under `~/.magi`.
