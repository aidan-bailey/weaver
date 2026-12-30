# Both chats: drafts, recall, and editing a held message

Epic ADEVT-608, batch 5: **ADEVT-621** (each chat keeps its own draft) and **ADEVT-623** (recall the
last message, edit a held one). Read against the branch at `14ca270` and loom's `main` at `09fc0274`.
A line marked **Call** is a decision of mine that the items leave open, with what it costs.

## What it is for

What you type should stay with the chat you typed it in, and what you sent should be easy to use again
or change. Today:

- The assistant has one box for all its chats. A half-typed message follows you from chat to chat, and is
  gone after a reload **and after closing the dock** (the item names only the reload).
- A message that fails to send comes back in the box of whatever chat is on screen by then.
- The agent chat keeps a draft per **agent session** (the item says per item), in memory, so a reload loses
  it. The Inbox keeps none.
- A sent message can't be brought back, and one waiting for the turn to end can only be cancelled.

## Goals

1. A draft per chat, in both chats, that survives a switch, closing the dock and a reload. A send clears
   it, and signing out clears all of them.
2. Up-arrow in an empty box brings back what you sent in that chat, with its tags.
3. A message waiting as "when finished" has an Edit. What you send then is what is delivered, once.

**Not goals:** drafts that follow you to another computer; a "Draft" mark in the chat list; editing a
message the agent already has; editing one that waits in another mode.

**Must not happen:** words lost without a trace; a held message delivered in both its versions; one person's
draft shown to the next one who signs in.

## Approaches

**Where a draft lives**

| | How | Trade-off |
|---|---|---|
| **A (chosen)** | One store in the browser, keyed by chat; the box only shows what the store holds for its chat | The five ways a text gets into a box today become writes to one place. Rewrites how `MessageBox` holds its text |
| B | Keep the box's own state, and add saving and loading around it | Smaller diff, but a sixth way in, and a failed send still lands in the wrong chat |
| C | Drafts on the server | They follow you to another computer. A table, routes and syncing, for something neither item asks |

**What Edit does with the held message**

| | How | Trade-off |
|---|---|---|
| **T (chosen): take it back** | Edit cancels the held message first; then the box holds it. Sending puts it back in the list | The old text can't go out while you change it, and there is never a second copy. Until you press Send, nothing goes: if you walk away, it stays in the box as a draft. Claude Code's own queue works this way |
| L: leave it waiting | The box gets a copy; sending replaces the held one | If you walk away, the old text still goes. But if the turn ends while you type, the text you were fixing is what the agent gets |
| H: hold it while it is edited | The list skips the message until you are done | Needs a time limit for an edit that was given up, and loom has nothing like it |

T is also the same in both chats, and needs almost nothing new: cancelling and sending both exist and are tested.

**Where recall reads from**

| | How | Trade-off |
|---|---|---|
| **Chosen** | Assistant: the transcript. Agent chat: a record of what this browser sent | Each is exact for its chat |
| The transcript in both | Loom's turns don't say who wrote them: a colleague's message, the Approve button and Weaver's own wrap-up prompt look like yours, and long or merged turns lose words and tags | |
| A browser record in both | One rule, but in the assistant Up would do nothing for a message you can see, if you sent it elsewhere | |

## Drafts (ADEVT-621)

### What a person sees

- Each chat's box holds its own text, tags and, in the agent chat, files. Go to another chat and back, close the
  dock, reload: the text and tags are still there.
- An item's draft tab and the chat its first message creates are one chat. If that first message fails, its
  text is back in that chat's box, whatever is on screen meanwhile, and so is the reason.
