# A message sent from the agent chat

**Symptom:** a message sent to a loom agent shows twice (a waiting row beside its turn), vanishes before its turn shows, is delivered twice by a Retry, or is marked "read while the agent was working" when it is a turn. Or a Stop or **Send now** cuts a turn that already has the message, or a session's row ends the first time someone presses Stop against an older loom. Or a message shows Weaver's blocks as words, or loses its tags or files, or a slash command's row stays, or goes early.

**Cause:** no one place knows where a message is. Loom answers a send with an id, lists the message in the session object's `undelivered` until its turn starts, and writes turns that carry no message id. A `next_step` message that Claude reads mid-turn never becomes a turn at all. Weaver keeps no record of a sent message of its own, so its tags and files travel in its text and are read back from it. An older loom lacks the list and the routes, and answers 404 for them, which `relayError` reads as "the session is gone".

**Rule:** loom's `undelivered` is the truth for every message it lists, and the browser's record only covers the gaps around it. Put a change to what a row shows in the pure rules of `web/src/utils/agentSends.ts` with a Vitest case, not in a component. Match and draw a text from loom through `readAgentMessage`, never as one string. `interrupt`, the `messages` routes and `commands` never use `relayError`.

## The message's states

| State | Where it is known | What draws it |
|---|---|---|
| Sending: the POST is out | the browser's memory (`LocalSend` in `web/src/utils/agentSends.ts`) | `WaitingRows`, "Sending…" |
| Not sent: the POST failed | the browser's memory | `WaitingRows`, the error with **Retry** (or **Edit**, below) and **Dismiss** |
| Waiting: loom lists it | the session object's `undelivered` | `WaitingRows`: its mode, **Send now** while a turn runs, **Cancel** while loom holds it, or loom's `failed` reason |
| Handed over: it left the list and its turn is not read yet | the browser's memory | `WaitingRows`, the message alone |
| A command that waits for its turn (below) | the browser's memory | `WaitingRows`, "Runs when the agent is free" |
| Read mid-turn (`next_step`, or lost to loom's cut, below): no turn will show it | the browser's `localStorage` (`web/src/utils/agentSteered.ts`) | `TurnList`, inside the transcript |

`rows` builds every row but the read mid-turn one; `settle` ends a send or hands it to Read mid-turn. A failed POST leaves the message in its row, not in the box. A reload forgets the sending, not-sent and command rows; a waiting row comes back from loom, and a `next_step` message in the stored record is followed again.

The browser records only what it sent. Loom's list also holds messages from other devices and the `loom` CLI; those are waiting rows while loom lists them and are not followed afterwards.

## The text loom gets

The browser sends `{text, mode?, tags?, attachments?}` and never the blocks. `composeAgentMessage` (`api/internal/service/agent_message.go`) writes what loom gets, with an empty line between the pieces:

1. the person's words, as typed (none for a message of files only);
2. the file block: an opening line that names the item and `download_attachment`, a line `- <name> (<content type>, <size> bytes) attachment_id <id>` for each file, taken from the attachment's row and not from the request, then `[End attachments]`;
3. the tag block of `AssistantTagService.Render`, the assistant's, with a `Tags:` line of JSON right after its opening line.

**The words come first** because loom trims a turn's text and cuts it at 16,384 bytes, keeping the start, and the transcript folds a long message from the top. A block in front would hide or cut what the person wrote. The `Tags:` line is first in its block for the same reason.

`readAgentMessage` (`web/src/utils/agentMessage.ts`) reads any text from loom into parts of `{said, files, tags, details, cut}`. Claude merges the messages queued during one turn, so a text can hold several parts, with a block in the middle. A block counts only when it is well formed; anything else stays words. A person can type one, so the reader keeps a tag's path only in the shape its kind has (`TAG_PATHS`), and a file opens only through the item's own download route.

The session's prompt (`api/internal/service/agent_prompt.tmpl`) tells the agent what the blocks are; `TestRenderAgentPrompt_MessageBlocks` checks that it names them as they begin.

### Changing the format

Go writes the fixtures in `api/internal/service/testdata/agent_message/` and Vitest reads the same files (`web/src/utils/agentMessage.test.ts`). Change both sides in one commit:

1. Add or change a case in `TestComposeAgentMessage_Fixtures` (`api/internal/service/agent_message_test.go`), with the parts the reader should make of it.
2. Run `cd api && mise exec -- go test ./internal/service/ -run TestComposeAgentMessage -update`, and read what changed in the fixtures.
3. Change the reader until `cd web && mise exec -- npx vitest run src/utils/agentMessage.test.ts` passes.

The reader also copies what no fixture ties to the API: `mayNameFile` repeats how a file's name is written into its line, and `TAG_PATHS` the paths of `itemPath` and its neighbours (`api/internal/service/assistant_tags.go`). A tag whose path gets a new shape becomes plain text with no error.

## The send path

- `ReplyBox` hands each send to `useAgentSends` and tells the box it is sent at once; files upload before that (below). The hook draws the row, then POSTs. The record lives in `web/src/utils/agentSendStore.ts`, outside React, so the POST finishes and the row stays when the chat unmounts. Don't move the POST into a `useMutation` callback of the component ([`mutation-results-in-callers.md`](mutation-results-in-callers.md)).
- The POST names the namespace that held at the send (`namespace`, else the active one then): it can go out later, after the first page, by when the person may have switched.
- `AgentSessionService.Send` (`api/internal/service/agent_session_sends.go`) passes `when_finished` and `next_step` to loom and leaves the mode out when the request has none.
- **`now` is composed by Weaver**, since loom refuses it: send the message held (`when_finished`), read the session, and interrupt only if loom lists the new id with `held: true`. A message loom does not hold is already going to Claude, and an interrupt cuts the turn that reads it. Once loom took the message the answer is 200, and a refused interrupt is its `refused` field, not an error: an error would offer a Retry that delivers the message twice.
- **Send now** on a row is the same interrupt behind a guard (`interruptIfWaiting`): the message is listed, not failed, and `held` or `next_step`. Anything else is `agent_message_not_waiting` and cuts nothing.
- **The interrupt has its own HTTP client** (`InterruptTimeout` in `api/internal/loom/client.go`), which outlasts the 503 loom answers for a long interrupt. On the default client the call reports loom unreachable while loom is still stopping the turn.
- A message id goes into loom's URL path, so the handler checks it against `agentMessagePattern` before loom is called.

## Slash commands

- **A command takes no mode, tags or files.** Loom reads the rest of the text as its argument and refuses a mode. The rule for what is a command is loom's (`parseCommand` in loom's core/mod_command.go), held twice as `isLoomCommand`: `api/internal/service/agent_session_sends.go` and `web/src/utils/loomCommands.ts`. Change them together, with both tests' cases. The API sends loom no mode whatever was asked, never interrupts for a `now`, answers `command: true` and refuses tags or files (`agent_command_takes_no_extras`). The box sends no mode, turns off the paperclip and the `@` picker, holds Send back while its text has tags or it has files (`commandHeld`), and its Send menu offers only "Runs when the agent is free".
- **The list is loom's** (`GET …/agent-session/commands`), read when the box's text starts with `/` and kept 30 seconds (`useAgentCommands`). With no list there is no picker, and a command typed by hand still follows the rules above. A loom without the route (404) and one that can't list now (409, with its words) are both `agent_commands_unavailable`, and neither touches the session row. **Enforced** by `TestAgentSessionHandler_Commands_LoomRefusalLeavesTheSessionLive`.
- **Enter takes a listed command only when its name starts with what was typed.** `commandEntries` lists each runnable command once: the typed whole name first, then the names that start with what was typed, then, marked `loose`, those that match elsewhere in the name or in the description. When every row is loose none is highlighted (`firstRow`), so Enter sends the text and an arrow key picks. A whole name that loom lists as not runnable gets no rows, so Enter sends it and loom's refusal shows.
- The command list floats over the page in both chats. The `@` list floats in the agent's box and stays inside the panel in the assistant's.

