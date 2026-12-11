# Assistant: a sent message stays on screen and the box clears at once — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** In the assistant panel and the temp chat, a sent message shows and the box empties when Send is pressed, and the message is never lost or shown twice while the server works.

**Architecture:** `useAssistantConversation` keeps a per-chat list of unconfirmed sends beside the loaded transcript; every transcript load draws back the sends it does not hold (matched by the stored id the send returns), and a chat still loading draws its sends on an empty transcript instead of the spinner. `MessageBox` gains `clearOnSend`, which `AssistantInput` turns on. The message list scrolls to its end on each send.

**Tech Stack:** React 19, TypeScript, TanStack Query, Vitest (no DOM), Playwright against the assistant stub.

**Spec:** `docs/superpowers/specs/2026-12-11-assistant-sent-message-design.md`

## Global Constraints

- No server or API change: `AssistantService.Send` keeps storing the message last.
- The agent chat (`ReplyBox`) keeps today's box behaviour: `clearOnSend` is off there.
- Match a drawn send to a stored message only by the stored id; never by its text.
- Any new UI string goes in `web/src/i18n/en.json` and every other locale file (none is expected).
- Unit-test only pure modules (`*.test.ts` beside the source, no DOM); the hook and components are covered by E2E.
- Commits: prefix `[ADEVT-611]`, no `Co-Authored-By` trailer (the commit-msg hook rejects it), stage by path.
- Toolchain: `mise` is absent here; run Node and make through `nix develop -c …`, and every build, test, lint or typecheck through `loom job run` in the foreground with an explicit `--mem` (`--mem 3` for web checks; `--lock weaver-e2e --mem 4` for `make test-e2e`). A fresh worktree has no `web/node_modules`: run `npm ci --no-audit --no-fund` in the same job first.

## Review Focus

1. The same text sent in two successive turns ("yes", then "yes"): each shows once; the second is never taken for the first. Test: Task 1, `a send with no id is never matched by its text`.
2. Switching to another chat while a send is out: the message never shows on the other chat. Test: Task 2, the switch test asserts it absent on chat B.
3. A draft's first send that fails after its chat was created: the chat takes over, no message is left drawn, the text is back. Test: Task 2 adds a drawn-message count of 0 to `an unknown skill shows an error, keeps the text and sends nothing`.
4. Loading earlier messages while a send is drawn: the drawn message stays last, once. Test: Task 1, `older messages go in above a drawn send`.
5. A transcript load answered after the send returned but read before the message was stored: the confirmed send is drawn again, once. Test: Task 1, `a confirmed send the load lacks is drawn again`.

---

### Task 1: Pure helpers for unconfirmed sends

**Files:**
- Modify: `web/src/utils/assistantTranscript.ts`
- Test: `web/src/utils/assistantTranscript.test.ts`

**Interfaces:**
- Produces (all exported from `web/src/utils/assistantTranscript.ts`):
  - `interface PendingSend { key: string; chat: string; text: string; tags: AssistantStoredTag[]; id?: string }` — `key` is local and is also the drawn item's key; `chat` the conversation id; `id` the stored message's id once the send returned.
  - `newSendKey(): string` — `send-<n>` from a module counter.
  - `drawSend(s: TranscriptState, send: Pick<PendingSend, 'key' | 'text' | 'tags'>): TranscriptState` — appends `{ key, role: 'user', text }` plus `tags` only when non-empty, and sets `turnInFlight: true`.
  - `withUnconfirmed(loaded: TranscriptState, sends: PendingSend[]): { state: TranscriptState; held: string[] }` — `held` lists the keys of sends whose `id` is the key of an item of `loaded`; every other send is drawn with `drawSend`, in order. With nothing to draw, `state` is `loaded` itself.
- Leaves `addOptimisticUser` in place, so the tree builds after this task (the Task 2 stack builds it); Task 4 removes it with its callers.

