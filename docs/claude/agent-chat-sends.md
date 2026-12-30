# A message sent from the agent chat

**Symptom:** a message sent to a loom agent shows twice (a waiting row beside its turn), vanishes before its turn shows, is delivered twice by a Retry, or is marked "read while the agent was working" when it is a turn. Or a Stop or **Send now** cuts a turn that already has the message, or a session's row ends the first time someone presses Stop against an older loom.

**Cause:** no one place knows where a message is. Loom answers a send with an id, lists the message in the session object's `undelivered` until its turn starts, and writes turns that carry no message id. A `next_step` message that Claude reads mid-turn never becomes a turn at all. An older loom lacks the list and the routes, and answers 404 for them, which `relayError` reads as "the session is gone".

**Rule:** loom's `undelivered` is the truth for every message it lists, and the browser's record only covers the gaps around it. Put a change to what a row shows in the pure rules of `web/src/utils/agentSends.ts` with a Vitest case, not in a component. `interrupt` and the `messages` routes never use `relayError`.

## The message's states

| State | Where it is known | What draws it |
|---|---|---|
| Sending: the POST is out | the browser's memory (`LocalSend` in `web/src/utils/agentSends.ts`) | `WaitingRows`, "Sending…" |
| Not sent: the POST failed | the browser's memory | `WaitingRows`, the error with **Retry** and **Dismiss** |
| Waiting: loom lists it | the session object's `undelivered` | `WaitingRows`: its mode, **Send now** while a turn runs, **Cancel** while loom holds it, or loom's `failed` reason |
| Handed over: it left the list and its turn is not read yet | the browser's memory | `WaitingRows`, the text alone |
| Read mid-turn (`next_step` only): no turn will show it | the browser's `localStorage` (`web/src/utils/agentSteered.ts`) | `TurnList`, inside the transcript |

`rows` builds the Sending, Not sent, Waiting and Handed over rows; `settle` ends a send or, for a `next_step` one, hands it to Read mid-turn. A failed POST leaves the text in its row, not in the box. A reload forgets the sending and not-sent rows; a waiting row comes back from loom, and a `next_step` message in the stored record is followed again.

The browser records only what it sent. Loom's list also holds messages from other devices and the `loom` CLI; those are waiting rows while loom lists them and are not followed afterwards.

## The send path

- `ReplyBox` hands each send to `useAgentSends` and tells the box it is sent at once. The hook draws the row, then POSTs. The record lives in `web/src/utils/agentSendStore.ts`, outside React, so the POST finishes and the row stays when the chat unmounts. Don't move the POST into a `useMutation` callback of the component ([`mutation-results-in-callers.md`](mutation-results-in-callers.md)).
- The POST names the namespace that held at the send (`namespace`, else the active one then): it can go out later, after the first page, by when the person may have switched.
- `AgentSessionService.Send` (`api/internal/service/agent_session_sends.go`) passes `when_finished` and `next_step` to loom and leaves the mode out when the request has none.
- **`now` is composed by Weaver**, since loom refuses it: send the message held (`when_finished`), read the session, and interrupt only if loom lists the new id with `held: true`. A message loom does not hold is already going to Claude, and an interrupt cuts the turn that reads it. Once loom took the message the answer is 200, and a refused interrupt is its `refused` field, not an error: an error would offer a Retry that delivers the message twice.
- **Send now** on a row is the same interrupt behind a guard (`interruptIfWaiting`): the message is listed, not failed, and `held` or `next_step`. Anything else is `agent_message_not_waiting` and cuts nothing.
- **A slash command takes no mode.** `isLoomCommand` applies loom's own rule (`parseCommand` in loom's core/mod_command.go): a command goes to loom as `{text}` whatever was asked, a `now` never interrupts for it, and the answer says `command: true`. The web takes the answer's word and holds no copy of the rule. Loom never lists a command, so its row is dropped on the answer.
- **The interrupt has its own HTTP client** (`InterruptTimeout` in `api/internal/loom/client.go`), which outlasts the 503 loom answers for a long interrupt. On the default client the call reports loom unreachable while loom is still stopping the turn.
- A message id goes into loom's URL path, so the handler checks it against `agentMessagePattern` before loom is called.

## An older loom

