---
status: draft
item: ADEVT-401
---

# Assistant temp chat

## Why

An admin using the assistant panel often has a quick question that has nothing to do with the
chat they are in (General or a work item's). Asking it there adds noise to that chat's
transcript and to its Claude session. ADEVT-401 adds a **Temp chat**: a throwaway chat in a
modal that runs on its own cheaper model, leaves the main conversation alone, and is gone when
the modal closes.

## Goals

- A "Temp chat" button sits next to "New chat" (`assistant.newChat`) in the panel header.
- Clicking it opens a small modal with its own chat.
- The temp chat starts its process with the `assistant_temp_model` / `assistant_temp_effort`
  system settings, `sonnet` / `high` when unset, whatever the main chat's model and effort are.
- Closing the modal ends the temp chat: its process stops, its key is revoked and its row and
  transcript are deleted. Reopening starts a fresh one.
- Nothing done in the temp chat changes the main chat's transcript, session or tabs.

## Non-goals

- No page context: the temp chat never gets the page preamble, and it is bound to no item.
- No history: a temp chat is never listed, restored or reopened.
- No change to the 4-live-chat cap (`assistantMaxChatsPerUser`): a temp chat counts toward it,
  and at the cap its first message stops the user's least recently active idle chat, as a fifth
  item chat does today. That chat keeps its transcript and resumes on its next message.

## Anti-goals

- A temp chat that shows up as a tab, or survives a closed modal.
- A temp chat whose model follows `assistant_model` / `assistant_effort` or the runner's
  `ASSISTANT_MODEL` / `ASSISTANT_EFFORT` defaults.

## Approaches

- **Stored row, deleted on close (picked).** A temp chat is an `assistant_conversations` row
  flagged temporary. The runner, consumer, transcript storage, stream and approvals all work
  unchanged; closing deletes the row and its messages cascade. The owner's answer on the item
  allows this ("Can be deleted on close").
- **In memory only.** No row: the consumer would have to skip `assistant_messages`, and the
  conversation view, approvals and stream would each need a second, memory-backed path. Much
  more special-casing for no user-visible gain.

## Design

### Data

- Migration: `assistant_conversations.temporary BOOLEAN NOT NULL DEFAULT false`. The constraint
  `uq_assistant_conversations_user_item` (`UNIQUE NULLS NOT DISTINCT (user_id, work_item_id)`)
  becomes a unique index on the same columns with `NULLS NOT DISTINCT` and `WHERE NOT temporary`,
  so a user still has one General row and one row per item, plus any number of temp rows
  (`work_item_id` NULL).
- Existing listings: `ListOpenItemConversations` joins work items, so temp rows stay out of the
  tab list. `ListUserConversationIDs` (the cap), `ListWithKeys` (sweep, resume, stop-all) keep
  including them, which is wanted.

### Settings

- `assistant_temp_model` and `assistant_temp_effort` (JSON strings), validated on save with the
  same checks as `assistant_model` / `assistant_effort` (`assistant.ValidModel`,
  `assistant.ValidEffort`), with their own keyed errors (`assistant_temp_model_invalid`,
  `assistant_temp_effort_invalid`).
- A temp chat's turn sends the temp settings; unset or invalid (logged) means `sonnet` / `high`,
  never empty, so the runner's defaults never apply.
- The status view gains `temp_model_setting` / `temp_effort_setting` for the admin card.

### API

- `POST /api/v1/assistant/conversations/temp` creates a temp conversation for the caller and
  returns its tab view (`kind: "temp"`). Gated like every assistant route (system admin, assistant
  available).
- Messages, stream, conversation view and approvals use the existing
  `/assistant/conversations/{conversationId}/…` routes. For a temp conversation, `Send` ignores
  the page context and uses the temp model settings; the system prompt is General's.
- `POST /assistant/conversations/{conversationId}/close` on a temp conversation does what it does
  for an item chat (stop the process, cancel pending approvals, revoke the key) and then deletes
  the row instead of setting `closed_at`. Sending to a deleted temp chat answers
  `assistant_conversation_not_found`.
- `NewChat` (`DELETE /conversations/{id}`) on a temp conversation is not needed by the UI; it
  behaves as for any conversation.
- Slash skills resolve as in General with no page context: global and personal skills only.

### Cleanup

- The worker's `assistant.sweep` (60 s) also deletes temp conversations whose process the runner
  no longer lists and whose `last_active_at` is more than an hour old, revoking any key first.
  This catches a browser closed with the modal open. A modal left idle past that answers
  `assistant_conversation_not_found` on its next message; the modal says the chat ended and
  offers a fresh one.

### Web

- A "Temp chat" button next to "New chat" in the panel header opens a modal (default `Modal`
  size, a fixed chat height). The modal reuses `AssistantMessageList` and `AssistantInput` and the
  conversation hook (`useAssistantConversation`).
- The modal starts as a draft: the temp conversation is created on the first message, so opening
  and closing without typing creates nothing.
- The × and Escape close the modal, even mid-reply; the backdrop does not (`dismissable` off with
  `onEscape`). Closing calls the close route when a conversation exists; unmounting (the panel
  closing) does the same.
- No context chip, no tabs. Approvals render inline as in the panel (no nested `Modal`).
- System Settings → Features, Assistant card: a "Temp chat" row with the same effort select and
  model input as the main pair, defaults shown as `high` / `sonnet`.

### Tests

- Go: service tests for create, send (temp settings and their fallback, no page context), close
  (row deleted), sweep (orphan deleted, live or recent kept); handler tests for the new route and
  close; repository/migration coverage per the package's rules; settings validation through the
  system-setting handler.
- E2E against the stub runner: the temp chat sends `sonnet` / `high` while the main chat's
  settings differ, the main chat's transcript is unchanged, and closing then reopening starts an
  empty chat.

## Left to the builder

- Icon, exact modal height and copy, within the i18n rules (`en.json` plus every locale).
- Whether the hub/state cleanup on delete reuses `CloseConversation`'s body or a shared helper.
