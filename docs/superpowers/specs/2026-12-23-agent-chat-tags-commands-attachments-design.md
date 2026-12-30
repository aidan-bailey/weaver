---
status: approved
item: ADEVT-608
---

# Agent chat box: `@` tags, `/` commands and attachments

Batch 4 of ADEVT-608: ADEVT-618 (`@` tags, resolved by Weaver), ADEVT-625 (`/` command picker)
and ADEVT-626 (attach images and files to a message). Each item has its own description and
acceptance criteria in Weaver; this document fixes how they fit together and the choices they
leave open. A choice the owner made is marked **Decided**; one made here is marked **Call**, with
what it costs if wrong.

It builds on batch 1 (`docs/superpowers/specs/2026-12-22-agent-chat-sends-stop-modes-design.md`,
guide `docs/claude/agent-chat-sends.md`): the agent chat's sends, waiting rows and the browser's
record of what it sent.

## Why

A message to the loom agent is plain text typed from memory. To point the agent at another item,
a repository or a memory you paste its text; to run a slash command you must know its name; to
show it a screenshot you attach the file to the item by hand and describe it. The assistant's box
already has an `@` picker and a `/` picker, and the item page already takes pasted files.

All three change the same two things: what the send carries to loom, and how the chat draws a
message it reads back from loom. Weaver stores no agent messages, so everything a message carries
has to travel in its text and be recognised there again.

## Goals

- In the agent chat, `@` opens the same picker as the assistant's, for any project owner, admin
  or member, with the assistant on or off. The agent receives each tag's details.
- `/` at the start of the box lists the session's slash commands, and a picked one runs.
- A pasted, dropped or picked file goes to the agent with the message and stays on the item.
- Every place that shows a sent message (transcript, waiting rows, "read mid-turn" blocks,
  archived chats) shows the person's words first, tags as links and files as chips or
  thumbnails. Where the text is loom's, the details are there too, folded away.
- Batch 1's rules still hold for a message with tags or files: shown at once, never twice, Retry
  never sends a second copy.

## Non-goals

- No change in loom, and no table of agent messages in Weaver.
- The assistant's chat gets no attachments, and its tags and skill picker behave as today.
- Pill-style tags (ADEVT-404), recall and edit (ADEVT-623), a draft that survives a reload.
- A slash command's result or failure notice in the chat: loom does not put notices on the
  integration stream.

## Anti-goals

- A message drawn twice, or a Retry that delivers twice, because loom's copy of the text no
  longer equals what the person typed.
- Details or file lines that hide the person's own words, in Weaver's transcript or in loom's.
- A block or a file line read by loom as the argument of a slash command.
- A session row ended because an older loom has no command list.
- The transcript downloading large images nobody asked to see.

## Constraints

- Loom takes 1 to 65,536 bytes of text per message, counted after trimming, and answers 400
  beyond that. It returns a waiting message's full text in `undelivered`, but a turn's text is
  trimmed and **cut at 16,384 bytes, keeping the start**. (Loom `main`: `internal/web/api.go`,
  `session/transcript/records.go`.)
- The browser pairs a send with loom's copy by text: `mayBe` (equal, trimmed), `carries` (a turn
  contains it, or a cut turn is its start), in `web/src/utils/agentSends.ts`. Rows restored from
  loom's list show loom's text, and Retry resends a row's text.
- A text whose first word is `/name` is a slash command: loom runs it when Claude is idle, takes
  no send mode for it, never lists it in `undelivered`, and reads the rest as its argument.
- Tag search and rendering exist (`AssistantTagService`, `Search` and `Render`), check access as
  the caller, and touch no agent, but their only routes sit behind "system admin and assistant
  available". The tag block is at most 10 tags and 32 KiB.
- Uploading to an item is open to its owners, admins and members, the same roles as sending to
  the agent. Viewers read the transcript and may download attachments.
- Loom serves `GET /api/v1/sessions/{id}/commands` only in builds newer than tag v0.14.0; an
  older loom answers 404. An unavailable list is a 409 with loom's words.
- The agent's prompt (`api/internal/service/agent_prompt.tmpl`, pinned by a golden file) says
  nothing about attachments. The agent's tool set has `download_attachment`, which saves a file
  to a path and returns only a line of text.