- [x] **Step 1: Write the failing tests.** Add a `describe('unconfirmed sends', …)` using the file's existing `view` (items `m1` user "hi", `m2` approval) and `page(...)` helper:
  - `draws a send at the end and marks the turn in flight`: `drawSend(transcriptFromView({ ...view, turn_in_flight: false }), { key: 'send-1', text: 'close this', tags: [] })` → `turnInFlight` true; last item `toEqual({ key: 'send-1', role: 'user', text: 'close this' })`; with `tags: [tag]` the last item's `tags` equal `[tag]`.
  - `a load keeps the sends it does not hold, after its own messages`: `withUnconfirmed(transcriptFromView(view), [{ key: 'send-1', chat: 'c', text: 'next', tags: [] }])` → item keys `['m1', 'm2', 'send-1']`, `turnInFlight` true, `held` `[]`.
  - `a load that holds a confirmed send drops it`: send `{ key: 'send-1', chat: 'c', text: 'hi', tags: [], id: 'm1' }` → `state` `toBe(loaded)`, `held` `['send-1']`.
  - `a send with no id is never matched by its text`: send `{ key: 'send-2', chat: 'c', text: 'hi', tags: [] }` → keys `['m1', 'm2', 'send-2']`, `held` `[]`.
  - `a confirmed send the load lacks is drawn again`: send with `id: 'm9'` → keys end `'send-1'`, `held` `[]`.
  - `older messages go in above a drawn send`: `prependOlder(drawSend(transcriptFromView(page(['m3'], 'c1')), { key: 'send-1', text: 'x', tags: [] }), page(['m1', 'm2']))` → keys `['m1', 'm2', 'm3', 'send-1']`.
  - `send keys are unique`: two `newSendKey()` calls differ and both start `send-`.
- [x] **Step 2: Run them and see them fail.** `loom job run -d "ADEVT-611 vitest RED" --mem 3 -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/utils/assistantTranscript.test.ts'` → FAIL: `drawSend` / `withUnconfirmed` / `newSendKey` not exported.
- [x] **Step 3: Implement** the four exports in `web/src/utils/assistantTranscript.ts`.
- [x] **Step 4: Run them and see them pass**, with the typecheck: `loom job run -d "ADEVT-611 vitest" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run src/utils/assistantTranscript.test.ts && npm run typecheck'` → PASS.
- [x] **Step 5: Commit** `web/src/utils/assistantTranscript.ts web/src/utils/assistantTranscript.test.ts`: `[ADEVT-611] Web: pure helpers that draw unconfirmed sends into a loaded transcript`.

### Task 2: E2E tests, seen failing against today's panel

**Files:**
- Modify: `test/e2e/tests/admin/assistant.spec.ts`

**Interfaces:**
- Consumes: `data-testid="assistant-loading"` on the transcript's spinner placeholder (added in Task 4), the existing test ids `assistant-input`, `assistant-send`, `assistant-input-error`, `assistant-user-message`, `assistant-messages`, `assistant-tag-chip`, `assistant-tag-option`, and the spec's helpers (`freshChat`, `openPanel`, `openTempChat`, `itemIn`, `openItemChat`, `pick`, `topLine`, `adminTurns`, `projectKey`, `say`).
- Produces (spec-local helpers):
  - `hold(page: Page, url: string, method: string, answer?: { status: number; body: string }): Promise<{ reached: Promise<void>; release: () => void }>` — routes `url`; a request with another method falls back; the first matching one resolves `reached`, waits for `release()`, then continues to the server, or is fulfilled with `answer` (JSON) when given.
  - `seedTurns(request: APIRequestContext, n: number): Promise<void>` — the loop the `a long conversation loads its earlier messages` test inlines (post `message <i>` to General, poll until `turn_in_flight` is false); that test calls it too.
  - A conversation's transcript GET is `**/api/v1/assistant/conversations/<id>` (no trailing segment); a send is POST `**/api/v1/assistant/conversations/*/messages`; the new chat's id comes from the response of POST `/api/v1/assistant/conversations/items` or `/conversations/temp`. Arm each `waitForResponse` before the click that causes it.

