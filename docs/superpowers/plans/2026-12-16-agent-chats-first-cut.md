# Agent Chats First Cut Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close an agent from any row that lists it, split "Waiting on you" into "Needs your answer" and "Finished, to review" with words and times on the rows, show when the dock's chat is not the page's (a pull request page counting as its item's), and put the Agent workspace in the sidebar.

**Architecture:** One definition of the two waiting kinds in `web/src/utils/needsYou.ts` feeds the dock's list, the workspace rail, the Feed and the counts. One close button component opens the existing confirm from every row. The dock's provider learns the page's item from the path or from a page's report, and exposes whether it differs from what the dock shows. The only API change is an added `status_since` on session rows, stored from loom's `since`.

**Tech Stack:** Go (chi, `database/sql`, Postgres, golang-migrate), React + TypeScript (Vite, TanStack Query, i18next, Vitest), Playwright against the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-16-agent-chats-first-cut-design.md`. The sub-items' own acceptance criteria are in Weaver: ADEVT-1420, 1421, 1427, 1429, 1431, 1432, 1435.

## Global Constraints

- Every commit message starts with `[ADEVT-1418]` and carries no `Co-Authored-By` trailer.
- Run Go, Node and npm through a `make` target, or through the pinned toolchain (root `CLAUDE.md`). Anything that compiles or runs tests goes through loom's work queue.
- Stage and commit by path. Never `git add -A`, `git add .` or `git commit -a`.
- Every user-facing string goes in all nine locale files (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`), translated, with `{{var}}` placeholders kept. The `i18n completeness` suite fails on an untranslated value.
- No native `title` tooltips: use the `relative group/<name>` tooltip pattern (`web/CLAUDE.md`). Hide a hover-revealed control with `can-hover:opacity-0`, never `opacity-0`. Never open a `<Modal>` over another.
- Web unit tests are Vitest without a DOM: test pure modules only, and keep every module a test imports free of `@/api/client` (type imports from `@/api/*` are fine).
- A component that can show another namespace's item passes the item's real slug through `paneNamespace` (`web/src/utils/agentDock.ts`) to every request and invalidation.
- Read the dock through the narrowest of `useDockActions`, `useDockHalves`, `useDockFrame`, `useDockLists`.
- The dock's chat must not regress: a visit, a pick, a draft and a close behave as today wherever a task does not say otherwise. Nothing reads a session's live view per list row.
- Names shared across tasks, exactly:
  - column `loom_sessions.status_since TEXT` (NULL = unknown); JSON `status_since` (string or `null`) on every session response; web `AgentSession.status_since?: string | null`;
  - `type WaitKind = 'answer' | 'review'`; `waitKind`, `chatWaitKind`, `sessionWait`, `chatWait`, `waitedFor` in `web/src/utils/needsYou.ts`;
  - `ListGroup = 'answer' | 'review' | 'agents' | 'chats'`; `ListRow.wait`, `ListRow.closable`;
  - `RailEntry.group: 'answer' | 'review' | 'other'`;
  - `canCloseAgent` in `web/src/utils/agentSession.ts`; `CloseAgentButton`, `CloseAgentIcon` in `web/src/components/agent/CloseAgentButton.tsx`;
  - `pageMismatch`, `PageMismatch` in `web/src/utils/dock.ts`; `DockLists.mismatch`, `DockLists.pagePullRequest`; actions `showPageItem`, `reportPageItem`; hook `useDockPageItem`;
  - strings: `assistant.list.answer` "Needs your answer", `assistant.list.review` "Finished, to review", `agent.wait.finished` "Finished {{when}} ago", `feed.chat.finished` "Finished", `agent.close.rowLabel` "Close the agent session for {{item}}", `agents.column.actions` "Actions", `dock.mismatch.line` "Showing {{shown}}. This page is {{page}}.", `dock.mismatch.back` "Show this page's chat", `dock.mismatch.elsewhere` "Not the page you are on", `dock.topLine.pullRequest` "PR #{{number}}". `assistant.list.waiting` and `feed.needsYou.title` are removed.
- Each task updates `docs/ARCHITECTURE.md` where it describes what the task changes, and `make lint-docs` passes.
- E2E specs run in the Docker stack (`docs/claude/e2e-one-spec-docker.md`), under the compose project `weaver-e2e-1418` with `/tmp/e2e-auth-1418`, `--workers=2`. Follow `test/e2e/CLAUDE.md`: fixtures for users and projects, an unnamed `getByRole('dialog')` for a `Modal`, a `waitForResponse` armed before an absence assertion, a `test.setTimeout` for a test that may wait out a 30 s poll.

## Review Focus

1. **A row with no `status_since`** (an API older than the field, a row no sync has touched since the migration, or a string `Date.parse` rejects). The row shows its reason and no time: never "NaN", "Invalid Date" or a thrown error. (Tasks 2 and 3)
2. **A row of another namespace.** Closing it from the dock's list, the rail or the global table sends the request to the item's namespace, not the active one, and the lists refresh. (Task 6)
3. **A close request that fails while its row re-renders.** The dialog stays open with the error, and the row keeps its control. (Task 6)
4. **A long question or title with no spaces.** A 300-character item title never makes the dock's list or the rail scroll sideways at the dock's minimum width. (Tasks 3 and 4)
5. **Moving between pages that report an item.** From one pull request to another, the dock follows to the second one's item; from a pull request to a page with no item, the report is dropped and the dock takes the path it takes leaving an item page. A pull request with no session item reports nothing. (Task 9)

---

### Task 1: `status_since` on session rows (API)

**Files:**
- Create: `api/internal/database/migrations/<next>_loom_session_status_since.up.sql`, `.down.sql` (`make migrate-new name=loom_session_status_since`; `000116` at the time of writing, `000117` after the merge with `main`)
- Modify: `api/internal/model/loom_session.go`, `api/internal/repository/loom_session.go`, `api/internal/service/agent_session.go` (`applyState`), `api/internal/handler/agent_session.go` (`agentSessionResponse`, `toAgentSessionResponse`), `web/src/api/agentSessions.ts`, `docs/ARCHITECTURE.md`
- Test: `api/internal/handler/agent_session_test.go`, `api/internal/service/agent_session_test.go`, `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_db_test.go`