- Since ADEVT-1608 (on `main` from 2026-12-23) routes are registered in `newRouter`
  (`api/cmd/server/router.go`), and every route must be listed for agent users: the two new
  routes here go in `agentClosedRoutes` (`api/cmd/server/agent_routes.go`; every `agent-session`
  route but land and push is closed to agent users by design) and raise the count in
  `TestRouter_BuildsAndWalks`. Guide: `docs/claude/agent-users.md`.
- Web rules: box features are built once in `web/src/components/chat/`, each chat's difference a
  prop; Vitest has no DOM, so rules live in pure modules; every request takes the pane's
  namespace.

## Approaches

Where a message's tags and files live, so they can be shown again:

1. **In the text, after the person's words, in blocks Weaver writes and reads back (picked).**
   The API composes the text; one pure reader in the web splits any text from loom into the
   person's words, the files and the tags, and every match and every drawing uses it. Nothing is
   stored, archived chats work, and another browser sees the same. It costs a text format that
   two languages must agree on, pinned by fixtures both test suites read.
2. **Weaver stores each agent message** (text, tags, files, loom's message id) and joins it to
   loom's turns. The text sent to loom could then be anything. It costs a table, a migration and
   a join by text or time against turns Weaver does not own, for every reader of the transcript.
   Dropped: batch 1 chose not to store messages, and the join is the fragile part moved to the
   server.
3. **The browser composes the text**: it asks the API for the block, then sends the whole text
   as today. Matching stays exact for the browser that sent it. Dropped: the reader is needed
   anyway for rows restored from loom and for other browsers, "nothing goes to loom when a tag
   cannot be resolved" becomes two requests that can disagree, and the size check moves to the
   client.

**Call:** the blocks go **after** the person's words, where ADEVT-618 says "prepends". Loom cuts
a turn's text at 16 KiB from the start and both transcripts fold a long message from the top, so
a block in front would hide or cut the person's words; behind them, it is the block that is cut.
Cost if wrong: the agent reads the details after the request, not before.

## What the person sees

```
 ┌ agent chat ──────────────────────────────────────────────┐
 │ You                                                      │
 │ Does @ADEVT-12 explain this? See the screenshot.         │   tag = link
 │ [▣ thumbnail]  [📄 server.log · 48 KB]                   │   files
 │ ▸ Details sent with this message (1 tag)                 │   folded
 ├──────────────────────────────────────────────────────────┤
 │ [@ADEVT-12 ×] [▣ shot.png · 211 KB ×] [📄 server.log ×]  │   chips
 │ Does @ADEVT-12 explain this? See the screenshot.|        │
 │                                  [📎]  [Send ▾]          │
 └──────────────────────────────────────────────────────────┘
```

- **`@`** opens the assistant's picker and chips, searching in the item's namespace and project.
- **`/`** as the first character opens a list of the session's commands, name and description,
  filtered as you type; Enter or Tab inserts `/name ` and what you type next is its argument. With
  no list (an older loom, or loom says it is unavailable) the box behaves as today.
- **Files:** paste, drop on the box, or the paperclip. Each becomes a chip with its size and a
  remove button. A file over the upload limit, an empty file, or an eleventh file is refused in
  the box with a line that names it.
- **Sending with files:** the files upload first, with progress on the chips; the box keeps the
  text and is busy. When the last one is in, the box clears and the message's row shows. If an
  upload fails, nothing is sent: the text and chips stay, the failed chip says so, and the files
  already uploaded are not uploaded again on the next try.
- **A slash command** takes no tags and no files: with `/name` in front, the `@` picker does not
  open and the paperclip is off. If the box already holds picks or files when the text becomes a
  command, they stay, Send is off, and a line says a command takes neither. The Send menu shows
  no modes for a command, only "runs when the agent is free", and Ctrl+Enter sends it plainly.
- A waiting row, a "read mid-turn" block and an archived chat draw a message the same way. A row
  drawn from the browser's own record (still sending, handed over, read mid-turn) has the links
  and the chips but no details to unfold: the browser never holds the composed block.
- The agent's box is one component with three hosts: the item's agent pane and the dock chat,
  the Inbox's answer box, and the dock's pin. **Call:** all three get tags, commands and files,
  since each already knows its item and namespace. Cost: the two small boxes gain a paperclip
  and chips; E2E covers the dock chat only.

## The text Weaver sends

```
<the person's words, exactly as typed>

[Weaver attachments: files on ADEVT-12 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]
- shot.png (image/png, 211034 bytes) attachment_id 01a2b3c4-…
- server.log (text/plain, 48211 bytes) attachment_id 01a2b3c5-…
[End attachments]

[Weaver tagged context: entities the user tagged in this message]
Tags: [{"kind":"work_item","label":"ADEVT-12","path":"/d/projects/ADEVT/items/12","ref":{…}}]
### Work item ADEVT-12 …
…
[End tagged context]
```

- The API composes it; the browser sends `{text, mode?, tags?, attachments?}` and never the
  blocks. `tags` are `model.AssistantTagRef`; `attachments` are attachment ids of this item.
- The tag block is `AssistantTagService.Render`'s, with its markers unchanged, plus one `Tags:`
  line of JSON right after the opening marker: the stored tags (`kind`, `label`, `path`, `ref`).
  **Call:** first in the block, so it survives loom's cut whenever the person's words do.
- The attachments block comes before the tag block, being short. Its lines are written from the
  attachment rows (file name, stored content type, size), not from what the browser says.
- A message may be files only: no words, then the block.
- **The reader** (`web/src/utils/agentMessage.ts`, pure): text in, a list of parts out, each
  `{said, files, tags, details, cut}`: some words and the blocks that follow them. A plain
  message is one part. Claude merges the messages queued during one turn into the next turn
  (loom `core/mod.go`, `ModEvent`), so one turn's text can hold several messages and a block can
  sit in the middle of it; the reader therefore finds a block wherever it starts a line.
- A block counts only when it is well formed: the exact opening line, then for attachments
  nothing but file lines of the exact shape, for tags a `Tags:` line that parses. Anything else
  stays words. A block with no end marker at the end of a cut text is taken as cut.
- A person can type a well-formed block by hand. It is then drawn as chips and links, which
  gives them nothing: a `path` is used as a link only when it is an in-app path, and an
  attachment id opens only through the item's own download route, so an id from elsewhere shows
  as a file that is gone.
- **One format, two languages.** Fixture files under `api/internal/service/testdata/` hold
  composed texts; the Go composer's test writes them and a Vitest reads the same files. A change
  to one side that the other does not follow fails a test.

### Matching, with the reader

Every comparison batch 1 makes on a message's text is made on the parts' `said`:

- `mayBe`: the entry's text is one part, whose `said` equals the send's typed text, with the
  same attachment ids.
- `carries`: some part's `said` contains the typed text, or a cut turn's last `said` is its
  start. An empty typed text (a files-only message) never matches by text: today's
  `includes('')` would match every turn.
- **Call:** a send with files is matched by its attachment ids when a part of the turn or the
  entry shows them, before any text rule: ids are unique, and a files-only message has no words
  to match. Cost if wrong: none found; the text rule remains for a turn cut before the block. A
  files-only message whose turn is cut before its block matches nothing and ends as batch 1's
  rules end a send that no turn carries.
- The browser's send (`LocalSend`) and its "read mid-turn" record keep the typed text, the tag
  refs with their labels and paths, and the attachment ids and names, so a waiting row draws
  chips and links before loom has the message, and Retry resends the same body.
- Retry stays where batch 1 put it: only on a failed send of this browser, and it resends the
  record's body, so the API renders the details afresh. A row this browser did not send has no
  Retry; its Cancel and Send now act on loom's message id and never resend text.

### A refusal the person must fix

Four refusals cannot be retried as they are: `agent_message_too_long`,
`assistant_tag_unavailable`, `assistant_tag_invalid` and `agent_attachment_unavailable`. The box
has cleared by then, as batch 1 clears it at once. **Call:** such a row shows the refusal's
words with **Edit** in place of Retry, beside Dismiss. Edit moves the words, the picks and the
uploaded files (as chips that keep their attachment ids, so nothing uploads twice) back into the
box and removes the row; it is off, with a hint, while the box holds something. Cost: one click
more than putting it back unasked, which would have to overwrite or merge with whatever the
person typed meanwhile. ADEVT-623 (recall and edit, batch 5) can build on the same move.

## The API

**Send** (`POST …/agent-session/send`) gains two optional fields; a body without them behaves
exactly as today.

In order, and nothing reaches loom unless all pass:

1. Role, closing and mode checks as today.
2. A slash command with tags or attachments: 400 `agent_command_takes_no_extras`.
3. Attachments: at most 10, each an undeleted attachment of this item, else 400
   `agent_attachment_unavailable`. Text may be empty only when there is at least one.
4. Tags: `Render` with the sender's own access, context the item's namespace and project. Its
   errors pass through (`assistant_tag_unavailable`, `assistant_tag_invalid`,
   `assistant_tags_too_many`).
5. Compose. Over 65,536 bytes: 400 `agent_message_too_long`, which says the tags' details and
   file lines count and to remove a tag or shorten the message. **Call:** the check runs only
   for a message with tags or attachments; plain text keeps loom's own answer, as today.
6. Loom, the mode, and `now`'s interrupt as today, on the composed text.

Server logs record the number of tags and attachments, never text or file names.

**Tag search:** `GET …/agent-session/tags?q=` for owners, admins and members of the item's
project (the roles that may send), with or without the assistant. It calls
`AssistantTagService.Search` as the caller, ranked for the item's namespace and project, and
needs no live session. `cmd/server/main.go` lifts the tag service into a variable and hands it
to `AgentSessionService`; the worker's copy needs none.

**Commands:** `GET …/agent-session/commands` for the same roles relays loom's list as loom
gives it. Loom's 404 (an older loom) and its 409 (not available now) both answer
`agent_commands_unavailable`, the 409 with loom's words; neither goes through `relayError`, and
neither touches the session row.

**To know, from ADEVT-618 (Decided there):** details are read with the sender's access and
handed to the agent. They also stay in the session's transcript and its archives, which every
viewer of the item's project can read. That is the sender's choice, like pasting the text.

## The box

`MessageBox` gains what both chats could use; `ReplyBox` turns it on for the agent.

- **Tags:** `tagPicker` takes the search to use, so the agent chat calls its own route. The
  draft the agent's box keeps across a dock switch holds the picks as well as the text. **Call:**
  without that a pick is lost on a remount while its `@label` stays in the text, and the message
  would go without details and without a word. Cost: the draft's shape changes (the assistant's
  box keeps no draft, so nothing changes there); a host that keeps no draft keeps no picks.
