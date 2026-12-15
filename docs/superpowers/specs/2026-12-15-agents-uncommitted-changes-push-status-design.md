# Agents workspace: uncommitted-only Changes, and a push status instead of Push (ADEVT-1169)

## Intent

Loom now pushes a session's branch after every commit (ADEVT-1161) and can diff only what isn't
committed (ADEVT-1162). The Agents workspace's Changes tab still shows the whole branch against its
base, and its Push button does by hand what loom now does on every commit. The tab should show only
what the agent hasn't committed, say which commit that sits on, and say whether the branch is on
origin. "Push now" stays as a fallback.

The owner doesn't review committed work in the Changes tab: they land when the agent says it's
done. So nothing has to replace the whole-branch view until pull requests (ADEVT-1139) show the
branch's diff.

## Goals

- The Changes tab lists only uncommitted files (untracked included), against the head they sit on.
- A push status line replaces the Push button, with a "Push now" fallback.
- Land keeps working when nothing is left uncommitted.
- A loom without the diff mode or the `push` block gets today's tab, button and dialog.

## Non-goals

- Pointing to a pull request's diff: Weaver has no pull requests yet (ADEVT-1139). The session
  header already links loom's GitHub pull request when there is one (ADEVT-688).
- A mirror sync on a new pushed head (ADEVT-1168).
- Counting unpushed commits: loom reports the branch's `head` and the last pushed head, not the
  commits between them.

## Constraints

- **Loom's fields.** `GET /sessions/{id}/diff?against=head` answers `{base, head, against, files}`,
  with `against: "head"`; an older loom ignores the parameter and leaves `against` out. The session
  object carries `head` (`""` while unknown), `ahead` with `parity_known`, and
  `push: {auto, head, at, error, error_at}`: whether the workspace pushes on commit (off by
  default), the last SHA pushed since loom's daemon started and when, and the latest failure
  (`""` once a push succeeds) and when. `POST …/push` now pushes existing commits only and answers
  `{branch, head, notices}`.
- **No breaking API change** (root CLAUDE.md). Weaver's `GET …/agent-session/diff` keeps its
  meaning without a parameter. Nothing in `mcp/` calls it.
- The API relays loom's session object to the browser unchanged (`AgentSessionView.Loom`), so the
  web reads `push`, `head` and `ahead` from it directly.

## Approaches

Where Land and the push status live, once the Changes tab no longer shows what Land lands:

1. **Both stay in the Changes tab's top row (chosen).** The status replaces the Push button, and
   Land stays where it is. This is the owner's flow today, minus the Push dialog, and the E2E specs
   find the controls where they are now. They still switch to the Changes tab to land.
2. **Both move to the side panel's top strip, beside the tabs**, shown on every tab. That saves a
   tab switch, but the strip already holds the tabs and the widen, hide and refresh buttons, and
   the layout and specs would change more.

The owner picked 1.

## Design

### Changes

- The web asks `GET …/agent-session/diff?against=head`. The handler accepts `against` empty,
  `base` or `head` and answers 400 to anything else. The service passes it to `loom.Client.Diff`,
  which adds `?against=` to loom's request only when it is set. With no parameter, Weaver behaves as
  it does today.
- **An answer with `against: "head"`** draws the uncommitted view. The summary reads "2 files
  uncommitted on 3f9c2ab" (the short `head`), and with no files, "Nothing uncommitted on 3f9c2ab".
  When `head` is empty, both drop the "on …" part.
- **An answer without `against`** is an older loom's full diff, drawn as today ("since <base>"),
  with today's Land gate.
- **Refresh (my call).** The tab reads again when the session's `head` changes, as well as on
  today's signal (the base diff's counts, a running session stopping). A commit empties the
  uncommitted list but leaves the base diff's counts unchanged.

### Land

- **For an uncommitted-view answer, the Land gate is the branch, not the file list.** Land shows
  when no close is under way, the user manages the agent, and the branch has commits not on its
  base: `parity_known` and `ahead > 0`. While loom can't tell (`parity_known` false, as when
  paused), Land shows and loom's answer decides.
- Land still sends the diff's `head`. Loom refuses if the branch has moved since, so what lands is
  the commit the tab names.
- **Uncommitted files hold Land back (corrected in the final review).** Loom refuses a land while
  the session's worktree has uncommitted files, so when the tab lists any, Land is disabled with a
  tooltip saying it waits until the agent commits them. (The first version of this design warned in
  the dialog that they "won't be landed", which assumed a land over a dirty worktree goes ahead.)

### Push status

The status comes from the session object, and shows only when it carries a `push` block. In order:

1. **`push.error` is set:** "Push failed: <loom's words>", in the alert style, with "Push now".
2. **`push.head` equals `head`:** "Pushed 3f9c2ab 2 min ago" (the relative time from `push.at`),
   with no "Push now".
3. **The branch has nothing to push** (`parity_known` and `ahead` 0, nothing pushed): no line.
4. **`push.auto` off:** "Automatic push is off for this workspace", with "Push now". A previous
   push adds "last pushed 3f9c2ab 5 min ago".
5. **`head` is unknown** (`""`, briefly after a start or a pause): no line.
6. **Otherwise** (auto on, `head` ahead of what was pushed, or loom just restarted and hasn't
   pushed yet): "Commits not pushed yet", with "Push now". A previous push adds "last pushed …".

- **"Push now"** relays `POST …/push` without a confirm dialog or a wait for the agent's turn,
  because the new push never commits. It is disabled while a land or a push runs. A failure shows as
  today's alert. A success shows loom's notices, if any, and refetches the session so the status
  line moves (my call: no separate "Pushed" line, which the status already says).
- **A session without `push`** keeps today's Push button, confirm dialog and turn gate unchanged.

### Where the work went, after a close (my call)

Today the closed item's line ("Pushed to origin at abc1234") knows only about pushes made through
Weaver. An automatic push would read as "Not landed or pushed: 3 commits went with the branch".
As built after merging ADEVT-1168, which landed first and keeps loom's push block in its own columns
(`loom_push_head`, `loom_push_at`, …) so that `pushed_at`/`pushed_head` stay Weaver's own Push: the
session JSON's `pushed` is the later of the two records, Weaver's Push or loom's report. An older loom
keeps today's rule: Weaver's push time, with the head from the first read 4 s after it. (This design
first had loom's push overwrite `pushed_at`/`pushed_head`, the approach ADEVT-1168's owner rejected.)

## Left to the builder

- The stub (`test/e2e/stubs/loom/server.mjs`): answer `?against=head` with `against: "head"` and
  its own uncommitted file list, report a `push` block only once a hook sets one (so existing specs
  still see an older loom), and answer push now with `{branch, head, notices}`, moving `push.head`
  to the session's head.
- E2E: the changes spec (the uncommitted view, its empty state and an older loom); the push spec
  (each status case, "Push now", and an older loom's dialog); the land spec (Land with nothing
  uncommitted, Land held back by uncommitted files); the whereabouts spec (a closed session pushed
  automatically).
- Go: handler tests for `against` (relayed, absent, 400), loom client tests for the query, decode
  and store tests for the `push` block, with the SQL run through `scripts/pg-scratch.sh`. Vitest for
  the status, gate and summary rules in `web/src/utils/`.
- Strings in `en.json` and every other locale. Update `docs/ARCHITECTURE.md` wherever it describes
  the Changes tab or Push, and the release notes.