- A prefill (the buttons on a workflow's actions page) replaces the draft of General, where it is aimed. The
  chat you came from keeps its draft.
- The Inbox, the dock and the Agents page show one draft for one agent session, live: type in one and
  the others have it.

### Rules

- **The key.** `general`; for an item's assistant chat its item and agent (`chatKey`), which a draft tab has
  before its chat exists; for an agent chat Weaver's session id. A chat that is not listed yet has no key, and
  its box is disabled, as now.
- **The store** is a module outside React, as `agentSendStore.ts` is. It holds the text, the picked tags and, for a
  message taken back, a note of that (below). The box reads it with `useSyncExternalStore` and every change goes
  through it. It replaces the box's `draft`, `restore`, `prefill`, `attach.sent` and `clearOnSend` props, the
  dock's draft map and prefill state, and the staged files' `unsent` words.
- **Send clears the draft at once**, in storage too; one whose files upload first is cleared when they are up, and only if
  its text is still the one sent. **Call**; costs: a reload in the moment between Send and the server's answer loses the
  words if that send then fails.
- **A failed send** puts its text and tags back under the key it was sent from, before anything typed since, whether
  or not a box is there. Its error is kept with the same key. After a sign-out it puts nothing back.
- **A prefill never lands on a message that was taken back** (below): there it goes in front of it, since the box holds the only
  copy. **Call**; costs: both texts are in the box, and you delete the one you don't want.
- **Storage.** `localStorage`, one entry per chat, its name holding the user's id. **Call:** not
  `sessionStorage`, which a phone drops when it closes the app; costs: a draft stays on the machine until it is sent,
  signed out of, or 30 days old. If storage refuses (full, private mode), the draft lives in memory.
- **Sign-out** clears every draft and every record of sent messages (below), in memory and storage, and the other tabs drop
  theirs from memory when they see the token go.
- **An expired session** does not go through sign-out (`api/client.ts:48`). Drafts and records both have the user's id in
  their names, so nobody else is ever shown them. If you are the next to sign in, they are there; if someone else
  is, their sign-in deletes yours.
- **Two tabs.** A change in one tab shows in the other (the browser's `storage` event). **Call**; costs: typing in the same
  chat in two tabs at once, the last key wins, and an upload in one tab does not lock the box in the other.
- **Files.** A file not uploaded yet can't be stored, so a reload loses it; one already on the item (after Edit or a
  half-failed upload) is kept. **Call**; costs: attach it again.
- **The temp chat** keeps its draft in memory only: closing it deletes the chat. Recall and Edit work there.
- **New chat** and closing a chat leave its draft. **Call**; costs: an old draft may be there when you open a chat on
  that item again.
- **A new agent session** on an item starts with an empty box. **Call**, as today; costs: a draft for a session that
  ended can't be reached.

## Recall (ADEVT-623)

- **Up** in an empty box puts the last message you sent in that chat in the box, with its tags and, in the agent
  chat, its files. Up again goes one further back, and stops at the oldest. **Down** goes forward, and from the newest
  to the empty box.
- Empty means no text and no files. With text in the box Up and Down move the caret, as now.
- Stepping goes on only while the recalled text is untouched and the caret is where recall left it, at the end. Type,
  click or move the caret, and the arrows are the text's again.
- Sending a recalled message sends a new one. It is a copy: a message still waiting stays in the list.
- **Assistant:** the source is what the chat shows: its transcript, then what waits, then what is on its way. Left
  out: turns Weaver's workflow actions started, and messages that were only picks on a screen (those can't go
  back in a box; a message with both comes back without them). It reaches as far back as the loaded messages.
- **Agent chat:** a new record per user and session in `localStorage`: the words, tags and files of each message sent
  from this browser, written at Send; loom's id is filled in when it is known (the answer, or `adopt`). It keeps the newest 50
  and 100 KB, for 30 days. Up skips a message that says the same as the one it is on. **Call**; costs: Up knows
  nothing you sent before this ships, from another browser, or in loom itself.

## Edit a held message (ADEVT-623)

```
  When finished   then run the tests            [Edit] [Cancel]
  When finished   and open a pull request       [Edit] [Cancel]
  ------------------------------------------------------------
  after Edit on the first:

  When finished   and open a pull request       [Edit] [Cancel]
  You took this message back. Enter puts it in the list again.
  [ then run the tests|                       ]  [Stop] [Send v]
```

1. **Edit shows** on a message that waits as "when finished" and that nobody has handed over: the same rows that offer
   Cancel, in that mode. In the agent chat only on messages this browser sent, which the record knows, also
   after a reload. **Call**: loom doesn't say who sent a message, and taking a colleague's words into your box is not an
   edit; costs: on another computer your own message has only Cancel. In the assistant not on a message with
   screen picks.
2. **It needs an empty box**, as batch 4's Edit does: with something in it, or a send of it still out, the button is off and
   says why.
3. **Pressing it notes the message in the draft, then cancels it.** The note holds its words, tags, files and place, so
   neither a reload nor a lost answer loses them. The box shows the words only once the note is settled:
   - **cancelled:** the box holds the words, tags and files, before anything typed meanwhile, and has the focus;
   - **refused:** nothing goes in the box, the note goes, and the chat says why. "Not waiting any more" is one answer for
     a message that was handed over, cancelled elsewhere or unknown, so the text says just that. Refused for another
     reason (a session that is closing or paused, an older loom), it still waits;
   - **no answer, or a reload in between:** the chat is read again, and that decides. Still in the list: the box stays
     empty and the message waits as before. In the transcript: the chat says it was delivered. In neither: the box gets
     the words. Loom's turns can't always show that a message went, so in the agent chat the words then come with a
     warning to look in the chat before sending. **Call**; costs: in that rare case the person decides.
4. **While the box holds it**, a line above the field says so. Enter and Send use "when finished" whatever your
   default is; Ctrl+Enter and the menu still offer the others. Empty the box and it is an ordinary box again. The note
   is part of the draft, so it survives a switch and a reload.
