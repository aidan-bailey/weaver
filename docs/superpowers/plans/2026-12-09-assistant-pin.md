# The agent's waiting question pinned above the item's chat (ADEVT-476) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** While an item's agent waits on the user, the dock's assistant view shows the agent's question at its top. The user answers it there, folds it away, and shares one reply draft with the agent view. This is step 3 of the ADEVT-473 design.

**Architecture:** The Inbox entry's body (`NeedsYouFeedEntry`'s reason, asks, Approve and reply box) moves into one component, `NeedsYouAnswer`. The Inbox and a new `DockPin` both render it, so the pin can't drift from the Inbox. `Dock` decides whether the pin shows with a pure `pinShown(display, row, view)`, built on the Inbox's own helpers. It passes the pin into `AssistantChatPane` as a slot that holds something only while the assistant view shows, so the pin's `ReplyBox` mounts afresh, from the dock's shared draft, on every switch. The fold is a dock preference held in `DockProvider` beside `dock_view`.

**Tech Stack:** React 19, TanStack Query, i18next, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md` ("Delivery" step 3; read "The pin", "Folding the pin", "One reply draft", "Polling", "Testing", "Calls I made" 3–6 and 19).

## Global Constraints

- No API change and no migration. The fold is saved through `PUT /user/preferences/{key}`.
- Every new string goes in `web/src/i18n/en.json` and every other locale (`ar de es fr ja ko pt zh`). The `i18n completeness` suite (`web/src/i18n/i18n.test.ts`) checks this, and also rejects a value identical to English unless the key is in `SAME_VALUE_ALLOWED`.
- No native `title` tooltips. Never a `<Modal>` over a `<Modal>`.
- Unit tests only for pure modules, kept free of `@/api/client` (type imports only from `@/api/*`).
- Every request of the pin goes through `paneNamespace` (`web/src/utils/agentDock.ts`), so it shares cache entries with the agent view and `useRefreshStaleAgentRows`.
- Commits start with `[ADEVT-476]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Run web checks through loom jobs with the pinned toolchain: `loom job run -d "…" -- nix develop -c make test-web`, or `nix develop -c sh -c 'cd web && npx vitest run src/utils/dock.test.ts'`. Run the E2E in Docker as a loom job with `--lock weaver-e2e --mem 4`.

## Calls this plan makes (where the design is silent)

1. **The pin shows exactly where the switch shows**: the user has both halves, the dock shows an item, and the page isn't the Agents workspace (`display.switchShown`). The workspace page postdates the design and shows the agent's own pane. A pin there would put a second reply box for the same session on screen, and two mounted boxes split the draft.
2. **The folded line's copy:** "Agent needs you:" for Needs you, and "Agent finished:" for Done and awaiting review. The text after it is the first line of the first ask's first question, else a permission ask's summary, else `entryReason`.
3. **One body component.** `NeedsYouAnswer` renders what an Inbox entry shows under its header. The Inbox passes the row's slug as its namespace, as it does today. The pin passes `paneNamespace`'s value and the dock's reply draft.
4. **The pin caps its height** at `40dvh` and scrolls inside, so a tall ask never pushes the assistant's input off the dock.
5. **Preference key `dock_pin_folded`** (boolean; a missing or non-boolean value reads as unfolded), held in `DockProvider` with a local override like `dock_view`, so a fold survives the pin remounting per item.
6. **Polling:** on the assistant view, the shown item's session view is read only when the item has an active agent row, so an item with no agent costs no request. The pin's own read polls every 5 s even before a first read lands (`refetchMs: AGENT_POLL_OPEN_MS`), as the Inbox entry does, so a failed first read recovers.
7. **The pin's region** is a `<section>` named "The agent's question", with test id `dock-pin`. Fold and Show are buttons named "Fold" and "Show".

## Review Focus

1. **The row and the live view disagree** (the row is up to 30 s old): the row says waiting and loom says working, or the other way round. The pin hides in both cases until the list catches up, which `rowOutOfDate` forces. Pinned by `pinShown` cases (Task 1).
2. **The live read fails or loom can't be reached while the row waits:** the pin shows the reason and the can't-reach line, and recovers. Pinned by `pinShown` with no view and with `loom: null` (Task 1). The pin polls with `refetchMs` (Task 3).
3. **Sending from the pin clears the shared draft:** after a send, the agent view's box is empty too. `ReplyBox` already calls `onTextChange('')`, and the E2E checks it (Task 4).
4. **A user whose role can't answer:** the pin shows the read-only line, from the row's `can_answer` through `entryBody`. `needsYou.test.ts` already covers `entryBody`. Task 2 keeps passing `row.can_answer`.
5. **A pin mounted while hidden:** the hidden assistant view never holds a pin, so its stale `ReplyBox` can't overwrite a draft typed in the agent view. Task 3 renders the slot only while `display.view === 'assistant'`, and the E2E's round trip (Task 4) checks it.

---

### Task 1: The pin's pure rules

**Files:**
- Modify: `web/src/utils/dock.ts`
- Test: `web/src/utils/dock.test.ts`

**Interfaces:**
- Produces, all exported from `web/src/utils/dock.ts`:
  - `DOCK_PIN_FOLDED_PREF = 'dock_pin_folded'`
  - `pinShown(display: DockDisplay, row: MyAgentSession | undefined, view: AgentSessionView | null | undefined): boolean` is `display.view === 'assistant' && display.switchShown && !!row && isWaitingOnUser(row) && stillWaiting(view)`.
  - `pinQuestion(row: NeedsYouSession, loom: Session | null): string`: the first non-empty line of `loom.asks[0].questions[0].question || loom.asks[0].summary || entryReason(row, loom)`, trimmed; `''` when all are empty.
  - `pinFoldedLabelKey(session: AgentSession): 'dock.pin.foldedDone' | 'dock.pin.foldedNeedsYou'`: done when `agentBadge(session) === 'done'`.

- [ ] **Step 1: Write the failing tests** in `dock.test.ts`, with `describe('pinShown: the pin shows while the Inbox would list the agent')`. Use builders like those in `needsYou.test.ts` (a `view({ loom: { group, verdict } })`). Let `ITEM` be a `DockDisplay` with `{ view: 'assistant', shown: { kind: 'item', item: ref(1) }, switchShown: true }`. Cases, all with the row `agent(ref(1), 'needs_you')` unless named:
  - the row and loom both needs_you → true;
  - the row and loom both `your_turn`/`done` → true;
  - the row needs_you, loom `working` → false;
  - the row `working`, loom needs_you → false (the row decides until the list refetches);
  - the row needs_you, the view's session ended → false;
  - the row needs_you, no view yet (`undefined`) → true; with `loom: null` (can't reach loom) → true;
  - no row and no view (an item with no agent) → false;
  - the row's `ended_at` set → false;
  - `{ ...ITEM, view: 'agent' }` → false; General (`{ view: 'assistant', shown: { kind: 'general' }, switchShown: false }`) → false; `{ ...ITEM, switchShown: false }` (the workspace) → false.

  `describe('pinQuestion')`:
  - an ask with `questions: [{ question: 'Which approach?\nDetails', … }]` → `'Which approach?'`;
  - a permission ask with `summary: 'Run make test'` and no questions → `'Run make test'`;
  - no asks, loom `wait.reason: 'Claude asked a question'` → that reason;
  - no loom, the row's `wait_reason: '  \nStored reason'` → `'Stored reason'`;
  - all empty → `''`.

  `describe('pinFoldedLabelKey')`: `your_turn`/`done` → `'dock.pin.foldedDone'`; `needs_you` → `'dock.pin.foldedNeedsYou'`.
- [ ] **Step 2: Run** `nix develop -c sh -c 'cd web && npx vitest run src/utils/dock.test.ts'`. Expected: FAIL, the functions aren't exported.
- [ ] **Step 3: Implement** the three functions and the constant in `dock.ts`, with type imports only (`AgentSession`, `AgentSessionView`, `NeedsYouSession` from `@/api/agentSessions`, `Session` from `@/api/loomTypes`) and `entryReason`/`stillWaiting` from `@/utils/needsYou`.
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-476] The pin's rules: when it shows, its folded question` (`git add web/src/utils/dock.ts web/src/utils/dock.test.ts`).

### Task 2: One body for the Inbox entry and the pin

**Files:**
- Create: `web/src/components/agent/NeedsYouAnswer.tsx`
- Modify: `web/src/components/agent/NeedsYouFeed.tsx`

**Interfaces:**
- Produces: `NeedsYouAnswer(props: { row: NeedsYouSession; view: AgentSessionView | null | undefined; readFailed: boolean; namespace: string | undefined; replyDraft?: { initialText: string; onTextChange: (text: string) => void } }): ReactElement`. It renders exactly the five `entryBody` branches `NeedsYouFeedEntry` renders today: loading with the reason, unreachable, read-only, asks (`NeedsYou`), and reply (the reason, Approve with its 2 s `Check`, the send error and `ReplyBox`). The Approve state and timer move in with it. `ReplyBox` gets `key={view.session.id}` and spreads `replyDraft`.

- [ ] **Step 1: Move the body** out of `NeedsYouFeedEntry` into `NeedsYouAnswer`, keeping its markup, classes and i18n keys (`feed.needsYou.*`, `agent.reply.failed`) unchanged. Swap each `row.namespace_slug` the body passes for the `namespace` prop. `NeedsYouFeedEntry` keeps its header, its `stillWaiting` hide and invalidation, and its "Open session" link. It renders `<NeedsYouAnswer row={row} view={view} readFailed={readFailed} namespace={row.namespace_slug} />`.
- [ ] **Step 2: Run** `loom job run -d "web lint and typecheck" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck'`. Expected: both pass.
- [ ] **Step 3: Commit** `[ADEVT-476] The Inbox entry's body becomes NeedsYouAnswer, for the pin to share`. `test/e2e/tests/workitems/feed-need-yous.spec.ts` covers the Inbox's behaviour and runs in Task 4's E2E pass.

### Task 3: The pin in the assistant view

**Files:**
- Create: `web/src/components/dock/DockPin.tsx`
- Modify: `web/src/contexts/dockContext.ts`, `web/src/contexts/DockContext.tsx`, `web/src/hooks/useDock.ts` (the closed default), `web/src/hooks/useRefreshStaleAgentRows.ts`, `web/src/components/dock/Dock.tsx`, `web/src/components/assistant/AssistantChatPane.tsx`, `web/src/i18n/*.json` (all nine)

**Interfaces:**
- Consumes: `pinShown`, `pinQuestion`, `pinFoldedLabelKey`, `DOCK_PIN_FOLDED_PREF` (Task 1); `NeedsYouAnswer` (Task 2).
- Produces:
  - `DockContextValue.pinFolded: boolean` and `setPinFolded: (folded: boolean) => void`, which saves `dock_pin_folded`. The closed default is `false` and a no-op.
  - `useRefreshStaleAgentRows(item, rows): AgentSessionView | null | undefined` now returns the view it reads.
  - `AssistantChatPane`'s new prop `pin?: ReactNode`, rendered first inside `assistant-view`, above the banners.
  - `DockPin(props: { row: MyAgentSession; namespace: string | undefined }): ReactElement`.
  - New i18n keys: `dock.pin.label` "The agent's question", `dock.pin.agent` "Agent", `dock.pin.fold` "Fold", `dock.pin.show` "Show", `dock.pin.foldedNeedsYou` "Agent needs you:", `dock.pin.foldedDone` "Agent finished:".

- [ ] **Step 1: The fold preference.** In `DockProvider`, read `usePreference<boolean>(DOCK_PIN_FOLDED_PREF)` and keep a `pinFoldedLocal` override like `viewLocal`, so `pinFolded = pinFoldedLocal ?? pref === true`. `setPinFolded` sets the override and calls `savePref`. Add both to the context value, its memo deps and the closed default.
- [ ] **Step 2: `DockPin`.**
  - It reads `useAgentSession(row.project_key, row.item_number, { enabled: true, tabOpen: true, namespace, refetchMs: AGENT_POLL_OPEN_MS })` and returns `null` when `!stillWaiting(view)`.
  - It takes `pinFolded`, `setPinFolded`, `getDraft` and `saveDraft` from `useDock()`.
  - It is a `<section aria-label={t('dock.pin.label')} data-testid="dock-pin">` with a bottom border, `max-h-[40dvh] overflow-y-auto`, and padding matching the views' `px-4 py-3`.
  - Unfolded: a first line holding `t('dock.pin.agent')`, `<AgentStatusBadge session={view?.session ?? row} />` and a Fold button (`aria-expanded={true}`, which calls `setPinFolded(true)`). Under it, `<NeedsYouAnswer row={row} view={view} readFailed={isError} namespace={namespace} replyDraft={…} />`. The draft is `getDraft`/`saveDraft` keyed by `view.session.id`, falling back to `row.id` before the view loads.
  - Folded: one line holding the status dot (`AGENT_DOT[AGENT_BADGE_COLOR[agentBadge(view?.session ?? row)]]`, `aria-hidden`), `t(pinFoldedLabelKey(view?.session ?? row))`, `pinQuestion(row, view?.loom ?? null)` in a `truncate min-w-0` span, and a Show button (`aria-expanded={false}`, which calls `setPinFolded(false)`).
- [ ] **Step 3: Wire it in `Dock`.**
  - `const view = useRefreshStaleAgentRows(display.view === 'agent' || (display.switchShown && agentRow) ? agentItem : null, agents)`.
  - `const showPin = agentRow !== undefined && pinShown(display, agentRow, view)`.
  - Pass `pin={showPin ? <DockPin key={agentRow.id} row={agentRow} namespace={paneNamespace(agentRow.namespace_slug, activeNamespace?.slug)} /> : null}` to `AssistantChatPane`. `pinShown` requires the assistant view, so the hidden pane never holds a pin.
- [ ] **Step 4: Add the six keys** to `en.json` and translate them in the eight other locales.
- [ ] **Step 5: Run** `loom job run -d "make test-web" -- nix develop -c make test-web`. Expected: lint, Vitest (with i18n completeness), typecheck and build pass.
- [ ] **Step 6: Commit** `[ADEVT-476] Pin the agent's waiting question above the item's chat, with its fold and the shared draft`.

### Task 4: E2E and docs

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts`, `docs/ARCHITECTURE.md` (the polling line, about line 422; and the dock's description, if it names what the assistant view holds)

- [ ] **Step 1: Write the test** `"the agent's waiting question is pinned above the item's chat: answered there, folded across a reload, one draft with the agent view"` in `assistant.spec.ts`, after the switch test. Use `freshChat`, `adminAgentItem`, `openPanel`, `switchOf`, `pick`, `openItemChat` and `reloadReadingPreferences`. A `pin(panel)` helper is `panel.getByTestId('dock-pin')`. The steps:
  1. On the item's page, on the assistant view: the pin shows `AGENT_QUESTION` and the assistant input shows below it.
  2. Pick "Small fix" and Answer in the pin. The pin goes (`toHaveCount(0)`, timeout 20 s), and the assistant input stays.
  3. Finish the session through the API (`sendAgentReply(…, '[e2e] finish')`). The pin comes back with "Finished: PR is up" and Approve (timeout 30 s, inside the 5 s session poll plus `rowOutOfDate`'s refetch).
  4. Approve: `stubSessions` shows the session's `replies` including `'Approve'`.
  5. The draft: type `half a reply` in the pin's box (`getByRole('textbox', { name: <agent.reply.label> })`). Switch to Agent, and the agent view's box has `half a reply`. Append ` and more`, switch back to Assistant, and the pin's box has `half a reply and more`. Pick a second item's row (its chat opened with `openItemChat`), pick the agent's row again, and the box still has the text. Send it from the pin, switch to Agent, and the box is empty.
  6. The fold: back on the assistant view, click Fold, await `PUT /user/preferences/dock_pin_folded`, and `reloadReadingPreferences`. The pin shows "Agent finished:" and Show, and no reply box. Show unfolds it.
- [ ] **Step 2: Run** the spec in the Docker stack as a loom job (`docs/claude/e2e-one-spec-docker.md`; `--lock weaver-e2e --mem 4`). Expected: the new test and the rest of `assistant.spec.ts` pass. Also run `feed-need-yous.spec.ts` for Task 2.
- [ ] **Step 3: Docs.** In `docs/ARCHITECTURE.md`, add the pin to the frontend's polling: the shown item's session view is polled at 5 s on the assistant view too, while the item's agent is active. Add one line on the pin wherever the dock's views are described. Run `nix develop -c make lint-docs`.
- [ ] **Step 4: Commit** `[ADEVT-476] E2E: answering from the pin, the fold, the shared draft; docs`.
