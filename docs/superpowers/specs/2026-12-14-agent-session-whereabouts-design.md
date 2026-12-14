---
status: approved
item: ADEVT-688
---

# Record where an agent session's work went (ADEVT-688)

## Intent

A finished agent's work reaches its item only as a free-text comment naming a branch. Once
Weaver closes the session, nothing on the item says where the work went. Loom's kill, the
close's last step, also deletes the session's branch, along with every commit that was
never landed or pushed. So a branch name on its own is not enough after a close. The item
must also say whether the work survived and where.

This item stores on the session's `loom_sessions` row:

- the session's branch, head commit and pull request;
- how far the branch is ahead of its base;
- what a Land or Push through Weaver did.

The item shows them after the session closes.

## Goals

- The row records the branch, head commit and pull request (the item's acceptance criterion), plus
  the `ahead` count and Weaver's land and push results (the owner's decision, below).
- After a close, the item's agent view says where the work went:
  - on the base branch;
  - landed through Weaver (which base, which head);
  - pushed to origin;
  - or none of these, so the branch's commits were deleted with it.
- Every archived session in the item's archive list says the same.

## Non-goals

- **Pull request state.** Only the PR's number and URL are stored. Its state (open, merged) and
  checks change after the close, when Weaver can no longer read them. Pull requests are
  ADEVT-1126.
- **Uncommitted work.** A kill also deletes uncommitted files. Loom's session object has no flag for
  a dirty worktree, and the close's wrap-up already asks the agent to finish. Not covered.
