# Assistant `@` tags: design

Work item: ADEVT-22 (Agent @ tagging). Follow-up epic: ADEVT-404 (pill-style tags in a rich text input).

## Intent

Typing `@` in the assistant chat box opens an inline search. Picking a result tags a high-level Weaver entity in the message, and the assistant receives a summary of each tagged entity as context on that turn. A tag is a quick way to drag context into the conversation: you name a thing, and the assistant knows what it is and what is going on in it without you pasting details or saying where to look.

The owner's own words: "tag entities such as work items, but also projects, namespaces, repo memories (not specific memories, just something like @loom:memories), essentially any high-level thing that could drag in context." Project tags carry activity as well as setup.

## Goals

- Typing `@` in the assistant input opens an inline search popup, and the results update as you keep typing.
- Choosing a result inserts a tag into the message text and remembers which entity it points to.
- Six kinds of tag: work item, project, namespace, milestone, repository, repository memories.
- When the message is sent, the server resolves each tag, checks the caller may see it, and puts a context block for the tags into the turn, before the user's text.
- Tagged entities show as chips beside the page-context chip before sending, and as links in the sent message in the transcript.
- Works the same in General chats, item chats and the draft item tab (whose first message creates the chat).

## Non-goals

- Pill-style tags in a rich text editor (ADEVT-404).
- Recognising tags typed or pasted by hand: only tags picked from the popup count.
- Queues, teams, saved searches, comments, people and single memory files as tags.
- Sending a tag's context again on later turns. The chat's Claude session keeps it after the turn that tagged it.
- Live updates to the context after sending: it is a snapshot taken at send time.

## Anti-goals (a failure even if it works)

- A tag that silently sends nothing: the user believes the assistant has context it doesn't.
- A context block so large that it crowds out the conversation, or pushes a turn past the runner's 1 MiB request cap.
- A tag that shows the caller an entity the rest of Weaver would hide from them.
- Breaking the `/` skill picker, Enter/Shift+Enter, prefill, or the existing send flows and their E2E specs.

## Constraints (from the code)

- **Only system admins can use the assistant.** `AssistantService.gate` calls `requireAdmin` (`api/internal/service/assistant.go`), and `/assistant` is mounted behind `middleware.RequireAdmin` (`api/cmd/server/main.go`).
  - Search and resolution share **one visibility rule**: what Weaver's global pages show the caller.
    - **Projects, items and milestones:** projects in `ProjectService.ResolveScope`.
    - **Namespaces:** `NamespaceService.ListUserNamespaces`.
    - **Repositories:** the repositories `SourceRepoService.ListAcross` lists over that scope. This is the global Repositories page's rule.
  - All three honour the admin's `hide_non_member_projects` preference. `resolveRepoAccess` alone does not, since it passes any admin, so it is not enough for a repository tag.
  - The rule also keeps the feature correct if the gate is ever relaxed.
- **Project keys are unique only within a namespace** (migration 000040). A tag must carry the namespace and project key together; `AssistantProjects.GetByKey` takes a bare key, which is ambiguous.
- **Nothing caps the total turn text.** `assistantMaxText` (16 KiB) applies to the user's typed text only, and the runner reads at most 1 MiB per turn (`maxTurnBody`, `api/internal/assistant/runner/server.go`). The tag block needs its own caps (below). The send route's body is capped at 64 KiB (`assistantMaxBody`), which the tag refs ride inside.
- **Weaver has no prefix search.** Every FTS query uses `plainto_tsquery` (whole words), and `GET /search` scopes by membership only, so it skips projects an admin isn't a member of. The popup needs a new search.
- **There is no project-wide activity query.** `work_item_events` has no `project_id` column and no index on `created_at` alone (`idx_events_work_item (work_item_id, created_at)`, `idx_events_type (event_type, created_at)`). Activity needs a new repository query that joins `work_items`. Comments live in their own table, and a `comment_added` event points to the comment.
- **Status-category counts** come from the `work_item_categories` view (`todo`, `in_progress`, `done`, `cancelled`). Milestone progress counts by `resolved_at` (`MilestoneRepository.attachProgress`), not by category.
- **The memory index already exists.** `MemoryService.List` returns the generated MEMORY.md (`buildMemoryIndex`: one `- [name](path) — description` line per file, capped at 200 lines and 25,000 bytes) and checks read access itself.
- Repository pages live under a project: `/:ns/projects/:key/repositories/:repoId` and `…/memories`.
- Repo rules that bite here:
  - Adding `assistant.Event` fields is **not** part of this change; the wire change is the send request and the stored message only.
  - UI strings go in every locale.
  - Keyed errors use stable snake_case keys.
  - Times are UTC in the API and in the context block.
  - Handler tests go at the entry point.

