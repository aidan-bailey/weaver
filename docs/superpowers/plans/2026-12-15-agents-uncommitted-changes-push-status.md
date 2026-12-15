# Uncommitted-only Changes and a push status (ADEVT-1169) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The Agents workspace's Changes tab shows only uncommitted work, on the head it sits on, and a push status from loom's `push` block replaces the Push button, while an older loom keeps today's tab, button and dialog.

**Architecture:** Weaver's diff route relays an optional `against` query to loom. The browser reads loom's session object (already relayed raw) for `head`, `ahead`, `parity_known` and `push`, and pure rules in `web/src/utils/` decide the summary, the Land gate and the status line. The worker's session reads also store loom's last pushed head on the row, so the closed item's "where the work went" line covers automatic pushes.

**Tech Stack:** Go (chi, zerolog, Postgres), React + TanStack Query + i18next, Vitest, Playwright with the Node loom stub.

**Spec:** `docs/superpowers/specs/2026-12-15-agents-uncommitted-changes-push-status-design.md`

## Global Constraints

- **No breaking API change:** `GET …/agent-session/diff` with no `against` answers exactly as today.
- **Older loom, diff:** an answer without `against` is the full diff, drawn with today's wording and today's Land gate (files > 0).
- **Older loom, push:** a session object without a `push` object keeps today's Push button, confirm dialog and turn gate, unchanged.
- **Every new UI string** goes in `web/src/i18n/en.json` and, translated (not English), in `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt` and `zh`, keeping `{{var}}` placeholders and `_one`/`_other` suffixes.
- **Times:** loom sends RFC 3339 UTC strings; the browser words them with `relativeTime` (`web/src/utils/relativeTime.ts`); Go stores UTC.
- **The loom stub** changes a session field only when loom would, and stamps `push.at` only when a push happens, never per read (test/e2e/CLAUDE.md).
- **Commits:** subject prefixed `[ADEVT-1169]`, no `Co-Authored-By` trailer (the worktrees don't run `.githooks/commit-msg`), staged by path (`git add <paths>`), never `-a` or `.`.
- **Toolchain:** mise is not installed on this machine: run Go, npm and make through `nix develop -c …`, and run anything that compiles or tests through `loom job run … -- <cmd>` in the foreground, with `--mem 3` for a Go package's tests, `--mem 4` and `GOFLAGS=-p=2` for `make test`, and `--lock weaver-e2e --mem 4` for `make test-e2e`.
- **Edit only under** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1169-weaver-agents-wor_18f15855c046a06a/`.

## Review Focus

1. **Loom's daemon restarted:** `push.head` is `""` while the branch has commits. Expect "Commits not pushed yet." with no "Last pushed" part. Pinned in Task 3 (`pushStatus` cases).
2. **A paused session** (`parity_known` false): Land still shows in the uncommitted view, and the status doesn't claim "nothing to push". Pinned in Task 3 (`landable` and `pushStatus` with `ahead` null).
3. **An unreadable `push.at`:** the line reads "Pushed 3f9c2ab." rather than a dangling time. Pinned in Task 3 (`pushStatusParts` with a `when` that answers `''`).
4. **Push now while the agent's turn is on** (the stub's sessions start Prompting): it is enabled and opens no dialog. Pinned in Task 5 (push spec).
5. **The agent commits while the tab is open:** the head moves and the base diff's counts don't, and the tab re-reads anyway. Pinned in Task 3 (`diffReadDue`) and Task 5 (changes spec).

---

### Task 1: Relay `against` on the diff route

**Files:**
- Modify: `api/internal/loom/client.go` (`Diff`, around line 425)
- Modify: `api/internal/service/agent_session.go` (`LoomClient.Diff` at line 135; `AgentSessionService.Diff` at line 1558; a new error helper beside `errAgentDiffUnavailable`)
- Modify: `api/internal/handler/agent_session.go` (`Diff` at line 656; its service interface)
- Modify: the fakes `ashLoom.Diff` (`api/internal/handler/agent_session_test.go:499`) and `asFakeLoom.Diff` (`api/internal/service/agent_session_test.go:760`)
- Modify: `web/src/i18n/*.json` (the error key), `docs/ARCHITECTURE.md:710`
- Test: `api/internal/loom/client_test.go`, `api/internal/handler/agent_session_test.go`

**Interfaces:**
- Produces: `(*loom.Client).Diff(ctx context.Context, id int64, against string) (json.RawMessage, error)`; `LoomClient.Diff` with the same signature; `(*AgentSessionService).Diff(ctx, info, projectKey string, itemNumber int, against string) (json.RawMessage, error)`; error key `agent_diff_against_invalid` (`model.ErrValidation`, so 400).

- [ ] **Step 1: Write the failing tests**
  - `TestDiff_SendsAgainstOnlyWhenSet` (client): an `httptest` server records `r.URL.RawQuery`. `c.Diff(ctx, 7, "head")` sends `against=head`, and `c.Diff(ctx, 7, "")` sends `""`. Update the existing `TestDiff` calls to pass `""`.
  - `TestAgentSessionHandler_Diff_RelaysAgainst`: after `e.startAgent(t)`, `GET ashBase+"/diff?against=head"` gives 200 and the fake records `diffAgainst == "head"`. A plain `GET ashBase+"/diff"` records `""`. Add `diffAgainst string` and `diffCalls int` to `ashLoom`.
  - `TestAgentSessionHandler_Diff_BadAgainst`: before a start, `?against=tip` gives 404 `agent_session_not_found` (access is checked first). After a start, `?against=tip` gives 400 with key `agent_diff_against_invalid`, and `diffCalls == 0`.
- [ ] **Step 2: Run them and watch them fail.** `loom job run -d "1169 diff against RED" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/handler/ -run "TestDiff|TestAgentSessionHandler_Diff" -race'`. Expect a compile failure on the new argument.
- [ ] **Step 3: Implement.**
  - The client passes `url.Values{"against": {against}}` to `c.do` only when `against != ""`.
  - The service calls `s.active(...)` first. It then refuses anything but `""`, `"base"` and `"head"` with `errAgentDiffAgainstInvalid()`: `model.NewKeyedError(model.ErrValidation, "agent_diff_against_invalid", "changes can be read against base or head only", nil)`. Then it relays.
  - The handler passes `r.URL.Query().Get("against")`.
  - Update both fakes.
  - Add `errors.agent_diff_against_invalid` to all nine locales ("Changes can only be read against the base or the head.").
  - In `docs/ARCHITECTURE.md:710`, say the route relays an optional `against` (`base`/`head`, else 400 `agent_diff_against_invalid`) and loom answers `{base, head, against, files}`, with `against` absent from an older loom.
- [ ] **Step 4: Run them and watch them pass.** Same job, plus `go vet ./...` in `api`.
- [ ] **Step 5: Commit:** `[ADEVT-1169] Diff route relays loom's against mode`

### Task 2: Store loom's pushed head on the session row

**Files:**
- Modify: `api/internal/model/loom_session.go` (`LoomWhereaboutsRead`, line 102)
- Modify: `api/internal/loom/client.go` (`decodeSessionState`, line 330)
- Modify: `api/internal/repository/loom_session.go` (`setWhereaboutsQuery` and `SetWhereabouts`, lines 295–340)
- Modify: `api/internal/service/agent_session.go` (`storeWhereabouts`, line 1882)
- Modify: the fake `asFakeSessions.SetWhereabouts` (`api/internal/service/agent_session_test.go:141`)
- Modify: `docs/ARCHITECTURE.md` (around line 759, the push-head paragraph)
- Test: `api/internal/loom/client_test.go`, `api/internal/repository/loom_session_db_test.go`, `api/internal/service/agent_session_test.go`

**Interfaces:**
- Produces: `model.LoomPushed{Head string; At time.Time}`, and `LoomWhereaboutsRead.Pushed *LoomPushed`, which is nil when loom sent no `push` object, an empty `push.head`, or a `push.at` that doesn't parse as RFC 3339. `At` is in UTC.

- [ ] **Step 1: Write the failing tests**
  - `TestSession_DecodesPush`: a body with `"push":{"auto":true,"head":"<sha40>","at":"2026-12-15T10:00:00Z","error":"","error_at":""}` decodes to `Pushed == &model.LoomPushed{Head: sha40, At: 2026-12-15T10:00:00Z UTC}`.
  - `TestSession_PushUnknowns`: three bodies all decode to `Pushed == nil`: no `push` key, `push.head` `""`, and `push.at` `"soon"`.
  - `TestDB_LoomSessionSetWhereabouts_LoomPush`, on `seedWhereaboutsSession`:
    1. A read with `Pushed{H1, T1}` on a row never pushed: `PushedHead` H1, and `GetForItem` shows `PushedAt` T1 in UTC.
    2. Then a read with no `Pushed` and head hX, 10 s later: the row keeps H1 and T1.
    3. Then `SetPushed(T2)` and a read with `Pushed{H2, T3}`: H2 and T3.
    4. Then a read with no `Pushed` at T3+10 s: the row keeps H2.
  - `TestAgentSync_StoresLoomPush`: the fake loom's state carries `Pushed{"h1", T}`. After `e.sync(t)`, `row.PushedHead` is "h1" and `row.PushedAt` equals T, and `e.sessions.whereaboutsReads[0].Pushed` is the same value.
- [ ] **Step 2: Run them and watch them fail.** `loom job run -d "1169 push store RED" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/service/ -run "TestSession_|TestAgentSync_" -race'`. The DB test runs under `make test-db` in Step 4.
- [ ] **Step 3: Implement.**
  - `decodeSessionState` reads `push` as `*struct{Head, At string}` and parses `At` with `time.RFC3339Nano`.
  - `setWhereaboutsQuery` gains `$7` (the pushed head, a NULL parameter when not reported) and `$8` (its time). Its two push columns become:

    ```sql
    pushed_at   = CASE WHEN $7::text IS NULL THEN pushed_at ELSE $8::timestamptz END,
    pushed_head = CASE WHEN $7::text IS NOT NULL THEN $7::text
                       WHEN pushed_at IS NOT NULL AND pushed_head IS NULL AND $2::text <> ''
                            AND pushed_at <= $6::timestamptz THEN $2::text
                       ELSE pushed_head END,
    ```

  - Update the query's comment: loom's pushed head wins, and the settle rule is for an older loom.
  - After a non-nil result, `storeWhereabouts` sets `row.PushedAt` to `b.Pushed.At` when `b.Pushed != nil`.
  - The fake applies `Pushed` the same way.
  - Check the query with `scripts/pg-scratch.sh` and `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
  - Add a sentence to ARCHITECTURE.md's push-head paragraph: a read carrying loom's `push.head` stores it and `push.at` directly.
- [ ] **Step 4: Run them and watch them pass.** The job above, then `loom job run -d "1169 test-db" --mem 3 -- nix develop -c make test-db`.
- [ ] **Step 5: Commit:** `[ADEVT-1169] Store loom's last pushed head on the session row`

### Task 3: Web types and pure rules

**Files:**
- Modify: `web/src/api/loomTypes.ts` (`Session`, `Patch`, `Pushed`)
- Modify: `web/src/api/agentSessions.ts` (`getAgentDiff`, line 502)
- Modify: `web/src/utils/agentChanges.ts` (`DiffSignal`, `diffSignal`, `diffReadDue`; new `patchScope`)
- Modify: `web/src/utils/agentLand.ts` (`landOffered`; new `landable`)
- Modify: `web/src/utils/agentPush.ts` (new `branchFacts`, `pushStatus`, `pushNowOffered`, `pushStatusParts`)
- Test: `web/src/utils/agentChanges.test.ts`, `web/src/utils/agentLand.test.ts`, `web/src/utils/agentPush.test.ts`

**Interfaces:**
- Produces, in `loomTypes.ts`:
  - `Session` gains `head?: string`, `ahead?: number`, `parity_known?: boolean` and `push?: SessionPush | null`.
  - `export interface SessionPush { auto: boolean; head: string; at: string; error: string; error_at: string }`.
  - `Patch` gains `against?: 'base' | 'head'`.
  - `Pushed` gains `branch?: string` and `head?: string`.
- Produces, in `agentChanges.ts`:
  - `DiffSignal` gains `head: string`.
  - `export type PatchScope = { kind: 'uncommitted'; head: string } | { kind: 'base'; base: string }`, with 7-character SHAs and `''` when unknown.
  - `patchScope(patch: Patch): PatchScope`.
- Produces, in `agentLand.ts`: `landable(patch: Patch, ahead: number | null): boolean`, and `landOffered(facts: { landable: boolean; closing: boolean; canManage: boolean; roleKnown: boolean }): boolean`, which replaces `files: number`.
- Produces, in `agentPush.ts`:
  - `export interface BranchFacts { head: string; ahead: number | null; push: SessionPush | null }`
  - `branchFacts(loom: Session): BranchFacts`, where `ahead` is null unless `parity_known === true`, and `push` is null unless it is an object.
  - `export type PushStatus = { kind: 'failed'; error: string } | { kind: 'pushed'; head: string; at: string } | { kind: 'off' | 'behind'; last: { head: string; at: string } | null } | { kind: 'none' }`
  - `pushStatus(push: SessionPush, head: string, ahead: number | null): PushStatus`
  - `pushNowOffered(status: PushStatus): boolean`
  - `export type PushStatusKey = 'agentPush.status.failed' | 'agentPush.status.pushed' | 'agentPush.status.pushedUndated' | 'agentPush.status.off' | 'agentPush.status.behind' | 'agentPush.status.last' | 'agentPush.status.lastUndated'`
  - `pushStatusParts(status: PushStatus, when: (iso: string) => string): { key: PushStatusKey; params: Record<string, string> }[]`

- [ ] **Step 1: Write the failing tests.** With `A = 'a'.repeat(40)` and `B = 'b'.repeat(40)`:
  - `pushStatus`, in the spec's order:
    - `error: 'rejected: non-fast-forward'` is `{kind:'failed', error}`, even when `push.head === head`;
    - `push.head === head === A` is `{kind:'pushed', head: A, at}`;
    - `ahead` 0 with `auto` false is `{kind:'none'}`;
    - `auto` false, head A, `push.head` B, `ahead` 2 is `{kind:'off', last:{head:B, at}}`;
    - `auto` false, `push.head` `''`, `ahead` 2 is `{kind:'off', last:null}`;
    - `auto` true, head `''`, `ahead` null is `{kind:'none'}`;
    - `auto` true, head A, `push.head` B, `ahead` 2 is `{kind:'behind', last:{head:B, at}}`;
    - `auto` true, head A, `push.head` `''`, `ahead` null (a restart) is `{kind:'behind', last:null}` (Review Focus 1, 2).
  - `pushNowOffered` is true for failed, off and behind, and false for pushed and none.
  - `pushStatusParts`:
    - pushed with `when = () => '2 minutes ago'` gives `[{key:'agentPush.status.pushed', params:{head:'aaaaaaa', when:'2 minutes ago'}}]`;
    - with `when = () => ''` it gives `pushedUndated` with `{head:'aaaaaaa'}` (Review Focus 3);
    - behind with `last` gives `[behind, last]`, and without `last` only `[behind]`;
    - failed gives `[{key:'agentPush.status.failed', params:{error}}]`;
    - none gives `[]`.
  - `branchFacts`:
    - `{parity_known:false, ahead:3}` gives `ahead` null;
    - `{parity_known:true, ahead:0}` gives 0;
    - a session with no `push` gives `push` null, and so does `push: null`.
  - `landable`:
    - against head, no files, `ahead` 2 is true;
    - `ahead` 0 is false;
    - `ahead` null is true (Review Focus 2);
    - with no `against`: no files is false, and one file is true whatever `ahead` is.
  - `landOffered` cases rewritten on `landable`.
  - `patchScope`:
    - `{against:'head', head:A}` is `{kind:'uncommitted', head:'aaaaaaa'}`;
    - with no head it is `head:''`;
    - with no `against` it is `{kind:'base', base: base.slice(0,7)}`.
  - `diffReadDue`: the existing cases gain `head`; a changed `head` with the same counts is true (Review Focus 5); the same head is false.
- [ ] **Step 2: Run them and watch them fail.** `loom job run -d "1169 vitest RED" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentPush.test.ts src/utils/agentLand.test.ts src/utils/agentChanges.test.ts'`
- [ ] **Step 3: Implement** the signatures above.
  - `getAgentDiff` requests `${sessionPath(...)}/diff?against=head`. Update its doc comment: an older loom ignores the parameter.
  - `pushStatus` order:
    1. `error !== ''` is failed;
    2. `head !== '' && push.head === head` is pushed;
    3. `ahead === 0` is none;
    4. `!auto` is off;
    5. `head === ''` is none;
    6. anything else is behind.
    - `last` is `{head: push.head, at: push.at}` when `push.head !== ''`, else null.
  - `pushStatusParts` shortens heads with `shortBase`, and uses the `…Undated` key when `when(at)` is `''`.
- [ ] **Step 4: Run them and watch them pass.** The same job, then `nix develop -c sh -c 'cd web && npm run typecheck'` through a job. Expect errors only at the callers Task 4 updates (`landOffered` in `AgentChanges.tsx`). If that blocks the typecheck gate, pass `landable: files.length > 0` at the old call so this task's tree typechecks.
- [ ] **Step 5: Commit:** `[ADEVT-1169] Pure rules for the uncommitted view, the Land gate and the push status`

### Task 4: The Changes tab, the push status and the Land dialog

**Files:**
- Create: `web/src/components/agent/AgentPushStatus.tsx`
- Modify: `web/src/components/agent/AgentChanges.tsx`, `AgentSidePanel.tsx:202`, `LandAgentModal.tsx`, `AgentPushOutcome.tsx`
- Modify: `web/src/i18n/*.json` (nine files)

**Interfaces:**
- Consumes: everything Task 3 produces.
- Produces:
  - `AgentPushStatus({ status, offerPushNow, busy, onPushNow }: { status: PushStatus; offerPushNow: boolean; busy: boolean; onPushNow: () => void })`
  - `AgentChanges` gains the prop `facts: BranchFacts`
  - `LandAgentModal` gains `uncommitted: number | null` (null: an older loom's full diff)
  - `AgentPushOutcome` gains `quiet: boolean`

- [ ] **Step 1: Add the strings** to `en.json`, and translated to the eight other locales:
  - `agentChanges.uncommittedOn` "uncommitted on {{head}}"
  - `agentChanges.uncommitted` "uncommitted"
  - `agentChanges.noneOn` "Nothing uncommitted on {{head}}."
  - `agentChanges.noneUncommitted` "Nothing uncommitted."
  - `agentPush.now` "Push now"
  - `agentPush.status.pushed` "Pushed {{head}} {{when}}."
  - `agentPush.status.pushedUndated` "Pushed {{head}}."
  - `agentPush.status.behind` "Commits not pushed yet."
  - `agentPush.status.off` "Automatic push is off for this workspace."
  - `agentPush.status.last` "Last pushed {{head}} {{when}}."
  - `agentPush.status.lastUndated` "Last pushed {{head}}."
  - `agentPush.status.failed` "Push failed: {{error}}"
  - `agentLand.checkedHead` "Only {{head}}, the commit the Changes tab names, lands. If the branch has moved since, loom refuses."
  - `agentLand.uncommitted_one` "{{count}} uncommitted file won't be landed: only commits land."
  - `agentLand.uncommitted_other` "{{count}} uncommitted files won't be landed: only commits land."
- [ ] **Step 2: Build `AgentPushStatus`.**
  - It renders `pushStatusParts(status, when)` as one line, with the parts joined by a space. `when` is `relativeTime(at, now, i18n.language)`, and `now` is a `Date.now()` state ticked every 30 s by `setInterval`, as `AgentJobs.tsx:100` does.
  - A failed status is a `<p role="alert">` in `ERROR_TEXT` with `break-words`. A pushed status is `role="status"` with the green `Check`. Off and behind are `MUTED`.
  - It shows a "Push now" button (`size="sm" variant="secondary"`) when `offerPushNow && pushNowOffered(status)`, disabled while `busy`. It has no dialog.
- [ ] **Step 3: Rework `AgentChanges`.**
  - `scope = patchScope(data)`, `ahead = facts.ahead`, `offered = landOffered({ landable: landable(data, ahead), closing, canManage, roleKnown })`.
  - **Row one** is the summary. With no files, it is the sentence: `noneOn`/`noneUncommitted` for an uncommitted scope, else today's `noneSince`/`none`. With files, it is the counts line, with `uncommittedOn`/`uncommitted` or today's `since`. When `facts.push === null` and `offered`, today's Push and Land buttons sit at its right, unchanged: the turn gate, the `PushAgentModal` and its tooltip.
  - **Row two** renders only when `facts.push !== null`. It holds `AgentPushStatus` (status `pushStatus(facts.push, facts.head, ahead)`, `offerPushNow = canManage && roleKnown && !closing`) and, at its right, Land when `offered`. Row two renders nothing when the status is none and Land isn't offered.
  - Land opens `LandAgentModal` with `uncommitted` set to `files.length` for an uncommitted scope, else null.
  - Push now calls `onPush()` directly. `busy` stays `land.running || push.running`.
  - Pass `quiet={facts.push !== null}` to `AgentPushOutcome`. Quiet turns a `pushed` outcome into its notices alone; a failure renders as today.
- [ ] **Step 4: Update `LandAgentModal`.** When `uncommitted !== null` and `head` is set, it shows `agentLand.checkedHead` in place of `agentLand.checked`, and adds `agentLand.uncommitted` (count) in the `ATTENTION` box when `uncommitted > 0`. An `uncommitted` of null renders exactly as today.
- [ ] **Step 5: Wire it.** `AgentSidePanel.tsx:202` passes `facts={branchFacts(facts.loom)}`. `diffSignal` already reads `head` (Task 3).
- [ ] **Step 6: Gate.** `loom job run -d "1169 test-web" --mem 4 -- nix develop -c make test-web`. Expect lint, Vitest (the i18n completeness suite included), typecheck and the build all green.
- [ ] **Step 7: Commit:** `[ADEVT-1169] Changes tab: uncommitted view, push status and Push now`

### Task 5: Loom stub and E2E specs

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (the header comment lines 58–81; `stubDiff`, `diffPage`, `stubPush`, `push`, `view`)
- Modify: `test/e2e/lib/loom.ts` (`setStubDiff`, `setStubPush`, and a new `StubPushState`)
- Modify: `test/e2e/tests/workitems/agents-workspace-changes.spec.ts`, `agents-workspace-push.spec.ts`, `agents-workspace-land.spec.ts`, `agent-whereabouts.spec.ts`

**Interfaces:**
- Produces:
  - `setStubDiff(request, id, patch: { base?; head?; files?; refuse?; uncommitted?: unknown[] })`. An `uncommitted` list makes the stub a loom with the mode.
  - `export interface StubPushState { auto?: boolean; head?: string; at?: string; error?: string; error_at?: string }`.
  - `setStubPush(request, id, push: { …today's fields; state?: StubPushState })`. A `state` makes the session report `push`.

- [ ] **Step 1: Stub, the diff.**
  - `stubDiff` stores `uncommitted` when it's an array, else null.
  - `diffPage(res, s, query)`: with `uncommitted` stored, `against` `''` or `base` answers `{base, head?, against:'base', files}`, `head` answers `{base, head?, against:'head', files: uncommitted}`, and anything else is 400 `{error:'against must be base or head'}`.
  - Without `uncommitted`, the answer is today's: the parameter is ignored and no `against` is sent.
  - Pass the request's `URLSearchParams` in from the router (line 874).
- [ ] **Step 2: Stub, the push.**
  - `stubPush` stores `state` as `s.pushState = {auto: true, head: '', at: '', error: '', error_at: '', ...state}`, and `view(s)` adds `push: s.pushState` only when it is set.
  - With `s.pushState`, `push()` keeps the call count, `delay_ms` and `status` as today. A stored `refuse` sets `error = refuse` and `error_at` to now, then answers 409. Success sets `head = s.branchFacts?.head || s.diff?.head || STUB_HEAD`, sets `pushState.head = head`, `at` to now and `error`/`error_at` to `''`, and answers 200 `{branch: s.branch, head, notices}`. It moves no head, because this push never commits.
  - Without `s.pushState`, today's code runs unchanged.
  - Rewrite the header comment's diff and push paragraphs to say all this.
- [ ] **Step 3: Specs.** Each new test arms `page.waitForResponse` on the diff (or session) read before asserting an absence, and sets `test.setTimeout` where it waits out a poll.
  - **Changes:**
    - `the tab lists only what isn't committed, on the head it sits on`: `files` [a, b], `uncommitted` [c], `head` H. The diff request URL carries `against=head`; c shows, a and b don't, and the row reads `1 file` and `uncommitted on <H7>`.
    - `nothing uncommitted says so, on the head`: `uncommitted` [] gives "Nothing uncommitted on <H7>.".
    - `a commit re-reads the tab without a reload`: from `uncommitted` [c] on H, `setStubWhereabouts` head H2 plus `setStubDiff` with `uncommitted` [] and `head` H2 give "Nothing uncommitted on <H2_7>." without a reload (Review Focus 5).
    - The existing tests stay as the older loom.
  - **Push** (a new `describe('push status')`, `setStubWhereabouts` head H, ahead 2):
    - pushed: `state {head: H, at: <now−2 min>}` gives text containing `Pushed <H7>`, and no `Push now` or `Push` button;
    - behind: `state {head: P, at}` gives `Commits not pushed yet.` and `Last pushed <P7>`. Without ending the turn (the session is Prompting), `Push now` is enabled; a click opens no dialog, `stubPushCalls` is 1, and the line becomes `Pushed <H7>` (Review Focus 4);
    - failed: `state {head: H0, error: 'rejected: non-fast-forward', error_at}` gives the alert `Push failed: rejected: non-fast-forward` and `Push now`;
    - off: `state {auto: false}` gives `Automatic push is off for this workspace.` and `Push now`;
    - viewer: they see the behind line, with no `Push now` and no `Land`.
    - The existing tests stay as the older loom.
  - **Land:**
    - `with nothing uncommitted, Land shows for a branch with commits and lands the head the tab names`: `uncommitted` [], head H, ahead 2. The dialog shows `Only <H7>, the commit the Changes tab names, lands.`, and on confirm `stubLandCalls` is `[{head: H}]`;
    - `uncommitted files are named as not landing`: `uncommitted` [c] gives `1 uncommitted file won't be landed: only commits land.`;
    - `a branch with nothing ahead offers no Land`: ahead 0, `uncommitted` [], and no `Land` once the diff and session reads have answered.
  - **Whereabouts:** `a session loom pushed by itself says which commit went to origin`: `setStubWhereabouts {head: STUB_HEAD, ahead: 2}` plus `setStubPush {state: {head: STUB_HEAD, at: <now>}}`, with no Push. Poll the session's `pushed.head` until it is STUB_HEAD, close, and expect `Pushed to origin at <STUB_HEAD 7>.`, as the existing pushed test does.
- [ ] **Step 4: Typecheck the E2E package** as `docs/claude/e2e-one-spec-docker.md` says: `cd test/e2e && npm ci --ignore-scripts`, then `web/node_modules/.bin/tsc --noEmit -p test/e2e`, reading only the changed files. Then delete `test/e2e/node_modules`.
- [ ] **Step 5: Run the four specs in a private Docker stack** (the procedure in `docs/claude/e2e-one-spec-docker.md`, project `weaver-e2e-1169`, `--workers=2`), through `loom job run`. Watch each new test fail against the old stub first. Restart the stub before the first run only (the guide's session-ID trap).
- [ ] **Step 6: Commit:** `[ADEVT-1169] Loom stub and E2E specs for the uncommitted view and the push status`

### Task 6: Release note and final gates

**Files:**
- Modify: `RELEASE_NOTES.md` (Unreleased → New Features)
- Modify: `docs/claude/agent-side-panel-tabs.md`, only if it now says something false about the Changes tab

- [ ] **Step 1:** Add a release note. **Agents workspace: uncommitted changes and push status**: the Changes tab shows what the agent hasn't committed, on the commit it sits on. A status line says whether loom has pushed the branch ("Pushed abc1234 2 minutes ago", "Commits not pushed yet", "Push failed: …", or automatic push off), with "Push now". Land shows whenever the branch has commits not on its base. An older loom keeps the full diff and the Push button.
- [ ] **Step 2:** `loom job run -d "1169 make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test`. Expect it green, `lint-docs` included.
- [ ] **Step 3:** `loom job run -d "1169 make test-e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`. Expect it green. A flaky test in a spec this branch didn't touch is reported with its name, not fixed here.
- [ ] **Step 4: Commit:** `[ADEVT-1169] Release note`
