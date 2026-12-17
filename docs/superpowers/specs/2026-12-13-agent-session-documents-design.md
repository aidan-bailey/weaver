---
status: approved
item: ADEVT-690
---

# A session's design document and plan in Weaver (ADEVT-690)

## Intent

An agent session's main products, before any code, are a design document and an implementation
plan (`docs/superpowers/specs/…-design.md`, `docs/superpowers/plans/….md` in the session's
worktree). Weaver holds neither. The owner reads them in an editor or in loom, and the item gets
only a comment naming two files on a branch that is often never pushed, so Weaver's repository
mirror never sees them and they are gone from reach once the worktree is removed.

This puts both documents in Weaver: beside the chat on the Agents workspace while the session
runs, so the owner reviews the design where they answer the agent, and on the item page for good,
so the item still shows what was designed and planned after the session closes. It is a sub-item
of ADEVT-527, whose aim is to read the design and plan, review the diff and the jobs, push and
land without leaving the item.

## Goals

- While a session has a design document or a plan, the Agents workspace's side panel shows each
  in a tab of its own, Design and Plan, read from the session's worktree through loom.
- Weaver keeps one copy of each document per session, replaced as the document changes, with no
  help from the agent and no change to loom.
- The item page shows the stored documents in a Documents tab, while the session is live and
  after it has ended, for every session of the item that left any.
- A session killed in loom without a close in Weaver still leaves its last copy.

## Non-goals

- Versions. The user chose latest only: no history of a document, no diff between two states.
- Approval in Weaver: no approve button, no record of which state was approved. Approval stays a
  chat reply or a flow gate (ADEVT-689).
- The markdown source. Loom serves a parsed tree, and Weaver stores and draws that tree. No
  download as `.md`, no editing, no full-text or semantic search over documents.
- Reading the documents through MCP (`get_items` is unchanged) or the assistant.
- An MCP tool for the agent to hand documents over, and any change to the agent's start prompt.
- The documents in the dock's agent view, or in the archived-chats list.
- A flow's other documents (`skeleton`, `record`, `drafts-state`, `report:…`), its board and its
  gates: ADEVT-689.
- Hosting a repository's generated docs (ADEVT-598): unrelated.
- An outline or table of contents built from the tree's headings.
- Any change to loom.

## Anti-goals

- A live session's row ended because loom answered 404 to a document read (an older loom lacks
  the route on its integration listener).
- A close that fails or waits because a document could not be copied. The close's copy is best
  effort: the worker's last copy stands.