### A command that waits

Loom never lists a command in `undelivered`, and one sent during a turn runs after it. So its send becomes `queued_command` and keeps a row with no buttons.

- **Made** only when a turn was under way (`Running` or `Prompting`) both in the view at the send and in the one at the POST's answer (`commandWaits`): a turn begun since may be the command's own.
- **Ended** by its turn (`mayBeRun`: a command turn whose text is the command, one turn for each send, in the order sent), or by a view read after the acceptance that shows any other status (`endCommands`).
- It is kept in memory only: a reload drops the row and the command still runs. The Inbox and the pin draw none, and it is never "read mid-turn".
- A command whose POST got no answer is matched to a turn by its whole text, not by words inside one, also to a turn loom does not mark as a command: a Retry would run it twice.
- The row goes early, or is never made, in some orders, and none says the command ran. Two different commands wait and a view reads `Ready` between them: the second's row goes. A command sent to an idle agent is sent again before its turn is loaded: that turn ends the second's row. The view still says `Ready` though a turn has just begun, as after a message sent right before: no row.

## Files

- **Where they wait.** `web/src/utils/stagedFilesStore.ts` keeps them for each agent session, outside React, until the message goes, a reload or sign-out (`clearStaged`). The words and picks are the box's draft (`BoxDraft`), which the dock keeps for each session and the Inbox doesn't. Text and picks change only together (`write` in `MessageBox`), or an `@label` would go out without its details.
- **They upload on Send,** one at a time, to the item's attachments (`uploadStaged`), in the namespace of the click, and the message goes when the last is in. The session's boxes are locked meanwhile, with the words. A failed upload sends nothing, and the next Send uploads only what is left. There is no cancel. The web sets no time limit, but the API stops reading a request after its `ReadTimeout` (`api/cmd/server/main.go`).
- **The upload outlives its box.** It calls the newest `onSend` at its end (`latestSend`), and a box mounted meanwhile drops the words that went (`sent`). When an upload fails after its box has gone, the words come back with the chips. The dock's draft holds them; for a host that keeps no draft (the Inbox) the files' store does (`unsent`), until an empty box of the session takes them (`takeUnsent`), the next message goes, or sign-out. They never replace words typed since.
- **Limits:** `MAX_FILES` in the web, `agentMessageMaxFiles` in the API, and the instance's `max_upload_size`; the box also refuses empty files and folders. A paste or drop beside a command adds nothing and says why.
- **A paste is text or files, never both** (`pastesFiles`, `web/src/utils/stagedFiles.ts`). Text whose only files are the clipboard's own `image.png`, as cells copied from a spreadsheet are, is pasted alone. Any other paste with files stages them and pastes no text.
- **Only one thing in the box deletes an attachment:** removing the chip of a file that is already uploaded, as after a failed try, also one **Edit** brought back. Files stay on the item when the message fails, is cancelled or dismissed. A tab closed between upload and send, or an upload's answer lost after the server stored the file (the next try stores a second copy), leaves an attachment no message names.
- **A session that pauses during an upload** refuses the POST, and the row offers to send it again. **Sign-out** during one can't call it back, so that file may still land on the item; nothing more uploads and nothing is sent.
- **Who sees them.** A sent file is an attachment of the item, and the person who reported the item sees every attachment of it in the customer portal (`verifyTicketOwnership`, `api/internal/handler/portal.go`), whatever its visibility. `ReplyBox` warns while files are staged on an item whose visibility is not `internal`. An item set back to `internal` that a customer reported gets no warning.