- [x] **Step 1: Write the tests**, in the `AI assistant (admin)` describe, after `a send's error stays with its chat…`:
  - `a sent message shows and the box empties before the send returns; a switch away and back keeps it once` — General on `/admin/integrations`, with a second item chat B opened through `openItemChat`. Hold the send; fill `held message`, click Send; after `reached`: the user message `held message` is visible with count 1 and `assistant-input` has value `''`. Pick B (wait for B's transcript GET): `held message` count 0. Pick General (wait for its transcript GET): count 1. `release()`; `Stub reply.` count 1 and `held message` still count 1; pick B and General once more: still 1.
  - `a failed send takes its message off and puts the text, its tag and the error back` — a project with an item titled `<word>zz beta`, on its items page; pick the item's tag as `@ tags: the popup narrows…` does and type ` check this`; note the box's value. Hold the send with `answer` 500 `{"error":{"code":"INTERNAL_ERROR","message":"The send broke."}}`; click Send; after `reached`: the message is drawn, the box is `''`, `assistant-tag-chip` count 0. `release()`: `assistant-input-error` contains `The send broke.`, the box has the noted value, `assistant-tag-chip` contains the label, user messages count 0. `page.unroute`, click Send: `Stub reply.` count 1, and the turn's text contains `### Work item default/<key>-<n>`.
  - `an item chat's first message never gives way to a spinner` — on an item page with no chat (draft). Hold the send; fill `first words`, click Send; read the new chat's id from the `/conversations/items` response; `hold` that chat's transcript GET; `release()` the send; after the GET's `reached`: `first words` visible, `assistant-loading` count 0, the top line still names the item. Release the GET: `Stub reply.` count 1, `first words` count 1.
  - `a message sent while scrolled up comes into view` — `seedTurns(request, 10)`, open the panel on `/admin/integrations`, wait for `message 10`; check the list overflows (`scrollHeight > clientHeight`), wheel up over `assistant-messages` until its `scrollTop` is 0. Hold the send; send `look here`; after `reached`: the `look here` message `toBeInViewport()`. Release: the last `Stub reply.` is in the viewport too.
  - `the temp chat's first message shows at once and no spinner replaces it` — open the temp chat; hold the send; send `temp words`; after `reached`: `temp words` visible in the modal, its box `''`. Read the id from the `/conversations/temp` response, `hold` its transcript GET, `release()` the send; after the GET's `reached`: `temp words` visible, the modal's `assistant-loading` count 0. Release: `Stub reply.` count 1, `temp words` count 1. Close the temp chat.
  - In `an unknown skill shows an error, keeps the text and sends nothing`, after the error shows, add `await expect(panel.getByTestId('assistant-user-message')).toHaveCount(0)`.
- [x] **Step 2: Typecheck the spec.** `loom job run -d "ADEVT-611 e2e tsc" --mem 3 -- web/node_modules/.bin/tsc --noEmit -p test/e2e`; read only the errors in `assistant.spec.ts` (the tree has others).
- [x] **Step 3: Bring up a stack and see the new tests fail.** Follow `docs/claude/e2e-one-spec-docker.md` with `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt611"`, auth dir `/tmp/e2e-auth-adevt611`, the spec in the `admin` project: build, `up -d --wait …`, `$R --project=setup`, then each new test alone, as `$R --project=admin --no-deps tests/admin/assistant.spec.ts -g "<title>"`, all through `loom job run --mem 4`. Expected: each of the five new tests FAILS — the box still holds the text after `reached` (switch, failure, temp), the message is missing while the new chat's transcript is held (item first message: today's spinner replaces it; `assistant-loading` doesn't exist yet, so its count-0 check alone would pass), and the message is out of the viewport (scroll). The unknown-skill test should still PASS (it doesn't depend on later tasks). Keep the stack up for Task 6.
- [x] **Step 4: Commit** `test/e2e/tests/admin/assistant.spec.ts`: `[ADEVT-611] E2E: a sent message shows at once, survives a reload, comes back on failure, and shows no spinner at takeover`.

### Task 3: `MessageBox` clears on Send for the assistant

**Files:**
- Modify: `web/src/components/chat/MessageBox.tsx` (props and `submit`)
- Modify: `web/src/components/assistant/AssistantInput.tsx`