**Interfaces:**
- Produces:
  - `model.LoomSession.StatusSince *string`, filled by every read that scans `loomSessionColumns`; `model.LoomSessionState.Since string`.
  - `UpdateState` writes `status_since = NULLIF(<since>, '')` beside the other state columns.
  - Response JSON `"status_since"`: loom's `since` as loom wrote it, or `null`. On every response built by `toAgentSessionResponse` (the item's view, the project, global, needs-you and mine lists).
  - Web: `AgentSession.status_since?: string | null` (optional: an older API omits it).

- [ ] **Step 1: Write the failing handler test** in `api/internal/handler/agent_session_test.go`, sending the real request through the chi router the file already wires:

```go
// TestAgentSessionHandler_Get_CarriesStatusSince:
// the stored row has StatusSince = ptr("2026-12-16T08:00:00Z");
// GET …/items/{n}/agent-session answers 200 and
// body.data.session.status_since == "2026-12-16T08:00:00Z".
// A second case with StatusSince nil: the key is present and null.
```

- [ ] **Step 2: Write the failing service test** in `api/internal/service/agent_session_test.go`: a sync (the test the file already has for `applyState` storing group and verdict is the model) whose loom answer has `Since: "2026-12-16T08:00:00Z"` calls `UpdateState` with `st.Since == "2026-12-16T08:00:00Z"`, and the row mirrored in memory has `StatusSince` pointing at the same string.

- [ ] **Step 3: Run both and see them fail to compile** on the missing fields.

Run: `cd api && go test ./internal/handler/ ./internal/service/ -run 'StatusSince|applyState' -race`

- [ ] **Step 4: Create the migration.** Up: `ALTER TABLE loom_sessions ADD COLUMN status_since TEXT;`. Down: `ALTER TABLE loom_sessions DROP COLUMN status_since;`.

- [ ] **Step 5: Implement.** Add `status_since` to `loomSessionColumns` directly after `wait_reason`, scan it in `scanLoomSession` in the same position into `StatusSince` (through `sourceRepoNullString`, like `wait_reason`); extend `UpdateState`; set `Since` and mirror `row.StatusSince` in `applyState` (nil for `""`); add the response field. Find every other hand-written column list or `Scan` of a `loom_sessions` row with `grep -n "wait_reason" api/internal/repository/*.go` and keep them in step.

- [ ] **Step 6: Pin and prove the query.** Update the query-text test in `loom_session_test.go` if it pins `UpdateState`. Add `TestDB_LoomSession_UpdateState_StoresStatusSince` to `loom_session_db_test.go`: after `UpdateState` with `Since: "2026-12-16T08:00:00Z"` a read returns it; after one with `Since: ""` a read returns nil. Run the changed `UPDATE` once with `PREPARE` through `scripts/pg-scratch.sh` (`docs/claude/checking-sql-against-postgres.md`).

- [ ] **Step 7: Run the tests.**

Run: `cd api && go test ./internal/handler/ ./internal/service/ ./internal/repository/ -race` and `make test-db`
Expected: PASS.

- [ ] **Step 8: Add the web type field** in `web/src/api/agentSessions.ts`, with a doc comment saying it is loom's `since` as last synced and absent from an older API. Add one line to `docs/ARCHITECTURE.md` where the session row's state fields are described.

- [ ] **Step 9: Commit** the files above: `[ADEVT-1418] API: session rows carry status_since, loom's since as last synced`.

---

### Task 2: The waiting kinds and the wait helpers

**Files:**
- Modify: `web/src/utils/needsYou.ts`
- Test: `web/src/utils/needsYou.test.ts`

**Interfaces:**
- Consumes: `AgentSession.status_since` (Task 1).
- Produces, all exported from `web/src/utils/needsYou.ts`:

```ts
export type WaitKind = 'answer' | 'review'
/** What every list needs of a session row to group it. */
export interface WaitingSession {
  session_group: string | null
  verdict: string | null
  ended_at?: string | null
  close_requested_at?: string | null
}
export function waitKind(s: WaitingSession): WaitKind | null
export function isWaitingOnUser(s: WaitingSession): boolean // waitKind(s) !== null
export function chatWaitKind(tab: AssistantTab): WaitKind | null
export interface Wait { kind: WaitKind; reason: string; approval: boolean; since: string | null }
export function sessionWait(row: WaitingSession & { wait_reason: string | null; status_since?: string | null }): Wait | null
export function chatWait(tab: AssistantTab): Wait | null
/** A bare duration ("5m", "1h 30m"), "< 1m" under a minute or for a time in the future; null when `since` is null or not a date. */
export function waitedFor(since: string | null | undefined, now: number): string | null
```

- [ ] **Step 1: Write the failing tests** in `needsYou.test.ts`:

```ts
describe('waitKind', () => {
  it('is answer for needs_you', () => expect(waitKind({ session_group: 'needs_you', verdict: null })).toBe('answer'))
  it('is review for your_turn judged done', () => expect(waitKind({ session_group: 'your_turn', verdict: 'done' })).toBe('review'))
  it('is null for your_turn with another verdict', () => expect(waitKind({ session_group: 'your_turn', verdict: 'stopped' })).toBeNull())
  it('is null for working and paused', () => { /* both groups */ })
  it('is null once ended', () => expect(waitKind({ session_group: 'needs_you', verdict: null, ended_at: '2026-12-16T08:00:00Z' })).toBeNull())
  it('is null while closing', () => expect(waitKind({ session_group: 'needs_you', verdict: null, close_requested_at: '2026-12-16T08:00:00Z' })).toBeNull())
})
// isWaitingOnUser: true exactly when waitKind is not null (the existing cases stay, plus the closing one).
// chatWaitKind: 'answer' for awaiting_approval, and for an idle chat with attention.verdict 'needs_you';
//   'review' for an idle item chat with attention.verdict 'done'; null for a done verdict with a turn in flight,
//   for a general chat, and for no attention.
// sessionWait: { kind: 'answer', reason: 'Which port?', approval: false, since: '2026-12-16T08:00:00Z' } for a
//   needs_you row with that wait_reason and status_since; reason '' for a null wait_reason; since null when
//   status_since is undefined; null for a working row.
// chatWait: approval → { kind: 'answer', reason: '', approval: true, since: null };
//   verdict needs_you → { kind: 'answer', reason: gist, approval: false, since: attention.at };
//   verdict done → kind 'review'; a busy chat → null.
// waitedFor('2026-12-16T08:00:00Z', Date.parse('2026-12-16T08:00:30Z')) === '< 1m'
// waitedFor('2026-12-16T08:00:00Z', Date.parse('2026-12-16T09:30:00Z')) === '1h 30m'
// waitedFor('2026-12-16T09:00:00Z', Date.parse('2026-12-16T08:00:00Z')) === '< 1m'   (a clock ahead)
// waitedFor(null, n), waitedFor(undefined, n), waitedFor('not a date', n) are all null
// stillWaiting: false for a view whose session has close_requested_at set and no ended_at.
```

