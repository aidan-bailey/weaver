---
status: draft
item: ADEVT-479
---

# MCP tool set redesign (ADEVT-479)

## Intent

Weaver's assistant makes far more tool calls than its work needs. The cause is the shape of the
tools, not the model: Weaver's MCP server (`mcp/`) has one tool per REST endpoint, so every fact
and every changed item costs the model a full round trip. This design replaces the server's 76
tools with 21 broader ones, in one release, so that a request takes a few calls instead of
dozens.

The assistant, the loom agent sessions Weaver starts, Claude Code sessions and the Claude Desktop
bundle all run the same server, so all four get the new set.

## Audit: the surface today

### One surface, three gates

- The in-app assistant is headless Claude Code with `mcp/` as its only tool source
  (`api/internal/assistant/runner/args.go`). Of the 76 tools it runs 33 freely
  (`assistant.ReadOnlyTools`, `api/internal/assistant/types.go`), asks before 39, and is denied 4
  (`assistant.DisallowedTools`). One tool, `semantic_search`, is registered only for it
  (`WEAVER_ASSISTANT=1`).
- A loom agent session gets the server with a read+write key for the bot user and every tool
  (`api/internal/service/agent_session.go`). Weaver applies no allow or deny list; one line of
  the agent's prompt ("comment only") is the only limit.
- Claude Code sessions and the Desktop bundle (`mcpb/`) get 75 tools.

### Cost

- The 76 definitions are 48,446 bytes of JSON (about 12k tokens) in every session.
- Every tool carries the same annotations, `readOnlyHint: false` and `destructiveHint: true`,
  `whoami` included, so no client can tell a read from a write. The assistant's read list is
  kept by hand in another Go module.

### What the assistant's transcripts show

`assistant_messages` on the owner's instance, 2026-12-03 to 2026-12-09: 50 conversations, 169
user messages, 1,634 tool calls.

- Calls per user message: mean 9.7, median 5, 90th percentile 20, maximum 208.
- Only 5 of 215 `get_work_item` calls re-read an item, and 19 calls failed. The model is neither
  looping nor fumbling; it is making the calls the tools require.

| Where the calls go | Share | Why |
|---|---|---|
| Reading code | 37% | One file or one search per call, one repository at a time; 85 of the 149 messages that used a tool read code, about 7 code calls each |
| Changes, one item per call | 29% | No tool takes a list: one message made 177 `link_sub_item` calls, another 28 `update_work_item`; `create_relation` repeated in 11 messages, up to 17 times |
| Reading items | 22% | `get_work_item` leaves out comments, relations, sub-items and linked repositories; one message fetched 42 items one by one |
| Lookups before real work | 6% | `set_namespace`, then `list_project_repositories` for a repository's UUID, in nearly every item chat |
| Listing items | 3% | The list hides assignee, milestone and repositories; one message re-ran it 29 times with different filters to work them out |

### Hidden requests and state

- 28 tools find an item's namespace with a search request on every call
  (`getClientForDisplayID`, `mcp/tools.go`), skipped only after `set_namespace`. When the display
  ID exists in two namespaces the tool answers with a request to call `set_namespace`.
- `set_namespace` sets a process-wide variable. A later call for an item in another namespace
  then looks in the wrong one.
- `milestoneNameCache` is keyed by project key alone and never invalidated.

### Defects found

- `list_work_items` documents `assignee` as taking an email; the API accepts only `me`,
  `unassigned` or a UUID and answers 400.
- `get_work_item` prints the assignee as a UUID. `list_comments` shows no author.
  `list_time_entries` prints the user as a UUID.
- `list_work_items` exposes no cursor, and the API caps a page at 100, so results past the
  first 100 of a filter cannot be reached.
- The API accepts fields the tools cannot set: on create `assignee_id`, `status`, `parent_id`,
  `queue_id`, `milestone_id`; on update `parent_id`, `queue_id`; on list `sort`, `order`,
  `label`, `queue`, `cursor`.