## An older loom

**`interrupt`, the `messages` routes and `commands` never use `relayError`.** A 404 from loom on `interrupt` or a `messages` route may be a loom that lacks the route while the session is live, so it becomes `agent_send_modes_unavailable` and the row stays; a session that is really gone is ended by the session read the page polls. The same holds for the interrupt half of a `now` send. `send` keeps `relayError`, since every loom has that route. **Enforced** by `TestAgentSessionHandler_Interrupt_Loom404LeavesTheSessionLive`, `TestAgentSessionHandler_CancelMessage_Loom404LeavesTheSessionLive` and `TestAgentSessionHandler_MessageNow_Loom404LeavesTheSessionLive`; a new route that loom may lack needs its own.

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
- **A send that would be marked read mid-turn (`mayGoUnshown`) is not given up while its turn may be on a page not loaded** (`reachesBack`, the `earlier` argument of `settle` and `rows`): no mark, and no handed row, until the loaded turns reach back to it. Marked read, it shows a second time beside its turn once that page loads.
- **An entry loom lists as `failed` is never taken as read mid-turn**, and its stored record goes as soon as it is seen, on every host (`forgetSteered`; Dismiss removes it too), or a reload after loom drops the entry brings it back as read.
- **The stored record is written before the store changes** (`apply`, and the `settle` effect): the render that drops a row reads `localStorage` to draw the message in the transcript.
- **A turns read is asked for, on a timer, until one lands** after a message leaves the list: an idle agent's turns are not polled, and the send is only given up by a read begun late enough (`HANDED_WAIT_MS`). A read of an earlier page doesn't count.
- **A host with no transcript** (the Inbox's answer box and the dock's pin, `NeedsYouAnswer`) passes `useAgentSends` no `turns`. It ends a send on accept, draws no handed row, only adopts, and never writes `leftAt`: its view can be of another age than the chat's and would undo what the chat noted. It stores a `next_step` message for the chat to follow (`recordAfterAnswer`) unless the session is `Ready`: not only while it is `Running`, since a turn paused on a permission dialog can read it mid-turn too.
- **Compare times parsed**, never as strings: `10:00:00.5Z` sorts before `10:00:00Z`.