**`interrupt` and the `messages` routes never use `relayError`.** A 404 from loom there may be a loom that lacks the route while the session is live, so it becomes `agent_send_modes_unavailable` and the row stays; a session that is really gone is ended by the session read the page polls. The same holds for the interrupt half of a `now` send. `send` keeps `relayError`, since every loom has that route. **Enforced** by `TestAgentSessionHandler_Interrupt_Loom404LeavesTheSessionLive`, `TestAgentSessionHandler_CancelMessage_Loom404LeavesTheSessionLive` and `TestAgentSessionHandler_MessageNow_Loom404LeavesTheSessionLive`; a new route that loom may lack needs its own.

The web knows a loom has send modes by the `undelivered` key on the session object, as an array or `null` (`hasSendModes`). The API relays that object unchanged; decoding it into a struct and writing it out again drops or invents the key, and the menu and Stop vanish, or appear on a loom that refuses them. Without the key there is no menu, no Stop and no waiting row from loom: the box sends no mode, and the row waits for its turn with no time limit.

A session whose mod predates send modes, on a loom that has them, still has the key. It gets the menu and Stop, and loom's refusal is what shows; a refused mode offers **Send when finished**, which every session takes.

## Never twice, never lost

Each of these is a rule of `web/src/utils/agentSends.ts` or `web/src/hooks/useAgentSends.ts` that looks removable and is not.