## Approaches considered

All three share the server-side context block and a new search endpoint. Two other options were dropped:
- **Building context in the browser:** many requests, no activity endpoint to call, and a block the server cannot vouch for.
- **A pointer-only tag** (the assistant fetches everything itself): it works against the point of the feature, which is to have the context there up front.

| | Approach | Trade-off |
|---|---|---|
| **A (chosen)** | Plain-text tags in the existing textarea; the box keeps a list of picked refs and sends those whose tag text is still in the message. Chips show what will be sent. | Smallest change: it reuses the `/` picker's pattern and keeps the textarea and its E2E specs. A tag is just text: edit one character and it stops counting (its chip disappears). Hand-typed tags don't count. |
| B | The server parses tags out of the text: `@ADEVT-22`, or `@personal/ADEVT-22` when the key is ambiguous. | Hand-typed and pasted tags work, and nothing extra is sent. But tags are sometimes longer, and a token grammar must be kept in step between Go and TypeScript. |
| C | A rich text editor with atomic pill tags. | Cleanest to use. But it needs a new dependency and a rebuild of the `/` picker, keyboard handling, prefill and the E2E selectors: biggest and riskiest. Split out as epic ADEVT-404. |

The owner chose A, and asked for C as a follow-up epic (ADEVT-404). A can grow B's hand-typed parsing later without changing the wire format.

## Design

### 1. Tag refs (wire format)

A tag ref identifies one entity. Kinds and their fields:

| `kind` | Fields | Inserted label |
|---|---|---|
| `work_item` | `namespace`, `project_key`, `number` | `@ADEVT-22` |
| `project` | `namespace`, `project_key` | `@ADEVT` |
| `namespace` | `namespace` | `@personal` |
| `milestone` | `namespace`, `project_key`, `milestone_id` (UUID) | `@ADEVT:<milestone name>` |
| `repository` | `repository_id` (UUID) | `@<repo name>` |
| `memories` | `repository_id` (UUID) | `@<repo name>:memories` |

`namespace` is a slug, as everywhere else in the API except `portal_projects`. Labels are what the popup inserts into the text; the server never parses them.

The server qualifies a label with its namespace when the bare label would be ambiguous among what the caller can see. That covers a project key in more than one visible namespace (`@personal/ADEVT-22`, `@personal/ADEVT`, `@personal/ADEVT:<milestone>`), and a repository name in more than one (`@aidan/weaver`, `@aidan/weaver:memories`). Labels can still collide across kinds, say a namespace and a repository both called `weaver`; section 3's one-label-one-ref rule handles that.

### 2. Search endpoint for the popup

`GET /api/v1/assistant/tags?q=<text>&namespace=<slug>&project=<key>`, in the existing admin-only `/assistant` route group. `namespace` and `project` are the chat's context (the item chat's item, else the page context) and only affect ranking. It returns `{ "data": [TagResult…] }`, where:

```
TagResult {
  kind, label,          // label as inserted, e.g. "@ADEVT-22"
  title,                // e.g. the item's title, the project's name
  subtitle?,            // e.g. "personal · In Progress", "aidan/weaver"
  path?,                // in-app path, for the chip and the transcript link
  ref                   // the tag ref of section 1
}
```