### Matching by words and files

- **An entry** (`mayBe`) is a send's message when it starts with the typed words, only Weaver's blocks follow, its files are the send's by id, it has tags if the send has and none if not, and its mode fits.
- **A turn** (`carries`) carries a message without files when a part's words hold its words. One with files goes by their ids: a part's file block names them all, or, cut short, names none but the send's.
- **A cut turn** matches by words when it ends inside them, or, for a message with files, ends behind them before the file block names a file whole (`cutInWords`, `cutInFiles`, `mayStartFiles`). A files-only message cut before its block matches nothing.
- **A message no turn shows, with a cut turn begun after it, is drawn as read mid-turn whatever its mode:** loom's cut may have taken it (`settle`, `mayGoUnshown`). Claude can merge it behind a message whose tags' details fill all that loom keeps, and a message that goes without a word is sent again. One lost some other way shows as read then too.
- **Files are strict** because two messages "Look" with different files must not carry each other. A message wrongly taken as carried is lost without a word.

### Retry and Edit

- **Retry sends the record's words, tags and files again.** The uploaded ids go as they are, so nothing uploads twice, and the API renders the tags' details afresh.
- **A refusal the same message meets every time offers Edit in place of Retry** (`NEEDS_EDIT`): `agent_message_too_long`, `assistant_tag_unavailable`, `assistant_tag_invalid`, `assistant_tags_too_many`, `agent_attachment_unavailable` and `agent_command_takes_no_extras`. Add a new refusal of this kind to the set, or its row offers a Retry that can never pass.
- **Edit moves the words, the picks and the uploaded files back into the box,** and is off while the box holds something (`draftOfSend`). A session with no box (paused) offers none.
- A row from the browser's record has tag links and its files but no details to unfold: the browser never holds the composed block.

## The box and the transcript