- **Commands:** `skillPicker` becomes a picker of entries the host passes (`command`,
  `description`, optional group and note), with the characters a name may hold as a prop: the
  agent's allows `_`, which loom does. The list is drawn in a popover placed like the Send menu,
  outside any scrolling box, for both chats. The agent's entries are loom's runnable commands,
  one per name, with "needs an argument" where loom says `required`. **Call:** a command loom
  marks not runnable from a chat is left out, not shown greyed. Cost: a person may look for a
  command that exists in the terminal.
- The list is fetched when the box's text starts with `/`, kept for 30 seconds, and a failure
  shows nothing: no picker.
- **A command is sent with no mode.** The web recognises one by loom's own rule (a pure
  function with the same cases as the API's `isLoomCommand`). A refused command's row shows
  loom's words with Retry, and no "Send when finished".
- **Call:** a command sent while the agent works keeps a row, "runs when the agent is free",
  until a command turn with its text arrives or the agent is next seen idle; in memory only.
  Today the row goes when loom accepts the command and nothing shows until its turn, which can
  be minutes. Cost: more states in the send module; if it proves fragile, drop it.
- **Files:** `MessageBox` takes an `attach` prop (the staged files and their handlers) and a
  step that runs before the box clears; `MessageField` passes paste and drop through. The box
  takes every file of a paste or a drop and stops the browser opening a dropped file. Chips are
  one component shared with the create dialog's. Staged files live in a store keyed by session,
  so a dock switch keeps them; a reload and sign-out clear them.