- A stored copy removed or emptied because loom stopped reporting the document (see Constraints:
  a flow can vanish from loom's list while its file is still there).
- A document's text put into the page as HTML. It is drawn as elements and text nodes only, as
  the chat is.
- A document that appears or changes taking the side panel's tab, opening a hidden panel, or
  widening over the chat.
- A new poll from the browser of loom-relayed bodies. A document body is read when it is first
  shown, when loom reports it changed, or when the user asks.
- A slow or failing document read delaying `loom.sync` or `loom.close`.

## Constraints

Checked in loom's source at `0411313c` and in this repository; nothing here was probed against a
running loom (see Testing, by hand).

- **Loom already names a session's documents.** The session object Weaver relays unchanged
  (`GET …/agent-session`, `view.loom`) carries `flows: [...] | null`. Each flow has, among other
  fields, `plan` (the plan's path from the worktree's top level; for a spec with no plan yet, the
  spec's path), `spec` (the spec's path, `""` for none), `title`, `stage` (`design` for a spec
  with no plan yet), `updated` (RFC 3339, the newest of the flow's files) and `unreadable` (why a
  flow file can't be read, `""` for none). The web's `Session` type (`web/src/api/loomTypes.ts`)
  doesn't declare `flows` yet, and `loom.SessionState` (`api/internal/loom/client.go`) doesn't
  decode it.
- **What loom counts as a flow.** Files touched since the session's base commit, committed or
  not, tracked or not. A spec is a file matching `specs/<name>-design.md`; alone, it is a flow in
  the `design` stage. A plan is a markdown file with a `**Spec:**` or `**Design:**` line before
  its first `## Story` heading (loom's own writing-plans skill writes one) or loom's plan marker.
  A plan without such a line is not a flow, and if it mentions the spec, the spec stops being a
  flow too: loom then reports neither. Weaver can't tell that case from "no documents".
- **When loom refreshes `flows`.** At its first sight of the session, when one of the session's
  jobs starts or ends, and when the agent's turn ends. Not on every write: a document edited
  mid-turn shows in `flows[].updated` when the turn ends.
- **Loom serves a document to Weaver already.** `GET /api/v1/sessions/{id}/flow/doc?plan=&doc=`
  is on the integration listener. `plan` must equal a reported flow's `plan`; loom never opens
  the caller's path, it matches it against the flows it found. `doc` is `spec` or `plan` here
  (loom has more kinds, out of scope). 200 is `{path, blocks, cut}`: `path` from the worktree's
  top level, `blocks` the document as the same tree loom sends for a chat message
  (`MdNode`, `web/src/api/loomTypes.ts`), `cut` true past 1 MiB of text or 40,000 nodes. 400: a
  missing or over-long `plan` or `doc`. 404: no such session for this token. 409
  `{"error": "<reason>"}`: no such flow, no such document (`doc=plan` in the design stage), no
  worktree, or a session that is `Recoverable`, `Loading` or being deleted. 503/504: no answer in
  time.
- **The tree is lossy.** Images are their alt text, raw HTML is text, a link keeps its `href`
  only when it is an absolute `http(s)` URL (so a link to another file in the repository is plain
  text), front matter is not kept. Code blocks keep their text and language.
- **The chat's renderer flattens headings.** `LoomMarkdown`
  (`web/src/components/agent/LoomMarkdown.tsx`) draws level 1 and 2 as one size and the rest as
  another, which suits a chat message and not a long document.
- **A 404 from loom ends the session's row** when a relay goes through
  `AgentSessionService.relayError` (`api/internal/service/agent_session.go`);
  `docs/claude/session-written-html.md` has the rule and the mockup and diff relays the pattern.
- **Sizes.** The repository's largest design is 47 KB and its largest plan 179 KB of markdown; a
  tree is a few times its source. `api/internal/loom`'s `maxBody` is 8 MiB, and a body cut there
  is not valid JSON.
- **The close.** Its `copying` step (`closeCopying`, `api/internal/service/agent_session_close.go`)
  runs with the session `Paused` or `Recoverable`, copies chats into object storage under
  `loom-archives/<loom_sessions row id>/`, and records each in `loom_session_chats`. Loom refuses
  a document read for a `Recoverable` session.
- **The worker.** `loom.sync` (30 s, `AgentSessionService.Sync`) reads every active session from
  loom; `loom.close` is a task of its own so a slow copy never delays it
  (`api/cmd/worker/main.go`).
- **The item page** (`web/src/pages/WorkItemDetailPage.tsx`) has tabs Comments, Activity,
  Relations, Repositories, Attachments, Time and Watchers, and no agent area; a closed session's
  chats show only in the dock's agent view (`AgentArchives`).
- `web/CLAUDE.md`'s rules apply: every string in every locale file (nine), no native `title`
  tooltips, every request and query key through `paneNamespace`, pure modules only under Vitest.
  Check each `CLAUDE.md`'s headroom (`cd tools && go run ./claudemd -root .. -v`) before adding a
  rule; context goes in `docs/claude/`.

## Approaches

How the documents reach Weaver and are kept:

- **A. Weaver reads them through loom, and the worker keeps the copy (picked by the user).** A
  relay of `flow/doc` feeds the tabs beside the chat; a worker task of its own stores a copy
  whenever loom reports a document changed, and the close takes a last one. Needs nothing from
  the agent and nothing from loom; a session killed in loom still leaves its last copy. It stores
  loom's tree, not markdown, and sees only what loom counts as a flow.
- **B. Store on view.** The relay saves what it just fetched and the close takes the last copy;
  no worker task. Less code, but a session nobody opened in Weaver and then killed in loom leaves
  nothing, and the item page lags until someone looks beside the chat.
- **C. The agent hands them over through MCP.** A new tool uploads the file and the start prompt
  tells the agent to call it after each write. True markdown, any plan format. It depends on the
  agent remembering, the copy is stale between calls, and the tabs beside the chat would show the
  last hand-over, not the worktree.

What is kept (the user picked 1):

- **1. Latest only.** One copy per document per session, replaced as it changes.
- **2. Every version.** A history and a version picker.
- **3. Approve in Weaver.** A button records the approved state and tells the agent; overlaps
  ADEVT-689's gate answering.

Where the item shows them (the user picked 1):

- **1. A Documents tab on the item page.** Full width, findable without the dock, live sessions
  too.
- **2. With the archived chats in the dock's agent view.** Smallest, but a narrow pane for a long
  document.
- **3. Both.**

## Design

### Terms

A **document** is one file of a session: kind `design` (a flow's `spec`) or `plan` (a flow's
`plan`, when the flow is not in the `design` stage). Its identity within a session is
(kind, path).

From a session's `flows`, the documents are, per flow with `unreadable == ""`:

- `spec != ""`: a `design` document, path `spec`, read with `plan=<flow.plan>&doc=spec`.
- `stage != "design"` and `plan != ""`: a `plan` document, path `plan`, read with
  `plan=<flow.plan>&doc=plan`.

The same (kind, path) from two flows (an epic's parts share one spec) is one document: the first
in loom's order (newest first) wins. Each document carries its flow's `title` and `updated`.
This rule is written twice, in Go for the worker and in TypeScript for the panel; each has a
table test over the same cases (see Testing).

### The relay (beside the chat)

- `loom.Client.FlowDoc(ctx, id, plan, doc) (json.RawMessage, error)`: `GET
  /sessions/{id}/flow/doc` with the two query values, through `do`. A body that is not valid JSON
  is `loom.ErrInvalidBody`, as `Diff` does. `LoomClient` (`api/internal/service/agent_session.go`)
  gains the method.
- `AgentSessionService.Document(ctx, info, projectKey, itemNumber, plan, doc)`: the active row
  through `s.active(…, agentReadRoles)` (a viewer may read, as with `Turns`), then the client
  call. `doc` other than `spec` or `plan`, or an empty `plan`, is the keyed validation error
  `agent_document_invalid` (400), and loom is not called.
- **It never calls `relayError`.** `loom.ErrNotFound` is the keyed error
  `agent_document_unavailable` (`model.ErrNotFound`) and the row is left alone;
  `loom.ErrInvalidBody` is `agent_document_unreadable`; every other error goes through
  `loomError` (a 409 is `loom_rejected` with loom's reason as `message`).
- `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/agent-session/document?plan=&doc=`
  (`AgentSessionHandler.Document`, registered beside `/mockup` and `/diff` in
  `api/cmd/server/main.go`): `writeData(w, 200, raw)`, loom's JSON unchanged.
- A document's text is never logged.

### The stored copy

**Table** `loom_session_documents` (a new migration, `make migrate-new`):

| column | |
|---|---|
| `id` | UUID, primary key |
| `loom_session_row_id` | references `loom_sessions(id)`, `ON DELETE CASCADE` |
| `kind` | `design` or `plan` (a CHECK) |
| `path` | the document's path from the worktree's top level |
| `title` | the flow's title, may be empty |
| `flow_plan` | the `plan` value the document was read with |
| `loom_updated_at` | the flow's `updated` when the copy was taken; compared to the microsecond, which is what the column keeps |
| `cut` | loom's `cut` |
| `bytes` | the stored body's size |
| `storage_key` | the object's key |
| `created_at`, `updated_at` | when the row was first written, and last replaced |

Unique on (`loom_session_row_id`, `kind`, `path`). The body is loom's response, `{path, blocks,
cut}`, unchanged, in object storage at `loom-archives/<row id>/documents/<kind>/<escaped
path>.json` (`archiveKey`, the path escaped as `conversationKey` escapes its id). Storing a copy
is: put the object, then upsert the row (the order `copyChat` uses), so a failure between the two
leaves the old row pointing at the new body, which is harmless.

**One routine does the copying**, used by the worker task and by the close:
`copyDocuments(ctx, row, raw, deadline, force)` takes the session's row and loom's session JSON, works out the
documents (Terms), and for each one whose stored row is missing or has a different
`loom_updated_at`, reads it with `FlowDoc` and stores it. Per document, a failure (loom's
refusal, an unreachable loom, an invalid body, a storage or database error) is logged at debug or
warn with the row id, kind and path, never the text, and the routine goes on to the next; nothing
is recorded in the database. It never deletes a row: a document loom no longer reports keeps its
last copy. It reports only whether loom could be reached: on an unreachable or unauthorized loom
it stops at once and says so, so the worker's run stops too instead of timing out once per
document. The close ignores the report.

**A read that can't succeed is not repeated every run.** A failure that will repeat for the same
state of the document (loom's 409 refusal, a body that isn't valid JSON, which is what one past
`maxBody` is) is remembered in the service's memory by (row, kind, path, `updated`), with the time
of the refusal, and that document is skipped until loom reports a different `updated`, ten minutes
(`agentDocumentRefusalTTL`) have passed since the refusal, or the worker restarts; then it is asked
again. Loom's 409 covers states that pass (a `Loading` or `Recoverable` session, one being
deleted), so a refusal must not outlive them: a document edited just before a loom restart would
otherwise never be copied. The close's last copy never consults the memory (`copyDocuments` takes
`force`, which the close sets): it asks for every changed document, and a refusal it meets is
remembered all the same. A failure that may pass (an unreachable loom, a 404, a storage or
database error) is not remembered, so the next run tries again.

**Without archive storage** (`s.storage` or the documents repository nil, the case
`AdvanceCloses` refuses), `SyncDocuments` and the close's copy do nothing. The list route answers
from the table as it is (`[]` without the repository), and a body that can't be opened is a
server error.

**The worker task** `loom.documents` (30 s, registered beside `loom.close` in
`api/cmd/worker/main.go`, its own task for `loom.close`'s reason):
`AgentSessionService.SyncDocuments(ctx)` lists the active rows, and for each with a loom session
id reads the session from loom (`s.loom.Session`) and calls `copyDocuments`. It changes nothing
else on the row: state, usage, sync errors and ending a gone session stay `Sync`'s. A session
loom can't be read for is skipped; if loom is unreachable the run stops, as `Sync` does. It stops
starting new reads once a budget has passed (the close's `agentCloseBudget` pattern), and what is
left waits for the next run.

**The close.** `closeCopying`, once every chat is copied and before it moves to `archiving`,
calls `copyDocuments` with the run's session JSON (`closeRun.raw`), bounded by the run's
deadline. Its outcome never changes the step: a refusal (a `Recoverable` session, a loom without
the route) leaves the worker's last copy as the kept one.

### Reading the stored copy

- `GET …/agent-session/documents` (`AgentSessionHandler.ListDocuments`,
  `AgentSessionService.ListDocuments`): the item's sessions that have at least one stored
  document, newest session first, live or ended:

  ```json
  [{"session": {"id": "…", "title": "…", "created_at": "…", "ended_at": null},
    "documents": [{"id": "…", "kind": "design", "path": "docs/superpowers/specs/…-design.md",
                   "title": "…", "loom_updated_at": "…", "updated_at": "…", "cut": false,
                   "bytes": 123456}]}]
  ```

  Documents within a session: `design` before `plan`, then newest `loom_updated_at` first. An
  item with none answers `[]`.
- `GET …/agent-session/documents/{documentId}` (`AgentSessionHandler.StoredDocument`): the stored
  body, streamed from storage as `ArchivedChat` streams a chat. A document that isn't one of this
  item's sessions' is `agent_document_not_found` (404). A row whose object is missing from
  storage is a server error, as it is for an archived chat: the storage layer doesn't tell a
  missing object from a failed read.
- Both need `agentReadRoles` on the item and work whether or not the loom integration is enabled,
  as the archives do: stored documents outlive the setting.

### The web: data

- `Session` (`web/src/api/loomTypes.ts`) gains `flows?: FlowSummary[] | null`, with
  `FlowSummary` copied from loom's `flowSummaryJSON` (`internal/web/flow.go`).
- A pure module, `web/src/utils/agentDocuments.ts` (client-free, under Vitest):
  - `sessionDocuments(loom)`: the documents of a session by the rule in Terms, each
    `{kind, path, title, updated, flowPlan, doc}`.
  - `agentDocumentQueryKey(projectKey, itemNumber, doc, namespace)`:
    `namespacedKey(['agent-document', projectKey, itemNumber, kind, path, updated], namespace)`.
    Rooted outside `projects` and outside `agentSessionQueryKey`, for the mockup's reason
    (`docs/claude/session-written-html.md`, step 3): the broad invalidations there would re-read
    a body of megabytes on every assistant turn and agent mutation. `updated` is in the key, so a
    changed document is a new entry: the tab re-reads it at the session poll that reports the new
    `updated`, with no interval of its own.
  - `storedDocumentQueryKey(documentId, updatedAt, namespace)`, rooted at
    `agent-stored-document`, for the same reason.
- `getAgentDocument`, `listAgentDocuments`, `getStoredAgentDocument` in
  `web/src/api/agentSessions.ts`, and hooks beside `useAgentMockup`:
  - `useAgentDocument`: no refetch interval, no refetch on focus, `staleTime: Infinity`, no retry
    on a keyed 4xx; it reads while its component is mounted.
  - `useAgentDocuments` (the list): keyed under `agentSessionQueryKey(…)` with `'documents'`, so
    the agent mutations' invalidations refresh it. While the item has a live session and the
    Documents tab is open it refetches every 30 s (the worker's interval); otherwise only on
    mount and focus.
  - `useStoredAgentDocument`: `staleTime: Infinity`, no interval.

### The web: drawing a document

`LoomMarkdown` gains a `variant` prop, `'chat'` (the default, today's look, unchanged) or
`'document'`: heading levels 1 to 6 each get their own size, and the body is set at the reading
width the panel or the page gives it. Still elements and text nodes only, never inner HTML.

One component, `AgentDocumentView`, draws a document for both places from `{path, blocks, cut}`
plus a line of facts: the path (the file name, with the full path in the repository's tooltip
component), when `updated` was (its age on the live tab; its date and time, in the user's locale
and timezone, on the item page, as the sketch below shows), and, when `cut`, a notice that the
document was cut to fit.

### The web: beside the chat

`PanelTab` (`web/src/utils/agentPanel.ts`) gains `'design'` and `'plan'`. `PanelFacts` gains
`documents` (from `sessionDocuments` of the held view's `loom`). `panelTabs`: a live session
whose view has carried `loom` has, in this order, Mockup (while it has one), Design (while it has
a design document), Plan (while it has a plan document) and Changes.

```
[ Mockup ] [ Design ] [ Plan ] [ Changes +120 −4 ]            ↻  ⤢  ✕
docs/…/2026-12-13-agent-session-documents-design.md · 2m
# A session's design document and plan in Weaver
…
```

- `selectedTab` is unchanged in what it prefers: the pick while it is among the tabs, else Mockup
  when there is one, else Changes. A document tab shows only when picked.
- `panelOpen` is unchanged: documents don't open the panel. (A session that has written a
  document has changed lines, so with no choice made the panel is open anyway.)
- A picked Design or Plan tab whose document goes away falls back by `selectedTab`'s rule.
- With more than one document of the tab's kind (an epic's plans), a select above the body picks
  one; the default is the newest `updated`. The choice is the body's own state and need not
  outlive the tab's unmount.
- The body (`AgentDocumentBody`) is mounted only while its tab is selected, as the others are. It
  reads through `useAgentDocument` and shows a spinner, the document, or an error:
  `agent_document_unavailable` ("This loom can't serve documents"), `loom_rejected` with loom's
  reason, and the generic line otherwise, each with the strip's reload button still working.
- The strip's reload button, on a document tab, refetches that document's query; its label is
  the document's ("Reload document").
- Widen and hide work as for the other tabs; nothing in `panelForm` or `keepWidened` changes.
- Below `xl`, where the panel sits behind the header's buttons (`AgentItemHeader`'s
  `panelButtons`), a Design button and a Plan button join Mockup and Changes, each shown while
  its document exists and opening the panel on that tab.

### The web: the item page

`WorkItemDetailPage` gains a `documents` tab, between Repositories and Attachments, present only
while `useAgentDocuments` has at least one session. It is a valid `tab` in the page's URL
handling; opened by URL on an item with none, the page falls back to Comments.

```
Comments | Activity | Relations | Repositories | Documents | Attachments | …
  Session: ADEVT-690 Weaver: store and s… · 13 Dec        (a select, only with more than one)
  [ Design ] [ Plan ]
  docs/…/2026-12-13-agent-session-documents-design.md · updated 13 Dec 11:40
  # A session's design document and plan in Weaver
  …
```

`ItemDocuments` (`web/src/components/agent/ItemDocuments.tsx`): a session select when more than
one session has documents (the newest first and selected), a Design / Plan switch showing only
the kinds that session has, a select when a kind has more than one document, then
`AgentDocumentView` over the stored body. A session that is still live says so beside its name
("live: the copy is refreshed as the agent's turns end"). Errors: `agent_document_not_found` and
the generic line.

### Strings

New keys in every locale file (nine): under `agentDocuments.*`, the two tab names, the reload
label, the cut notice, the live note, the pickers' labels and the load-failed line;
`tabs.documents` for the item page's tab; and `errors.<key>` for each new API error key
(`agent_document_unavailable`, `agent_document_unreadable`, `agent_document_invalid`,
`agent_document_not_found`). A word that is the same in English and another language ("Design",
"Plan", "Documents") joins `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts` with its reason.

### Docs

- `docs/ARCHITECTURE.md`, Loom agent sessions: the `document` relay (a loom 404 never ends the
  row), the `loom.documents` task, the table and storage layout, the close's best-effort copy,
  and the two read routes. Its sentence listing which relays end the row on a loom 404 gains the
  document relay among those that don't.
- `api/internal/workers/CLAUDE.md` names the tasks that run slow, budgeted work in a task of
  their own; `loom.documents` joins that list in the commit that registers it, after a check of
  the file's headroom.
- `docs/claude/session-written-html.md` is about HTML and stays as it is. If the work teaches a
  trap worth keeping, it goes in a new guide listed in `docs/claude/INDEX.md`.

## Testing

- **Loom client** (`api/internal/loom/client_test.go`): `FlowDoc` sends `plan` and `doc`, relays
  the body, and maps an invalid body to `ErrInvalidBody`.
- **Handler, at the route** (`api/internal/handler/agent_session_test.go`):
  - `Document`: 200 relays loom's JSON; a viewer may read; a bad `doc` or empty `plan` is 400 and
    loom is not called; loom's 409 is `loom_rejected` with its reason;
    `TestAgentSessionHandler_Document_Loom404LeavesTheSessionLive`.
  - `ListDocuments`: sessions newest first, live and ended, `[]` for none, works with the
    integration off, refused without a read role.
  - `StoredDocument`: streams the stored body; another item's document id is 404.
- **Service** (`api/internal/service`): the documents-of-a-session rule as a table (design stage,
  plan with spec, plan without spec, shared spec across flows, `unreadable`, `flows: null`);
  `copyDocuments` stores a new document, replaces a changed one, skips an unchanged one, keeps a
  vanished one, carries on past a refused one, skips that one until its `updated` changes or ten
  minutes pass (and not on the close's forced copy), and retries next run one that failed on an
  unreachable loom; `SyncDocuments` skips rows
  without a loom id and stops on an unreachable loom; `closeCopying` moves to `archiving` whether
  the document copy worked or not.
- **Repository** (`api/internal/database`): upsert on the unique key, list by session, get by id
  scoped to an item.
- **Vitest**: `agentDocuments.test.ts` (the same table as the service's, and the query keys'
  roots); `agentPanel.test.ts` (the tabs' order and presence, `selectedTab` falling back when a
  picked document tab goes).
- **E2E** against the loom stub (`test/e2e/stubs/loom/server.mjs`), which gains a hook to set a
  session's flows with each document's blocks (`PUT /__stub/sessions/{id}/flows`), reports them
  in `flows`, and answers `GET /api/v1/sessions/{id}/flow/doc`. A new spec,
  `test/e2e/tests/workitems/agents-workspace-documents.spec.ts`: the Design tab shows the
  document's text beside the chat; a changed document shows without a page reload; the item
  page's Documents tab shows the stored copy; after the session is closed, the item page still
  shows it.
- **By hand, against a real loom** (ADEVT-527 asks for it; nothing above was probed live): a
  session that writes a spec and then a plan shows both tabs; the stored copy follows a change;
  a session that is `Paused` at the close's `copying` step still yields its last copy; a plan
  without a `**Spec:**` line shows nothing, as Constraints says.

## Calls I made (for the user to check)

- **Tabs named Design and Plan**, between Mockup and Changes, each present only while loom
  reports that document.
- **Below `xl`, Design and Plan get header buttons** beside Mockup and Changes, so a document is
  one click away in a narrow window too.
- **A document never takes the tab or opens the panel.** You pick the tab when the agent asks for
  a review.
- **The stored copy follows the agent's turns, not its keystrokes**: loom refreshes `flows` when
  a turn ends, and the worker runs every 30 s, so the item page is at most about half a minute
  behind the end of the turn that changed the document.
- **Stored copies are never deleted while the session's row exists**, including a document the
  agent deleted or renamed: the item then shows the old path's last copy beside the new one.
- **Flows that loom reports as unreadable are skipped**, silently.
- **A document loom refuses, or one too large to relay, is not retried until it changes or ten
  minutes pass** (kept in the worker's memory, not the database), so one bad document can't cost a
  large read from loom every 30 s. The close's last copy asks whatever is remembered, since loom's
  409 covers states that pass.
- **The Documents tab sits between Repositories and Attachments** and is absent on an item with
  no stored documents.
- **Stored documents outlive the loom setting**, as archived chats do.
- **The document view uses real heading sizes**; the chat's look is unchanged.
- **The `document` relay accepts only `spec` and `plan`.** ADEVT-689 can widen it for a flow's
  other documents instead of adding a second relay.

## Left to the builder

- The migration's number and the Go names of the model, repository and its mock.
- Whether `SyncDocuments` decodes `flows` from the raw session JSON itself or `loom.SessionState`
  gains the field.
- The budget constant for `loom.documents` and how the run's deadline is passed to
  `copyDocuments`.
- The exact heading sizes and reading width of the `document` variant, in the app's existing
  type scale, light and dark.
- Component boundaries inside `ItemDocuments` and `AgentDocumentBody`, and the shape of the E2E
  stub's hook body.
- Whether the item page's list query runs for every item or only when the loom integration is
  on or the item has ever had a session (it must still show stored documents with the
  integration off).