- [ ] **Step 2: Run and see them fail.** Run: `cd web && npx vitest run src/utils/needsYou.test.ts`

- [ ] **Step 3: Implement.** `isWaitingOnUser` keeps its name and callers. `stillWaiting` returns false for a closing session (`close_requested_at` set, not ended) before it reads loom's group. `waitedFor` uses `formatDuration` from `@/utils/duration`, as the Feed's private copy does today.

- [ ] **Step 4: Run the file's tests, then the whole web unit suite**, since `isWaitingOnUser` has callers in `dock.ts`, `agentDock.ts`, `agentWorkspace.ts` and `assistantList.ts`.

Run: `cd web && npx vitest run` and `npm run typecheck`
Expected: PASS.

- [ ] **Step 5: Commit:** `[ADEVT-1418] The two waiting kinds: needs your answer, and finished`.

---

### Task 3: The dock's list: four groups, the status word, the waiting line

**Files:**
- Modify: `web/src/utils/assistantList.ts`, `web/src/components/dock/DockList.tsx`, `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/assistantList.test.ts`, `test/e2e/tests/workitems/agents-dock.spec.ts`, and the existing specs that name the old group (`grep -rln "Waiting on you" test/e2e`)

**Interfaces:**
- Consumes: Task 2's `waitKind`, `chatWaitKind`, `sessionWait`, `chatWait`, `waitedFor`, `Wait`.
- Produces: `ListGroup = 'answer' | 'review' | 'agents' | 'chats'`; `ListRow.wait: Wait | null`. Strings `assistant.list.answer`, `assistant.list.review`, `agent.wait.finished`; `assistant.list.waiting` removed. Test IDs on a row: `dock-row-status` (the status word) and `dock-row-wait` (the second line).

