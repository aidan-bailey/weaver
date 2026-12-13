# Push action for agent sessions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Relay loom's `POST /sessions/{id}/push` through Weaver's API and add a Push button beside Land on the Agents workspace's Changes tab.

**Architecture:** Push copies Land's relay (ADEVT-687): a loom client method with its own 45 s timeout, a service method that maps loom's errors to push keys without ever ending the row, and a handler route. On the web, the per-agent running/outcome state that `useAgentLand` holds becomes a generic hook, which Land and the new `useAgentPush` both use. The Changes tab gains a Push button, a confirm dialog and an outcome line.

**Tech Stack:** Go (chi, `httptest`), React + TanStack Query + i18next, Vitest, Playwright against the loom stub (`test/e2e/stubs/loom/server.mjs`).

**Spec:** `docs/superpowers/specs/2026-12-13-agent-session-push-design.md` (read it; Land's spec `docs/superpowers/specs/2026-12-13-agent-session-land-design.md` is the template).

## Global Constraints

- **Edit only in this worktree:** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-686-weaver-push-action_18f0cdf441bd51cb`. Never edit the main checkout.
- **Commit messages** start with `[ADEVT-686]` and carry **no** `Co-Authored-By` trailer. The commit-msg hook that rejects one isn't installed in loom worktrees.
- **Stage by path** (`git add <paths>`), never `git add -A` or `.`.
- **Tooling:** mise isn't installed on this machine. Run Go and make through `nix develop -c …`, and every build or test through loom's queue, in the foreground:
  - Go package tests: `loom job run --mem 3 -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -race'`
  - Web: `loom job run --mem 4 -d "<what>" -- nix develop -c make test-web`
  - Full gate: `loom job run --mem 4 --env GOFLAGS -d "make test" -- nix develop -c make test` with `GOFLAGS=-p=2` exported.
- **Roles:** owner, admin and member may push (`agentWriteRoles`); a closing session answers `agent_session_closing`.
- **Never end the session row on a loom 404 from the push**: no `relayError`.
- **Error keys** (new): `agent_push_unavailable` (404, "loom can't push this session"), `agent_push_unconfirmed` (503, "loom didn't confirm the push; it may still be running, try again in a minute").
- **Push timeout:** `loom.PushTimeout = 45 * time.Second`, past loom's 30 s token 503.
- **Every UI string** goes in `web/src/i18n/en.json` and all 8 other locales (ar, de, es, fr, ja, ko, pt, zh), translated. The `i18n completeness` suite rejects a value equal to English unless its key is in `SAME_VALUE_ALLOWED`.
- **Copy (en):**
  - `agentPush.button`: "Push"
  - `agentPush.title`: "Push this branch?"
  - `agentPush.body`: "Loom first commits every uncommitted change in the session's worktree, skipping commit hooks, then pushes the session's branch to origin."
  - `agentPush.waits`: "Push waits for the agent's turn to end."
  - `agentPush.running`: "Pushing… This can take up to a minute."
  - `agentPush.pushed`: "Pushed {{branch}} to origin."
  - `agentPush.pushedNoBranch`: "Pushed the session's branch to origin."
  - `agentPush.failed`: "Loom didn't confirm the push. It may still be running: try again in a minute."
  - `errors.agent_push_unavailable`: "Loom can't push this session."
  - `errors.agent_push_unconfirmed`: "Loom didn't confirm the push. It may still be running: try again in a minute."
- **Land's behaviour must not change.** `test/e2e/tests/workitems/agents-workspace-land.spec.ts` passes unchanged.

## Review Focus

1. A push that settles while another agent is shown is stored for its own agent and shows when the user returns. The generic hook keys by `itemKey`, as Land's does; review that `useAgentPush` passes the item's key, not the shown one's, and that the in-flight map is per key.
2. A turn that starts while the push dialog is open disables the dialog's Push and shows the waits line. Task 4's working test covers it.
3. Loom answering 200 `{"notices": null}`, or with no `notices`, is a push with no notice lines, never a failure. Task 2's `pushOutcome` tests cover it.
4. A session whose loom `branch` is empty reads "Pushed the session's branch to origin.", never "Pushed  to origin.". Task 2's `pushedText` tests cover it.
5. A double click on the dialog's Push sends one push. Task 4's running test asserts the stub saw exactly one.

---

### Task 1: API relay of loom's push

**Files:**
- Modify: `api/internal/loom/client.go` (const block near `LandTimeout`; `Client` struct and `New`; a `Push` method after `Land`)
- Modify: `api/internal/service/agent_session.go` (`LoomClient` interface; error helpers beside `errAgentLandUnconfirmed`; a `Push` method after `Land`)
- Modify: `api/internal/handler/agent_session.go` (a `Push` handler after `Land`)
- Modify: `api/cmd/server/main.go:1128` (register `r.Post("/push", agentSessions.Push)` after `/land`)
- Modify: `api/internal/service/agent_session_test.go` (`asFakeLoom.Push` returns `nil, nil`)
- Test: `api/internal/loom/client_test.go`, `api/internal/handler/agent_session_test.go`
- Docs: `docs/ARCHITECTURE.md` (a `…/agent-session/push` bullet after the land bullet near line 651), `docs/claude/session-written-html.md:20` (name the push 404 test beside the land one)

**Interfaces:**
- Produces: `loom.PushTimeout`; `(*loom.Client).Push(ctx context.Context, id int64) (json.RawMessage, error)`; `LoomClient.Push` with the same signature; `(*service.AgentSessionService).Push(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (json.RawMessage, error)`; `(*handler.AgentSessionHandler).Push(w, r)`; route `POST /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/push` answering `{"data": <loom's {notices} unchanged>}`.

- [ ] **Step 1: Write the failing loom client tests** in `client_test.go`, reusing `newLandServer` (it records any request):
  - `TestPush_PostsNoBodyAndRelaysTheAnswer`: answer `{"notices":[{"text":"pushed","error":false,"at":"2026-12-13T00:00:00Z"}]}` at 200. Assert the raw answer equals it, `rec.method == "POST"`, `rec.path == "/api/v1/sessions/7/push"`, and `rec.body == ""` and `rec.contentType == ""`.
  - `TestPush_MapsLoomsStatuses`: table as `TestLand_MapsLoomsStatuses`, with each case returning a nil raw:
    - 409 `{"error":"push x: failed to push branch: rejected"}` is a `*RejectedError` with that message;
    - 404 is `ErrNotFound`;
    - 503 is `ErrUnreachable` and neither `ErrNotSent` nor `ErrNotFinished`;
    - 500 is `ErrUnreachable`;
    - 401 is `ErrUnauthorized`;
    - a 200 body `{"notices":` is `ErrInvalidBody`.
  - `TestPush_UsesItsOwnTimeout`: `New("http://x","t").pushHTTP.Timeout == PushTimeout` and `PushTimeout > 30*time.Second`.

- [ ] **Step 2: Run them and see them fail to compile**
  `loom job run --mem 3 -d "loom client push tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ -run TestPush -race'`. Expected: build failure, `c.Push undefined`.

- [ ] **Step 3: Implement `PushTimeout`, `pushHTTP` and `Client.Push`**
  Copy `Land`'s shape: no body, `c.do(ctx, c.pushHTTP, http.MethodPost, sessionPath(id, "/push"), nil, nil)` with **no** `notFinishedOn503`, then `json.Valid` → `fmt.Errorf("%w: POST %s", ErrInvalidBody, path)`. The doc comment says what loom's push does (commits uncommitted changes, pushes the branch) and that a 503 is `ErrUnreachable`.

- [ ] **Step 4: Run the loom client tests and see them pass** (same command; expected PASS).

- [ ] **Step 5: Write the failing handler tests** in `agent_session_test.go`, after the land section:
  - Add `pushCalls int`, `pushErr error` and `pushRaw string` to `ashLoom`. `Push` increments `pushCalls`, then returns `pushErr`, or `json.RawMessage(f.pushRaw)`.
  - Add `asFakeLoom.Push` returning `nil, nil` in the service test file.
  - `TestAgentSessionHandler_Push`, modelled on `TestAgentSessionHandler_Land`:
    - before start, 404 `agent_session_not_found`;
    - a member's push with `e.loom.pushRaw = ashPushed` (`{"notices":[{"text":"pushed agent/1","error":false,"at":"2026-12-13T00:00:00Z"}]}`) answers 200 with `data.notices[0].text == "pushed agent/1"`, and `pushCalls == 1`;
    - a viewer gets 403;
    - a user with no role gets the same code as their `/send`, and not 200;
    - no refused request reaches loom.
  - `TestAgentSessionHandler_Push_LoomErrors`: table as Land's. Rejected 409 → 409 `loom_rejected` with loom's message in the body; `loom.ErrUnreachable` → 503 `agent_push_unconfirmed`; a wrapped `loom.ErrInvalidBody` → 503 `agent_push_unconfirmed`; `loom.ErrNotSent` → 503 `loom_unreachable`; `loom.ErrUnauthorized` → whatever `/turns` answers for it (`loom_unauthorized`).
  - `TestAgentSessionHandler_Push_Loom404LeavesTheSessionLive`: `pushErr = loom.ErrNotFound` → 404 `agent_push_unavailable`; `e.onlyRow(t).EndedAt == nil`; a GET of the session afterwards shows `ended_at` null.
  - `TestAgentSessionHandler_Push_ClosingSessionRefused`: after `/close` (202), a push is 409 `agent_session_closing` and `pushCalls == 0`.

- [ ] **Step 6: Run them and see them fail**
  `loom job run --mem 3 -d "handler push tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestAgentSessionHandler_Push -race'`. Expected: build failure (no `Push` on the service, handler or interface).

- [ ] **Step 7: Implement the interface method, the errors, `AgentSessionService.Push`, the handler and the route**
  - `errAgentPushUnavailable()` is `model.NewKeyedError(model.ErrNotFound, "agent_push_unavailable", …)`; `errAgentPushUnconfirmed()` is `model.NewKeyedError(model.ErrUnavailable, "agent_push_unconfirmed", …)`, with the Global Constraints messages.
  - `Push` follows `Land` exactly: `s.active(…, agentWriteRoles)`, the closing check, then the same switch with the push errors (`ErrNotFound` → unavailable; `ErrNotSent` → `loomError`; `ErrUnreachable`/`ErrInvalidBody` → unconfirmed; other → `loomError`). Its doc comment says why it never ends the row.
  - The handler takes no body: `agentRequest`, then `h.svc.Push`, then `handleAgentSessionError(w, r, err, "failed to push agent session")` or `writeData(w, http.StatusOK, raw)`.

- [ ] **Step 8: Run the loom, service and handler packages and see them pass**
  `loom job run --mem 3 -d "push api tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/service/ ./internal/handler/ -race'`. Expected: PASS.

- [ ] **Step 9: Docs**
  - In `docs/ARCHITECTURE.md`, add a push bullet after the land one: the route, loom's `{notices}` unchanged, that loom commits every uncommitted change (`git add .`, hooks skipped) and pushes the branch, `loom.PushTimeout`, 404 → `agent_push_unavailable` never ending the row, the unconfirmed cases → `agent_push_unconfirmed`, and that nothing is stored.
  - In `docs/claude/session-written-html.md:20`, add `TestAgentSessionHandler_Push_Loom404LeavesTheSessionLive` beside the land test.
  - Run `loom job run --mem 2 -d "lint docs" -- nix develop -c make lint-docs`. Expected: PASS.

- [ ] **Step 10: Commit**
  `git add api/internal/loom/client.go api/internal/loom/client_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go docs/ARCHITECTURE.md docs/claude/session-written-html.md`, then `git commit -m "[ADEVT-686] API: relay loom's push for an agent session"`.

---

### Task 2: Web state: a generic per-agent action, Land on it, and Push's rules, call and hook

**Files:**
- Create: `web/src/utils/agentAction.ts`, `web/src/utils/agentAction.test.ts`
- Create: `web/src/hooks/useAgentActions.ts`
- Create: `web/src/utils/agentPush.ts`, `web/src/utils/agentPush.test.ts`
- Create: `web/src/hooks/useAgentPush.ts`
- Modify: `web/src/utils/agentLand.ts` (drop `landStarted`, `landSettled` and the `LandState` interface for the generic ones), `web/src/utils/agentLand.test.ts` (move the "land states" describe to `agentAction.test.ts`)
- Modify: `web/src/hooks/useAgentLand.ts` (built on `useAgentActions`)
- Modify: `web/src/api/loomTypes.ts` (`Pushed`), `web/src/api/agentSessions.ts` (`pushAgentSession`)

**Interfaces:**
- Produces (`web/src/utils/agentAction.ts`, pure, client-free):
  - `interface ActionState<O> { running: boolean; outcome: O | null }`
  - `const IDLE_ACTION: ActionState<never>` (frozen)
  - `actionStarted<O>(states: Record<string, ActionState<O>>, itemKey: string): Record<string, ActionState<O>>`: returns `states` itself when that key is already running
  - `actionSettled<O>(states, itemKey, outcome: O): Record<string, ActionState<O>>`
- Produces (`web/src/hooks/useAgentActions.ts`): `useAgentActions<O>(): { stateOf(itemKey: string | null): ActionState<O>; run(itemKey: string, perform: () => Promise<O>): Promise<void> }`.
  - `perform` never rejects and starts its own follow-up refreshes before it resolves.
  - A `run` for a key already in flight returns that run's promise.
  - The in-flight entry is released in `finally`, only if it is still this run's.
- Produces (`web/src/utils/agentLand.ts`): `type LandState = ActionState<LandOutcome>` and `NO_LAND = IDLE_ACTION`. `reviewedHead`, `landOutcome` and `landOffered` are unchanged.
- Produces (`web/src/utils/agentPush.ts`, pure, client-free):
  - `type PushOutcome = { kind: 'pushed'; notices: Notice[] } | { kind: 'failed'; error: unknown }`
  - `type PushState = ActionState<PushOutcome>`
  - `NO_PUSH = IDLE_ACTION`
  - `pushOutcome(answer: unknown): PushOutcome`
  - `pushWaitsForTurn(loom: Session | null): boolean`: true only for `group === 'working'`
  - `pushedText(branch: string): { key: 'agentPush.pushed' | 'agentPush.pushedNoBranch'; params: { branch?: string } }`
- Produces: `interface Pushed { notices: Notice[] | null }` in `loomTypes.ts`; `pushAgentSession(projectKey: string, itemNumber: number, namespace?: string): Promise<Pushed>` (POST `…/push` with no body).
- Produces (`web/src/hooks/useAgentPush.ts`): `interface AgentPush { stateOf(itemKey: string | null): PushState; push(item: DockItem, itemKey: string): Promise<void> }` and `useAgentPush(): AgentPush`. After an answer it invalidates `agentSessionQueryKey(item.projectKey, item.itemNumber, ns)` (fire-and-forget, `.catch(() => undefined)`); after a failure it re-reads nothing.

- [ ] **Step 1: Write the failing unit tests**
  - `agentAction.test.ts`: the "land states" cases moved from `agentLand.test.ts` and rewritten against `IDLE_ACTION`, `actionStarted` and `actionSettled`, typed with a stand-in outcome:
    - idle has no outcome;
    - started clears the last outcome;
    - a second start returns the same object;
    - settled leaves other keys as they were.
  - `agentPush.test.ts`:
    - `pushOutcome({ notices: [n] })` → `{ kind: 'pushed', notices: [n] }`;
    - `pushOutcome({ notices: null })` and `pushOutcome({})` → `{ kind: 'pushed', notices: [] }`;
    - `pushOutcome(null)`, `pushOutcome('x')` and `pushOutcome([])` → `kind: 'failed'` with an `Error`;
    - `pushWaitsForTurn` is true for `group: 'working'`, false for `your_turn`, `needs_you`, `paused` and for `null`;
    - `pushedText('agent/7')` → `{ key: 'agentPush.pushed', params: { branch: 'agent/7' } }`;
    - `pushedText('')` → `{ key: 'agentPush.pushedNoBranch', params: {} }`.

- [ ] **Step 2: Run them and see them fail**
  `loom job run --mem 2 -d "vitest agentAction agentPush" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/agentAction.test.ts src/utils/agentPush.test.ts src/utils/agentLand.test.ts'`. Expected: FAIL, modules not found.

- [ ] **Step 3: Implement `agentAction.ts`, `agentPush.ts` and the `agentLand.ts` changes**, per the Interfaces above.

- [ ] **Step 4: Run the same tests and see them pass.**

- [ ] **Step 5: Implement `useAgentActions`, rebuild `useAgentLand` on it, and add `Pushed`, `pushAgentSession` and `useAgentPush`**
  - `useAgentLand` keeps its `AgentLand` interface and behaviour: the same refusal re-read of the diff and the same session invalidation after an answer, now started inside `perform`.
  - Its long comment on why it isn't a `useMutation` moves to `useAgentActions`.

- [ ] **Step 6: Run the web gate and see it pass**
  `loom job run --mem 4 -d "make test-web" -- nix develop -c make test-web` (lint, Vitest, typecheck, build). Expected: PASS.

- [ ] **Step 7: Commit**
  `git add` the files above by path, then `git commit -m "[ADEVT-686] Web: a per-agent action state shared by Land and Push, and Push's rules and call"`.

---

### Task 3: Web UI: the Push button, dialog and outcome line

**Files:**
- Create: `web/src/components/agent/AgentNotices.tsx` (loom's notice lines, moved out of `AgentLandOutcome`)
- Create: `web/src/components/agent/PushAgentModal.tsx`
- Create: `web/src/components/agent/AgentPushOutcome.tsx`
- Modify: `web/src/components/agent/AgentLandOutcome.tsx` (draws notices through `AgentNotices`)
- Modify: `web/src/components/agent/AgentChanges.tsx`, `web/src/components/agent/AgentSidePanel.tsx`, `web/src/pages/AgentWorkspacePage.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: `PushState`, `pushWaitsForTurn` and `pushedText` from `@/utils/agentPush`; `useAgentPush` from Task 2.
- Produces:
  - `AgentNotices({ notices }: { notices: Notice[] })`: each notice a `<p>` with `whitespace-pre-wrap break-words text-xs`, in `ERROR_TEXT` when `error` and `MUTED` otherwise, as `AgentLandOutcome` draws them today.
  - `PushAgentModal({ running, working, onConfirm, onClose }: { running: boolean; working: boolean; onConfirm: () => void; onClose: () => void })`:
    - title `agentPush.title`, body `agentPush.body`;
    - when `working`, the `agentPush.waits` line in `ATTENTION` style;
    - when `running`, `role="status"` `agentPush.running`;
    - Cancel, and Push disabled when `running || working`.
  - `AgentPushOutcome({ outcome, branch }: { outcome: PushOutcome; branch: string })`:
    - failed: `role="alert"` through `getLocalizedError(outcome.error, t, 'agentPush.failed')`;
    - pushed: `role="status"` with a green `Check`, `t(key, params)` from `pushedText(branch)`, then `<AgentNotices>`.
  - `AgentChanges` gains the props `working: boolean`, `branch: string`, `push: PushState` and `onPush: () => Promise<void>`.
  - `AgentSidePanel` gains `push: PushState` and `onPush: () => Promise<void>`, and passes `working={pushWaitsForTurn(facts.loom)}` and `branch={facts.loom.branch}`.

- [ ] **Step 1: Add the strings** to `en.json` (Global Constraints copy, the `agentPush.*` keys beside `agentLand.*` and the two `errors.*` keys beside `errors.agent_land_*`) and translated to the 8 other locales.

- [ ] **Step 2: Build the components and wire them**
  - **Outcome lines:** in `AgentChanges`, the push outcome line renders right after Land's, in both the no-data and data branches.
  - **Busy:** `const busy = land.running || push.running`. Land's button and Push's button are `disabled={busy}` and `disabled={busy || working}`.
  - **Push button:** shown where Land's is (`landOffered(...)`), to Land's left, `size="sm"`, `variant="secondary"`. Move `ml-auto` to a wrapper that holds both buttons.
  - **Tooltip:** while `working`, Push is wrapped in `Tooltip` (`@/components/ui/Tooltip`) with `content={t('agentPush.waits')}`; otherwise the content is `undefined`, so no tooltip shows.
  - **Dialog:** a `pushConfirm` boolean state opens `PushAgentModal`, whose confirm is `void onPush().then(() => setPushConfirm(false))`.
  - **Page:** in `AgentWorkspacePage`, `const agentPush = useAgentPush()`, passing `push={agentPush.stateOf(itemKey)}` and `onPush={() => agentPush.push(shown, itemKey)}` to both `AgentSidePanel` uses.

- [ ] **Step 3: Run the web gate and see it pass**
  `loom job run --mem 4 -d "make test-web" -- nix develop -c make test-web`. Expected: PASS, the `i18n completeness` suite included.

- [ ] **Step 4: Commit**
  `git add` the files above by path, then `git commit -m "[ADEVT-686] Web: a Push button, dialog and outcome line on the Changes tab"`.

---

### Task 4: Loom stub push route and the E2E spec

**Files:**
- Modify: `test/e2e/stubs/loom/server.mjs` (header comment, a `stubPush` hook, a `push` route)
- Modify: `test/e2e/lib/loom.ts` (`setStubPush`, `stubPushCalls`)
- Create: `test/e2e/tests/workitems/agents-workspace-push.spec.ts`

**Interfaces:**
- Produces (stub):
  - `PUT /__stub/sessions/{id}/push` (no auth) with `{refuse?: string, status?: number, delay_ms?: number, notices?: Notice[]}` stores how the push answers.
  - `GET` on the same path answers `{calls: number}`.
  - `POST /api/v1/sessions/{id}/push` counts the call, waits `delay_ms`, then answers:
    - a stored `status` with `{error: 'the push is still running'}`;
    - else a stored `refuse` as 409 `{error: refuse}`;
    - else 200 `{notices: <stored, else null>}`.
- Produces (`test/e2e/lib/loom.ts`): `setStubPush(request, id, push: { refuse?: string; status?: number; delay_ms?: number; notices?: { text: string; error: boolean; at: string }[] }): Promise<void>` and `stubPushCalls(request, id): Promise<number>`.
- Consumes: the stub's session `branch` is `agent/<id>`; a reply of exactly `[e2e] busy` (through `sendAgentReply(request, testUser.token, key, number, text)`) makes the session `working`, and any other reply makes it `your_turn`.

- [ ] **Step 1: Write the spec**, modelled on `agents-workspace-land.spec.ts`:
  - **Shared setup:**
    - its `withAgent`, `panelOf`, `oneFile` and the 1440×900 viewport;
    - `pushButtonOf = panelOf(page).getByRole('button', { name: 'Push', exact: true })`;
    - `confirmPushOf = page.getByRole('dialog').getByRole('button', { name: 'Push', exact: true })`;
    - `test.setTimeout(90_000)` in each test.
  - **Tests:**
    1. `a push says it pushed the branch, with loom's notices`:
       - `setStubDiff` with a file, and `setStubPush` with a notice `"remote: Create a pull request\n  https://example.test/pr"`;
       - click Push; the dialog heading is `Push this branch?` and the dialog contains `skipping commit hooks`;
       - confirm; the dialog closes;
       - `getByRole('status').filter({ hasText: 'Pushed agent/' })` contains `Pushed agent/${sessionId} to origin.` and both notice lines;
       - `stubPushCalls == 1`.
    2. `loom's refusal shows as loom wrote it`: `refuse: 'push x: failed to push branch: ! [rejected] (non-fast-forward)'`; the alert contains `Loom refused the request: <refusal>`; the dialog closes.
    3. `a push loom never confirms says it may still be running`: `status: 503`; the alert contains `Loom didn't confirm the push. It may still be running: try again in a minute.`
    4. `Push waits while the agent works, and is offered again when its turn ends`:
       - with the agent idle, open the dialog;
       - `sendAgentReply(..., '[e2e] busy')`;
       - within 20 s the dialog's Push is disabled and the dialog shows `Push waits for the agent's turn to end.`;
       - Escape; the panel's Push is disabled while Land is enabled;
       - hovering Push's wrapper shows `getByRole('tooltip')` with the waits text;
       - `sendAgentReply(..., 'carry on')`; within 20 s Push is enabled;
       - `stubPushCalls == 0`.
    5. `a viewer sees no Push button`: as Land's viewer test, with the members read awaited before the absence check, and the owner's control.
    6. `a running push locks Push and Land, and its outcome outlives the body`:
       - `delay_ms: 5000`; confirm; the dialog shows `Pushing… This can take up to a minute.` and its Push is disabled;
       - Escape; Push and Land are both disabled;
       - widen the panel; the pushed status shows within 20 s and stays after 2 s;
       - both buttons are enabled; `stubPushCalls == 1`.

- [ ] **Step 2: Run the spec against the old stub and see it fail**
  Bring up a private stack per `docs/claude/e2e-one-spec-docker.md` (project `weaver-e2e-adevt686`, auth dir `/tmp/e2e-auth-adevt686`) inside one `loom job run --mem 4 -d "push e2e" -- sh -c '…'`, and run `--project=chromium --no-deps --workers=2 tests/workitems/agents-workspace-push.spec.ts`. Expected: the tests that push fail on the stub's 404 (`Loom can't push this session.`).

- [ ] **Step 3: Implement the stub route, hook, header comment and `lib/loom.ts` helpers.**

- [ ] **Step 4: Restart the stub, then run the push spec, Land's spec and the Changes spec**
  Bring the stack down with `-v` and up again, as the guide's stub-restart trap says. Run `tests/workitems/agents-workspace-push.spec.ts tests/workitems/agents-workspace-land.spec.ts tests/workitems/agents-workspace-changes.spec.ts` with `--workers=2 --repeat-each=2`. Expected: all pass. Take the stack down with `down -v --rmi local --remove-orphans`.

- [ ] **Step 5: Commit**
  `git add test/e2e/stubs/loom/server.mjs test/e2e/lib/loom.ts test/e2e/tests/workitems/agents-workspace-push.spec.ts`, then `git commit -m "[ADEVT-686] E2E: the loom stub's push and the Push action's spec"`.

---

### Final gates

- `GOFLAGS=-p=2 loom job run --mem 4 --env GOFLAGS -d "make test" -- nix develop -c make test`: PASS.
- `loom job run --lock weaver-e2e --mem 4 -d "make test-e2e" -- nix develop -c make test-e2e`: PASS, with any flaky spec outside this change named.