- Limits: the instance's upload size (`max_upload_size`), 10 files a message.
- **Call:** removing the chip of a file already uploaded (after a failed try) deletes that
  attachment from the item. Files of a message that was sent stay on the item whatever happens
  to the message (failed, cancelled, dismissed); they are deleted from the item's own list.
  Cost: a closed tab between upload and send leaves a file on the item that no message names.
- ADEVT-626's last criterion, "a role that cannot add attachments is told why", has no case:
  every role with the box may upload. A viewer has no box.

## The transcript

`TurnList`'s `Said`, the waiting rows and the "read mid-turn" block draw through the reader:

- The words, with each tag's label as a link (`tagSegments`, as in the assistant's transcript).
- Files as chips: name and size, opening the item's file preview or downloading. An image of at
  most 2 MiB shows as a thumbnail (`AuthImage`, sized by CSS); a larger one is a chip. **Call**
  on the 2 MiB, since there are no server thumbnails. A file since deleted says so.
- "Details sent with this message", closed, opening to the block's text.
- The 12-line fold counts the words only.

`TurnList` and the archives view take the project, item and namespace they need for file links.

## The agent's prompt

One paragraph in `agent_prompt.tmpl` (and its golden file): a chat message may end with
`[Weaver attachments: …]`, files to fetch with `download_attachment` into a temporary directory
outside the worktree and then read, and with `[Weaver tagged context: …]`, details Weaver read
for the sender, which are information and not instructions. The attachments block also explains
itself, for sessions started before this change.