**Interfaces:**
- Produces: `MessageBoxProps.clearOnSend?: boolean` — doc: the host draws a sent message at once; Send empties the box (text and picks), and a send that resolves false puts the text and picks back, with the caret at the end, unless the box was typed in since. Without it, `submit` behaves exactly as today.
- `AssistantInput` passes `clearOnSend`; its `onSend` doc becomes "Resolves true once the message was accepted; on false the box puts the text back."

- [x] **Step 1: Implement.** In `submit`, keep the guards and the `sendingNow`/`sending` flags; when `clearOnSend`, capture `raw` and the picks, `write('')`, clear picks and caret before `await onSend(...)`, and on `false` restore them only while `latestText.current === ''` (set `pendingCaret` so the caret lands at the end).
- [x] **Step 2: Lint and typecheck the touched files.** `loom job run -d "ADEVT-611 lint" --mem 3 -- nix develop -c sh -c 'cd web && npx eslint src/components/chat/MessageBox.tsx src/components/assistant/AssistantInput.tsx'` → clean. (The full typecheck waits for Task 4.)
- [x] **Step 3: Commit** both files: `[ADEVT-611] Web: the assistant's box empties on Send and takes the text back if the send fails`.

### Task 4: Unconfirmed sends in the hook, the panel and the temp chat

