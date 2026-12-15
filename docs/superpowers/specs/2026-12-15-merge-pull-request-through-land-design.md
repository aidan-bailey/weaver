---
status: approved
item: ADEVT-1373
commit: af0b0a9
---

# Merge a pull request through `land` (ADEVT-1373)

## Intent

Pull requests (ADEVT-1139) can be opened, read, commented on, closed and reopened, but not merged.
The land queue (ADEVT-1146, ADEVT-1374) will automate landing: a merge agent merges, runs the
checks and pushes. It is still some way off, since loom's routine path (ADEVT-1164) is in planning.
Until it ships, the owner wants to **land reviewed work by hand from the pull request**: press
Merge, and the commit the page shows lands on the local base through loom's `land`, the same way
the Agents workspace's Land does today. Once the queue ships, the same Merge button queues instead
(ADEVT-1374).

## Goals

- An open pull request has a **Merge** action. It lands exactly the commit the page shows, through
  the pull request's own session, and marks the pull request merged, recording the landed commit
  and when.
- A land loom doesn't confirm leaves the pull request open and says "try again". A retry lands
  once and marks it merged once.
- Loom's refusals show in loom's words.
- A merged pull request says, until it is true, that the work is on the owner's **local** base
  only and not pushed. The notice clears itself once the base is pushed and the mirror syncs.

## Non-goals

- The land queue and its progress (ADEVT-1374, ADEVT-1170).
- Approvals (ADEVT-1145). Until they exist, the "approved" commit is the one the page shows. Once
  ADEVT-1145 is in, Merge sends the approved head instead.
- Pushing anything. `land` pushes nothing, and the owner pushes main.
- Moving linked items' status after a merge, or adding a line to their Activity.
- Merging a pull request whose session has ended (continuing one is ADEVT-1144).
- Changing the Agents workspace's Land. It keeps calling `land` and leaves pull requests alone.
- A Merge MCP tool.
- Showing "not pushed" in the pull request lists.
- Stopping an agent from calling Merge with its member key (as for Land, ADEVT-687: it has a shell
  in the same repository).

## Anti-goals

These would make the work a failure even if every route answers:

- **A commit nobody saw lands.** Merge sends only the head the page showed. Weaver checks it
  against the stored head, and loom checks it against the branch's tip.
- **Merged without a land.** A pull request is marked merged only after loom confirms the land
  (`200`). An unconfirmed land leaves it open.