5. **Its place in the list.**
   - **Assistant:** it goes back where it stood, before everything that was sent after it. A waiting message says its
     `place`, and a "when finished" send may carry one.
   - **Agent chat:** it goes to the end, and the line says so when others wait. **Loom has no way to put a message
     anywhere but last.** With one message waiting, the usual case, there is no difference. This is the one point where
     the item's "replaces the held one in place" is not met; a loom item would close it (see Proposals).
6. If the turn ended meanwhile, sending sends it at once, and the line says "It goes when you send it."

**Files.** Removing a chip deletes the file from the item, as batch 4 has it, except where a sent message may name it: a chip
that came from recall never does, nor does one whose file a message in the record names. A confirmed Edit takes its
message out of the record, since it was not sent; an unanswered one and a plain Cancel leave it there.

## API

Additions only.

- A waiting message in the conversation view and the `waiting` event gains `place`: a whole number, which can be 0 or below.
- `POST …/conversation[s/{id}]/messages` takes `place`, with mode `when_finished` only (400 with any other).
  The message is stored there, and what stands at that place or after it moves one on, in the same statement: a message sent
  meanwhile may have been given the same number. The answer says how the message really stands (today's code
  assumes the end of the list). With no turn running the place means nothing, and the message goes as now. A Retry does not
  use it.
- Nothing for the agent chat.

## Small faults this batch closes

Parked by earlier batches for this one:

1. A page loaded while a send is out stays busy if that send then fails: the API tells the tabs nothing (`unsend`).
2. A send to a process that ended just then can leave its key valid until the next send (`sendLocked`; `6b4cd03`
   fixed the same elsewhere).
3. Leaving a page while it reads a chat logs "assistant runner unreachable".
4. Stop, Cancel and Send now in the agent chat can stay off while an unrelated slow query runs (`useAgentSends`).
5. A dismissed message can be taken up again by a failed send with the same words (`adopt`).

`MessageBox.tsx` (690 lines) first gives its two pickers to a hook, with no change in behaviour, since the rest
of the file changes here.

## Failure cases

| Case | What happens |
|---|---|
| The turn ends as you press Edit | Either the cancel came first and the box has it, or the agent has it and the chat says so. Never both |
| The changed message gets no answer | As any send without one today: the box may have the text again while the list shows the message. The old version is gone either way |
| The edited message is refused or fails | As any failed send: the assistant's box has the text again, still marked as taken back; the agent chat's row offers Retry or Edit |
| A tag's item was deleted since | The send is refused, naming the tag, as now |
| An attached file was deleted since | `agent_attachment_unavailable`, as now |
| Edit pressed in two tabs at once | The second is told the message is not waiting any more |
| Someone else cancels it first (agent chat) | The same |
| Reload right after Edit | The draft and its note are there |

## Tests

- **API:** `place` through the handler (kept, 0 and below, the last message's place after another was sent, refused with
  another mode, ignored when idle); faults 1 to 3; and `TestAssistant_NoMessageIsReadTwice` learns the step "take back and
  send changed", with two new checks: the old text is never read after its cancel was confirmed, and the changed one stands
  where the old one stood.
- **Vitest:** the store (keys, users, age, a full storage, put-back, another tab, sign-out during a send), how a note is settled
  in each case, stepping, both sources of recall, the record's limits, which rows offer Edit, the file rule.
- **E2E:** a draft across a switch, a closed dock and a reload, with a tag; a first message that fails while
  another chat is on screen; sign-out, and another person signing in; the prefill beside a draft; one draft in the
  Inbox and the dock; recall in both chats, two steps and back; an edit of a held message in both chats, read from
  what the stub was given, once; a refused Edit; one whose answer is lost, with the message still there and gone; a
  steered message with no Edit. The switch test runs against today's code first, which is the confirmation
  ADEVT-621 asks for.

## Not verified

- That a phone keeps `localStorage` when it closes the installed app is general browser behaviour, not tried here.
- What a real loom does between a cancel and the turn's end is read from its source: both run on one loop, so one is
  first. No run here meets a real loom.

## Docs

`docs/claude/agent-chat-sends.md` (the record, Edit, the file rule), `docs/claude/assistant-chat-sends.md` (the store in place
of the put-back), `web/CLAUDE.md` where a rule names what this replaces, `docs/ARCHITECTURE.md` (`place`), `RELEASE_NOTES.md`.

## Proposals, not built here

- **A loom item:** put a sent message at a given place in the held list, or replace a held one. It would close the gap in
  "Its place in the list".
- **The API keeps a retried message more simply** (from batch 3): looked at again for this batch. It would make Edit neither
  easier nor harder, so it stays a proposal.

## Left to the builder

The wording and its keys; how the note and `place` travel in the draft; how the staged files and the draft share their
uploaded files; whether the store and the record share a module; how a box asked for the focus before it exists gets it.
