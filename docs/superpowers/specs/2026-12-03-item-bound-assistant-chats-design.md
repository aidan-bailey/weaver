---
status: draft
date: 2026-12-03
item: ADEVT-92
---

# Item-bound assistant chats

The AI assistant panel gains tabs: a **General** tab (today's chat, unchanged) and one tab per work
item, each a separate conversation with its own history, its own `claude` process and its own
context. An item's chat is about that item, whatever page the user is on. Builds on the assistant
v1 design (`docs/superpowers/specs/2026-12-02-ai-assistant-design.md`), whose rules (admins only, one
Weaver key per process, approvals) all still hold.

## Intent

The owner works on an issue with the assistant, clicks away to do something else, and today the
other page's context is injected into the same chat. They want to work on different issues at
different times: leave issue A's chat mid-conversation, work on B in its own chat, come back to A
exactly as they left it, with A's chat still knowing it is about A.

## Goals

- One chat per work item **per user**, kept on the server, private to the user who opened it.
- An item's chat always tells the agent which item it is about, and never carries the current page's
  context.
- Visiting an item page brings up that item's tab (creating it on the fly), without leaving a pile
  of tabs behind from browsing.
- Closing an item's tab hides it; visiting the item again brings it back with its history.
- Replies in different tabs can run at the same time.
- The General chat behaves as today, page context included, and existing API routes keep working.

## Non-goals

- Sharing item chats with project members or other admins (the owner ruled it out: a chat is
  visible only to the user who opened it).
- Chats bound to anything other than a work item (projects, milestones, boards).
- A searchable list or archive of past chats beyond the tabs.
- Opening the assistant to non-admins.
- A runner-wide cap on processes across users (the instance has one user; the per-user cap below is
  enough).
- Moving a chat from one item to another, or from General onto an item.

## Anti-goals (failure even if it works)

- Another page's context reaches an item's chat.
- A user sees, or the API serves, another user's item chat.
- Closing a tab loses its history.
- Browsing items leaves a tab per item visited.
- A Weaver key outlives the process it was minted for (unchanged from v1, now per chat).

## Constraints

- Root `CLAUDE.md`: no breaking API change (the `/api/v1/assistant/conversation*` routes keep their
  meaning: the caller's General chat); times in UTC; test at the entry point; 80% coverage; every new
  string in every locale (`web/src/i18n/*.json`).
- `api/CLAUDE.md`: `handler → service → repository`; interfaces declared in `service`; keyed errors
  through `writeErrorFromService` with `errors.<key>` in every locale; items addressed by namespace,
  project key and number, never UUID; `stream-json` parsed only in the runner; a change to
  `assistant.Event` or the runner wire types made together with `web/src/api/assistantTypes.ts` and
  `test/e2e/stubs/assistant/server.mjs`.
- Postgres is pg16 (`docker-compose.yml`), so `UNIQUE NULLS NOT DISTINCT` is available.
- A `claude` process resumes a session only from the same working directory: the runner's
  per-conversation directory under `WorkRoot` must be keyed by the conversation ID.

## Approaches

| | Approach | Trade-off |
|---|---|---|
| **Chosen** | **One `claude` process per chat.** The runner's conversation key becomes the conversation ID instead of the user ID; the API caps live chats per user and stops the least recently used idle one. | Replies in different tabs run in parallel, as the owner's tab behaviour needs. Costs one Node process per live chat; a stopped chat resumes in a few seconds on its next message. |
| Rejected | One process per user, re-attached (`--resume`) to whichever chat is messaged. | Light on memory, but one reply at a time across all tabs, and every tab switch then send pays a restart. |
| Rejected | Separate tables for item chats beside today's per-user ones. | Duplicates every repository method and the consumer; the v1 spec already anticipated `assistant_conversations` gaining an `id`. |

Tab behaviour, also the owner's choice: **automatic** (visiting an item brings its tab up) over
**on request** (an "Ask assistant" button on the item page).

## Decisions

| Topic | Decision |
|---|---|
| Ownership | A conversation belongs to one user. Every route checks the conversation's `user_id` is the caller; another user's conversation ID answers 404, never 403, so IDs can't be probed. |
| Identity of the General chat | Its conversation ID **is the user's ID**. Existing rows, the runner's live processes and their work directories (`WorkRoot/<user id>`) keep working across the upgrade with no data move. |
| Process model | One `claude` process per conversation, its own 24 h Weaver key, its own "Approve all for this chat". |
| Live-chat cap | At most **4** live processes per user (a constant; builder may expose it as `ASSISTANT_MAX_CHATS_PER_USER`). Sending to a chat with no live process when the user already has 4 stops the user's least recently active live chat that has no turn in flight and no pending approval (stop = runner `DELETE`, key revoked, as an idle stop). If all 4 are busy, the send fails with 409 `assistant_too_many_chats`. |
| Item chat context | Every turn in an item chat gets the v1 preamble built from the **bound item** (namespace, project key, item number), never from the page. The frontend sends no page context for item chats; the API ignores any it is sent. The process starts with `WEAVER_NAMESPACE` set to the item's namespace. |
| Item chat system prompt | The v1 system prompt plus one line: this conversation is about work item `<display id>` (`<url>`), and "this", "it" and "the item" mean that item unless the user says otherwise. |
| Tab list | Server-side: a conversation has `closed_at` (nullable). The panel's item tabs are the caller's item conversations with `closed_at IS NULL` and an item that is not soft-deleted. A row is created only by a first send (below), so a row with no messages is a chat the user started and then cleared (New chat) or whose first send failed; it stays a tab *(my call: no message-count filter)*. |
| Draft tab | Visiting an item with no conversation shows a faint draft tab for it, client-side only. The row is created on the first message. Leaving the item without sending removes the draft tab. |
| Closing | × on an item tab sets `closed_at`; history stays. General has no ×. Visiting the item again clears `closed_at` and shows the tab. **A closed tab never has a live process** *(my call)*: closing an idle chat also stops its process and revokes its key (freeing a cap slot); closing one with a turn in flight or an approval pending first asks "Stop the reply and close?", and on confirm stops the process (a pending approval ends as the process dies), then closes. |
| Approval in a background tab | `GET /conversations` carries `awaiting_approval` per conversation, from the API's in-memory `assistantState.pending`; the tab shows a distinct amber marker for it, so an approval in a tab the user isn't looking at doesn't time out unseen *(my call)*. |
| New chat | In any tab: stops that chat's process, revokes its key, clears its Claude session ID and its messages. An item chat's row stays (its tab stays open, empty). |
| Item deleted | Soft-deleted items drop out of the tab list; their conversation rows stay (and come back if the item is restored). The FK to `work_items` cascades on a hard delete. |

## 1. Data

One migration (`make migrate-new name=assistant_item_conversations`):

- `assistant_conversations`
  - add `id UUID`, backfilled `= user_id`, made `NOT NULL` and the primary key (the old PK on
    `user_id` is dropped; `user_id` stays `NOT NULL`, FK users, `ON DELETE CASCADE`).
  - add `work_item_id UUID NULL REFERENCES work_items(id) ON DELETE CASCADE` (NULL = General).
  - add `closed_at TIMESTAMPTZ NULL`.
  - add `last_active_at TIMESTAMPTZ NOT NULL DEFAULT now()`, set on every send (orders tabs and
    picks the chat to stop under the cap).
  - `UNIQUE NULLS NOT DISTINCT (user_id, work_item_id)`: one General chat and one chat per item per
    user.
- `assistant_messages`
  - add `conversation_id UUID`, backfilled `= user_id`, `NOT NULL`, FK `assistant_conversations(id)
    ON DELETE CASCADE`; index `(conversation_id, id)` replaces `idx_assistant_messages_user`.
  - `user_id` stays (cheap, and keeps ownership checks on messages possible); whether to drop it is
    the builder's call.
- New item conversations get UUIDv4 IDs.
- Down migration: delete item conversations (cascading their messages), then restore the v1 shape.

`AssistantRepo` (declared in `service`) moves from user-keyed to conversation-keyed methods, plus:
get the General conversation (ensure on first use, as `EnsureConversation` does now), get or create an
item conversation by `(user, work_item_id)`, list a user's open item conversations joined to the item
(display ID, title, namespace slug, project key, number; `work_items.deleted_at IS NULL` in the
join's `ON`/`WHERE` as `api/CLAUDE.md` requires), set or clear `closed_at`, touch
`last_active_at`, and `ListWithKeys` returning conversation rows for the sweep.

## 2. Runner

The runner's key becomes the conversation ID. Its HTTP shape is unchanged
(`/v1/conversations/{id}/…`, `GET /v1/conversations`); what changes is naming and meaning:

- `conversation.user` → `conversation.id`; `WorkRoot/<id>` per conversation (General's ID is the
  user's, so existing directories line up).
- `assistant.LiveConversation.UserID` (`json:"user_id"`) → `ConversationID` (`json:"conversation_id"`),
  changed in the same commit in `api/internal/assistant/types.go`, the API client, and
  `test/e2e/stubs/assistant/server.mjs`. The runner and the API ship in one release.
- `api/internal/assistant/client.go` takes a conversation ID where it takes a user ID.
- No cap in the runner (the API enforces it per user, since only the API knows which conversations
  belong to whom).

## 3. API

### Service

`AssistantService`'s per-user maps (`states`, `locks`, `views`, the hub's subscribers) become keyed by
conversation ID. Each method resolves and authorises the conversation first (`gate`, then the row's
`user_id` must equal the caller). `Send` gains the cap check before it starts a process (it already
calls `runner.Live`; intersect that list with the user's conversation IDs). The cap decision (count,
pick, stop) runs under a **per-user** lock, beside the per-conversation lock, so two sends from
different tabs can't both pass the check or stop each other's chat. For an item conversation
it builds the preamble from the bound item and ignores the request's context.

Resolving an item reference (namespace slug, project key, number) to a work item resolves the
namespace slug first (`AssistantProjects.GetByKey` is scoped only through `NamespaceIDFromContext`),
then goes through the existing project and work item lookups, and answers 404 for an item that doesn't exist or is
deleted. The assistant is admin-only, so no project-role check beyond the gate is added.

`Sweep` and the startup resume iterate conversations instead of users; nothing else about key
revocation changes.

### Routes (all under `/api/v1/assistant`, behind `middleware.RequireAdmin`, as today)

Kept, meaning the caller's General chat (no change for existing clients):

| Route | Does |
|---|---|
| `GET /conversation`, `DELETE /conversation`, `POST /conversation/messages`, `GET /conversation/stream`, `POST /conversation/approvals/{approvalId}` | As v1, on the General conversation. |

New:

| Route | Does |
|---|---|
| `GET /conversations` | The tab list: General first, then open item conversations by `created_at`. Each: `id`, `kind` (`general` \| `item`), for items `item: {namespace, project_key, number, display_id, title}`, `turn_in_flight`, `awaiting_approval`, `last_active_at`. |
| `POST /conversations/items/open` | Body `{namespace, project_key, item_number}`. Returns the caller's conversation for that item, clearing `closed_at`, or 404 `assistant_conversation_not_found` if none exists. Never creates. Called when the user visits an item page. |
| `POST /conversations/items` | Same body. Creates the item conversation, or returns the existing one (idempotent), clearing `closed_at`. Called by the draft tab's first send. 404 for an unknown or deleted item. |
| `GET /conversations/{id}` | Transcript, as `GET /conversation`. |
| `DELETE /conversations/{id}` | New chat in that tab. |
| `POST /conversations/{id}/messages` | `{text, context?}`; `context` is used only for General. 409 `assistant_turn_in_flight` per conversation; 409 `assistant_too_many_chats` under the cap. |
| `GET /conversations/{id}/stream` | SSE, as `/conversation/stream`. |
| `POST /conversations/{id}/approvals/{approvalId}` | As today. |
| `POST /conversations/{id}/close` | Stops the conversation's process if it has one (revoking its key), then sets `closed_at`. Item conversations only; General answers 400 `assistant_general_not_closable`. The confirm for a busy chat is the panel's; the endpoint always stops. |

The old routes are thin wrappers that resolve the General conversation and call the same handlers;
they stay supported, not deprecated (they are still the natural way to reach General).

New error keys, each in every locale: `assistant_conversation_not_found`,
`assistant_too_many_chats`, `assistant_general_not_closable`.

## 4. Frontend

### Panel

A tab strip under the panel header:

```
✦ Assistant                                   + New chat   ×
[General] [ADEVT-92 ●] [ADEVT-14 ×] [ADEVT-40]
```

- **General** first, never closable. Item tabs show the display ID (title as tooltip), × on hover
  and on the active tab. The strip scrolls horizontally when it overflows (the overlay below
  1024 px included).
- A draft tab is italic/faint with a `+`, last in the strip.
- An amber marker shows a tab awaiting an approval (`awaiting_approval`); otherwise a dot marks a tab whose turn is in flight, or whose reply finished while the tab wasn't active
  (the "unread" half is client-side, for the session only).
- "New chat" acts on the active tab, with today's confirm when a turn is in flight.
- The context chip shows, in General, today's page context (with ×); in an item tab, the bound item
  with a pin icon and no ×.

### Which tab is active

- Navigating to an item page (`page: 'item'` from `pageContextFromLocation`) makes that item's tab
  active: an open tab if listed, else the result of `POST /conversations/items/open`, else a draft
  tab. This happens whether the panel is open or closed; the open state is untouched.
- Navigating anywhere else **does not change the active tab**, except that leaving the item of a
  draft tab removes the draft and returns to the tab that was active before it.
- Closing the active tab moves to General. Closing the tab of the item page the user is on does not
  bring it straight back; it returns on the next navigation to that item.
- On a reload, the route decides: an item page activates its tab, anything else General.
- Active tab and draft state live in `AssistantProvider` (React state), next to `open` and `extras`.

### Data flow

- `useAssistantConversation(conversationId)` takes the ID and loads/streams that conversation, as it
  does now for the single one. Only the active tab streams. Switching tabs aborts the old stream and
  loads the new one.
- The tab list comes from `GET /conversations` (React Query), refetched every 5 s while the panel is
  open and any tab has `turn_in_flight` or `awaiting_approval`, and on send, close and tab switch. When a background tab's
  `turn_in_flight` goes from true to false, the panel invalidates non-assistant queries (the
  assistant may have changed data), as the active stream's tool events already do.
- Sending from a draft tab: `POST /conversations/items`, swap the draft for the real tab, then send.
- `pageContextFromLocation` is unchanged; an item tab simply never sends it.
- None of this runs (no `items/open` call, no tab list) unless the assistant is available to the
  user (`available` in `AssistantProvider`: admin and `assistant_available`).

## 5. Testing

- **Runner**: existing tests pass with the renamed key; a test that two conversations run at once,
  each in its own work directory.
- **Repository / migration**: the backfill keeps a v1 user's conversation and messages under
  `id = user_id`; the unique constraint allows one General and one per item.
- **Service**: cap (stops the LRU idle chat; 409 when all busy; two concurrent sends from different chats at the cap don't both start); close stops a live process and revokes its key; `awaiting_approval` follows the pending set; item preamble ignores the request's
  context; per-conversation turn-in-flight (two chats in flight at once); New chat on an item clears
  only that item; another user's conversation is not found.
- **Handlers** (chi-wired, `httptest` runner): every new route, including 404 for another user's
  conversation ID, the old routes still hitting General, close on General → 400, open-without-create
  → 404, create idempotent.
- **Vitest**: the tab-selection logic as a pure helper (route change × current tabs × draft →
  next active tab and draft), and the tab-list → strip model.
- **E2E** (`test/e2e/tests/admin/assistant.spec.ts`, stub runner): visit an item → its draft tab is
  active; send → the stub saw the item's context; navigate to a board → tab stays, the next message
  still carries only the item context; close the tab, revisit the item → history is back; visit an
  item and leave without sending → no tab left; General still gets page context.

## 6. Docs

- `docs/ARCHITECTURE.md` "AI assistant": conversations are per user per item plus General, one
  process per conversation, the cap.
- The v1 spec's "Later → Chat history" row is now partly done; leave the v1 spec as written (it is a
  dated design), and mention this spec from ARCHITECTURE.

## 7. Left to the builder

- Whether `assistant_messages.user_id` is dropped.
- Exposing the cap as an env var.
- The exact styling of the tab strip, the dot and the draft tab, within the sketch above.
- Repository method names and how the old routes delegate to the new handlers.