- **A send still out claims a matching new entry** (`claims`, `mayBe`): loom can list a message before the POST answers, most often a `now` one. Loom lists `now` as `when_finished`.
- **A POST that failed without an answer may have reached loom** (`adopt`). A matching new entry makes it the accepted send, which takes its Retry away. Adoption skips the ids listed when this send left and every id another send holds; skipping what other sends *knew* too leaves a Retry that delivers twice.
- **A row whose POST is unanswered (`pending`) offers neither Send now nor Cancel.** Loom may list it already, but a `now` one is about to cut the turn itself, and a second interrupt cuts the turn that reads it.
- **A cancel ends the send by the row's key as well as the id** (`cancelled`), and `accept` drops a send answered with a cancelled id: otherwise the cancelled text comes back, or offers a Retry.
- **A listed entry is always drawn** (unless cancelled or dismissed here), even when a loaded turn holds its text. A text match must not hide a message loom says is waiting, with its Cancel. The hook reads the session again instead, once.
- **Only a view read after the POST was accepted shows that a message left the list** (`acceptedAt` against the view's read time, in `observe`). The view from before the POST lacks every new message. A restored one counts from when it was stored (`savedAt`).
- **`observe` runs on each read of the view and on each change of the sends' states and ids**, not only when `undelivered` changes: React Query keeps an unchanged list by reference, so a message delivered at once never changes it.
- **Turn ids restart with each conversation** (`/clear`), so `inConversation` resets every `sinceTurn` when the conversation changes.
- **A send made before the transcript's first page holds its POST** for that page, briefly (`firstPage`, `anchor`). With no `sinceTurn`, an old turn with the same text ("yes") carries the send, and its row goes. A send whose page never came, and one restored from the record, is matched by the browser's time for it (`sentAt`, less `CLOCK_MARGIN_MS`) until loom's `queued` is known.
- **A send still out is never settled**: its POST may yet be refused, and its row is what shows that.
- **A `next_step` send is not given up while its turn may be on a page not loaded** (`reachesBack`, the `earlier` argument of `settle` and `rows`): no mark, and no handed row, until the loaded turns reach back to it. Marked read, it shows a second time beside its turn once that page loads.
- **An entry loom lists as `failed` is never taken as read mid-turn**, and its stored record goes as soon as it is seen, on every host (`forgetSteered`; Dismiss removes it too), or a reload after loom drops the entry brings it back as read.
- **The stored record is written before the store changes** (`apply`, and the `settle` effect): the render that drops a row reads `localStorage` to draw the message in the transcript.
- **A turns read is asked for, on a timer, until one lands** after a message leaves the list: an idle agent's turns are not polled, and the send is only given up by a read begun late enough (`HANDED_WAIT_MS`). A read of an earlier page doesn't count.
- **A host with no transcript** (the Inbox's answer box and the dock's pin, `NeedsYouAnswer`) passes `useAgentSends` no `turns`. It ends a send on accept, draws no handed row, only adopts, and never writes `leftAt`: its view can be of another age than the chat's and would undo what the chat noted. It stores a `next_step` message for the chat to follow (`recordAfterAnswer`) unless the session is `Ready`: not only while it is `Running`, since a turn paused on a permission dialog can read it mid-turn too.
- **Compare times parsed**, never as strings: `10:00:00.5Z` sorts before `10:00:00Z`.

## The box and the transcript

- The menu, Stop and the waiting rows are built in `web/src/components/chat/`, for the other chats to reuse: `ReplyBox` sets the menu and Stop on the shared box, and each host draws `WaitingRows` itself.
- **The shared box calls `onSend(text, tags, mode)`, so a host that wraps it must not pass on a function whose third parameter means something else.** A prop typed with two parameters hides the mistake: TypeScript takes a function with an optional third parameter there, and takes that prop as the box's three-argument `onSend`. `web/src/components/assistant/AssistantInput.tsx` therefore hands its host the mode in an object, and `doSend` in `AssistantChatPane` takes `{ mode, withPicks }`, so a wrong hand-over is a type error. How the assistant's chats send is in [`assistant-chat-sends.md`](assistant-chat-sends.md).
- **The default mode is one store for every box** (`web/src/utils/sendModeStore.ts`, read by `useSendMode`). Several boxes are on screen at once, and state per box leaves one sending `now` after another chose Next step, which cuts a turn. Sign-out (`AuthContext`) resets it and clears both the stored records and the in-memory sends (`clearSends`), so the next person in the tab sees none of them.
- **The Send menu is portalled to the body** (`web/src/components/chat/SendMenu.tsx`): a scroller around the box (the dock's pin) clips an absolute one. So the `disabled` fieldset of a closing session does not reach its items, and `pick` checks the caret.
- **Escape belongs to one thing at a time:** the menu, else an open picker, else Stop. The menu and Stop also stop the event, or a `<Modal>` around the box closes with it.
- **Stop stays busy until the session has been read again** (and so do Cancel and Send now), and a held Escape stops once: until that read the page says the turn runs, and a second interrupt cuts the next turn.
- **Anything new drawn in the transcript's pane goes into `drawnRows`** (`web/src/components/agent/AgentConversation.tsx`). A row grows when its send fails, and a reader at the end is otherwise left with **Retry** below the fold.
- The "turn stopped" line (`stopAfter`) is left out where the turn already ends in loom's own "interrupted" note, so a stop never shows twice.

## The two gaps in loom

- **ADEVT-1806: loom has no `now` mode and no promote.** `deliverNow` in `api/internal/service/agent_session_sends.go` is the one place that turns "now" into an interrupt; both `send` with `now` and `messages/{msg}/now` go through it. When loom has them, change it, and with it what assumes the composition: `Send` asks loom for `when_finished`, `interruptIfHeld` and `interruptIfWaiting` guard the interrupt, `mayBe` expects a `now` message listed as `when_finished`, and the loom stub refuses `now` on a send (`sendMessage` in `test/e2e/stubs/loom/server.mjs`), so an E2E of a real `now` gets a 409 until it takes it.
- **ADEVT-1807: a `next_step` message Claude reads mid-turn is not in loom's turns.** `web/src/utils/agentSteered.ts` is the one module to drop, with its callers, and the text match in `carries` and the `HANDED_WAIT_MS` guess go once a turn says which message it holds. **Move `stopAfter` (and `lastBegunBy`, which it uses) out first:** the "turn stopped" line lives in that module and has nothing to do with the gap.

## Testing against the loom stub

`setStubState` and `deliverStubMessage` (`test/e2e/lib/loom.ts`) drive `test/e2e/stubs/loom/server.mjs`.

| Control | What the stub does |
|---|---|
| `hold: true` | Each later send joins `undelivered` instead of becoming a turn. A text starting `[e2e]` is never held. |
| `deliverStubMessage` with `turn` or `step` | Takes a held message off the list, as a turn, or as one read mid-turn with no turn. |
| `legacy: true` | A loom without send modes: no `undelivered` key, any mode taken, no `id` answered, and `hold` ignored. Its `interrupt` and cancel routes answer 404. |
| `interrupt_refuse: '<words>'` | The interrupt answers 409 with those words; `''` clears it. |
| `ask: false` | Takes the session's asks away. While one is open the interrupt answers 409 `an ask is open`, and a new stub session starts with one. |

The stub's `POST /sessions/{id}/interrupt` answers `interrupted: false` and delivers nothing unless the session's status is `Running`, so a test of Stop or of a `now` send sets `status: 'Running'` with `ask: false`. Otherwise it turns every listed message into a turn, empties the list, stamps `interrupted_at`, counts `interrupts` and leaves the session `Ready`. Its `POST /sessions/{id}/messages/{msg}/cancel` removes a held message and answers 409 for any other. It refuses `now` as loom does; the API never sends it, so a `now` shows in `sends` as `when_finished` and in `interrupts` as a count.

- Assert what loom was sent from the stub's `sends`, not from the page. A send with no mode has no `mode` key.
- **A test of how a message behaves on an older loom sets `hold` beside `legacy`.** A session that holds nothing turns a plain send into a turn anyway, so with `legacy` alone what the page shows is the same whether or not the stub does anything with it.
- **A message the stub holds is not yet one the browser has an answer for.** Loom lists it, and the API writes its server log, before the POST answers. Before reloading or clicking on its row, wait for the send's response (`page.waitForResponse`, then `finished()`) or, for a `next_step` message, for the browser's `weaver_agent_steered:` record; a reload in that window loses a `next_step` message from the record, and the spec fails only when the machine is slow.
- A message delivered without a turn stays a handed row for `HANDED_WAIT_MS` and more, so give its mark a timeout well past that.
- To assert a row is in view, fill the pane first (`openLongChat` in `test/e2e/tests/workitems/agents-dock-sends.spec.ts`) and ask for `toBeInViewport({ ratio: 1 })`: a pane with nothing to scroll passes whatever the code does.
- The Send menu is on the page, not inside the dock's locator. Name the Send button with `exact: true`, since other buttons' names start with "Send".

## What the gates won't tell you

- **The hooks and components have no unit test**, since Vitest here has no DOM: `useAgentSends`, `useSendMode`, `MessageBox`, `SendMenu`, `WaitingRows`. The pure rules are **Enforced** by `web/src/utils/agentSends.test.ts`, `web/src/utils/agentSteered.test.ts`, `web/src/utils/agentSendStore.test.ts`, `web/src/utils/sendMode.test.ts` and `web/src/utils/sendModeStore.test.ts`; what the hook does, and the order of its effects, only E2E sees (`test/e2e/tests/workitems/agents-dock-sends.spec.ts`).
- **The stub cannot refuse a mode on a send**, so no spec meets the "Send when finished" offer of a session whose mod predates send modes.
- **`isLoomCommand` and the composition of `now` copy loom's behaviour.** A change in loom leaves every test green.
- A message read mid-turn shows only in the browser that sent it.

Matching a turn by its text is a guess, and these edges are known and open:

- A turn that reaches loom's transcript later than `HANDED_WAIT_MS` shows a `next_step` message twice, once marked and once as its turn.
- A message loom never listed, matched by `sentAt`: with the browser's clock more than `CLOCK_MARGIN_MS` ahead of loom's, its own turn is missed, and a `next_step` one shows as read mid-turn beside that turn; a turn with the same words begun within the margin before it carries it, and its record is deleted.
- After `/clear`, a send that has no `queued` and no `sentAt` is carried by any turn with the same words in the new conversation.
- The stored record is restored once per mount. A message sent from the Inbox or the pin while the same session's chat is mounted is not followed there, so one read mid-turn gets no mark until the chat mounts again.
- A `next_step` message that fails while its chat stays closed past the ten minutes loom lists a failed entry shows as read mid-turn: loom has forgotten the failure (ADEVT-1807).
- In the Inbox or the pin, a POST that got no answer stays "Not sent" even when loom delivered the message at once, and **Retry** then delivers it twice.
- NOT VERIFIED on a real loom: the "turn stopped" line may be drawn one turn late when a `next_step` message is waiting. The stub stamps the next turn 1 ms after the stop, so E2E cannot see it.
- A waiting `when_finished` message that loom loses in a restart is dropped `HANDED_WAIT_MS` later, after a turns read, with no word.