- [ ] **Step 1: Write the failing unit tests** in `assistantList.test.ts` (the file's builders for a tab and an agent row are the model):

```ts
// groups: with one needs_you agent, one done agent, one working agent, one chat judged needs_you on a
//   fourth item, one chat judged done on a fifth and one idle chat on a sixth:
//   model.groups.map(g => [g.group, g.rows.map(r => r.displayId)]) equals
//   [['answer', [needsYouAgent, needsYouChat]], ['review', [doneAgent, doneChat]], ['agents', [working]], ['chats', [idle]]]
// a row whose agent is working and whose chat waits for an approval is in 'answer'
// a row whose agent is done and whose chat is judged needs_you is in 'answer' (answer wins over review)
// a closing agent that loom still groups needs_you is in 'agents'
// order inside 'answer': rows sort by wait.since, oldest first, agents and chats together; a row with
//   since null (an approval, or no status_since) comes after every timed row, in input order
// wait: the answer-agent row has wait = { kind: 'answer', reason: <wait_reason>, approval: false, since: <status_since> };
//   a working agent's row with a chat judged needs_you has that chat's wait; a row in 'agents' or 'chats' has wait null
// filterList keeps wait and the group order
```

- [ ] **Step 2: Run and see them fail.** Run: `cd web && npx vitest run src/utils/assistantList.test.ts`

- [ ] **Step 3: Implement `listModel`.** A row's group: `answer` when its agent's `waitKind` or any chat's `chatWaitKind` is `answer`; else `review` when one of them is `review`; else `agents` with a live agent, else `chats`. `row.wait` is the agent's `sessionWait` when the agent's kind is the row's group, else the `chatWait` of the first chat, in the row's chat order, whose kind is. Sort `answer` with a stable sort on `Date.parse(wait.since)`, unparsable or null last. `review` keeps today's order (agents' rows, then chats').

- [ ] **Step 4: Run the unit tests.** Expected: PASS.

- [ ] **Step 5: Write the failing E2E tests** in `agents-dock.spec.ts`:

```ts
// 'the list groups agents that need an answer apart from finished ones': two agent items through the loom
//   stub, one left asking (setStubState group 'needs_you', ask: true), one set to group 'your_turn', verdict
//   'done'. Open the dock's list: the group named 'Needs your answer' holds the first row and the group named
//   'Finished, to review' the second; no group is named 'Waiting on you'.
// 'a row says its status, and a waiting row what is asked and for how long': the asking row's
//   dock-row-status has text 'Needs you'; its dock-row-wait contains 'Claude asked a question' and matches
//   /Waiting (< 1m|\d+m)/; the finished row's dock-row-wait matches /Finished (< 1m|\d+m) ago/; a working
//   agent's row has a dock-row-status 'Working' and no dock-row-wait.
// 'a long question never widens the list': with the dock dragged to its minimum width and the asking
//   agent's item titled with 300 characters and no space, the list's nav has scrollWidth <= clientWidth.
```

- [ ] **Step 6: Implement `DockList`.** `GROUP_LABEL` gains the two keys. Each agent row shows `t('agent.status.<badge>')` as visible muted text (`data-testid="dock-row-status"`, `shrink-0`), replacing the screen-reader-only status. A row with `wait` gets a second line inside its pick button (`data-testid="dock-row-wait"`): the reason truncated to one line (`feed.chat.approval` for an approval), then `feed.needsYou.waiting` for `answer` or `agent.wait.finished` for `review`, with `when: waitedFor(wait.since, Date.now())`; no time when that is null. The title and the reason truncate (`min-w-0 truncate`); nothing else in the row grows. Rows without `wait` stay one line.

- [ ] **Step 7: Add the strings to all nine locales**, remove `assistant.list.waiting`, and update the existing specs that name "Waiting on you" in the dock's list to the group the row now falls in.

- [ ] **Step 8: Run** `cd web && npm run lint && npx vitest run && npm run typecheck`, then the changed specs in the Docker stack.
Expected: PASS.

- [ ] **Step 9: Update `docs/ARCHITECTURE.md`** where it describes the list's groups, and commit: `[ADEVT-1418] Dock list: Needs your answer and Finished, to review, with the status, the question and the wait on each row`.

---

### Task 4: The workspace rail: the same groups and the time

**Files:**
- Modify: `web/src/utils/agentWorkspace.ts`, `web/src/components/agent/AgentRail.tsx`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/agentWorkspace.test.ts`, `test/e2e/tests/workitems/agents-workspace.spec.ts`

**Interfaces:**
- Consumes: Task 2's helpers; Task 3's strings.
- Produces: `type RailGroup = 'answer' | 'review' | 'other'`; `RailEntry` gains `group: RailGroup`; `railGroups(entries: RailEntry[]): { group: RailGroup; entries: RailEntry[] }[]` (only the groups that have entries, in order). Test ID `agent-rail-group` on each group, named by its heading.

- [ ] **Step 1: Write the failing unit tests** in `agentWorkspace.test.ts`:

```ts
// railEntries(rows, chats).map(e => [e.group, e.key]) for a needs_you row, a done row, a working row, a chat
//   judged needs_you, a chat judged done and an idle chat is
//   [['answer', loom:needs], ['answer', chat:needs], ['review', loom:done], ['review', chat:done],
//    ['other', loom:working], ['other', chat:idle]]
// each part keeps its input order (two needs_you rows stay in the order given)
// a closing row that loom still groups needs_you is 'other'
// railGroups drops an empty group and keeps the order answer, review, other
// currentEntryKey is unchanged by the grouping (the existing cases stay)
```

- [ ] **Step 2: Run and see them fail.** Run: `cd web && npx vitest run src/utils/agentWorkspace.test.ts`

- [ ] **Step 3: Implement `railEntries` and `railGroups`.** A loom row's group is its `waitKind`, a chat's its `chatWaitKind`; null maps to `other`.

- [ ] **Step 4: Write the failing E2E test** in `agents-workspace.spec.ts`:

```ts
// 'the rail groups agents that need an answer apart from finished ones, and says how long each has waited':
//   an asking agent and a finished one. The rail's group named 'Needs your answer' holds the first row, whose
//   text matches /Waiting (< 1m|\d+m)/; the group named 'Finished, to review' holds the second, whose text
//   matches /Finished (< 1m|\d+m) ago/. With the asking agent's item titled with 300 characters and no space, the
//   rail's scroller has scrollWidth <= clientWidth.
```

- [ ] **Step 5: Implement `AgentRail`.** Draw `railGroups(entries)`: each group is a `role="group"` labelled by a small heading (`assistant.list.answer`, `assistant.list.review`, `assistant.list.agents`) with its own `<ul>`; one scroller (`overflow-y-auto overscroll-contain`) holds all the groups. A row with a wait (`sessionWait(row)` or `chatWait(tab)`) shows the time after its reason line, with the same two strings as Task 3; a wait with no reason still shows its time. Row markup, test IDs and the current-row marking stay.

- [ ] **Step 6: Run** the web checks and the changed spec. Expected: PASS.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`** for the rail's order, and commit: `[ADEVT-1418] Workspace rail: the two waiting groups, and how long each row has waited`.

---

### Task 5: The Feed's two sections, and counts of blocked agents only

**Files:**
- Modify: `web/src/components/agent/NeedsYouFeed.tsx`, `web/src/utils/needsYou.ts`, `web/src/hooks/useAssistant.ts`, `web/src/hooks/useAgentSession.ts`, `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/needsYou.test.ts`, `test/e2e/tests/workitems/feed-need-yous.spec.ts`, `test/e2e/tests/admin/assistant-waiting.spec.ts`, and the other specs that name "Need yous" (`grep -rln "Need yous" test/e2e`)

**Interfaces:**
- Consumes: Task 2's helpers.
- Produces:
  - `needsYouBadge(rows: WaitingSession[] | undefined): number | undefined` counts rows whose `waitKind` is `answer`.
  - `finishedChats(tabs: AssistantTab[] | undefined): AssistantTab[]` in `needsYou.ts`: the chats whose `chatWaitKind` is `review`, newest `attention.at` first.
  - `useFinishedChats(enabled: boolean): UseQueryResult<AssistantTab[]>` in `useAssistant.ts`, a selector over the chat list's cache entry, as `useWaitingChats` is.
  - Feed sections with `data-testid="feed-answer"` and `data-testid="feed-review"`, each labelled by its heading. String `feed.chat.finished`; `feed.needsYou.title` removed.

- [ ] **Step 1: Write the failing unit tests** in `needsYou.test.ts`:

```ts
// needsYouBadge([needsYouRow, doneRow, closingNeedsYouRow]) === 1; needsYouBadge([doneRow]) === undefined;
//   needsYouBadge(undefined) === undefined
// finishedChats keeps only idle item chats judged done, newest attention.at first, and never a chat that
//   waitingChats returns
```

- [ ] **Step 2: Run, see them fail, implement both, run again.** Run: `cd web && npx vitest run src/utils/needsYou.test.ts`

- [ ] **Step 3: Write the failing E2E tests** in `feed-need-yous.spec.ts`:

```ts
// 'the Feed lists agents that need an answer apart from finished ones': an asking agent and a finished one.
//   feed-answer has the heading 'Needs your answer', the count 1 and the first agent's entry; feed-review has
//   the heading 'Finished, to review', the count 1 and the second's. No heading reads 'Need yous'.
// 'the sidebar and the top bar count only agents that need an answer': with one finished agent and no asking
//   one, the Feed's sidebar badge and the top bar's Agents count are absent (wait for the needs-you response
//   first); after the stub makes a second agent ask, both read 1.
```

And in `assistant-waiting.spec.ts`: a chat judged done lists under "Finished, to review" on the Feed with the text "Finished", and a chat judged needs_you stays under "Needs your answer".

- [ ] **Step 4: Implement the Feed.** Split `useNeedsYou`'s rows with `waitKind` (a closing row is in neither). The first section lists the `answer` rows and then `useWaitingChats`' chats; the second the `review` rows and then `useFinishedChats`' chats. Each section has its `<h2>` and count and is left out when empty; the empty text shows when both are empty; loading and error states stay as they are. `NeedsYouFeedEntry` reads the time from `view?.loom?.since ?? row.status_since` through `waitedFor`, and words it by the row's kind. `WaitingChatFeedEntry` takes the chat's `chatWait`: for `review` the reason is the gist, else `feed.chat.finished`, and the time uses `agent.wait.finished`. The private `waitedFor` in this file goes.

- [ ] **Step 5: Update the strings in all nine locales and the specs that name "Need yous".**

- [ ] **Step 6: Run** the web checks and the changed specs. Expected: PASS.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`** for the Feed's sections and the counts, and commit: `[ADEVT-1418] Feed: Needs your answer and Finished, to review; the counts say how many are blocked`.

---

### Task 6: Close an agent from a row

**Files:**
- Create: `web/src/components/agent/CloseAgentButton.tsx`, `web/src/components/agent/AgentRowClose.tsx`
- Modify: `web/src/utils/agentSession.ts`, `web/src/utils/assistantList.ts`, `web/src/components/agent/CloseAgentModal.tsx`, `web/src/components/agent/AgentSessionPane.tsx`, `web/src/hooks/useAgentSession.ts`, `web/src/components/dock/DockList.tsx`, `web/src/components/dock/Dock.tsx`, `web/src/components/agent/AgentRail.tsx`, `web/src/pages/GlobalAgentsPage.tsx`, `web/src/pages/ProjectAgentsPage.tsx`, `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/agentSession.test.ts`, `web/src/utils/assistantList.test.ts`, `test/e2e/tests/workitems/agent-close.spec.ts`, `test/e2e/tests/workitems/agents-dock-namespace.spec.ts`

**Interfaces:**
- Produces:

```ts
// web/src/utils/agentSession.ts
/** canCloseAgent: a live session that is not closing, has no failed close, and whose viewer may manage it. */
export function canCloseAgent(s: AgentSession | null | undefined, canManage: boolean): boolean

// web/src/components/agent/CloseAgentButton.tsx
/** The bare control: a CircleX icon button with the "Close session" tooltip. */
export function CloseAgentIcon(props: { displayId: string; onClick: () => void; className?: string }): ReactElement
/** The control with its own confirm: the button while `show`, the dialog while open whatever `show` says. */
export function CloseAgentButton(props: {
  projectKey: string
  itemNumber: number
  /** The item's real namespace slug; the button applies paneNamespace. */
  namespace: string
  displayId: string
  show: boolean
  variant: 'icon' | 'text'
  /** The text variant's label; defaults to agent.close.button. */
  label?: string
  className?: string
}): ReactElement | null

// web/src/components/agent/AgentRowClose.tsx: a table cell's content: reads useAgentCanManage for the row's
// project (through paneNamespace) and draws <CloseAgentButton variant="text">.
export function AgentRowClose(props: { session: AgentSession; projectKey: string; itemNumber: number; namespace: string; displayId: string }): ReactElement | null

// web/src/utils/assistantList.ts
ListRow.closable: boolean // canCloseAgent(agent, agent.can_answer); false for a row with no live agent
```

- Both buttons carry `data-testid="close-agent"` and the accessible name `agent.close.rowLabel` (icon) or their label (text).

- [ ] **Step 1: Write the failing unit tests.** In `agentSession.test.ts`: `canCloseAgent` is true for a live session with `canManage`; false without `canManage`, for null, for an ended session, for one with `close_requested_at` set, and for one with `close_step: 'failed'` and no `close_requested_at`. In `assistantList.test.ts`: `closable` is true for a live agent's row with `can_answer`, false with `can_answer: false`, false while closing, false for a chat-only row.

- [ ] **Step 2: Run, see them fail, implement `canCloseAgent` and `closable`, run again.**

Run: `cd web && npx vitest run src/utils/agentSession.test.ts src/utils/assistantList.test.ts`

- [ ] **Step 3: Write the failing E2E tests** in `agent-close.spec.ts` (its existing close-from-the-pane tests are the model for the stub and the waits):

```ts
// 'closes an agent from its row in the dock list without opening its session': on a page that is not the
//   item's, with the dock's list open, the row's control named 'Close the agent session for <ID>' opens the
//   confirm; Close session sends POST …/agent-session/close; the row's status reads 'Closing' and the
//   control is gone. The dock never showed the agent view (the agent-view test ID stays absent).
// 'closes an agent from the workspace rail': the same from a rail row.
// 'closes an agent from the project Agents table and the global one': the row's 'Close session' button,
//   the confirm, then the row's badge reads 'Closing' and the button is gone, on each page.
// 'a viewer sees no close control on a row': a project member with the viewer role sees the rows on the
//   project table and no close-agent control (wait for the members response first).
// 'a close that fails keeps the dialog open with its error': route the close POST to a 500; the dialog
//   stays, shows the error text, and after Cancel the row still has its control.
```

And in `agents-dock-namespace.spec.ts`: closing a row of another namespace from the dock's list sends the close to that namespace's path (assert the request URL's namespace segment), and the row turns to "Closing".

- [ ] **Step 4: Implement the shared pieces.** `CloseAgentModal.confirm` becomes `await close.mutateAsync()` in a try/catch, calling `onClose` after success. `useInvalidateAgentSession` also invalidates `['global', 'agent-sessions']`. `AgentSessionPane` uses `canCloseAgent` for its existing button.

- [ ] **Step 5: Implement the surfaces.**
  - **Dock list:** a row with `closable` draws `CloseAgentIcon` as a sibling of its pick button, left of the chats' ✕ when the row has both, hidden with `can-hover:opacity-0` until the row is hovered, focused or active; the pick button's right padding grows to clear the controls it has. `DockList` gains `onCloseAgent: (row: ListRow) => void`. `Dock` keeps the row being closed in state and draws one `CloseAgentModal` for it, outside the list, with `paneNamespace(row.item.namespace, activeNamespace?.slug)`; the list stays open. It is never open together with the busy-close dialog.
  - **Rail:** each loom row's `<li>` is `relative`, and `CloseAgentButton variant="icon"` sits at its top right, a sibling of the link, with `show={canCloseAgent(row, row.can_answer)}`.
  - **Tables:** both pages gain a last column (heading `agents.column.actions`, screen-reader-only) whose cell is `AgentRowClose`; chat rows get an empty cell. Sum the fixed column widths and raise the table's `min-w` by the new column's width (`docs/claude/datatable-column-widths.md`).

- [ ] **Step 6: Add the strings to all nine locales.**

- [ ] **Step 7: Run** the web checks and the two specs. Expected: PASS.

- [ ] **Step 8: Update `docs/ARCHITECTURE.md`** where it says "Close session" lives only in the pane, and commit: `[ADEVT-1418] Close an agent from its row: the dock list, the workspace rail and both Agents tables`.

---

### Task 7: Close a finished agent from the Feed and the pin

**Files:**
- Modify: `web/src/components/agent/NeedsYouAnswer.tsx`, `docs/ARCHITECTURE.md`
- Test: `test/e2e/tests/workitems/feed-need-yous.spec.ts`, `test/e2e/tests/workitems/agents-dock.spec.ts`

**Interfaces:**
- Consumes: Task 6's `CloseAgentButton`; Task 2's `stillWaiting` (false while closing); Task 5's Feed (a closing row is in neither section).
- Produces: in `NeedsYouAnswer`, beside Approve, for a session whose `agentBadge` is `done` and whose body is `reply`: the text close button; after a failed close, the failure line and the button reading "Retry close".

- [ ] **Step 1: Write the failing E2E tests.**

```ts
// feed-need-yous.spec.ts
// 'a finished agent is closed from its Feed entry': the entry under 'Finished, to review' has a
//   'Close session' button beside Approve; the confirm sends the close; the entry leaves the Feed and the
//   page's URL never changed.
// 'an agent that asks a question offers no close in the Feed': the asking agent's entry has no
//   close-agent control (wait for its agent-session response first).
// 'a failed close shows in the entry, with a retry': with page.route, fulfil the finished item's
//   agent-session GET with the real answer patched to session.close_step 'failed', session.close_error
//   'loom_unreachable' (or another key errors.* already translates) and close_requested_at null. The entry
//   shows 'Closing failed:' with that reason and a button 'Retry close'; its confirm sends the close POST.
// agents-dock.spec.ts
// 'a finished agent is closed from the pin': on the item's page with the assistant view showing, the pin of
//   a finished agent has 'Close session'; after the confirm the pin goes.
```

- [ ] **Step 2: Implement.** With `session = view?.session ?? row`: when the body is `reply` and `agentBadge(session) === 'done'`, draw `CloseAgentButton variant="text"` in the Approve row with `show={row.can_answer && isLive(session) && !isClosing(session)}` and `label` set to `agent.close.retry` when `isCloseFailed(session)`. When `isCloseFailed(session)` and `session.close_error`, draw the pane's failure line above the row: `t('agent.close.failed', { reason: t('errors.' + session.close_error, { message: '' }) })`.

- [ ] **Step 3: Run** the web checks and the two specs. Expected: PASS.

- [ ] **Step 4: Update `docs/ARCHITECTURE.md`** for the Feed entry and the pin, and commit: `[ADEVT-1418] Feed and pin: Close session on a finished agent`.

---

### Task 8: The dock says when its chat is not the page's, with a way back

**Files:**
- Modify: `web/src/utils/dock.ts`, `web/src/utils/assistantTabs.ts`, `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`, `web/src/hooks/useDock.ts`, `web/src/components/dock/Dock.tsx`, `web/src/components/dock/DockTopLine.tsx`, `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/dock.test.ts`, `web/src/utils/assistantTabs.test.ts`, `test/e2e/tests/workitems/agents-dock.spec.ts`

**Interfaces:**
- Produces:

```ts
// web/src/utils/dock.ts
export type PageMismatch =
  | { kind: 'none' }
  | { kind: 'differs'; page: AssistantItemRef }
  | { kind: 'elsewhere' }
export function pageMismatch(shown: DockShown, pageItem: AssistantItemRef | null, onWorkspace: boolean): PageMismatch

// web/src/utils/assistantTabs.ts
/** The way back to the page's item: onRouteChange's step for it, keeping the view the dock shows now. */
export function onReturn(
  s: TabState,
  item: AssistantItemRef,
  chatId: string | null,
  opts: { ask: boolean; view: DockView; kept: DockView },
): RouteStep

// web/src/contexts/dockContext.ts
DockLists.mismatch: PageMismatch          // closedLists: { kind: 'none' }
DockLists.pagePullRequest: number | null  // always null until Task 9
DockActions.showPageItem: () => Promise<void> // rejects when the lookup it starts fails
```

- Test IDs: `dock-mismatch` (the line), `dock-mismatch-back` (its button), `dock-elsewhere` (the top line's mark).

- [ ] **Step 1: Write the failing unit tests.**

```ts
// dock.test.ts: pageMismatch
// shown general, page item A                 → { kind: 'none' }
// shown agents (no item), page item A        → { kind: 'none' }
// shown item A, page item A                  → { kind: 'none' }
// shown item A, page item B                  → { kind: 'differs', page: B }
// shown item A, no page item, not workspace  → { kind: 'elsewhere' }
// shown item A, no page item, on workspace   → { kind: 'none' }
// shown item A, page item B, on workspace    → { kind: 'differs', page: B }
// the same number in another project, or the same key in another namespace, differs

// assistantTabs.test.ts: onReturn
// with an open chat for the item: the state shows that chat, lookup null
// view 'agent', kept 'assistant'  → state.override === 'agent'
// view === kept                   → state.override === null
// no chat, ask true               → the item is wanted and lookup is the item (onRouteChange's own answer)
// no chat, ask false              → the item shows bare, lookup null
```

- [ ] **Step 2: Run, see them fail, implement both functions, run again.**

Run: `cd web && npx vitest run src/utils/dock.test.ts src/utils/assistantTabs.test.ts`

- [ ] **Step 3: Write the failing E2E tests** in `agents-dock.spec.ts`:

```ts
// 'on an item page with another item's chat open, the dock says so and returns in one click': two items, each
//   with an agent. On item B's page with the dock open, pick item A's row in the list. dock-mismatch reads
//   'Showing <A>. This page is <B>.'; the button 'Show this page's chat' puts <B> in the top line, on the view
//   the dock was on, and the line goes. No POST created or reopened a chat beyond what the visit to B's page
//   sent (collect requests to /assistant/ from before the click).
// 'no line while the dock and the page agree, or on General': on B's page showing B, and after picking
//   General, dock-mismatch is absent.
// 'on a page with no item the top line is marked, with no button': from A's page go to the project's list
//   page with the dock still on A: dock-elsewhere is visible with the accessible name 'Not the page you are
//   on', and dock-mismatch is absent.
// 'moving from one item page to the next never shows the line': navigate A's page → B's page by a link, with
//   a MutationObserver installed before the click that records any element with data-testid dock-mismatch;
//   after the top line reads <B>, the record is empty.
```

- [ ] **Step 4: Implement the provider.** The page's item is state the route effect sets in the same pass as the `commit` it makes (the item, or null), so the two never disagree for a render. `mismatch` is `useMemo(() => pageMismatch(display.shown, pageItem, onWorkspace), …)`, in the lists' value with `pagePullRequest: null`. `showPageItem` reads `route.current`, runs `onReturn` with `ask: halves.assistant && itemPage`, the shown view and the kept view, commits, and awaits `lookUp` when the step returns one (as `pickRow` does). Add both fields to `closedLists` and the action to `closedActions` in `useDock.ts`.

- [ ] **Step 5: Implement the dock.** For `differs`, `Dock` draws the line directly under `DockTopLine`, above the tabs: `role="status"`, the text `dock.mismatch.line` with `shown` the top line's display ID and `page` the page item's `<KEY>-<number>`, and the button. A failed return shows through the existing `error` state, as a failed pick does. For `elsewhere`, `DockTopLine` takes `elsewhere: boolean` and draws, between the heading button and the open-item link, a `role="img"` span with lucide's `Unlink`, the accessible name and the tooltip `dock.mismatch.elsewhere`. It sits outside the heading button, so the button's accessible name and text stay as they are.

- [ ] **Step 6: Add the strings to all nine locales.**

- [ ] **Step 7: Run** the web checks, then `agents-dock.spec.ts`, `assistant.spec.ts` and `agents-workspace.spec.ts`, which drive the same provider. Expected: PASS.

- [ ] **Step 8: Update `docs/ARCHITECTURE.md`** for the page's item and the mismatch, and commit: `[ADEVT-1418] Dock: a line when the open chat is not the page's, with a way back`.

---

### Task 9: A pull request page is its session item's page

**Files:**
- Modify: `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`, `web/src/hooks/useDock.ts`, `web/src/utils/dock.ts`, `web/src/pages/PullRequestPage.tsx`, `web/src/components/dock/Dock.tsx`, `web/src/components/dock/DockTopLine.tsx`, `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`, `docs/claude/other-namespace-components.md` (only if it lists the dock's sources of an item)
- Test: `web/src/utils/dock.test.ts`, `test/e2e/tests/workitems/agents-workspace-pull-request.spec.ts`

**Interfaces:**
- Consumes: Task 8's `mismatch`, `pagePullRequest`, the route effect's page item.
- Produces:

```ts
// web/src/contexts/dockContext.ts
export interface PageReport { item: DockItem; pullRequest: number | null }
DockActions.reportPageItem: (report: PageReport | null) => void // read only through useDockPageItem, like setExtras

// web/src/hooks/useDock.ts
/** Tells the dock which item a page that names none in its path is about; cleared when the page unmounts or the item changes. */
export function useDockPageItem(item: DockItem | null, pullRequest: number | null): void

// web/src/utils/dock.ts
/** The pull request the top line names: the report's, while the path names no item and the dock shows the reported item. */
export function shownPullRequest(shown: DockShown, pathItem: AssistantItemRef | null, report: PageReport | null): number | null

// web/src/components/dock/DockTopLine.tsx
DockTopLineShown (kind 'item') gains pullRequest: number | null
```

- [ ] **Step 1: Write the failing unit test** in `dock.test.ts`: `shownPullRequest` is the report's number when the dock shows the reported item and the path names none; null when the dock shows another item, when the path names an item (even the same one), when there is no report, and when the report's `pullRequest` is null.

- [ ] **Step 2: Run, see it fail, implement, run again.**

- [ ] **Step 3: Write the failing E2E tests** in `agents-workspace-pull-request.spec.ts` (`setUpPullRequestItem` in `test/e2e/lib/loom.ts` makes the item, its session and its pull request):

```ts
// 'a pull request page shows its session item in the dock': with the dock open on General's neighbour (the
//   agent view of another item), open the pull request's page. The top line reads '<ID> · PR #<n>' and the
//   dock shows that item's agent; dock-mismatch and dock-elsewhere are absent.
// 'leaving the pull request page behaves as leaving an item page': from there go to the project's list page:
//   the top line no longer names the pull request, and the dock shows what it shows after leaving that
//   item's own page on the same view (assert against the item page's behaviour in the same test).
// 'from one pull request to another the dock follows': two pull request items; open the first's page, then
//   follow a link to the second's: the top line names the second item and its pull request.
// 'a pull request with no session item leaves the dock as it is': a pull request opened by hand for a branch
//   (no session), with the dock on another item: the top line keeps that item and dock-elsewhere shows.
```

- [ ] **Step 4: Implement.** The provider keeps the report in state; the route's item is the path's (`dockRouteItem`), else the report's, and a reported item counts as an item page (`itemPage: true`) for the route effect and for `showPageItem`. `pagePullRequest` is `shownPullRequest(display.shown, <path item>, report)`. `useDockPageItem` calls `reportPageItem` in an effect keyed on the item's namespace, project key and number and on the pull request number, and reports null in its cleanup. `PullRequestPage` calls it with the session item (`pr.items.find((i) => i.session_item)`, in the page's namespace: build the `DockItem` as `PullRequestSidebar` does for its workspace link) and the pull request's number; null while the pull request loads or has no session item. `Dock` passes `pagePullRequest` into the top line, which draws ` · ` and `dock.topLine.pullRequest` after the display ID.

- [ ] **Step 5: Add the string to all nine locales.**

- [ ] **Step 6: Run** the web checks, then this spec and `agents-dock.spec.ts`. Expected: PASS.

- [ ] **Step 7: Update `docs/ARCHITECTURE.md`** (the dock's route item now has two sources), and commit: `[ADEVT-1418] Dock: a pull request page counts as its session item's page`.

---

### Task 10: The Agent workspace in the sidebar

**Files:**
- Modify: `web/src/utils/sidebarNav.ts`, `web/src/utils/navigationCatalog.ts`, `web/src/utils/agentChats.ts`, `web/src/hooks/useAssistant.ts`, `web/src/components/AppSidebar.tsx`, `docs/claude/adding-a-page.md`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/sidebarNav.test.ts`, `web/src/utils/navigationCatalog.test.ts`, `web/src/utils/agentChats.test.ts`, `test/e2e/tests/workitems/agents-workspace.spec.ts`, `test/e2e/tests/workitems/agents-page.spec.ts`

**Interfaces:**
- Produces:

```ts
// web/src/utils/sidebarNav.ts
export function userNavItems(t: Translate, opts?: { agentWorkspace?: boolean }): SidebarNavItem[]
// with agentWorkspace: a fourth item { to: AGENT_WORKSPACE_PATH, label: t('agentWorkspace.title'), icon: BotMessageSquare, end: false }

// web/src/utils/agentChats.ts
/** The agent chats that wait for an answer: what the workspace rail lists under "Needs your answer" beside loom's rows. */
export function waitingAgentChatCount(tabs: AssistantTab[] | undefined): number | undefined

// web/src/hooks/useAssistant.ts
export function useWaitingAgentChatCount(enabled: boolean): number | undefined
```

- [ ] **Step 1: Write the failing unit tests.**

```ts
// sidebarNav.test.ts: userNavItems(t).map(i => i.to) is ['/user/inbox', '/user/watchlist', '/user/feed'];
//   with { agentWorkspace: true } it ends with '/user/agents', labelled t('agentWorkspace.title').
// navigationCatalog.test.ts: with agentsEnabled or assistant, exactly one entry has target.to '/user/agents'
//   and its id is the sidebar's ('user:/user/agents'); with neither, none; for a customer-only user, none.
// agentChats.test.ts: waitingAgentChatCount counts agent chats (not the plain Assistant's) for which
//   chatWaitsOnYou holds; undefined for none and for undefined.
```

- [ ] **Step 2: Run, see them fail, implement the three, and remove the hand-written catalog entry.** `sidebarNav.ts` must stay free of `@/api/client`: `AGENT_WORKSPACE_PATH` comes from `@/utils/agentWorkspace`, which is.

Run: `cd web && npx vitest run src/utils/sidebarNav.test.ts src/utils/navigationCatalog.test.ts src/utils/agentChats.test.ts`

- [ ] **Step 3: Write the failing E2E tests.**

```ts
// agents-workspace.spec.ts
// 'the sidebar opens the Agent workspace from any page, with the count of agents that need an answer': from a
//   project's list page, the sidebar link 'Agent workspace' shows the badge 1 with one asking agent and one
//   finished one, and a click lands on /user/agents. The command palette lists 'Agent workspace' once.
// agents-page.spec.ts (beside its no-assistant, loom-off checks)
// 'without agents or the assistant the sidebar has no Agent workspace entry': wait for the settings response,
//   then assert the link's absence.
```

- [ ] **Step 4: Implement `AppSidebar`.** Pass `{ agentWorkspace: agentsEnabled || assistant }` to `userNavItems`, and give the entry the badge `sumBadge(needsYouCount, waitingAgentChatCount)`. Check that the entry's active state does not also light the scoped Agents link.

- [ ] **Step 5: Run** the web checks and the two specs. Expected: PASS.

- [ ] **Step 6: Update `docs/claude/adding-a-page.md`**, which names the workspace as its example of a page with no sidebar entry: say the convention still holds for such a page, and name no example that no longer exists. Update `docs/ARCHITECTURE.md`. Commit: `[ADEVT-1418] Sidebar: an entry for the Agent workspace, with the count of agents that need an answer`.

---

### Task 11: Release notes, and the gates on the merged tree

**Files:**
- Modify: `RELEASE_NOTES.md`, `docs/superpowers/specs/2026-12-16-agent-chats-first-cut-design.md` (`status: implemented`)

- [ ] **Step 1: Write the release notes entry** in the file's current style: closing from a row; the two waiting groups and what the counts now mean; the row text; the mismatch line and the pull request page; the sidebar entry; the added `status_since` field.

- [ ] **Step 2: Merge `main` into the branch** and resolve by the guide (`docs/claude/merging-main-before-a-pull-request.md`): the migration number, the locale files, `docs/ARCHITECTURE.md`.

- [ ] **Step 3: Run the gates on the merged tree.**

Run: `make test`, `make test-db`, then `make test-e2e` (under loom's `weaver-e2e` lock).
Expected: all pass. Typecheck the E2E package (`web/node_modules/.bin/tsc --noEmit -p test/e2e`, reading only the changed files' lines).

- [ ] **Step 4: Commit:** `[ADEVT-1418] Release notes: the first cut of agent chat navigation and closing`.