Matching is by prefix, so results narrow as you type:
- **Work items:** the query matches the start of any word in the title, or a display-ID prefix. `ADEVT-2` finds ADEVT-2, ADEVT-20…29, ADEVT-200…; a bare number matches item numbers in the context project.
- **Projects:** key or name prefix.
- **Namespaces:** slug or name prefix.
- **Milestones:** name prefix.
- **Repositories:** name or full-name prefix. Each matching repository yields two results, the repository and its memories. The memories result is offered only when the repository has memory files.

Rules for the result list:
- **Scope:** the visibility rule under Constraints.
  - Projects from `ProjectService.ResolveScope` with an empty query, and their items and milestones.
  - The caller's namespaces from `NamespaceService.ListUserNamespaces`.
  - The repositories `SourceRepoService.ListAcross` lists over that scope.
- **Ranking:** exact matches first (an exact key or display ID), then the context project's entities, then the rest by most recently updated. Projects, namespaces and repositories carry no update time in the scope, so after exact and context matches they sort by namespace slug and then key or name.
- **Limits:** up to 8 work items and up to 5 of each other kind. Deleted rows are excluded (`deleted_at IS NULL`).
- **Empty query** (a bare `@`): the context project, its namespace, and the context project's 8 most recently updated items. With no context project, the 8 most recently updated items in scope.

The mechanism is the builder's choice: `to_tsquery('simple', '<word>:*')` on `search_vector` for item titles (it uses the GIN index), and `ILIKE '<q>%'` for the small tables are the obvious fits. Escape the query so tsquery operators and `%`/`_` in user input are literals.

### 3. The popup (web)

- **Trigger:** the popup opens when the text between an `@` and the caret contains no whitespace (at most 64 characters), and that `@` is at the start of the text or follows whitespace or `(`. So `name@example.com` never opens it. The `/` skill picker keeps its own rule (a `/` at the start of the text). The two can't both be open, because a `/` token has no `@`.
- **Behaviour:** it mirrors `SkillPicker`:
  - a listbox above the box, grouped by kind with headings: work items, projects, milestones, namespaces, repositories, memories; a kind holding a row whose label is exactly what was typed (ignoring case and a namespace qualifier) comes first, so `@weaver` leads with the weaver repository rather than the items that mention it
  - arrow keys move, Enter or Tab picks, Escape dismisses until the text changes
  - a press outside closes it
  - the textarea keeps focus
- **Requests:** a query runs about 150 ms after the last keystroke, and an older response never replaces a newer one. A loading row shows while the first response is pending; "No matches" shows on an empty result. A failed request shows the error in the popup through `getLocalizedError`.
- **Rows:** each shows the kind's icon, the label, the title, and the subtitle.
- **Picking** replaces `@<query>` with `<label> ` and puts the caret after the space. It adds the result to the box's list of tags.
  - **One label maps to one ref.** A pick replaces any earlier pick with the same label, so the last pick wins, and the chip shows that entity's title. This way two refs can never hide behind one label in the text, the chips or the transcript.
- **Chips:** a tag counts while its label occurs in the text followed by the end of the text or a character other than a letter, digit, `-`, `_`, `:` or `/`. That stops `@ADEVT` from counting inside `@ADEVT-22`, and `@personal` inside `@personal/ADEVT-22`. A full stop still ends a tag, so "see @ADEVT-22." counts. Counted tags show as read-only chips beside the page-context chip; deleting a tag's text removes its chip.
- **Sending** sends the counted tags, in the order their labels first appear. A send that succeeds clears the list along with the text. A prefill replaces the list with an empty one.
- **Shared helpers:** the trigger rule, the label rule, picking and the counted-tags filter are pure helpers in a client-free module beside `assistantSkills.ts`, unit-tested like `pickerQuery` and `applySkillPick`.

### 4. Sending tags

