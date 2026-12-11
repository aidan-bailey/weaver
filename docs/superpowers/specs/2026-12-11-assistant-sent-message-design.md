---
status: approved
item: ADEVT-611
---

# Assistant: a sent message stays on screen and the box clears at once

## Intent

The assistant panel and the temp chat should feel immediate: a sent message shows and the box
empties the moment Send is pressed, and the message is never lost or shown twice while the server
works. It is part of ADEVT-608 (both dock chats feel immediate) and comes before ADEVT-614, which
opens the box while a reply runs.

## Goals

- With the send slow, the message is on screen and the box is empty before the request returns.
- A transcript reload during the send (a new runner epoch resetting the stream, a reconnect, a
  switch away and back) keeps the message, shown once.
- A failed send removes the drawn message and puts the text and its `@` tags back in the box, with
  the error under the box.
- The first message of an item's chat, and of a temp chat, never shows a spinner in place of the
  transcript.
- Sending while scrolled up brings the message into view.

## Non-goals

- The agent chat: it shares the box, but draws a sent message only once ADEVT-610 lands, so it
  keeps today's behaviour (text stays until the send succeeds).
- Sending while a reply runs, Stop, waiting messages (ADEVT-613, ADEVT-614).
- Per-chat drafts (ADEVT-621).
- Any server change: `AssistantService.Send` keeps storing the message last.

## Anti-goals

- A message shown twice, or a reply drawn above the message that started it.
- A failed send that leaves the message on screen, or loses the text the person wrote.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Chosen** | **The browser keeps unconfirmed sends.** A per-chat list holds each send until a loaded transcript contains it, matched by the stored message id the send returns; each transcript load adds back what it lacks. | No API change. A reload whose answer reaches the browser after the server stored the message but before the send's own answer arrives would show it twice until that answer lands; the send's answer leaves the server first, so this needs a response held back longer than a full round trip. |
| Rejected | The browser list, plus the server stores the message before starting the turn, matched by a `client_id` the browser picks. | Exact in any timing, but adds an API field, a repository delete for a turn that fails to start, and a handler test; a failed cold start can flash the message in another tab. |
| Dropped | The server stores first, with no browser list. | A reload before the request reaches the server (a slow link, a switch away and back) still loses the message, and the takeover spinner still needs browser work. |

Aidan picked the chosen approach in the session.

## Design

**Unconfirmed sends.** A list, per conversation id, of messages this browser sent that no loaded
transcript holds yet: text, tags, a local key, and the stored message id once the send returns. It
lives with the transcript hook the panel and the temp chat share, which stays mounted across a
switch of chat, so a switch away and back keeps it.

- A send adds its entry and draws the message into the shown transcript at once, marking the turn
  in flight (as `addOptimisticUser` does today).
- When the send returns, the entry takes the stored id.
- Every transcript load (the first and each reload) adds back, at its end, the entries it does not
  hold, so the reply streams in below them; an entry whose id the load holds is dropped. An entry
  with no id yet is never matched by its text.
- A failed send drops its entry and its drawn message, and the transcript reloads as today, to show
  the real turn state.

**Takeover.** An item chat's first message, and a temp chat's, is drawn on the empty draft
transcript until its chat is created, as today; from then on it is an entry of the new chat. A chat
whose transcript is still loading but has entries shows them on an empty transcript instead of the
spinner; the loaded history then appears above.

**The box.** `MessageBox` gains a prop, set by `AssistantInput` only, that clears the text and the
picks when Send is pressed. On a failed send it puts them back, unless the person has typed since
(not possible today, as the box is disabled while a turn runs, but it is once ADEVT-614 opens it).

**Errors.** Every failed send shows its error under the box, where the restored text is, not only
the skill and tag errors that go there today. A send refused because a turn is already running
stays silent and reloads, as today.

**Scrolling.** A send scrolls the transcript to the bottom and makes it follow new content again,
wherever it was scrolled.

## Tests

- Vitest for the pure part: adding entries back into a loaded transcript, dropping the ones it
  holds, never matching an unconfirmed entry by text.
- E2E against the assistant stub (`test/e2e/tests/admin/assistant.spec.ts`), with the send held
  at the network: the message shows and the box empties before it returns; a switch away and back
  during it keeps the message once; a failed send restores the text, tag and error and removes the
  message; an item chat's first message shows no spinner while the new chat's transcript is held;
  a send while scrolled up brings the message into view; the temp chat's first message, the same.

## Left to the builder

- Where the list sits (inside `useAssistantConversation` or a hook beside it) and the prop's name.
- How the message list learns of a send, to scroll (a counter from the pane, or its last user
  message changing).