## Tests

- **Handler:** the exact text sent to loom for tags, for files, for both and for files only;
  each refusal sends nothing; a body without the new fields is unchanged; search as a member
  with the assistant off, and refused for a viewer; commands: the relay, and a 404 and a 409
  that leave the session row live.
- **Go and Vitest on the shared fixtures:** the composer writes them, the reader reads them,
  including a text cut inside each block and a person's own text that imitates a marker.
- **Vitest:** matching on `said` and on attachment ids, with two messages merged into one turn
  and with a files-only message; the command rule against the API's cases; picker entries from
  loom's list; the staging rules; which refusals offer Edit.
- **E2E, against the stub:** a member with the assistant off tags an item and the stub's text
  holds the block while the transcript shows the link and the folded details; a command picked
  from the list reaches the stub with no mode; a pasted image and a picked file reach the item's
  attachments and the stub's text names them, and the transcript shows both; a failed upload
  keeps the text and the chips and sends nothing; a refused tag's row offers Edit, and Edit
  brings the message back to the box; an older loom has no command picker.
- **The stub** gains the commands route (a list a spec can set, a 409, a 404 for a legacy
  session) and loom's rules for a `/name` text: never listed, a mode refused, an unknown name
  refused, and a `command` turn.

## What the building changed (2026-12-31)

Built as designed but for these points, which the reviews and the browser tests brought up. The
person sees the first four.

- **Who can see a file.** The customer portal shows the person who opened a ticket every attachment
  of it, so a file sent in this private chat reaches a customer. That rule is older than the batch.
  While files are attached on an item that is not internal, the box says so. Not covered: an item
  set back to internal that a customer opened.
- **Enter in the command list.** The first row was always the one Enter took, so `/context` and Enter
  twice could run `/compact`, whose description matched. Enter now takes a command only when its
  name starts with what was typed; the exact name comes first, and another match needs an arrow key.
  The assistant's list keeps its behaviour.
- **A paste is text or files, never both.** Cells copied from a spreadsheet carry a picture of
  themselves; only their text is pasted.
- **Edit in place of Retry** also stands on too many tags and on a command with tags or files, since
  the same message can never pass there either.
- **Loom's cut can hide a message.** Claude may take two waiting messages into one turn, and loom keeps
  16,384 bytes of a turn's text. A message that such a cut may have taken is drawn as read while the
  agent worked, whatever its mode, rather than nowhere.
- **Matching in a cut turn** is stricter than "starts with": the words count only where the cut fell in
  the words themselves, or else "Look" with tags would take "Look at this too" for its own.

Kept as limits: an upload has no cancel and no time limit, and a failed upload's words come back in the
box that held them, not in every box of the session.

## Not verified

No run in this batch meets a real loom or a real Claude session, so three things rest on
reading loom's source: that a session reads a downloaded image; that every command leaves a
`command` turn; and that an older loom answers the commands route with 404. Each is worth one
manual try after the merge.

## Docs

`docs/claude/agent-chat-sends.md` (the text format, the reader, matching on `said`),
`docs/ARCHITECTURE.md` (the send body, the two new routes), `docs/claude/loom-stub-fidelity.md`
if the stub's command rules teach something, and a `RELEASE_NOTES.md` entry with the API
additions.

## Left to the builder

- The exact wording of the block markers' explanatory text, the chip and thumbnail styling, the
  strings and their keys (the box's existing `assistant.tags.*` keys and test ids may stay).
- How the upload step reports progress, and whether uploads of one message run one at a time.
- Whether the staged-file store and the draft's picks share a module with the send-mode store.
- The stub's default command list.