- **Lands and pushes done outside Weaver** (loom's TUI or phone app, a `git push` by hand) are not
  recorded as lands or pushes. A merge into the base by any route still shows, through `ahead`.
- **A count of commits made after a push.** `ahead` counts commits that aren't on the base, not
  commits since the push, so the line says "later commits" without a number.
- No change to loom.

## Anti-goals

- **Never say work is safe when it may be gone.** Show "On the base branch" only when loom's last
  known `ahead` was 0. Show "Pushed" only when Weaver relayed a push that loom confirmed.
- **Never blank a stored value with a read that lacks it.** Loom answers `head: ""` from a pause
  until its next tick, and reports parity unknown for the whole pause.

## Decision (owner, 2026-12-14): option C

Three options were considered:

- **A.** Branch, head and PR only. The item could not tell landed work from deleted work.
- **B.** A, plus Weaver's own land and push results. This misses a merge done outside Weaver, such
  as the owner's local `--no-ff` merges into `main`, which would read as "not landed".
- **C (picked).** B, plus loom's `ahead` count. At 0, every commit on the branch is on its base,
  however it got there.

## Decision (owner, 2026-12-14): a push records the commit it sent (option b)

The builder check asked what the line says when the agent commits after a push. Loom's push
answers notices only, and it commits uncommitted work just before it pushes, so its answer can't
say which commit it sent.

- **(a)** "Last pushed to origin on {{date}}" only. Commits made after the push would vanish
  without the line saying so.
- **(b) (picked).** Record the head that a loom read shows one tick after the push, and say when
  the final head differs from it.

## What loom reports (read in loom at `0a22b6c7`, which has ADEVT-912)

`GET /api/v1/sessions/{id}` (`sessionJSON`, `internal/web/fleet.go`):

- `branch`: the session's branch name.
- `head`: the full SHA of the branch's tip (`refs/heads/<branch>`), or `""` while unknown. Loom's
  health tick reads it every 3 s while the session runs. A pause clears it, and the next tick reads
  it once. A failed read clears it.
- `ahead`, `behind` and `parity_known`: the count from `git rev-list --left-right --count
  branch...base`, local refs only. The base is the workspace's configured or auto-detected branch,
  local `refs/heads/<name>` first, then `origin/<name>` only when there is no local one
  (`session/git/base.go`, `ResolveBaseCommit`). So a fast-forward land and a local `--no-ff` merge
  both bring `ahead` to 0. **Parity is unknown (`parity_known: false`, `ahead: 0`) while the session
  is paused or recoverable** (`session/instance.go`, `UpdateParity`), and also before the first
  count and after a failed one.
- `pr`: `{number, state, checks, url?}` or null. `url` is omitted when empty.
- Loom's session and workspace objects name no base branch. Only a land's answer does
  (`{base, head, already, notices}`).

## Design

### Storage

A migration, `000101_loom_session_whereabouts` (renumber it if `main` has taken 101 by the merge),
adds nullable columns to `loom_sessions`:

| Column | Type | Written from |
|---|---|---|
| `branch` | `TEXT` | every loom read, when `branch` is not empty |
| `head_commit` | `TEXT` | every loom read, when `head` is not empty |
| `ahead` | `INTEGER` | every loom read, when `parity_known` is true |
| `ahead_head` | `TEXT` | with `ahead`: the same read's `head`, null when that was empty |
| `pr_number` | `INTEGER` | every loom read, when `pr` is not null (with `pr_url`) |
| `pr_url` | `TEXT` | as above; null when loom sends no URL |
| `landed_base` | `TEXT` | a land loom confirmed, `already` included |
| `landed_head` | `TEXT` | as above |
| `landed_at` | `TIMESTAMPTZ` | as above, Weaver's clock, UTC |
| `pushed_at` | `TIMESTAMPTZ` | a push loom confirmed (a 200), Weaver's clock, UTC |
| `pushed_head` | `TEXT` | cleared by each confirmed push; set by the first loom read taken a tick after it (below) |

Every write keeps `WHERE ended_at IS NULL`, as the usage write does. An ended row never changes,
so its values are the last ones seen before the kill. A read that lacks a value keeps the stored
one: an empty `branch` or `head`, `parity_known: false`, or `pr: null`. A later land replaces an
earlier one, and a later push moves `pushed_at`.

**`ahead` is paired with the head it was measured at** (builder check; my call). A read after
a pause stores a head but no count, so the stored head can be newer than the stored count. For
example: a land brings `ahead` to 0, then the agent commits in its wrap-up turn, then the close
pauses within loom's 3 s tick. The row would end with `ahead = 0` and a newer head.

So `ahead` and `ahead_head` are always written together, from the same read. Loom's tick reads
the head just before it counts parity (`core/tick.go`, `probeJob`), so the two belong together.
A count is usable only while `ahead_head` equals `head_commit`; otherwise it is unknown. The
API sends `ahead` as null whenever it isn't usable, so the web never sees a count paired with
the wrong head. The alternative, nulling `ahead` whenever a parity-less read moves the head,
loses the count for good and has to be applied at every read site.

`model.LoomSession` gains the fields, and `scanLoomSession` and `loomSessionColumns` read them.
The column list feeds every query that reads a row, so they all carry the fields.

### Writing from loom's reads

`loom.Client.Session` already decodes the fields Weaver stores into `loom.SessionState`. It also
decodes `branch`, `head`, `ahead`, `parity_known` and `pr` (number, URL). `applyState`, the one
place every read stores state, stores them too. Its callers include `loom.sync`, the item view's
live read, the prompt read, the transition read and the close's reads, so every read that stores
state stores these. Like usage, a failed store is logged and never fails the read. The service
also mirrors the stored values onto the in-memory row.

`AdvanceCloses` calls only `storeUsage` before `advanceClose`, not `applyState`. It must store the
whereabouts there too, before `advanceClose` can end the row.

### The read before the kill

Closing pauses the session first. `closePausing` reads loom right after the pause, when `head` is
`""` and parity is unknown, so that read stores neither. The stored head is then the one from
before the pause. That head is at most one tick (3 s) old, so it can miss a commit the agent made
in the last seconds of its wrap-up turn.

`closeKilling` therefore reads loom's session once more before it calls `Kill`, and stores what it
read through the same write. By then the copy and the archive have run, and loom's tick has
normally read the paused branch's tip. If it hasn't, the read answers `""` and the stored head
stays.

This read is best-effort. If it fails, the failure is logged and the kill goes ahead with the
values already stored: a close never stalls on an extra read. A 404 is not a special case here,
since the kill that follows answers the same 404 and `closeKilling` already handles it.

`ahead` isn't read again after the pause, because loom reports parity unknown while paused. The
stored count is from the last read before the pause. A paused agent can't commit, so only a merge
into the base made while the close waits (for jobs, say) is missed: the item then shows the
branch as not on its base. That is the accepted limit.

### Writing from Land and Push

- `AgentSessionService.Land` decodes loom's answer and stores `landed_base`, `landed_head` and
  `landed_at` with a new repository method. An answer it can't decode is relayed unchanged and
  stores nothing (log a warning). A failed store is logged and never fails the land, because the
  land has already happened in loom. The answer to the client is unchanged.
- `AgentSessionService.Push`, after a 200, stores `pushed_at` and clears `pushed_head` in one
  write. A failed store is logged and never fails the push. Nothing is stored for an unconfirmed
  push (`agent_push_unconfirmed`) or a refused one.
- Neither has stored anything until now. `docs/ARCHITECTURE.md`'s "Nothing is stored" sentences
  for land and push change.

### The commit a push sent

Loom's push commits the worktree's uncommitted changes and then pushes, all before it answers.
Loom's tick reads the branch head every 3 s, so a session read taken at least one tick after the
push's answer shows a head at or past the pushed commit.

The same write that stores a loom read's values therefore also sets `pushed_head`, when all of
these hold:

- `pushed_at` is set and `pushed_head` is null;
- the read's `head` is not empty;
- the read was taken at least `pushHeadSettle` after `pushed_at`.

`pushHeadSettle` is 4 s: loom's 3 s tick plus a margin. It is a named constant beside the write.
The whole condition sits in the SQL statement, so two reads can't race each other into it. Cast
each parameter in the `CASE` (api/CLAUDE.md's rule).

The reads that follow a push all go through `applyState`: the item view's live read (every 5 s
while the view is open), `loom.sync` (30 s) and the close's reads, including the one before the
kill. So `pushed_head` is normally set within seconds.

Known limits:

- **A commit made before that read counts as pushed.** That needs a new turn to commit between
  the push's answer and the read. Push waits for the agent's turn to end, so it is unlikely.
- **A push on a session paused in loom** (paused there, not closing through Weaver, since a closing
  session refuses Push). Loom doesn't re-read a paused session's head (ADEVT-949), so if the push
  committed, `pushed_head` and the final head are both the older commit. That commit is an
  ancestor of what was pushed, so the line still says the work is on origin, which is true.
- **The session closes before such a read lands.** `pushed_head` stays null and the line falls
  back to the date (the push part, below).

### API

`agentSessionResponse` (`api/internal/handler/agent_session.go`) gains these fields. The keys are
always present, and the change is additive, so no client breaks.

```json
"branch": "aidanb/adevt-688-weaver-record-wher",   // null when never seen
"head": "0a22b6c7…",                                // full SHA, null when never seen
"ahead": 3,                                          // null unless usable (ahead_head == head)
"pr": {"number": 12, "url": "https://…"},            // null for none; url null when loom sent none
"landed": {"base": "main", "head": "…", "at": "…"}, // null when no land through Weaver
"pushed": {"at": "…", "head": "…"}                   // null when no push through Weaver; head null until read
```

Every route that answers a session row carries them, as it does `usage`: the item view, the
archives list, the Agents pages and the dock lists. `web/src/api/agentSessions.ts`'s session type
gains them.

### Showing it

**Where the work went.** A pure function in `web/src/utils/` maps a session row to one line,
tested in Vitest beside it. "Head" below is the row's `head`. "Ended" means `ended_at` is set.

A live row shows only what a Land or Push through Weaver did: rule 1's land text and rule 2's
parts, with the push part worded as still in progress. Rule 1's base-branch text and rule 3 are
for an ended row only. A fresh session sits at `ahead` 0 before its first commit, and a live
session's commits are still in its worktree, so neither text says anything a live reader needs
(planning; my call).

1. **`ahead === 0`** shows only this, since nothing can be lost:
   - after a Weaver land: "Landed on {{base}} at {{head}}."
   - otherwise: "Every commit is on the base branch (head {{head}})." This is also true for a
     session that never committed, and doesn't claim that work landed (builder check; my call).
     `ahead` is non-null only with a matching head, so `{{head}}` is always filled.
2. **Otherwise the line joins a land part and a push part**, in that order, when either exists:
   - **Land part:**
     - with `ahead` above 0: "Landed on {{base}} at {{landedHead}}; {{count}} later commit(s) not
       on it." (plural keys);
     - with `ahead` unknown: "Landed on {{base}} at {{landedHead}}."
   - **Push part:**
     - `pushed.head` equals head: "Pushed to origin at {{head}}."
     - `pushed.head` differs from head:
       - ended row: "Pushed to origin at {{pushedHead}}; later commits weren't pushed and went
         with the branch."
       - live row: "Pushed to origin at {{pushedHead}}; later commits aren't pushed yet."
     - `pushed.head` null: "Last pushed to origin on {{date}}."
3. **Neither part, and `ahead` above 0:**
   - ended row: "Not landed or pushed when it closed: {{count}} commit(s) went with the branch."
   - live row: nothing; the live Changes tab is where that work is reviewed.
4. **Otherwise, nothing:** a row from before this change, or one loom never reported parity for.

A land at an older head followed by a push of the final head reads: "Landed on main at abc1234;
2 later commits not on it. Pushed to origin at def5678." Each part is true on its own, and
together they say where each commit went.

Heads show as 7-character SHAs, with the full SHA in a tooltip. Use the styled tooltip pattern,
never the native `title`.

**Pane header** (`AgentSessionPane`, used by the dock and the Agents workspace):

- The branch reads from `session.branch`, falling back to the live `loom.branch`, so it stays
  after the close.
- A short head follows the branch.
- When there is a PR, a "PR #{{number}}" link (new tab) follows. It is plain text when loom sent
  no URL.

**Ended view.** When the session isn't live, the "where the work went" line shows under
`agent.ended`.

**Archives** (`AgentArchives`). Each archived session's line shows the branch, short head and the
"where the work went" line beside its final cost.

Every string goes in `web/src/i18n/en.json` and every other locale file.

### Tests

- **Repository:** the queries' text, and each query `PREPARE`d against `scripts/pg-scratch.sh`
  (api/CLAUDE.md's rule). The tests check that an empty, unknown or null value keeps the stored one
  and that an ended row is never written. The `pushed_head` condition is checked against Postgres
  for each case: before `pushHeadSettle`, after it, an empty head, and an already-set
  `pushed_head`.
- **Loom client:** `Session` decodes branch, head, ahead with `parity_known`, and the PR with and
  without a URL.
- **Service:**
  - `applyState` stores the values and keeps stored ones on an empty read.
  - A parity-less read that moves the head leaves `ahead` unusable: the response's `ahead` is
    null.
  - `AdvanceCloses` stores them before `advanceClose`.
  - `closeKilling` reads before the kill and still kills when that read fails.
  - Land stores the result (`already` included) and stores nothing for an undecodable answer.
  - Push stores `pushed_at` and clears `pushed_head` on a 200, and stores nothing on a refusal or
    an unconfirmed push.
  - A read at least `pushHeadSettle` after a push sets `pushed_head`. An earlier read doesn't, and
    a second push clears it again. Use the service's injected clock.
  - A failed store never fails a land or push.
- **Handler:** the response carries the new keys, null when unset (root CLAUDE.md: test at the
  entry point the real client hits).
- **Web:** every branch of the line function's rules in Vitest, plural forms and the live/ended
  tense included.
- **Loom stub** (`test/e2e/stubs/loom/server.mjs`): a session carries `head`, `ahead`,
  `parity_known` and `pr`, each settable through the stub's hook. `parity_known` goes false while
  the session is paused, as loom's does. A successful push already moves the diff's head to
  `STUB_PUSHED_HEAD`; the session's `head` moves with it.
- **E2E:**
  - Start a session, land it (stub), close it, and check that the item's agent view still shows
    the branch, head and "Landed on main at …" after the close. The archive list shows them too.
  - Close a session with `ahead` above 0 and no land or push, and check the "Not landed or pushed"
    line.
  - Push a session, wait past `pushHeadSettle` for a read, close it, and check "Pushed to origin at
    …" after the close.

### Docs

`docs/ARCHITECTURE.md`:

- `loom.sync`'s paragraph gains the new stored fields and the keep-on-empty rule.
- The land and push paragraphs say what they now store, and how `pushed_head` is read.
- The close's paragraph mentions the read before the kill.

## Left to the builder

- Whether the new fields go in `UpdateState`'s statement or a separate repository write, and
  whether they ride on `loom.SessionState` or a sibling struct.
- The repository method names, and the exact i18n keys and wording within the rules above.
- Where the stub's new hook fields live, following the stub's existing hook pattern.