- The send body gains `tags?: TagRef[]` (`POST /assistant/conversation/messages` and `POST /assistant/conversations/{id}/messages`). It is optional, so older clients are unaffected.
- `AssistantService.Send` gains a `tags` parameter. Validation runs before the turn is claimed (like `invokedSkill`), so a bad tag touches neither the runner nor the transcript:
  - **More than 10 tags:** 400, keyed `assistant_tags_too_many` (param `max`).
  - **Unknown kind or malformed fields** (bad slug, non-positive number, non-UUID ID): 400, keyed `assistant_tag_invalid`.
  - **An entity that doesn't exist or the caller may not see:** 400, keyed `assistant_tag_unavailable` (param `tag`, the label the server rebuilds from the ref). The box keeps its text (as on any failed send), and the error names the tag. Telling the user beats sending a message whose context silently went missing.
  - **Duplicate refs** are collapsed.
- The web passes `tags` through `AssistantInput.onSend`, `AssistantPanel.doSend` (both the draft-tab path and the normal path), `useSendAssistantMessage` and `sendAssistantMessage`. The optimistic user item carries the tags too, so its links appear at once.
- **Retry resends the tags.**
  - Today the panel's Retry calls `doSend(lastUserText)` (`AssistantPanel.tsx`), with `lastUserText` rebuilt from the transcript's text only.
  - It must rebuild the last user message's text and its stored `tags` together, and send both. The server then resolves the refs again.
  - Otherwise a retried message keeps `@ADEVT-22` in its text and silently loses its context.
- **The draft item tab:** a tag rejected on the draft tab's first message fails after `createItemChat` has already created the item chat. That is how any failed first send behaves today, and it stays that way: the tab becomes a real chat, and the text and tags stay in the box for another try.

### 5. The context block

`Send` joins the parts in this order: skill block, page preamble, tag block, user text. The tag block looks like this:

```
[Weaver tagged context: entities the user tagged in this message]
### Work item ADEVT-22: Agent @ tagging
…
### Project ADEVT (personal)
…
[End tagged context]
```

**What each kind contains.** Every section starts with the entity's link (built with `weburl`) and the IDs Weaver's MCP tools take.

- **Work item:**
  - display ID, title and namespace
  - type, status (with category), priority, assignee, milestone, labels, due date
  - description, cut at 2,000 characters with a marker saying it was cut
- **Project:**
  - name, key, namespace, description and linked repositories
  - counts by status category
  - **items in progress:** up to 20, with ID, title and assignee
  - **open milestones:** name, due date, and closed/total item counts
  - **recent activity:** the latest 25 events from the last 14 days, newest first. Each event shows when (UTC), who (user or API key name), which item, and what happened, phrased per event type: created, status from→to, assigned/unassigned, comment added, and so on. Events of other types may be phrased generically. Internal events are included, since the caller is an admin. Comment bodies are not included.
- **Namespace:** name and slug, and its projects (up to 50) with each one's key, name, open count and in-progress count.
- **Milestone:**
  - name, project, status and due date
  - description, cut at 1,000 characters
  - closed/total item counts
- **Repository:**
  - name, full name, namespace, description, default branch and URL
  - `repository_id`, for `search_repository_code` and `read_repository_file`
  - the projects it is linked to
- **Memories:**
  - the repository's name, namespace and `repository_id`, and how many memory files it has
  - the MEMORY.md index from `MemoryService.List`, cut at 8 KiB on a whole line, with a note that the rest can be found with `search_memories` and opened with `read_memory`

**Size and safety:**
- **Size budget:** the whole tag block is capped at 32 KiB. Sections are rendered in tag order. A section that would cross the budget is replaced by a one-line reference (kind, label, link and IDs) that says its details were left out for size.
- **Safety:** text that people wrote is cleaned so it cannot close the block or forge another one. That covers titles, names, descriptions, the memory index and event values. Single-line fields reuse `cleanText`; multi-line text keeps its newlines but must not be able to produce the block's start or end marker lines.

### 6. The transcript