- **Two `merged` events, or none, on a retry or a double press.**
- **A refusal reworded or summarised.** The owner acts on loom's words.
- **A live session's row ended because the land answered 404** (root `CLAUDE.md`, ADEVT-687).
- **A merged pull request showing the wrong diff.** Its compare keeps reading the stored merge base
  against the stored head (ADEVT-1139's design, "Which revisions the page reads"), unchanged here.

## Constraints (what exists at `af0b0a9`)

- **Loom's land** (loom `session/git/land.go`, `POST /sessions/{id}/land`):
  - it fast-forwards the workspace's local base to the session branch's tip and pushes nothing;
  - it takes an optional `{"head"}` and refuses with a 409, "the branch moved since it was
    reviewed: its tip is …, not …", when the tip is another commit;
  - it answers `{base, head, already, notices}`. `head` is the **base's tip** after landing, and
    `already` is true when the tip was already on the base (equal to it or an ancestor of it), so a
    repeat is safe;
  - **the head check runs before the `already` check**;
  - it refuses with a 409 when the base has moved since the session branched, among other cases
    (ADEVT-687's notes);
  - it answers 503 to a token after 30 s while it carries on.
- **Weaver's Land** (`AgentSessionService.Land`, `api/internal/service/agent_session.go`):
  - it resolves the item's *active* session through `active()` with `agentWriteRoles`, refuses a
    closing session (`agent_session_closing`) and calls `s.loom.Land(ctx, *row.LoomSessionID, head)`;
  - it maps errors as follows: `loom.ErrNotFound` → 404 `agent_land_unavailable` (the row is never
    ended); `loom.ErrNotSent` → `loom_unreachable`; `loom.ErrUnreachable` or `loom.ErrInvalidBody`
    → 503 `agent_land_unconfirmed`; anything else → `loomError` (a 409 is `loom_rejected` with
    loom's words);
  - it then stores `landed_base`, `landed_head` and `landed_at` on the session row (`recordLand`).
- **Pull requests** (`api/internal/service/pull_request.go`, migration `000107_pull_requests`):
  - `state` already allows `merged`, and `landed_commit` and `merged_at` exist, so **no migration**
    is needed;
  - `setState` moves only between open and closed, and refuses any change to a merged pull request
    (`pull_request_merged`);
  - `session_id` is nullable (`ON DELETE SET NULL`);
  - `head_commit` is the branch's tip as the mirror last showed it, and the page's diff ends there;
  - the worker task `pull_requests.heads` follows open pull requests only.
- **Error mapping:** `handlePullRequestError` (`api/internal/handler/pull_request.go`) already maps
  keyed `ErrConflict` → 409, `ErrUnavailable` → 503, a keyed `ErrNotFound` → 404 and
  `ErrValidation` → 400. Land's keyed errors therefore pass through the pull request handler
  unchanged.
- **The mirror's reader:** `PullRequestMirror` already offers `Resolve` and `MergeBase`. `MergeBase`
  needs two full object IDs (`api/internal/vcs/gitmirror/reader_compare.go`).
- **Web:**
  - `PullRequestHeader.tsx` holds Edit, Close and Reopen and the state error line;
  - `pullRequestNotices` (`web/src/utils/pullRequests.ts`) derives the notices from the pull request
    and the compare's flags;
  - `eventLine` names the timeline's events;
  - `errors.loom_rejected` and `errors.agent_land_unconfirmed` are already localized.

## Approaches

1. **Merge in one request, and check "pushed" when the page reads the compare (picked).** A Merge
   route lands through the pull request's session, reusing Land's loom call and error handling
   factored to take a session row, and marks the pull request merged in the same request. "Not
   pushed yet" comes from one extra mirror check in the pull request's compare. It needs no
   migration and no new background work. *Trade-off:* an unconfirmed land leaves the pull request
   open until Merge is pressed again, and the lists can't show "not pushed".
2. **The same Merge, but the worker checks "pushed".** `pull_requests.heads` would also follow
   merged, unpushed pull requests and store when their commit reached the base. *Trade-off:* a
   migration and more worker code, only so the lists can show it too.
3. **Merge in the background.** Merge would mark the pull request "merging", and a worker would run
   the land and retry until loom confirms. *Trade-off:* no retry for the owner, but a new state and
   a worker task that the queue's own tracking (ADEVT-1170) soon replaces.

The owner picked **1** (2026-12-15). It is the smallest option that does the job, it reuses the
land handling that already works, and it leaves nothing for the queue to tear out. A retry is safe,
so pressing Merge again costs little.

Also decided with the owner: the merged pull request shows a self-clearing "not pushed yet" notice.
The alternatives were a fixed "landed locally" note, or a separate "merged locally" state.

## Design

### API

`POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/merge`, registered
beside `/close` and `/reopen` in `api/cmd/server/main.go`, and in the handler test's router.

- **Body:** `{"head": "<sha>"}`, required: the head the page showed. It must be 40 or 64 lowercase
  hex characters. Anything else, a missing `head`, an unknown field or a body that isn't a JSON
  object is 400 `invalid request body`, as for the item's land route.
- **Who:** the pull request write roles (`load(…, write=true)`): owner, admin and member, plus a
  system administrator. A viewer gets 403. A non-member or a customer gets 404, and a system API key
  403. These are the same people `agentWriteRoles` lets Land today.
- **200:** `{"data": <the pull request JSON>}`, with one extra field `land`: loom's answer
  `{base, head, already, notices}`, unchanged. It is `null` when the pull request was already
  merged before this request.
- **The checks, in order** (all in `PullRequestService.Merge`):

  | Case | Answer |
  |---|---|
  | Already merged | 200, the pull request unchanged, `land: null`, no loom call |
  | Closed | 409 `pull_request_closed` (new): "this pull request is closed; reopen it to merge" |
  | No stored `head_commit` | 409 `pull_request_not_in_mirror` (existing key) |
  | `head` ≠ stored `head_commit` | 409 `pull_request_head_moved` (new): the pull request's head moved since the page loaded |
  | No `session_id`, the session row is gone, it has ended (`ended_at` set) or it has no loom session ID | 409 `pull_request_session_ended` (new): the session has ended, and Merge needs a live session |
  | Session closing | 409 `agent_session_closing` (from Land) |
  | Loom not configured | 503 `loom_not_configured` (from Land) |
  | Loom's answers | as Land maps them: 409/400 `loom_rejected` with loom's words; 503 `agent_land_unconfirmed`; 404 `agent_land_unavailable`; `loom_unreachable`; `loom_unauthorized` |

### Landing a given session

The body of `AgentSessionService.Land`, after `active()`, moves into a new exported method:
`LandSession(ctx, row *model.LoomSession, head string) (json.RawMessage, error)`. It does the
`Enabled` check (`loom_not_configured`), the closing check, the loom call, the error mapping and
`recordLand`, exactly as Land does today. It checks no roles, because its callers do. `Land`
becomes `active()` plus `LandSession`, and its behaviour and tests are unchanged.

`PullRequestService` declares the interface it consumes, `PullRequestLander { LandSession(…) }`, in
`pull_request.go`. `PullRequestDeps` gains `Lander`, wired to the `AgentSessionService` in
`api/cmd/server/main.go`. The pull request's session is read through the existing
`PullRequestSessions.GetByID`.

### Recording the merge

- **Model:** `model.PullRequestEventMerged = "merged"`.
- **Store:** `PullRequestStore.SetMerged(ctx, id, landedCommit string, ev *model.PullRequestEvent)
  (bool, error)`. In one transaction it runs `UPDATE pull_requests SET state = 'merged',
  landed_commit = $2, merged_at = now(), updated_at = now() WHERE id = $1 AND state = 'open'`, and
  inserts `ev` only when a row moved. Check the new query with `scripts/pg-scratch.sh` and `PREPARE`.
- **What is recorded:**
  - `landed_commit` is **the head Merge sent**, never loom's answered `head`. A fast-forward lands
    exactly the reviewed commit, while an `already` answer names the base's tip, which may be
    further on.
  - The `merged` event has the caller as actor, and metadata `{commit: <the head sent>, base:
    <loom's base>, already: <loom's already>}`.
  - If loom's answer lacks `base`, store `""`. The page then falls back to the pull request's
    `base_branch`.
- **A race:** if `SetMerged` moves nothing (a concurrent Merge or Close won), answer the pull request
  as it now is, with the `land` answer. Exactly one `merged` event is ever recorded.
- **The session row:** `LandSession` keeps recording `landed_base`, `landed_head` and `landed_at`.
- **Already on the base:** when loom answers `already: true`, for example because the branch was
  merged into local main by hand, Merge still marks the pull request merged. That is what makes a
  retry after an unconfirmed land work. *(My call: it also lets Merge record work that reached
  local main another way, while the session lives.)*

### "Not pushed yet": `landed_in_base` on the compare

- `PullRequestCompare` gains `LandedInBase *bool`, and `pullRequestCompareResponse` gains
  `landed_in_base` (`true`, `false` or `null`).
- It is set only for a **merged** pull request with a `landed_commit`, when the mirror is on:
  - resolve the base branch's tip (`Resolve(ctx, repoID, pr.BaseBranch)`);
  - then compute `MergeBase(ctx, repoID, tip, landed)`;
  - it is `true` when the merge base equals the landed commit, meaning the commit is on the mirror's
    base, so it was pushed; otherwise it is `false`.
- Any error in this check leaves it `null`, is logged at warn level, and never fails the compare.
- The landed commit is the stored head, which came from the mirror, so the mirror always has it.
- It runs on every compare read of a merged pull request: one resolve and one merge-base. The
  compare's existing revision rules don't change.

### Web

**The Merge button** (`PullRequestHeader.tsx`):

- It shows on an **open** pull request when the user isn't read-only, as the primary button after
  Edit and Close.
- It is disabled, with the reason as its tooltip and accessible description, when:
  - there is no `head_commit` (the `not_in_mirror` notice already explains it);
  - `session` is null or has `ended_at` ("This pull request's session has ended. Merge needs a live
    session.").
- *(My call)* It is **not** disabled while the `mirror_behind` notice shows. Loom's head check
  decides, and its words say what moved.

**The confirm dialog** (a new `MergePullRequestModal.tsx`, with `Modal`, Cancel and Merge):

```
┌ Merge weaver!12? ──────────────────────────────────────┐
│ Fast-forwards your local main to 6a81c99, the commit   │
│ this page shows. Only that commit lands. Nothing is    │
│ pushed.                               [Cancel] [Merge] │
└────────────────────────────────────────────────────────┘
```

- "main" is the pull request's `base_branch`, and the hash is the short `head_commit`.
- The `head` sent is the pull request's `head_commit` as it was when the dialog opened, never a
  later refetch's.
- While the request runs, Merge is disabled and a line says it can take up to a minute. Dismissing
  the dialog doesn't stop the merge, and the dialog closes when the request settles.

**The outcome:**

- **Success:** the page shows the merged pull request (badge Merged, the sidebar's landed commit,
  the timeline line). Loom's `notices`, if any, show once under the header until the page reloads,
  as the Agents workspace's Land shows them:
  - each `text` is a wrapping text node that keeps its line breaks;
  - it is in the error colour when `error` is set, and muted otherwise.
- **Failure:** the header's existing error line, through `getLocalizedError`:
  - a refusal reads "Loom refused the request: …";
  - an unconfirmed land reads "Loom didn't confirm the land. Try again: a repeat is safe.";
  - the pull request is refetched, so a moved head shows.

**After a merge:** invalidate the pull request, its events and compare, the project's and the
item's pull request lists, and the item's agent session, since `recordLand` changed it.

**The timeline** (`eventLine`): `merged` reads "merged {{commit}} into {{base}}", with the short
hash. `base` comes from the event's metadata, falling back to `base_branch` when it is empty.

**The notice** (`pullRequestNotices`, `PullRequestNotices.tsx`):

- The new notice `not_pushed` shows when the pull request is merged and the compare answered
  `landed_in_base: false`.
- Its text: "Merged into your local {{base}} only. It isn't pushed yet; this clears once {{base}} is
  pushed and the mirror syncs."
- It goes last in the order.
- `null`, or a failed compare, shows nothing.
- On a merged pull request, `already_in_base` and `landed_on_base` don't show.

**Strings:** every new string goes in all nine locales (`web/src/i18n/*.json`), keeping the pinned
terms for "pull request" in French and Spanish. That covers:

- the button, the dialog and the disabled reasons;
- the timeline line and the notice;
- `errors.pull_request_closed`, `errors.pull_request_head_moved` and
  `errors.pull_request_session_ended`.

### Agents workspace

Unchanged. Its Land keeps calling the item's land route and never touches pull requests (ADEVT-1146,
decision 1). A pull request whose branch was landed there can still be merged with Merge while its
session lives, since loom answers `already` and Merge records it.

## Tests

- **Handler** (`api/internal/handler/pull_request_test.go`):
  - roles: a viewer gets 403, and a customer or non-member 404;
  - a bad or missing `head` is 400;
  - closed is 409, and already merged is 200 with no loom call;
  - a moved head, no stored head, and an ended or missing session are each a 409 with their key;
  - a closing session is refused;
  - loom's answer comes back as `land`, unchanged;
  - a loom 409 is 409 `loom_rejected` with loom's words, and the pull request stays open;
  - a 503 or a dropped connection is 503 `agent_land_unconfirmed`, with the pull request still open
    and no event;
  - a retry answering `already` marks it merged, with `landed_commit` = the sent head and one
    `merged` event;
  - a loom 404 is 404 `agent_land_unavailable`, and the session row stays live.
- **Service:** Land's existing tests pass unchanged after the `LandSession` refactor. Compare tests
  cover `landed_in_base` true, false and `null` (open, no mirror, a failing check).
- **Repository** (`make test-db`): `SetMerged` moves only an open pull request, stamps
  `landed_commit` and `merged_at`, and records its event once.
- **Web unit:**
  - `pullRequestNotices`: `not_pushed`, and merged pull requests hide `already_in_base` and
    `landed_on_base`;
  - `eventLine` for `merged`, including the `base_branch` fallback.
- **E2E** (`test/e2e/tests/workitems/pull-requests.spec.ts`, or a sibling spec), using the loom
  stub's land hooks (`setStubLand`, `stubLandCalls` in `test/e2e/lib/loom.ts`):
  - Merge sends the pull request's head and the page shows Merged with the timeline line;
  - a refusal shows loom's words and the pull request stays open;
  - a viewer sees no Merge;
  - Merge is disabled once the session has ended.

## Docs

`docs/ARCHITECTURE.md`'s Pull requests section gains the route, `landed_in_base` and the `merged`
event.

## Known gaps (accepted)

- **A retry after the agent commits again.** Loom checks the reviewed head before `already`. If a
  land went through unconfirmed and the agent then commits before the retry, the retry is refused
  ("the branch moved"), and the pull request stays open although the reviewed commit is on local
  main. To recover, once the new commits reach the mirror, review them and Merge again, which lands
  them too. Or close the pull request.
- **Loom lands on another base.** Loom lands on its workspace's base, which it names only in its
  answer. If that isn't the pull request's `base_branch`:
  - the pull request is still marked merged, and the timeline names loom's base;
  - but the "not pushed" check reads `base_branch`, so that notice won't clear.

  This should be rare, since sessions are cut from the workspace's base and pull requests take the
  repository's default branch.
- **Work that reached main without Merge, after its session ended,** stays open. It shows
  `landed_on_base` once pushed and can be closed. Marking it merged is left for later.

## Calls I made

These were mine, not the owner's:

- Merge lands the pull request's own session, never the item's active one.
- Merge is disabled with a reason when there is no stored head, or the session is gone or has
  ended. It is not disabled while the mirror is behind loom.
- Weaver checks the sent head against the stored head before calling loom (`pull_request_head_moved`).
- `landed_commit` is the head sent, never loom's answered head.
- An already-merged pull request answers 200 unchanged, and a closed one 409 `pull_request_closed`.
- `already: true` marks the pull request merged, which also records work merged into local main by
  hand while the session lives.
- Loom's notices show once after a merge and are not stored.
- Linked items don't move, and their Activity gets no line.
- The Agents workspace's Land leaves pull requests alone.
- A base mismatch is recorded, not refused.

## Left to the builder

- The exact copy, within the meanings above.
- Whether loom's notices reuse the Agents workspace's outcome component or a small shared part of
  it.
- How the disabled reason is shown (tooltip, `aria-describedby`, or both).
- Whether the E2E cases extend `pull-requests.spec.ts` or go in a new spec beside it.