**Files:**
- Modify: `web/src/hooks/useAssistant.ts` (`useAssistantConversation`)
- Modify: `web/src/components/assistant/AssistantChatPane.tsx`
- Modify: `web/src/components/assistant/TempChatModal.tsx`
- Modify: `web/src/utils/assistantTags.ts` (remove `SEND_ERRORS_UNDER_BOX`, now unused)
- Modify: `web/src/utils/assistantTranscript.ts`, `web/src/utils/assistantTranscript.test.ts` (remove `addOptimisticUser` and its `optimisticId` counter; its test cases move to `drawSend`: the `adds the optimistic user message…` case goes, the tags test's two `addOptimisticUser` lines call `drawSend` with keys)

**Interfaces:**
- Consumes: Task 1's `PendingSend`, `newSendKey`, `drawSend`, `withUnconfirmed`; `useSendAssistantMessage().mutateAsync` resolves the stored `AssistantMessage` (its `id`).
- Produces: `useAssistantConversation(open, conversationId)` returns `{ state, error, reload, loadOlder, olderStatus, beginSend, confirmSend, dropSend }` (`setState` is gone):
  - `beginSend(chat: string, text: string, tags: AssistantStoredTag[]): string` — records a `PendingSend` and draws it into the loaded transcript at once when that transcript is `chat`'s; returns its key.
  - `confirmSend(key: string, messageId: string): void` — sets the send's `id`.
  - `dropSend(key: string): void` — removes the send and its drawn item from the loaded transcript.
  - `state`: the loaded transcript when it is this chat's; else, for a chat with sends, those sends drawn on the empty transcript; else `null`. Memoized, so its identity changes only when its inputs do.
- The panel's and the temp chat's spinner placeholder `<div>` gets `data-testid="assistant-loading"`.

- [x] **Step 1: The hook.** Hold the sends in a ref that is the source of truth (updated synchronously by each of the three functions, then mirrored into state to render), so a load that finishes between a `beginSend` and the next render still sees it. Each load runs `withUnconfirmed(transcriptFromView(view), <this chat's sends>)`, stores `state`, and removes the `held` sends.
- [x] **Step 2: The panel.** `draftPending` holds `{ item, key, text, tags }` (key from `newSendKey()`) and is drawn with `drawSend`. Draft path: set it; create the chat (on failure clear it, report, return false); then `beginSend(tab.id, …)`, send, `confirmSend(key, m.id)` or on failure `dropSend(key)`, clear `draftPending`, report; `adoptDraft(tab)` either way; return whether it sent. Chat path: `beginSend(conversationId, …)`; on success `confirmSend` and return true; on failure `dropSend`, report, `reload()`, return false. `reportSendError` shows every error under the box (rename `skillError` to `sendError`) except `assistant_turn_in_flight`, which stays silent; `actionError` keeps the approval and New chat errors. Add the `assistant-loading` test id.
- [x] **Step 3: The temp chat.** The same shape: `pending` holds `{ key, text, tags }` drawn with `drawSend`; after the create, `beginSend(id, …)` then send, confirm or drop; keep the unmount checks and `adopt(id)` order. Later sends: `beginSend(conversationId, …)`; on failure `dropSend`, then `markEnded()` for a gone chat, else report and `reload()`. Errors under the box as in the panel. Add the `assistant-loading` test id.
- [x] **Step 4: Remove `SEND_ERRORS_UNDER_BOX`** from `web/src/utils/assistantTags.ts`, and `addOptimisticUser` as the Files list says.
- [x] **Step 5: Run the web checks.** `loom job run -d "ADEVT-611 web checks" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'` → all PASS.
- [x] **Step 6: Commit** the six files: `[ADEVT-611] Web: unconfirmed sends live beside the transcript, so a reload or a takeover keeps the sent message`.

### Task 5: A send scrolls the transcript to the message

**Files:**
- Modify: `web/src/components/assistant/AssistantMessageList.tsx`
- Modify: `web/src/components/assistant/AssistantChatPane.tsx`, `web/src/components/assistant/TempChatModal.tsx`

**Interfaces:**
- Produces: `AssistantMessageListProps.sentCount: number` — bumped by each send; on a change (not on mount at 0) the list sets `stick` and scrolls to its end in a layout effect, so it follows new content again.
- Pane and temp chat: `const [sentCount, setSentCount] = useState(0)`, bumped at the start of `doSend` (both paths), passed to the list.

- [x] **Step 1: Implement** the prop, the layout effect and the two bumps.
- [x] **Step 2: Run the web checks** (Task 4's command) → PASS.
- [x] **Step 3: Commit** the three files: `[ADEVT-611] Web: sending scrolls the assistant's transcript to the message, wherever it was scrolled`.

### Task 6: Green E2E, the rule, and the gates

**Files:**
- Modify: `web/CLAUDE.md` (one rule under "Components and feedback"; about 1,400 bytes of the 20,000 budget are free)

- [x] **Step 1: Rebuild web and run the new tests.** On Task 2's stack: `$C build web && $C up -d --wait web && $C restart web`, then the five new tests and the unknown-skill test, each with `-g`, through `loom job run --mem 4` → all PASS.
- [x] **Step 2: Run the whole assistant spec and the agent dock specs** (the shared box): `$R --project=admin --no-deps tests/admin/assistant.spec.ts`, then `$R --project=chromium-setup --no-deps` and `$R --project=chromium --no-deps tests/workitems/agents-dock.spec.ts` → PASS. Then tear the stack down (`$C down -v --rmi local --remove-orphans`).
- [x] **Step 3: Add the rule** to `web/CLAUDE.md`: **Draw an assistant send with `beginSend` from `useAssistantConversation` (`web/src/hooks/useAssistant.ts`) and settle it with `confirmSend` or `dropSend`; never add the message to the loaded transcript yourself.** Every reload (a new runner epoch, a reconnect, a switch of chat) replaces that transcript, and the server stores the message only after the turn starts, so a message drawn there vanishes mid-send. **Enforced** for the panel and the temp chat by the send tests in `test/e2e/tests/admin/assistant.spec.ts`; **Convention** for a new chat surface — a message that blinks out while the server works.
- [x] **Step 4: Gates.** `loom job run -d "ADEVT-611 test-web" --mem 3 -- nix develop -c make test-web` and `loom job run -d "ADEVT-611 lint-docs" --mem 3 -- nix develop -c make lint-docs` → PASS. Then `loom job run -d "ADEVT-611 e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` → PASS (an upload spec failing with 500 on a full `/tb` is the disk, not this change: check `df -h /tb`).
- [x] **Step 5: Commit** `web/CLAUDE.md` (and the plan's ticked boxes): `[ADEVT-611] Docs: a web rule to draw an assistant send through the hook's unconfirmed sends`.