- The stored user message gains `tags` beside `skill`: `{"text": …, "skill": …, "tags": [{kind, label, path?, ref}]}`.
- `AssistantMessageContent` and `TranscriptItem` gain `tags`.
- In the user bubble, each occurrence of a stored tag's label in the text renders as an in-app link to its `path`, by the same counting rule as the chips. The rest of the text stays plain.
- A stored tag with no `path` stays plain text: for example, a repository linked to no project, or a repository the assistant's caller reaches only through its namespace.
- **A repository's or memories tag's `path`** goes through one of the projects the repository is linked to:
  - the context project, if it is one of them;
  - otherwise the first linked project in the caller's scope, ordered by namespace slug and then project key.
  
  The search result carries the path and the transcript stores it, so it stays fixed after sending.

### 7. Where the code goes

- **Service:** a tag resolver and renderer (search, validate, resolve, render) as its own service type, injected into `AssistantService` through a narrow interface declared in `service`. This keeps `assistant.go` from growing, and lets `Send`'s tests mock it.
- **Repository:** new queries for:
  - the prefix searches
  - category counts per project
  - project activity, which joins `work_item_events` to `work_items` and filters `wi.project_id`, `wi.deleted_at IS NULL` and the 14-day window
  
  The builder decides whether the activity query needs a new index after checking its plan on a realistic table.
- **Wiring:** `api/cmd/server/main.go` wires the new collaborators. `MemoryService` is built inline today, so it needs a variable.
- **E2E stub:** `test/e2e/stubs/assistant/server.mjs` learns to skip the tag block when it matches trigger words, the way it skips the skill block and the page preamble.

### 8. Tests

- **Go:**
  - handler tests for `GET /assistant/tags` and for sends with tags, covering valid, too many, invalid and unavailable
  - service tests for resolution and rendering of each kind, the size budget, cleaning, and ranking
  - repository tests in the package's existing style for the new queries
- **Web:** Vitest for the pure helpers: the trigger rule, picking, the label-counting rule, and splitting text into links.
- **E2E:** one spec that:
  1. types `@` and a word, and sees results narrow
  2. picks a work item and sees the chip
  3. sends the message
  4. reads `/__stub/turns` and asserts the turn holds the tag block with the item's title before the user's text
  5. checks the sent bubble links the tag

  It also checks that a project tag's block carries its activity section.

## Calls made without the owner (marked as mine)

- Search scope and ranking: everything visible, context project first, with the limits above.
- Only picked tags count; a tag typed by hand stays plain text.
- Context is sent once, on the tagging turn.
- Activity window and sizes: 25 events, 14 days, 20 in-progress items, 50 namespace projects, and 10 open milestones (soonest due first). A namespace's "open" count is its projects' to-do count.
- Description cuts (2,000 and 1,000 characters), the memory index cut (8 KiB), the 32 KiB block budget, and the maximum of 10 tags.
- An unavailable tag fails the send with a keyed error rather than sending without it.
- Chips are read-only: deleting a tag's text removes its chip, and chips have no ×.
- The popup's query stops at whitespace, so multi-word title queries match on one word.
- Milestone labels are `@KEY:<name>`; repository labels use the repository's name.
- The following were settled after the builder check:
  - Retry resends a message's tags.
  - A label ambiguous among what the caller sees gets its namespace (`@personal/ADEVT-22`), and one label maps to one ref, with the last pick winning.
  - Search and resolution share one visibility rule (the global pages' rule), so `hide_non_member_projects` applies to every kind of tag.
  - A tag rejected on the draft tab's first message leaves the created chat, as any failed first send does.
  - A repository linked to several projects is linked through the context project, else the first by namespace slug and key.

## Left to the builder

- The SQL for each prefix search, and whether the activity query needs an index.
- How each event type is phrased in the activity list.
- The icons per kind, and the exact chip and popup styling, within the existing `SkillPicker` and `ContextChip` look.
- Where the new endpoint and resolver sit in `docs/ARCHITECTURE.md`.
