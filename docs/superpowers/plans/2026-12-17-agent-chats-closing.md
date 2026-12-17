# Agent Chats, the Rest of Closing Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One dialog closes an item's chats and agent, the close dialog can skip the wrap-up, the dock leaves a session whose close the user asked for, a merge can close its session, the dock's hide control stops looking like a close, and one action closes every finished agent.

**Architecture:** The close route takes an optional `skip_wrap_up`, written with the close in one statement. On the web every close request goes through one hook (`useCloseAgents`), which also tells the dock's provider that this tab asked; the provider keeps those asks and a pure function says where the dock goes when an asked session ends. The dock owns one dialog state for all its dialogs. Finished agents are picked by one pure function for the dock's list, the rail and the Agents tables.

**Tech Stack:** Go (chi, `database/sql`, Postgres), React + TypeScript (Vite, TanStack Query, i18next, Vitest), Playwright against the loom stub.

**Spec:** `docs/superpowers/specs/2026-12-17-agent-chats-closing-design.md`. The sub-items' own acceptance criteria are in Weaver: ADEVT-1422, 1423, 1424, 1425, 1426.

## Global Constraints

- Every commit message starts with `[ADEVT-1418]` and carries no `Co-Authored-By` trailer.
- Run Go, Node and npm through the pinned toolchain; anything that compiles or runs tests goes through loom's work queue (`/tmp/adevt-1418-env.md` has the exact commands).
- Stage and commit by path. Never `git add -A`, `git add .` or `git commit -a`.
- Every user-facing string goes in all nine locale files (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`), translated, with `{{var}}` placeholders and `_one`/`_other` suffixes kept. German uses the formal "Sie".
- No native `title` tooltips: the `relative group/<name>` pattern (`web/CLAUDE.md`). Hide a hover-revealed control with `can-hover:opacity-0`. Never open a `<Modal>` over another.
- Web unit tests are Vitest without a DOM: pure modules only, free of `@/api/client` (type imports from `@/api/*` are fine).
- A request for an item that can be in another namespace carries the item's real slug through `paneNamespace` (`web/src/utils/agentDock.ts`), and so does every invalidation.
- A mutation whose refetch can unmount its caller is read with `await …mutateAsync()` or an awaited promise, never `mutate(…, { onSuccess })`; a row's dialog is owned above every list the row can move between (`docs/claude/polled-lists.md`).
- Read the dock through the narrowest of `useDockActions`, `useDockHalves`, `useDockFrame`, `useDockLists`; a new callback goes to the actions.
- `web/CLAUDE.md` and `api/CLAUDE.md` have no bytes left: add no rule to them. `docs/ARCHITECTURE.md` is updated by each task where it describes what the task changes, and `make lint-docs` passes.
- The close route without a body behaves exactly as before this plan.
- Names shared across tasks, exactly:
  - request body `{"skip_wrap_up": true}`; Go `service.AgentCloseOptions{SkipWrapUp bool}`; `AgentSessionService.Close(ctx, info, projectKey, itemNumber, opts AgentCloseOptions)`; repository `RequestClose(ctx, id, by, at, prompt *string, skipWrapUp bool)`;
  - web `closeAgentSession(projectKey, itemNumber, namespace?, opts?: CloseOptions)` with `interface CloseOptions { skipWrapUp?: boolean }` in `web/src/api/agentSessions.ts`;
  - `interface CloseTarget { projectKey: string; itemNumber: number; namespace: string }` (the item's real slug) and `useCloseAgents(): (target: CloseTarget, opts?: CloseOptions) => Promise<AgentSessionView>` in `web/src/hooks/useAgentSession.ts`; `useCloseAgentSession(projectKey, itemNumber, namespace?)` keeps its arguments and its mutation takes `CloseOptions | void`;
  - `SkipWrapUpOption` in `web/src/components/agent/SkipWrapUpOption.tsx`, props `{ checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }`;
  - dock actions `noteAgentClose(item: DockItem, sessionId: string): void` and `agentCloseSeen(item: DockItem, sessionId: string, outcome: 'ended' | 'failed'): void`;
  - `afterAgentClose` and `type AfterClose`, `closeAskKept` in `web/src/utils/dock.ts`;
  - `finishedAgents`, `hasUnsavedWork` in `web/src/utils/agentSession.ts`; `CloseFinishedModal`, `CloseFinishedButton` in `web/src/components/agent/CloseFinished.tsx`; `CloseItemModal` in `web/src/components/dock/CloseItemModal.tsx`;
  - strings (English): `agent.close.skipOption` "Skip the wrap-up", `agent.close.skipOptionHint` "Anything the agent hasn't recorded yet stays only in the archived chat."; `dock.hide` "Hide the assistant and agents panel", `assistant.hide` "Hide the assistant", `agentDock.hide` "Hide the Agents panel", `dock.hideTip` "Hide ({{keys}})"; `assistant.list.closeItem` "Close {{item}}…", `dock.closeItem.title` "Close {{item}}?", `dock.closeItem.chats_one` "Its chat", `dock.closeItem.chats_other` "Its {{count}} chats", `dock.closeItem.chatsHint` "A reply in progress stops. The history is kept.", `dock.closeItem.agent` "Its agent session", `dock.closeItem.confirm` "Close"; `pullRequests.merge.closeSession` "Close the agent session after merging", `pullRequests.merge.closeSessionAhead` "The session has newer commits that this merge does not land. Closing it deletes them unless they are pushed.", `pullRequests.merge.sessionClosing` "The agent session is closing.", `pullRequests.merge.closeFailed` "Merged. Couldn't close the agent session: {{reason}}"; `agent.closeFinished.button` "Close finished agents", `agent.closeFinished.title_one` "Close {{count}} finished agent?", `agent.closeFinished.title_other` "Close {{count}} finished agents?", `agent.closeFinished.unsaved` "Work not pushed or merged", `agent.closeFinished.confirm_one` "Close {{count}} session", `agent.closeFinished.confirm_other` "Close {{count}} sessions".
- E2E specs run in the private Docker stack `weaver-e2e-1418` through `/tmp/adevt-1418-e2e.sh`, `--workers=2`. Follow `test/e2e/CLAUDE.md`: fixtures for users and projects, an unnamed `getByRole('dialog')` for a `Modal`, a `waitForRequest`/`waitForResponse` armed before the click, a `test.setTimeout` for a test that waits out the worker's 30 s close tick.

## Review Focus

1. **A skip asked for a session whose close is past the wrap-up.** The request answers 202 with the session as it is: no error, no flag written, no step moved back. (Task 1)
2. **An item of another namespace.** The combined dialog and the bulk close send each request to the item's own namespace, and the lists refresh. (Tasks 4 and 7)
3. **One part refused.** In the combined dialog and in the bulk close, a refusal shows beside the part or agent it belongs to, everything else is closed, the dialog stays open while its rows re-render or leave the list, and Confirm tries only what failed. (Tasks 4 and 7)
4. **A session that ends without an ask.** Closed from another tab, ended by a transition, or a failed close: the dock stays on the pane. A user who left the session and came back to it ended is not sent away. (Task 3)
5. **A merge that fails, or a dialog dismissed while the merge runs.** A failed merge sends no close request; a dismissed dialog's tick still applies as confirmed, and the page never reads it from a refetched pull request. (Task 6)

---

### Task 1: The close request carries `skip_wrap_up` (API, ADEVT-1423)

**Files:**
- Modify: `api/internal/repository/loom_session.go` (`RequestClose`), `api/internal/service/agent_session.go` (the sessions interface), `api/internal/service/agent_session_close.go` (`Close`), `api/internal/service/agent_session_transition.go` (`requestTransitionClose` passes `false`), `api/internal/handler/agent_session.go` (`Close`, and its service interface), `docs/ARCHITECTURE.md` (the "Closing a session" paragraph)
- Test: `api/internal/handler/agent_session_test.go`, `api/internal/service/agent_session_close_test.go`, `api/internal/service/agent_session_test.go` (the fake), `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_db_test.go`

**Interfaces:**
- Produces: the names in Global Constraints. `RequestClose` writes `close_skip_wrap_up = <skipWrapUp>` in its one `UPDATE`. `Close` sets the returned row's `CloseSkipWrapUp` from the option, not `false`.
- A session already closing: with `opts.SkipWrapUp`, at step `wrapping_up` and without the flag, `Close` calls `SetCloseSkipWrapUp` and returns the row with the flag; otherwise it returns the row as it is.

- [ ] **Step 1: Write the failing handler tests** beside `TestAgentSessionHandler_Close`, through the chi router the file wires. `TestAgentSessionHandler_Close_SkipWrapUp`: `POST …/agent-session/close` with body `{"skip_wrap_up":true}` answers 202 with `"close_skip_wrap_up":true` and `"close_step":"wrapping_up"`. `TestAgentSessionHandler_Close_BodyShapes`, table-driven: no body and `{}` and `{"skip_wrap_up":false}` answer 202 with `"close_skip_wrap_up":false`; `[]`, `{"skip_wrap_up":"yes"}`, `{"skip":true}`, `{"skip_wrap_up":true}{}` and `not json` answer 400 and the fake's `RequestClose` is never called.
- [ ] **Step 2: Write the failing service tests** in `agent_session_close_test.go`. `TestAgentClose_SkipWrapUpReachesTheRow`: `Close` with `AgentCloseOptions{SkipWrapUp: true}` calls the fake's `RequestClose` once with `skipWrapUp == true` and the view's session has `CloseSkipWrapUp`. `TestAgentClose_SkipOnAClosingSession`: a row closing at `wrapping_up` takes the flag through `SetCloseSkipWrapUp` (one call) and no second `RequestClose`; a row closing at `pausing` gets no call at all and is returned unchanged; a plain `Close` on a closing row at `wrapping_up` sets nothing. The fake records the `skipWrapUp` argument of each call (`requestCloseSkips []bool`).
- [ ] **Step 3: Update the repository tests.** `TestRequestClose_ResetsSkipWrapUpKeepsSent` reads `RequestClose`'s source for the literal `close_skip_wrap_up = false`: change it to require that the statement assigns `close_skip_wrap_up` from a parameter and still starts at `wrapping_up` and leaves the sent columns alone, and rename it `TestRequestClose_WritesSkipWrapUpKeepsSent`. Add `TestDB_LoomSession_RequestClose_WritesTheSkipInOneWrite` to `loom_session_db_test.go`: after `RequestClose(…, nil, true)` one read of the row shows `close_step = wrapping_up` and `close_skip_wrap_up = true`; after a second `RequestClose(…, nil, false)` it is `false`.
- [ ] **Step 4: Run them to see them fail.** Handler and service: `nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ ./internal/repository/ -run "Close|RequestClose" -race'` (through `loom job run --mem 3`). Expected: compile errors on the new argument and option.
- [ ] **Step 5: Implement.** The handler reads the optional body the way `landRequestHead` does (trimmed empty body is no option; one JSON object, unknown fields refused, nothing after it), in a helper `closeRequestOptions(w, r) (service.AgentCloseOptions, bool)`. Update every `RequestClose` caller and fake.
- [ ] **Step 6: Run the tests again**, the same command, then the database test: `loom job run --mem 3 -d "TestDB RequestClose" -- nix develop -c sh -c 'make test-db'` is the full run; the subset script `/tmp/adevt-1418-dbsub.sh` shows how the first cut ran one `TestDB_` test, use it for `TestDB_LoomSession_RequestClose`. Expected: PASS.
- [ ] **Step 7: Update `docs/ARCHITECTURE.md`** (the close paragraph names the optional body and that the skip is written with the close), run `make lint-docs`, and commit: `[ADEVT-1418] API: a close request can skip the wrap-up`.

### Task 2: The close dialog's "Skip the wrap-up", and one hook for every close (web, ADEVT-1423)

**Files:**
- Create: `web/src/components/agent/SkipWrapUpOption.tsx`
- Modify: `web/src/api/agentSessions.ts`, `web/src/hooks/useAgentSession.ts`, `web/src/components/agent/CloseAgentModal.tsx`, `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`, `web/src/hooks/useDock.ts`, nine `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `test/e2e/tests/workitems/agent-close.spec.ts`

**Interfaces:**
- Consumes: Task 1's request body.
- Produces: `closeAgentSession(…, opts)` sends `{ skip_wrap_up: true }` only when `opts.skipWrapUp`, and no body otherwise. `useCloseAgents()` returns a stable function that posts the close for `target` (through `paneNamespace(target.namespace, activeNamespace?.slug)`), then invalidates what `useInvalidateAgentSession` invalidates for that item (whether it succeeded or failed), and on success calls `noteAgentClose({ namespace, projectKey, itemNumber }, view.session.id)` when the view has a session. `useCloseAgentSession` is a `useMutation` over it. The dock action `noteAgentClose` exists and, in this task, only stores the ask in a ref of the provider (`Map<itemKey, sessionId>`); Task 3 reads it. `agentCloseSeen` is declared with the no-op default and implemented in Task 3.
- `SkipWrapUpOption`: a labelled checkbox (`agent.close.skipOption`) with `agent.close.skipOptionHint` under it, `data-testid="skip-wrap-up"` on the input.

- [ ] **Step 1: Write the failing E2E test** in `agent-close.spec.ts`: `'a close with the wrap-up skipped is one confirm'`. Start an agent, open its session in the dock, click Close session, tick "Skip the wrap-up" in the dialog, arm `page.waitForRequest(isCloseOf(…))`, confirm. Assert the request's `postDataJSON()` equals `{ skip_wrap_up: true }`, the dialog closes, and the pane shows no "Skip wrap-up" button (`agent.close.skipWrapUp`) while it says the session is closing. A second test, `'a plain close sends no body'`: the same without the tick asserts `request.postData()` is null.
- [ ] **Step 2: Run it to see it fail:** `/tmp/adevt-1418-e2e.sh run chromium tests/workitems/agent-close.spec.ts -g "wrap-up skipped|sends no body"` (after `api` and `web`). Expected: FAIL, no checkbox.
- [ ] **Step 3: Implement** the API function, the hook, the option component, the modal's tick (state in the modal, passed to `close.mutateAsync({ skipWrapUp })`), the action and the strings in nine locales. `AgentClosing`'s Retry keeps calling the mutation with no option.
- [ ] **Step 4: Run** `npm run lint`, `npm run typecheck`, `npx vitest run src/i18n` and the two E2E tests plus the whole of `agent-close.spec.ts`. Expected: PASS.
- [ ] **Step 5: Commit:** `[ADEVT-1418] Close dialog: skip the wrap-up up front; one hook for every close request`.

### Task 3: The dock leaves a session whose close was asked here (ADEVT-1423)

**Files:**
- Modify: `web/src/utils/dock.ts`, `web/src/contexts/DockContext.tsx`, `web/src/components/dock/Dock.tsx`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/dock.test.ts`, `test/e2e/tests/workitems/agents-dock.spec.ts`

**Interfaces:**
- Consumes: `noteAgentClose` and the asks ref from Task 2; `waitKind` (`web/src/utils/needsYou.ts`); `activeAgentRow`, `refOfAgentRow`, `itemKey`.
- Produces:
  - `type AfterClose = { to: 'agent'; item: AssistantItemRef } | { to: 'page' } | { to: 'assistant' } | { to: 'hide' }`
  - `afterAgentClose(rows: MyAgentSession[] | undefined, closed: AssistantItemRef, pageItem: AssistantItemRef | null, halves: DockHalves): AfterClose`: the first row, in list order, with `waitKind` `'answer'` that is not `closed`, else the first with `'review'`, gives `agent`; else a `pageItem` other than `closed` gives `page`; else `assistant` with the assistant half, `hide` without.
  - `closeAskKept(askKey: string, display: DockDisplay): boolean`: true only while `display.view === 'agent'` and it shows the item with that key.
  - Provider: an effect on the shown item's key and the view deletes every ask that `closeAskKept` does not keep. `agentCloseSeen(item, sessionId, outcome)`: when the asks hold that item with that session id it deletes the ask and, for `'ended'`, applies `afterAgentClose` with the current agents list, route item and halves: `agent` commits `onPick(state, item, chatIdFor(item), { ask: false, override: null })`; `page` calls `showPageItem()` (its rejection is swallowed, as the route effect's lookup is); `assistant` calls `chooseView('assistant')`; `hide` calls `setOpen(false)`. With no matching ask it does nothing.
  - `Dock.tsx`: an effect on its live view (`liveView`, already read for the shown item) calls `agentCloseSeen(agentItem, session.id, 'ended')` when the agent view shows an item whose view has a session with `ended_at`, and `…, 'failed')` when `isCloseFailed(session)`.

- [ ] **Step 1: Write the failing unit tests** in `dock.test.ts`, `describe('afterAgentClose')`: an answering agent wins over a finished one listed before it; the closed item's own row is never picked, even while its row still looks live; a closing row (`close_requested_at` set) is never picked; with no waiting agent a page item other than the closed one gives `{ to: 'page' }`; a page item equal to the closed one gives `{ to: 'assistant' }` with both halves and `{ to: 'hide' }` with agents only; `rows` undefined behaves as no agents. `describe('closeAskKept')`: kept on the agent view showing the item; not on the assistant view of the same item, another item, General or the agents fallback.
- [ ] **Step 2: Run them to see them fail:** `npx vitest run src/utils/dock.test.ts`. Expected: FAIL, the functions are not exported.
- [ ] **Step 3: Implement the two functions**, run the unit tests again. Expected: PASS.
- [ ] **Step 4: Write the failing E2E tests** in `agents-dock.spec.ts` (agents-only member, as the file's other tests; `test.setTimeout` for the close tick). `'after a close asked here the dock leaves the ended session for the next agent waiting'`: two started agents A and B (both ask their question); the dock shows A's session; Close session with the wrap-up skipped; wait until the stub no longer has A's session; assert the dock's top line names B and the text "This agent session has ended." is not shown. `'a session that ends without an ask keeps its pane'`: the dock shows A; end it from outside (`killStubSession`, then a read so the row ends, as the file's existing ended-session test does); assert "This agent session has ended." shows and the top line still names A. `'the dock hides when nothing else waits'`: one agent, the agents-only member on a page with no item; after the asked close ends the dock is hidden (`getByTestId('dock')` has count 0).
- [ ] **Step 5: Run them to see them fail**, implement the provider effect, the action and the dock's effect, and run them again with the whole of `agents-dock.spec.ts` and `tests/admin/assistant.spec.ts` (the both-halves dock). Expected: PASS.
- [ ] **Step 6: Update `docs/ARCHITECTURE.md`** (the dock section: the asks, when they are forgotten, where the dock goes), `make lint-docs`, commit: `[ADEVT-1418] Dock: leave a session whose close was asked here, once it ends`.

### Task 4: One close for an item's chats and agent (ADEVT-1422)

**Files:**
- Create: `web/src/components/dock/CloseItemModal.tsx`
- Modify: `web/src/components/dock/Dock.tsx`, `web/src/components/dock/DockList.tsx`, nine `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `test/e2e/tests/admin/assistant.spec.ts` (a row with chats and an agent needs both halves), `test/e2e/tests/workitems/agent-close.spec.ts` if a row test there changes

**Interfaces:**
- Consumes: `useCloseAgents`, `SkipWrapUpOption`, `closeChats` (dock action), `ListRow.closable`, `ListRow.badge`.
- Produces:
  - `Dock.tsx` holds one state for its dialogs: `type DockDialog = { kind: 'chats'; ids: string[] } | { kind: 'agent'; row: ListRow } | { kind: 'item'; row: ListRow } | { kind: 'finished'; … } | null` (Task 7 fills `finished`). The two separate states of today (`closing`, `closingAgent`) become it; opening one replaces any other.
  - `DockList` draws, per row: `row.chats.length > 0 && row.closable` gives one ✕ (`aria-label` `assistant.list.closeItem`, `data-testid="close-item"`) calling `onCloseItem(row)`; chats only, or chats with an agent that is not closable, gives today's chats ✕; an agent only gives today's `CloseAgentIcon`. `PICK_PADDING` follows: never two controls on a row.
  - `CloseItemModal` props `{ item: AssistantItemRef; displayId: string; chatIds: string[]; finished: boolean; onClose: () => void }`. Two ticks: chats (ticked) and agent (ticked when `finished`), each with its text (`dock.closeItem.chatsHint`; `agent.close.body`), `SkipWrapUpOption` disabled while the agent is unticked. Confirm (`dock.closeItem.confirm`, danger, disabled with nothing ticked or while running) runs the ticked parts with `Promise.allSettled([closeChats(chatIds), close(target, { skipWrapUp })])`. A part that succeeded is removed from the dialog; a part that failed stays ticked with its error under it (`getLocalizedError`, fallbacks `assistant.loadFailed` and `agent.close.requestFailed`). With no failure the dialog closes.

- [ ] **Step 1: Write the failing E2E tests** in `assistant.spec.ts`, beside the first cut's list-row close tests. `'one dialog closes an item's chat and its finished agent'`: an item with an open chat and a finished agent (`driveAgent(…, 'finished')`); open the dock's list; the row has exactly one close control (`close-item`) and no `close-agent`; click it; the dialog has both ticks on; arm the waits for the chat's close and the agent's close request; confirm; both requests are sent, the dialog closes, the row loses its chat mark. `'for a working agent only the chats are ticked'`: the agent tick is off, and confirming sends no agent close. `'a refused part stays in the dialog and the other is closed'`: route the agent's close to a 500; confirm; the chat is closed, the dialog stays with "Couldn't close the session." under the agent tick, the chats tick is gone; unroute, confirm again, the dialog closes.
- [ ] **Step 2: Run them to see them fail** (`admin-assistant` project, as the file's header says how it runs). Expected: FAIL, two controls on the row.
- [ ] **Step 3: Implement** the dialog state, the row's one control, the modal and the strings in nine locales.
- [ ] **Step 4: Run** lint, typecheck, `npx vitest run src/i18n`, the three tests, then the whole of `assistant.spec.ts`, `agent-close.spec.ts` and `agents-dock.spec.ts`. Update a first-cut assertion that expected two controls on such a row. Expected: PASS.
- [ ] **Step 5: Update `docs/ARCHITECTURE.md`** (which control a list row draws, the one dialog state), `make lint-docs`, commit: `[ADEVT-1418] Dock list: one close for an item's chats and its agent`.

### Task 5: The hide control (ADEVT-1425)

**Files:**
- Modify: `web/src/components/dock/DockTopLine.tsx`, `web/src/components/dock/Dock.tsx`, `web/src/utils/dock.ts` (`dockLabelKeys`: field `close` becomes `hide`), `web/src/utils/dock.test.ts`, nine `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `test/e2e/tests/workitems/agents-dock.spec.ts`, `test/e2e/tests/navigation/scroll-fit.spec.ts`, `test/e2e/tests/admin/assistant.spec.ts`

**Interfaces:**
- Produces: `DockTopLine` props `hideLabel: string`, `hideKeys: string`, `onHide: () => void` in place of `closeLabel`/`onClose`. The button: `PanelRightClose` icon, `aria-label={hideLabel}`, `data-testid="dock-hide"`, wrapped in `relative group/hide` with the tooltip `t('dock.hideTip', { keys: hideKeys })` below it, right-aligned. `Dock.tsx` passes `hideKeys` `'Ctrl+.'` on the assistant view and `'Ctrl+;'` on the agent view. The keys `dock.close`, `assistant.close` and `agentDock.close` are renamed to `dock.hide`, `assistant.hide` and `agentDock.hide` with the Global Constraints' text; check `grep -rn "assistant.close'\|agentDock.close'\|dock.close'" web/src` for another reader first and keep a key that has one.

- [ ] **Step 1: Write the failing E2E test** in `agents-dock.spec.ts`: `'the hide control says Hide and hides the dock'`: the dock's `getByRole('button', { name: 'Hide the Agents panel', exact: true })` exists, no button in the dock's top line is named "Close the Agents panel", hovering it shows "Hide (Ctrl+;)", and a click removes `getByTestId('dock')`. Update the five existing locators that click "Close the Agents panel" or "Close the assistant and agents panel" (`scroll-fit.spec.ts:140`, `assistant.spec.ts:1523`, `agents-dock.spec.ts:410, 488, 537`) to the new names.
- [ ] **Step 2: Run it to see it fail.** Expected: FAIL, no such button.
- [ ] **Step 3: Implement**, run lint, typecheck, `npx vitest run src/utils/dock.test.ts src/i18n`, the new test and the three specs' tests that hide the dock. Expected: PASS.
- [ ] **Step 4: Update `docs/ARCHITECTURE.md`** where it names the top line's close, `make lint-docs`, commit: `[ADEVT-1418] Dock: the hide control has its own icon and says Hide`.

### Task 6: A merge can close the session (ADEVT-1424)

**Files:**
- Modify: `web/src/components/pullRequests/MergePullRequestModal.tsx`, `web/src/pages/PullRequestPage.tsx`, `web/src/utils/pullRequests.ts`, nine `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/pullRequests.test.ts`, `test/e2e/tests/workitems/pull-requests.spec.ts`

**Interfaces:**
- Consumes: `useCloseAgents`; `PullRequestDetail.session` (`ended_at`, `head`); `getErrorKey`.
- Produces:
  - `mergeCloseChoice(pr: Pick<PullRequestDetail, 'session'>, head: string): { offered: boolean; byDefault: boolean; ahead: boolean }` in `web/src/utils/pullRequests.ts`: `offered` while the session exists with no `ended_at`; `ahead` when the session's `head` is known and is not `head`; `byDefault` is `offered && !ahead`.
  - `MergePullRequestModal`: `onConfirm: (closeAfter: boolean) => void`. When offered it shows the tick (`pullRequests.merge.closeSession`, `data-testid="merge-close-session"`), on by `byDefault`, with `pullRequests.merge.closeSessionAhead` under it when `ahead`. Not offered: no tick, and it confirms with `false`.
  - `PullRequestPage.merge(head, closeAfter)`: after `mergeMutation.mutateAsync(head)` succeeds and with `closeAfter` and a session item, it awaits `close({ projectKey, itemNumber: sessionItem.item_number, namespace: <the active namespace's slug> })`. Success adds the notice `pullRequests.merge.sessionClosing`. A failure whose error key is `agent_session_gone` or `agent_session_not_found` adds nothing; any other sets the page's state error to `pullRequests.merge.closeFailed` with the localized reason. The session item is read before the merge is awaited, not from the refetched pull request.

- [ ] **Step 1: Write the failing unit tests** for `mergeCloseChoice`: no session; an ended session; a live session with an unknown head (offered, on); with the same head (on); with another head (offered, off, ahead).
- [ ] **Step 2: Run to fail, implement, run to pass:** `npx vitest run src/utils/pullRequests.test.ts`.
- [ ] **Step 3: Write the failing E2E tests** in `pull-requests.spec.ts`, modelled on the file's merge tests (a workflow with no merged status, so the merge itself ends nothing). `'merge closes the agent session when asked'`: open the merge dialog; the tick is on; arm the wait for the session item's close request; confirm; the merge request is answered before the close request is sent; the page says "The agent session is closing." `'merge with the tick off leaves the session'`: untick, confirm; after the merge answers, no close request was sent (arm the merge's response, then assert a recorded list of requests has no close) and the item's session view is still live. `'no tick for an ended session'`: after the session ended, the dialog has no `merge-close-session`. `'a merge that fails closes nothing'`: the file's refusal test (loom refuses the land) with the tick on sends no close request.
- [ ] **Step 4: Run them to see them fail**, implement the modal, the page and the strings, run them again with the whole of `pull-requests.spec.ts` and `agents-workspace-pull-request.spec.ts`. Expected: PASS.
- [ ] **Step 5: Update `docs/ARCHITECTURE.md`** (the pull request page's merge), `make lint-docs`, commit: `[ADEVT-1418] Pull request merge: offer to close the agent session`.

### Task 7: Close all finished agents (ADEVT-1426)

**Files:**
- Create: `web/src/components/agent/CloseFinished.tsx`
- Modify: `web/src/utils/agentSession.ts`, `web/src/utils/agentChats.ts` (or where `chatsInScope` lives: a sibling `agentsInScope`), `web/src/components/dock/DockList.tsx`, `web/src/components/dock/Dock.tsx`, `web/src/components/agent/AgentRail.tsx`, `web/src/pages/GlobalAgentsPage.tsx`, `web/src/pages/ProjectAgentsPage.tsx`, nine `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`
- Test: `web/src/utils/agentSession.test.ts`, `web/src/utils/agentChats.test.ts`, `test/e2e/tests/workitems/agent-close.spec.ts`

**Interfaces:**
- Consumes: `useCloseAgents`, `SkipWrapUpOption`, `agentBadge`, `canCloseAgent`, `useMyAgentSessions`, Task 4's `DockDialog`.
- Produces:
  - `finishedAgents(rows: MyAgentSession[] | undefined): MyAgentSession[]`: rows with `agentBadge(row) === 'done'` and `canCloseAgent(row, row.can_answer)`, in list order.
  - `hasUnsavedWork(s: Pick<AgentSession, 'head' | 'ahead' | 'merged_at' | 'pushed'>): boolean`: `ahead` a number above 0, `merged_at` empty, and either no `pushed` or a `pushed.head` that is known and differs from `head`.
  - `agentsInScope(rows: MyAgentSession[], scope: GlobalScope): MyAgentSession[]`: `chatsInScope`'s narrowing, on `namespace_slug` and `project_key`.
  - `CloseFinishedModal` props `{ agents: MyAgentSession[]; onClose: () => void }` (a snapshot taken when it opened). Title `agent.closeFinished.title` with the count, `agent.close.body` once, then a list (`data-testid="close-finished-row"`): a tick (on), `PROJECT-N`, the item's title, the namespace's name when the agents span namespaces, and `agent.closeFinished.unsaved` in amber when `hasUnsavedWork`. `SkipWrapUpOption` for all. Confirm `agent.closeFinished.confirm` with the count of ticked rows, disabled at 0 or while running. Confirming sends one close per ticked row in parallel and waits for all (`Promise.allSettled`); a row that succeeded leaves the list, a row that failed stays ticked with its error under it; with none failed the dialog closes.
  - `CloseFinishedButton` props `{ agents: MyAgentSession[]; className?: string }`: the text button (`agent.closeFinished.button`, `data-testid="close-finished"`) while `agents.length >= 2`, and its own modal, which stays open whatever `agents` becomes.
  - Dock list: `DockList` takes `onCloseFinished(rows: ListRow[])` and draws the button at the end of the `review` group's heading while that group, as filtered, has two or more rows with `badge === 'done'` and `closable`; `Dock.tsx` maps them to their agent rows (`activeAgentRow`) and opens `{ kind: 'finished', agents }` in its one dialog state.
  - Rail: `AgentRail` draws `CloseFinishedButton` at the end of the `review` group's heading with `finishedAgents(rows)`; the button owns its dialog (a `Modal` covers the rail, so the row's own close dialog cannot open over it).
  - Tables: both pages read `useMyAgentSessions(enabled)` and draw `CloseFinishedButton` beside `AgentWorkspaceLink`, with `finishedAgents` narrowed to the project and active namespace (project page) or by `agentsInScope` (global page).

- [ ] **Step 1: Write the failing unit tests.** `finishedAgents`: keeps a `done` row the user may answer; drops one that needs an answer, one that is closing, one whose close failed, one with `can_answer` false, and an ended one; undefined gives `[]`. `hasUnsavedWork`: `ahead` 0, null and 3; merged; pushed at the head; pushed at another head; pushed with an unknown head; never pushed. `agentsInScope`: by namespace, by `namespace/project`, and an empty scope keeps all.
- [ ] **Step 2: Run to fail, implement the three functions, run to pass.**
- [ ] **Step 3: Write the failing E2E tests** in `agent-close.spec.ts`. `'close finished agents from the dock list, with a refusal shown for one'`: three items, agents A and B finished, C still asking; the dock's list shows "Close finished agents" on the "Finished, to review" heading; the dialog lists A and B and not C; route B's close to a 500; arm the wait for A's close; confirm; A's request is sent, the dialog stays with B and "Couldn't close the session." under it; unroute; confirm; the dialog closes. `'a finished agent with unpushed commits is marked'`: `setStubWhereabouts` gives A commits ahead and no push; its row in the dialog shows "Work not pushed or merged" and B's does not. `'one finished agent shows no bulk button'`. `'close finished agents from the project Agents table closes only mine in scope'`: two finished agents on the user's items in the project; the header button opens the dialog with both; confirming with "Skip the wrap-up" sends two close requests whose bodies are `{ skip_wrap_up: true }`. `'the rail has the same button'`: on the workspace, the heading's button opens the dialog with both.
- [ ] **Step 4: Run them to see them fail**, implement the components, the buttons and the strings, and run them again with the whole of `agent-close.spec.ts`, `agents-dock.spec.ts`, `agents-workspace.spec.ts` and `agents-page.spec.ts`. Check by hand in the E2E run's screenshots or a width assertion that the heading with its button does not widen the dock's list at the dock's smallest width or the rail (it wraps). Expected: PASS.
- [ ] **Step 5: Update `docs/ARCHITECTURE.md`** (the bulk close, who it covers on a table), `make lint-docs`, commit: `[ADEVT-1418] Close all finished agents in one action`.

### Task 8: Release notes, `main`, the gates (controller)

- [ ] **Step 1:** Add the batch's entry to `RELEASE_NOTES.md` under Unreleased, after the first cut's, naming the optional `skip_wrap_up` on the close route as an additive API change.
- [ ] **Step 2:** `git merge-tree --write-tree --name-only HEAD main`; when `main` moved, merge it in, read what landed, and check migration numbers, the byte budgets and `tsc -p test/e2e` (`docs/claude/merging-main-before-a-pull-request.md`).
- [ ] **Step 3:** Final whole-branch review, one fix wave, one re-review.
- [ ] **Step 4:** Gates on the final tree: `make test-api test-mcp`, `make test-web lint-docs lint-ci`, the full E2E suite, then `make test-db` alone.
- [ ] **Step 5:** Mark the spec `status: implemented`, merge the branch into local `main` under a guard that `main` is an ancestor, confirm the tree hash, set ADEVT-1422 to 1426 to Done and comment on ADEVT-1418.