- `list_inbox` takes `include_completed` as a string and only `"true"` works.
- A successful result over 50,000 characters is saved by Claude Code to a file and replaced with
  its path. The assistant runs with no file tools (`--tools ""`), so such a result is lost to
  it. `read_repository_file` can return up to 512 KiB.
- `mcp/mcp` is an 11 MB binary committed by accident on 2026-11-28, stale, referenced by
  nothing.

### Gaps (API features with no tool)

Watchers, description revisions, saved searches, teams and on-call, SLA targets, escalation
lists, queue categories, project workflows and type-workflows, invites, agent sessions,
namespace management, assistant skills, memory writes, user preferences. These stay out of this
design (see Non-goals) and become follow-up items.

## Goals

- Replace the 76 tools with the 21 below, with no old name left.
- Any tool that takes one item, file, relation or comment takes a list.
- No session state: `set_namespace` goes, and a call names what it acts on.
- One call returns what the next step needs: names with the reference to pass back, never a
  bare UUID where a name exists.
- No result the assistant cannot read: every result stays under a fixed size and says how to
  fetch what it left out.
- Reads and changes are told apart by tool name, and the one tool that destroys content can be
  gated on its own.
- The defects above are fixed.

### Targets

Measured the same way after the switch (the query is under "Measuring"):

| Measure | Today | Target |
|---|---|---|
| Tool definitions, full set | 48,446 bytes | at most 24,000 bytes (half) |
| Calls per user message, mean | 9.7 | at most 5 |
| Calls per user message, 90th percentile | 20 | at most 10 |
| First message of an item chat | 6 calls before any work | 1 |

## Non-goals

- Tools for the gaps listed above. The new set covers what today's covers, plus the fields the
  API already accepts.
- New bulk API endpoints. A batch runs through the existing endpoints inside the MCP server.
- The remote MCP server and OAuth authorization server (`docs/specs/remote_mcp.md`,
  `docs/specs/oauth.md`).
- Changes to RBAC, to what an API key may do, or to the approval flow beyond the two changes
  under "Approval".
- A tool that runs model-written scripts.
- Old tool names kept as aliases. (Decided by the owner: nobody else uses the server.)

## Anti-goals

- A tool that both reads and changes. Claude Code allows tools by name, and the assistant's
  approval and the web app's refresh rule depend on it.
- A batch whose approval card does not show what it will change.
- A namespace chosen by guessing when a reference is ambiguous.
- A result over the size limit, which the assistant silently cannot read.
- Anything in the MCP server that widens or filters what the caller's key can do. Every tool
  calls the API with that key and nothing else.

## Approaches

1. **Widen the existing 76 tools.** Optional list parameters and fuller results on the current
   names. Nothing breaks and it can ship in pieces, but definitions grow past 48 KB, the sprawl
   and redundancy stay, and the model can still pick the one-at-a-time form.
2. **Replace the set with about 20 broader tools (picked).** The largest cut in calls and in the
   fixed definition cost, one way to do each thing, and the session state and annotation
   problems fixed in the same pass. It breaks every prompt, list and test that names a tool, and
   it is one large rewrite.
3. **Assistant only: put the item's comments, relations and repositories in the chat's opening
   context.** The smallest change, but it removes only the opening lookups (about 10 to 15% of
   calls), costs tokens on every message, and does nothing for loom agents.

The owner picked 2, with a clean switch: the old names go in one release and every place that
names a tool changes with them.

## Design

### Shared rules

**References.** A tool takes names, not UUIDs.