- The menu, Stop, the pickers, the files and the waiting rows are built in `web/src/components/chat/`, for the other chats to reuse: `ReplyBox` turns them on in the shared box, and each host draws `WaitingRows` itself.
- **The shared box calls `onSend(text, tags, mode)`, so a host that wraps it must not pass on a function whose third parameter means something else.** A prop typed with two parameters hides the mistake: TypeScript takes a function with an optional third parameter there, and takes that prop as the box's three-argument `onSend`. `web/src/components/assistant/AssistantInput.tsx` therefore hands its host the mode in an object, and `doSend` in `AssistantChatPane` takes `{ mode, withPicks }`, so a wrong hand-over is a type error. How the assistant's chats send is in [`assistant-chat-sends.md`](assistant-chat-sends.md).
- **The default mode is one store for every box** (`web/src/utils/sendModeStore.ts`, read by `useSendMode`). Several boxes are on screen at once, and state per box leaves one sending `now` after another chose Next step, which cuts a turn. Sign-out (`AuthContext`) resets it and clears both the stored records and the in-memory sends (`clearSends`), so the next person in the tab sees none of them.
- **The Send menu is portalled to the body** (`web/src/components/chat/SendMenu.tsx`): a scroller around the box (the dock's pin) clips an absolute one. So the `disabled` fieldset of a closing session does not reach its items, and `pick` checks the caret. The floating pickers are outside it too, and check the field (`shutUnderPicker`).
- **Escape belongs to one thing at a time:** the menu, else an open picker, else Stop. The menu and Stop also stop the event, or a `<Modal>` around the box closes with it.
- **Stop stays busy until the session has been read again** (and so do Cancel and Send now), and a held Escape stops once: until that read the page says the turn runs, and a second interrupt cuts the next turn.
- **Anything new drawn in the transcript's pane goes into `drawnRows`** (`web/src/components/agent/AgentConversation.tsx`). A row grows when its send fails, and a reader at the end is otherwise left with **Retry** below the fold.
- The "turn stopped" line (`stopAfter`) is left out where the turn already ends in loom's own "interrupted" note, so a stop never shows twice.
- **A sent message is drawn by `SentMessage`** in turns, waiting rows, read mid-turn blocks and archives. Text from loom goes through the reader: the person's own turns that are no command, and a waiting row from loom's list. A read mid-turn block and a row from the browser's record are built from the record.
- **A file's name, type and size are only what the text claims,** so the server's answer decides whether it is small enough for a thumbnail (`THUMBNAIL_MAX_BYTES`, and `markThumbnails` for how many a turn gets) and whether it is previewed (`servedAs`). A thumbnail sits in a tile of fixed size, or a late image would move a transcript kept at its end.

## The two gaps in loom

- **ADEVT-1806: loom has no `now` mode and no promote.** `deliverNow` in `api/internal/service/agent_session_sends.go` is the one place that turns "now" into an interrupt; both `send` with `now` and `messages/{msg}/now` go through it. When loom has them, change it, and with it what assumes the composition: `Send` asks loom for `when_finished`, `interruptIfHeld` and `interruptIfWaiting` guard the interrupt, `mayBe` expects a `now` message listed as `when_finished`, and the loom stub refuses `now` on a send (`sendMessage` in `test/e2e/stubs/loom/server.mjs`), so an E2E of a real `now` gets a 409 until it takes it.
- **ADEVT-1807: a `next_step` message Claude reads mid-turn is not in loom's turns.** `web/src/utils/agentSteered.ts` is the one module to drop, with its callers, and the text match in `carries` and the `HANDED_WAIT_MS` guess go once a turn says which message it holds. **Move `stopAfter` (and `lastBegunBy`, which it uses) out first:** the "turn stopped" line lives in that module and has nothing to do with the gap.

## Testing against the loom stub

`setStubState` and `deliverStubMessage` (`test/e2e/lib/loom.ts`) drive `test/e2e/stubs/loom/server.mjs`.

| Control | What the stub does |
|---|---|
| `hold: true` | Each later send joins `undelivered` instead of becoming a turn. A text starting `[e2e]` is never held. A command is never listed: it waits (below). |
| `deliverStubMessage` with `turn` or `step` | Takes a held message off the list, as a turn, or as one read mid-turn with no turn. |
| `legacy: true` | A loom without send modes: no `undelivered` key, any mode and any `/name` text taken, no `id` answered, and `hold` ignored. Its `interrupt`, cancel and `commands` routes answer 404. |
| `interrupt_refuse: '<words>'` | The interrupt answers 409 with those words; `''` clears it. |
| `ask: false` | Takes the session's asks away. While one is open the interrupt answers 409 `an ask is open` and a command waits, and a new stub session starts with one. |
| `setStubCommands` | Sets the session's `commands`, or a `refuse` that the list and a command's send answer 409 with. `{}` brings the default list back. |
| `run_commands: true` | Makes a turn of each waiting command and leaves the session's status. |

The stub's `POST /sessions/{id}/interrupt` answers `interrupted: false` and delivers nothing unless the session's status is `Running`, so a test of Stop or of a `now` send sets `status: 'Running'` with `ask: false`. Otherwise it turns every listed message into a turn, empties the list, stamps `interrupted_at`, counts `interrupts` and leaves the session `Ready`. A command waits while `hold` is set, an ask is open or the status is `Running` or `Prompting`. It runs as soon as none of those holds, as after the ask's answer, a `setStubState` or a send that leaves the session `Ready`, and on an interrupt. A new session is `Prompting`, so one that should run at once needs `{ ask: false, status: 'Ready', group: 'your_turn' }`. Its `POST /sessions/{id}/messages/{msg}/cancel` removes a held message and answers 409 for any other. It refuses `now` as loom does; the API never sends it, so a `now` shows in `sends` as `when_finished` and in `interrupts` as a count.

- Assert what loom was sent from the stub's `sends`, not from the page. A send with no mode has no `mode` key.
- **A test of how a message behaves on an older loom sets `hold` beside `legacy`.** A session that holds nothing turns a plain send into a turn anyway, so with `legacy` alone what the page shows is the same whether or not the stub does anything with it.
- **A message the stub holds is not yet one the browser has an answer for.** Loom lists it, and the API writes its server log, before the POST answers. Before reloading or clicking on its row, wait for the send's response (`page.waitForResponse`, then `finished()`) or, for a `next_step` message, for the browser's `weaver_agent_steered:` record; a reload in that window loses a `next_step` message from the record, and the spec fails only when the machine is slow.
- A message delivered without a turn stays a handed row for `HANDED_WAIT_MS` and more, so give its mark a timeout well past that.
- To assert a row is in view, fill the pane first (`openLongChat` in `test/e2e/tests/workitems/agents-dock-sends.spec.ts`) and ask for `toBeInViewport({ ratio: 1 })`: a pane with nothing to scroll passes whatever the code does.
- The Send menu, the tag list and the command list are on the page, not inside the dock's locator. Name the Send button with `exact: true`, since other buttons' names start with "Send".
- The dock chat's helpers are in `test/e2e/lib/agentChat.ts`, and `pasteFiles` and `dropFiles` in `test/e2e/lib/files.ts`. A made drop event never navigates, so what they return (the app took the event) is the check that the browser would not open the file.

## What the gates won't tell you

- **The hooks and components have no unit test**, since Vitest here has no DOM: the sends, the pickers, the files and how a sent message is drawn. The pure rules are **Enforced** by the tests beside them: `web/src/utils/agentSends.test.ts`, `web/src/utils/agentSteered.test.ts`, `web/src/utils/agentSendStore.test.ts`, `web/src/utils/sendMode.test.ts`, `web/src/utils/sendModeStore.test.ts`, `web/src/utils/agentMessage.test.ts`, `web/src/utils/loomCommands.test.ts`, `web/src/utils/messageBox.test.ts`, `web/src/utils/boxDraft.test.ts`, `web/src/utils/stagedFiles.test.ts` and `web/src/utils/stagedFilesStore.test.ts`. What the hooks do, the order of their effects, keys and focus, only E2E sees (the `agents-dock-*` specs in `test/e2e/tests/workitems/`).
- **The stub cannot refuse a mode on a send**, so no spec meets the "Send when finished" offer of a session whose mod predates send modes.
- **`isLoomCommand`, the composition of `now` and the stub's command rules (`commandRule`) copy loom's behaviour.** A change in loom leaves every test green.
- Enter completes a typed name that a listed one starts (`/status` becomes `/statusline`), and while the list still loads Enter sends and Escape is Stop's.
- A message read mid-turn shows only in the browser that sent it.

Matching a turn by its text is a guess, and these edges are known and open:

- The text can't always tell messages apart. A turn cut right behind "Look" also carries a waiting "Look at this too", and one cut in the words both blocks open with, or inside a file line that fits two sends, carries either. A message without files is carried by any part that holds its words.
- A turn that reaches loom's transcript later than `HANDED_WAIT_MS` shows a `next_step` message twice, once marked and once as its turn.
- A message loom never listed, matched by `sentAt`: with the browser's clock more than `CLOCK_MARGIN_MS` ahead of loom's, its own turn is missed, and a `next_step` one shows as read mid-turn beside that turn; a turn with the same words begun within the margin before it carries it, and its record is deleted.
- After `/clear`, a send that has no `queued` and no `sentAt` is carried by any turn with the same words in the new conversation.
- The stored record is restored once per mount. A message sent from the Inbox or the pin while the same session's chat is mounted is not followed there, so one read mid-turn gets no mark until the chat mounts again.
- A `next_step` message that fails while its chat stays closed past the ten minutes loom lists a failed entry shows as read mid-turn: loom has forgotten the failure (ADEVT-1807).
- In the Inbox or the pin, a POST that got no answer stays "Not sent" even when loom delivered the message at once, and **Retry** then delivers it twice.
- NOT VERIFIED on a real loom: the "turn stopped" line may be drawn one turn late when a `next_step` message is waiting. The stub stamps the next turn 1 ms after the stop, so E2E cannot see it.
- A waiting `when_finished` message that loom loses in a restart is dropped `HANDED_WAIT_MS` later, after a turns read, with no word.

## Not verified

No test meets a real loom or a real Claude session, or a real browser's paste and drop. Each of these rests on reading loom's source or the code, and one try by hand settles it:

- **A session reads a downloaded image.** Paste a screenshot with words in it to a live session and ask what it says.
- **Every command leaves a `command` turn,** which ends the waiting row and takes an unanswered command's Retry away. While a turn runs, send `/compact`, then a plugin's command: each row should give way to its turn. A row that goes only once the agent is idle left none.
- **An older loom answers the commands route with 404.** Against a loom of tag v0.14.0 or older, type `/` in a session's box: no list shows, the message still sends and the session stays.
- **Paste and drop.** E2E makes the events itself. Paste a screenshot (one chip), paste spreadsheet cells (their text, no chip), paste a copied file (a chip, no text) and drop a folder, in Chrome, Firefox and Safari.