- Item: `KEY-N` or `namespace/KEY-N`. Project: `KEY` or `namespace/KEY`. The namespace part is a
  slug, `default`, or `d` (the web app's spelling of the default namespace).
- A bare key resolves against the projects the caller can see (`GET /api/v1/projects`, which
  spans namespaces). One match: use it. Several: use the one in `WEAVER_NAMESPACE` when that is
  set and among them; otherwise fail with the qualified candidates. The assistant runner stops
  setting `WEAVER_NAMESPACE` (a General chat moves between namespaces); agent sessions keep it.
- User: email, exact display name, `me`, or UUID. Milestone and queue: name within the project,
  or UUID. Repository: name, full name (`owner/name`), or UUID. Status: name.
- A name that matches nothing, or more than one thing, fails with the candidates. No tool acts
  on a guess.
- Results print each thing with a reference that can be passed straight back, qualified with the
  namespace when the key exists in more than one visible namespace.
- Name lookups may be cached in the process for at most 60 seconds, keyed by namespace and
  project. A write whose name misses the cache refetches before failing. Nothing else is kept
  between calls.

**Batches.** A call acts on at most 200 targets in total, counted across nested lists (an
`update_items` call's targets are the items of all its elements together). A call over the limit
is refused before anything runs, with a message to split it.

- Reads run in parallel, at most 8 requests at once.
- Writes run in order, one API request per element, through today's endpoints. A failed element
  does not stop the rest, except that an element depending on a failed one (a child of an item
  that was not created) is skipped.
- The result has one line per element: what changed, or why it failed, with the API's message.
  The call is an MCP error only when no element succeeded. Nothing is rolled back, and each write
  tool's description says so.

**Result size.** A result is at most 40,000 characters, under Claude Code's 50,000-character
save-to-file threshold. When the content does not fit, the tool returns what does and ends with
exactly what was left out and the call that returns it: the remaining item references, a cursor,
or a `start_line`.

**Annotations.** Read tools set `readOnlyHint: true`. Write tools set `destructiveHint: false`,
except `delete`. `idempotentHint` is set per tool. `openWorldHint` is `false` throughout.

**Naming.** A read tool's name starts with `get_`, `find_`, `read_` or `search_`. No other tool's
name may.

**Errors.** An error says what would work: the statuses reachable from the item's current one,
the candidates for an ambiguous name, the role the route needs.

### The tools

Parameters marked `*` are required. Every `item`, `project`, `user`, `milestone`, `queue` and
`repository` value follows the reference rules.

#### Read tools

**`get_items`** replaces `get_work_item`, `list_comments`, `list_relations`, `list_sub_items`,
`list_events`, `list_attachments`, `list_time_entries`.

- `items*`: list of item references.
- `include`: any of `comments`, `relations`, `sub_items`, `repositories`, `history`,
  `attachments`, `time`. Default: the first four.
- Each item prints every field the API returns that has a value (reporter, queue, estimate and
  complexity included), assignee and reporter by name, then the included sections. Comments
  print author, time, internal flag and ID. Sub-items print reference, title, status, assignee.
  Repositories print name and default branch.
- When the result would pass the size limit: descriptions and the newest comments are kept
  first, older comments are counted and left out, and items that did not fit are named at the
  end.

**`find_items`** replaces `list_work_items`, `semantic_search`, `list_inbox`, `inbox_count`.

- Filters: `project` or `namespace`; `status`; `status_category`; `priority`; `type`; `assignee`
  (a user reference or `unassigned`); `milestone` (name or `none`); `repositories` (names or
  `none`); `label`; `queue`; `parent`; `has_parent`; `has_sub_items`; `dependency` (`blocked` or
  `ready`); `text` (keyword).
- `inbox: true` lists the caller's inbox in inbox order; only `text` and `include_completed`
  combine with it.
- `sort`, `order`, `limit` (default 50, at most 100), `cursor`.
- `detail`: `brief` (default) prints one line per item with reference, type, title, status,
  priority, assignee, milestone, labels, parent, sub-item progress, blocked flag, repositories
  and due date. `full` adds descriptions, within the size limit.
- The result ends with the total and, when there is more, the cursor.
- `query` searches by meaning through `/api/v1/search`, as `semantic_search` does today: semantic
  hits, then the keyword hits they missed, each labelled, and hits that are comments, projects,
  milestones, queues, teams or attachments are returned as such. It combines only with
  `project`, `namespace`, `kinds` and `limit`; given with any other filter the tool fails and
  points at `text`. The `query` parameter exists only in the assistant tool set, keeping the
  ruling of ADEVT-369.

**`get_projects`** replaces `list_namespaces`, `list_projects`, `get_project`, `list_statuses`,
`list_members`, `list_milestones`, `get_milestone`, `list_queues`, `get_queue`,
`list_project_repositories`.

- `projects`: list of project references. Without it: every namespace and project the caller
  can see, one line each with open and in-progress counts.
- `include`: any of `statuses`, `milestones`, `repositories`, `members`, `queues`. Default: the
  first three.
- Statuses print with category. Milestones print name, status, due date and progress.
  Repositories print name, full name, URL and default branch. Members print name, email and
  role.

**`read_code`** replaces `read_repository_file`, `list_repository_files`,
`list_repository_branches`.

- `repository*`, `ref` (default: the default branch).
- `paths*`: list of `{path, start_line, end_line}`. A path that is a directory returns its
  listing, and `recursive: true` on that element lists everything under it.
- `branches: true` returns the branches and tags in place of file content.
- Files print with line numbers, the commit and the mirror's last sync, as today. The size limit
  is shared across the paths in order; a file cut short ends with the `start_line` that
  continues it, and paths not reached are named.

**`search_code`** replaces `search_repository_code`.

- `queries*`: list of patterns. `regex`, `ignore_case`, `path`, `ref`.
- `repositories` (list) or `project` (every repository of that project). One of the two.
- `context`: lines of context around each match, 0 to 5, default 2.
- Results are grouped by repository, then file. The API's caps (200 matches, 20 per file) apply
  per query and repository; the size limit applies to the whole result, and what was cut is
  named.

**`find_memories`** replaces `search_memories`, `read_memory`.

- `query`, `repository`, `limit`: search as today, then print the matching memory files in
  full, best first, until the size limit; the rest are listed by path.
- `paths` or `version_ids` (with `repository*`): read those in full.

**`get_workflows`** replaces `list_workflows`, `get_workflow`, `list_transition_actions`.

- Without arguments: every workflow with its statuses.
- `workflows`: names or IDs; each prints statuses, transitions and each transition's actions
  with their prompts, and the action rules.
- These routes need a system admin. A 403 is reported as that.

**`find_users`** replaces `search_users`, `whoami`.

- `query`: name or email fragment. Without it: the caller (name, email, role, instance URL).

#### Write tools

**`create_items`** replaces `create_work_item`, `create_sub_item`.

- `items*`: list of `{project*, title*, type, priority, description, labels, due_date,
  assignee, status, milestone, queue, parent, repositories, relations, ref}`.
- `relations` is a list of `{type, target}`.
- `ref` is a label for this element. A later element's `parent` or relation `target` may name
  it as `$label`, so a parent and its children, or items that block one another, are created in
  one call.
- A relation or repository link that fails after its item was created is reported on that
  element's line; the item stays.

**`update_items`** replaces `update_work_item`, `link_sub_item`, `unlink_sub_item`,
`reorder_sub_items`, `link_repository`, `unlink_repository`, `add_to_inbox`,
`remove_from_inbox`, `reorder_inbox`, `clear_completed_inbox`.

- `updates*`: list of `{items*, ...fields}`: each element applies its fields to every item it
  names, so one element covers "the same change to many items" and several elements cover
  different changes.
- Fields: `title`, `type`, `status`, `priority`, `description`, `assignee` (or `none`),
  `labels`, `add_labels`, `remove_labels`, `due_date` (or `none`), `milestone` (or `none`),
  `queue` (or `none`), `estimate_minutes`, `parent` (an item reference or `none`; it replaces
  any current parent), `add_repositories`, `remove_repositories`, `sub_item_order` (the item's
  children in their new order), `inbox` (`add` or `remove`), `inbox_position`.
- An empty string clears `description`.
- Clearing the completed items from the inbox is `find_items` with `inbox` and
  `include_completed`, then `update_items` with `inbox: remove`.
- A status change is not a browser action, so it never runs a transition's agentic actions
  (`UpdateWorkItemInput.RunTransitionActions` stays unset).

**`add_comments`** replaces `add_comment`, `update_comment`.

- `comments`: list of `{item*, body*, internal}`.
- `edits`: list of `{item*, comment_id*, body*}`.

**`relate_items`** replaces `create_relation`, `delete_relation`.

- `add`, `remove`: lists of `{from*, type*, to*}`, with the relation types of today.

**`split_item`** replaces `split_work_item`, unchanged apart from the reference rules.

**`log_time`** replaces `log_time`, `update_time_entry`.

- `entries`: list of `{item*, minutes*, started_at, description}`.
- `edits`: list of `{item*, entry_id*, minutes, started_at, description}`.

**`update_project`** replaces `create_project`, `update_project`, `add_member`,
`update_member_role`, `remove_member`, `create_milestone`, `update_milestone`, `create_queue`,
`update_queue`.

- `project*`, or `create: {namespace, key*, name*}` for a new one.
- `name`, `description`.
- `members`: list of `{user*, role}` or `{user*, remove: true}`.
- `milestones`: list of `{milestone, name, description, due_date, status}`; an element naming an
  existing milestone changes it, otherwise it creates one.
- `queues`: the same shape, with the queue fields of today.

**`save_transition_actions`** replaces `create_transition_action`, `update_transition_action`,
`reorder_transition_actions`.

- `workflow*`, `transition*`.
- `actions`: list of the action fields of today; an element with `id` changes that action, one
  without creates it.
- `order`: the transition's action IDs in their new order.
- The prompt grammar sentence in its description stays in step with the server, as
  `api/CLAUDE.md` requires for today's tools.

#### The delete tool

**`delete`** replaces `delete_work_item`, `delete_comment`, `delete_attachment`,
`delete_time_entry`, `delete_milestone`, `delete_queue`, `delete_project`,
`delete_transition_action`.

- `kind*`: one of `item`, `comment`, `attachment`, `time_entry`, `milestone`, `queue`,
  `project`, `transition_action`. One kind per call, so an approval card reads plainly.
- `targets*`: list, each identified the way its kind needs (an item reference; an item
  reference and a comment ID; a project and a milestone).
- `destructiveHint: true`.
- Removing a link (a parent, a repository link, a relation, a member, an inbox entry) destroys
  no content and stays in the write tools.

#### Local tools

`login`, `logout`, `upload_attachment`, `download_attachment` keep their names and behaviour;
the attachment tools take item references by the shared rules.

### Tool sets

`WEAVER_TOOLSET` selects what the server registers. It replaces `WEAVER_ASSISTANT` and
`assistant.DisallowedTools`. An unknown value stops the server at start.

| Set | Who | Tools |
|---|---|---|
| `full` (default) | Claude Code sessions, the Desktop bundle | all 21 |
| `assistant` | the in-app assistant | 17: everything but the four local tools; `find_items` has `query` |
| `agent` | loom agent sessions | 15: no `delete`, `update_project`, `save_transition_actions`, `get_workflows`, `login`, `logout` |

`agent_session.go` adds `WEAVER_TOOLSET=agent` to the server's env. The owner approved taking
`delete` and `update_project` from agents; taking the two workflow tools as well is the
designer's call (an agent that edits the actions that start agents is a loop nobody asked for).

### Approval (assistant)

- `assistant.ReadOnlyTools` becomes the eight read tools. Every other tool asks, as today.
- **"Approve for this chat" never covers `delete`.** `Manager.RequestApproval`
  (`api/internal/assistant/runner/manager.go`) skips the `approveAll` shortcut for it, so each
  delete shows its card.
- `Summarize` (`api/internal/assistant/runner/summary.go`) states the size of a batch: the
  tool, the number of targets and the fields set (`update_items: 177 items, parent`).
- **A batch is never approved from a summary alone.** An approval's input is dropped past
  128 KiB (`approvalInputMaxBytes`, `manager.go`), and the card then has only the summary. When
  that happens to a call with more than one target, the runner denies it without asking, with a
  message telling the model to split the call. A call with one target keeps today's behaviour:
  the summary names the one thing it changes.
- The panel draws a batch's input as a list, one row per element, for every write tool and for
  `delete`. The transition-action card (`web/src/utils/transitionActionApproval.ts`,
  `TransitionActionApproval.tsx`) moves to `save_transition_actions` and its input shape.
- `web/src/utils/assistantRefresh.ts` takes the read prefixes from the naming rule.

### One list of tools, checked on three sides

`mcp/toolset.json` is checked in: each tool's name, its kind (`read`, `write`, `delete`,
`local`) and the sets it belongs to. Tests hold everything else to it:

- `mcp/`: each set registers exactly its tools; annotations and the name prefix match the kind.
- `api/`: `assistant.ReadOnlyTools` equals the read tools of the assistant set; every tool a
  prompt template names exists in the set that prompt goes to (the assistant's prompt against
  `assistant`; the agent, wrap-up and transition prompts against `agent`).
- `web/`: the read prefixes classify every tool as the file does; the transition card's tool
  exists.

The `api/` and `web/` tests read the file by relative path, since `mcp/` is its own Go module.
This turns today's hand-kept lists into enforced ones. A further `mcp/` test holds the full
set's definitions to 24,000 bytes.

Until the switch, the file lists only the new tools, and the `mcp/` tests check that each listed
tool is registered in its sets with the right annotations and prefix. The checks that nothing
else is registered, the definition size, and the `api/` and `web/` tests arrive with stage 5.
`WEAVER_TOOLSET` exists from stage 1 and governs only the new tools; the old tools stay
registered as today and `WEAVER_ASSISTANT` keeps gating `semantic_search` until stage 5. The
integration branch is not deployed before then.

### API changes

All additive; no request that works today changes.

- `GET /api/v1/repositories/{repoId}/search` takes `context` (0 to 5), passed to the mirror
  reader's `git grep` as `-C`. `grep` is already in `readAllowed`.
- (Dropped while building: the comment and time-entry responses were to gain display names
  beside the IDs. The MCP server names users from the project's member list instead, which it
  already caches, so the API did not need the change. See "As built".)

Everything else the tools need exists: the cross-namespace project list, the item's
repositories route, the list filters and cursor.

### Everything that names a tool

All of these change in the same release.

- Assistant: `assistant.ReadOnlyTools`, `assistant.DisallowedTools` (removed), `ClaudeArgs` and
  `MCPConfigJSON` (`api/internal/assistant/runner/args.go`).
- Prompts: `api/internal/service/assistant_prompt.tmpl` (the `set_namespace` rule goes; the
  "Finding things" lines name the new tools; one line says to pass lists and that results name
  what they left out; "a card shows one call at a time" is reworded, since a card now lists a
  batch), `agent_prompt.tmpl`, `agent_wrapup.tmpl`,
  `api/internal/service/transition_prompt.go`, `agent_session_transition.go`,
  `assistant_tags_render.go`, and their golden files.
- References the assistant is given are qualified. The item chat's prompt line, the page-context
  preamble (`assistant_preamble.go`) and the tag block (`assistant_tags_render.go`) print items
  and projects as `namespace/KEY-N` and `namespace/KEY`, since the assistant has no
  `WEAVER_NAMESPACE` to break a tie. An item chat's first `get_items` call then cannot fail on a
  key that exists in two namespaces.
- The seeded skill of migration `000079` names `list_workflows` and `get_workflow`. A new
  migration rewrites the skill's body, as a new version, only where the current body is still
  the seeded text.
- Web: `assistantRefresh.ts`, `transitionActionApproval.ts`, the batch list in the approval
  card, and their tests.
- Tests and stubs: `test/e2e/stubs/assistant/server.mjs`, the assistant E2E specs, the Go tests
  in `api/internal/assistant/runner` and `api/internal/service`.
- Docs: `docs/ARCHITECTURE.md`, `mcp/CLAUDE.md` (the `getClientForDisplayID` and
  `activeNamespace` rules give way to the reference rules and the `mcp/toolset.json` checks),
  `README.md` ("50+ tools"), `mcpb/README.md`, `MANUAL_INSTALL.md`,
  `docs/claude/adding-a-work-item-filter.md`, the tool table in `docs/specs/remote_mcp.md`,
  `RELEASE_NOTES.md`. Historical specs and plans under `docs/superpowers/` stay as written.
- `mcp/mcp` is removed from git and ignored.

### Chats that exist at the switch

Claude Code resends a conversation's first system prompt on every resume until it compacts
(`docs/ARCHITECTURE.md`, "AI assistant"). A chat resumed after the switch would carry a prompt
that names tools that no longer exist. The release's migration clears
`assistant_conversations.claude_session_id`, so each chat's next message starts a new Claude
session: the transcript stays on screen, and the assistant no longer remembers it. Stored tool
cards keep their old names; they only display them.

### Rollout

One release. Four things run the server and must move together:

- the API, worker and web images;
- the assistant image, which builds `weaver-mcp` itself (`docker/Dockerfile.assistant`);
- the `weaver-mcp` on the host that loom agent sessions run (`LOOM_AGENT_MCP_COMMAND`). It is
  installed apart from the images. Until it is updated, a new agent prompt names tools the old
  binary lacks;
- the Desktop bundle (`make build-mcpb`) and any `.mcp.json` pointing at a local build.

Agent sessions running at the switch keep their old server process and their old prompt until
they end.

### Order of work

One plan per stage, on one integration branch, merged when the last is done. Stages 1 to 4 add
the new tools beside the old ones, so the tree stays green; stage 5 is the switch.

1. **Groundwork in `mcp/`:** reference resolution, the batch runner, the result size limit,
   `mcp/toolset.json` with the tool sets and annotations.
2. **Read tools:** `get_items`, `find_items`, `get_projects`, `find_users`, `get_workflows`,
   `find_memories`.
3. **Code tools:** `read_code`, `search_code`, with the search route's `context`.
4. **Write tools and `delete`.**
5. **The switch:** remove the old tools; the assistant's lists, runner arguments, approval rule
   and summaries; every prompt; both migrations; the web changes; the E2E stub and specs; the
   agent session env; the docs; `mcp/mcp`.
6. **Measure** after a week of use, and file what the numbers show.

### Measuring

Calls per user message, from the assistant's transcript table:

```sql
WITH m AS (
  SELECT conversation_id, role,
         sum((role = 'user')::int) OVER (PARTITION BY conversation_id ORDER BY id) AS turn
  FROM assistant_messages
  WHERE created_at >= :since
), t AS (
  SELECT conversation_id, turn, count(*) FILTER (WHERE role = 'tool') AS calls
  FROM m WHERE turn > 0 GROUP BY 1, 2
)
SELECT count(*) AS messages, round(avg(calls), 1) AS mean,
       percentile_cont(0.5) WITHIN GROUP (ORDER BY calls) AS median,
       percentile_cont(0.9) WITHIN GROUP (ORDER BY calls) AS p90, max(calls)
FROM t;
```

Definition size: the byte length of the `tools` array in the server's `tools/list` answer, per
tool set.

### Tests the plans must carry

Each at the tool handler's own entry point, against an `httptest` API, as `mcp/CLAUDE.md`
requires:

- One `update_items` call that sets `parent` on 177 items makes 177 API requests and reports
  177 lines.
- A batch with one failing element reports it and completes the rest; a batch where all fail is
  an MCP error.
- `create_items` with a parent and children joined by `ref` creates them in order, and skips the
  children when the parent fails.
- A bare key in two namespaces fails with both qualified candidates, and resolves when
  `WEAVER_NAMESPACE` names one of them.
- `get_items`, `read_code` and `search_code` given more than fits return at most 40,000
  characters and name what was left out.
- Each tool set registers exactly the tools `mcp/toolset.json` gives it, and an unknown
  `WEAVER_TOOLSET` fails at start.
- The assistant runner asks for `delete` after "approve for this chat".

## Decisions and who made them

The owner decided:

- Replace the set (approach 2), with a clean switch and no aliases.
- The 21 tools and what each replaces.
- Same capabilities as today plus fields the API already accepts; gaps become follow-up items.
- Batches run through the existing API one element at a time.
- Inbox, time, queues and members stay, folded in.
- "Approve for this chat" never covers `delete`.
- Loom agents do not get `delete` or `update_project`.
- Defects found in the audit are fixed in this work.

The designer decided (open to correction):

- The `WEAVER_TOOLSET` sets, and that agents also lose the two workflow tools.
- `mcp/toolset.json` and the tests around it.
- The 40,000-character result limit and the 200-target limit per call.
- A batch whose input is too large to show is denied, never approved from its summary.
- The definition target of 24,000 bytes, enforced by a test from stage 5.
- How `mcp/toolset.json` and its tests are staged before the switch.
- `WEAVER_NAMESPACE` breaks a tie between namespaces, and the assistant stops setting it.
- Search by meaning stays assistant-only, as ADEVT-369 ruled.
- Existing chats start a new Claude session at the switch.
- The additive API change (one, as built).
- Minutes, not seconds, for time entries and estimates.

## Left to the builder

- The exact text of each tool's description and each result's layout, within the definition
  size target.
- Whether `get_items` fans out to the existing routes or the item route gains an `include`
  parameter, if the fan-out proves slow.
- Which `find_items` filters combine on which route: today the cross-project route rejects
  `status` and the project route rejects `status_category`. The tool reports the rule in its
  error or resolves it, as fits.
- The shape of a `delete` target for each kind.
- How the files in `mcp/` are split (today `tools.go` is 2,800 lines).
- The cache's shape for name lookups, within the 60-second rule.
- The batch list's look in the approval card, following the existing card.

## As built (2026-12-09)

Built on `aidanb/adevt-479-rethink-weaver-assi` in one session, without separate plans per
stage. Where the code differs from the text above, the code is right; the differences:

- **One API change, not two.** Code search takes `context=0..5`. The display names on comments
  and time entries were not needed: `userNames` (`mcp/refs.go`) names users from the project's
  members.
- **Two parameters the design did not list.** `get_items` takes `comments_skip`, so the older
  comments a result leaves out can be read. `find_memories` takes `start_line` when reading
  files, so a memory file larger than one result can be read to its end.
- **`find_items` resolves the route for the caller.** `project` with `status_category` goes to
  the cross-project route narrowed to the project; status names are checked against the
  project's statuses first, so a wrong name fails with the valid ones.
- **`read_code` tells a directory from a file by asking.** The file route answers a directory
  and a missing path alike, so a path is read as a file and listed as a directory only after
  that fails; a trailing `/` or `recursive` goes to the listing first.
- **The assistant's turn request lost its `namespace` field** (`assistant.TurnRequest`): the
  server has no home namespace to set.
- **"Approve for this chat" covers a batch too large to show.** The size rule denies only a
  call that would otherwise be approved from its card; after approve-all no card is shown for
  any write. A `delete` still asks.
- **Client code nothing calls any more was removed** with the old tools (inbox count and clear,
  the single-item create and sub-item calls, the old list and search parameters).
- **`find_users` and a user reference match the caller too.** The API's user search leaves out
  whoever asks, so the server checks the caller's own name and email itself (`resolveUser`,
  `mcp/refs.go`); found by driving the built server against a real API.
- **Measured definitions:** full set 23,624 bytes, assistant 22,345, agent 17,170, against
  48,446 for the 76 tools.

Found on the way, not fixed here:

- `PATCH /{namespace}/projects/{key}` ignores `"description": null`, so the old tool's "clear
  the description" never worked. `update_project` sends `""`, which does clear it.
- `DELETE` of a milestone or a queue that work items still use, deleted items included, answers
  500 (the foreign keys of `work_items` have no `ON DELETE`), so `delete` reports "internal
  server error" for it. The web app's confirmation says a milestone's items are unassigned; for
  a queue the wanted behaviour is not written down.
- The gaps under "Gaps" above remain: watchers, saved searches, teams, SLA and the rest have
  no tool.

The numbers under "Targets" are still to be measured, a week after the switch is deployed,
with the SQL under "Measuring".
