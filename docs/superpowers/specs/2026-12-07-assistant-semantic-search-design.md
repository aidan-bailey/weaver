---
status: draft
item: ADEVT-369
---

# Assistant semantic search (ADEVT-369)

## Intent

Weaver's assistant (the global assistant and item-bound chats) can only search by keyword: the
`search` filter on `list_work_items` and the inbox. Weaver already runs semantic search
(pgvector and Ollama) behind `GET /api/v1/search`, which powers the Ctrl+K palette. This item
gives the assistant a tool over that endpoint, so it can find work items, projects, milestones,
queues, teams, comments and attachments by meaning.

## Goals

- An MCP tool, `semantic_search`, that runs `/api/v1/search` and returns the matches with
  clickable web links.
- Optional filters for entity type, project and namespace. With none, it searches everything the
  user can see. It never defaults to the session's current namespace.
- When semantic search works, the tool returns the semantic hits and then the keyword hits they
  missed, each set labelled. The semantic search drops hits below a similarity cutoff, so an exact
  display ID or title word can find nothing there. (Agreed with the owner: both sets.)
- When the semantic-search setting is off (`semantic.available` false) or the embedding call fails
  (`semantic.status` `"error"`), the tool returns the keyword hits and says they are keyword
  matches and why.
- Only the assistant gets the tool. External MCP clients (Claude Code sessions, loom agents, the
  MCPB bundle) do not.

## Non-goals

- Full-text indexes for projects, comments or attachments. Keyword search covers only work items,
  teams, queues and milestones, so in fallback the tool says those three types can't be found.
- Changing what the `project` filter does without `namespace`. It still takes the first
  membership whose key matches (exact, then case-insensitive), which the palette relies on.
- Palette changes. The new `namespace` param and `url` field are additive.

## Anti-goals

- A namespace filter that widens a search. `SearchFilter.ProjectIDs` treats an empty list as "no
  narrowing", so a namespace that resolves to no projects must end the request, never search
  unscoped.
- Any result the endpoint's RBAC wouldn't return. The tool calls the endpoint with the user's key
  and filters nothing itself.

## Approaches

1. **Endpoint `namespace` param and `url`, plus a new MCP tool (picked).** The endpoint narrows
   before it applies `limit`, and the API knows the public base URL (`BASE_URL`).
2. **Filtering by namespace in the MCP tool after the fetch.** Rejected: it uses up `limit` on
   results that get thrown away (the item's notes say so).
3. **Building links in the MCP server.** Rejected: in the assistant, `WEAVER_URL` is the API's
   internal address, not the web address.

## Design

### API (`/api/v1/search`)

- **`namespace=<slug>`** narrows every result type, `project` rows included, to the caller's
  memberships in that namespace (`ListByUser` already returns `namespace_slug`). The handler
  resolves it before streaming starts, as it does `project`, and sets `filter.ProjectIDs`. A slug
  with no visible projects gets 403 "namespace not found or not accessible", worded the same
  whether the namespace exists or not. The search's RBAC is membership-based, customers included,
  so this narrows the same membership set rather than going through `ProjectService.ResolveScope`
  (which drops customer memberships). The param only narrows; the project set never comes from
  the request.
- **`project` with `namespace`** resolves the key only among that namespace's memberships. Without
  `namespace`, nothing changes.
- **`url`** on every result, in both the JSON and SSE responses, built from `BASE_URL` with
  `api/internal/weburl` (default namespace segment `d`):
  - work item: `/projects/KEY/items/N`
  - comment: `/projects/KEY/items/N?tab=comments&highlight=ID`
  - attachment: `/projects/KEY/items/N?tab=attachments&highlight=ID`
  - project: `/projects/KEY`
  - milestone: `/projects/KEY/milestones/ID`
  - queue: `/projects/KEY/queues/ID/items`
  - team: `/projects/KEY/teams/ID`

  A work item, comment or attachment in a project where the caller is a customer links to
  `/projects/KEY/support/N`, as the palette does, because customers can't open `/items/N`. The
  service marks those results, since only it knows the caller's roles. A result missing the
  fields its link needs gets no `url`.

### MCP (`mcp/`)

- `semantic_search` takes `query` (required), `entity_types` (comma-separated, checked against
  the seven types), `project` (key), `namespace` (slug) and `limit` (default 10, clamped to 100).
- A new client method reads both sections. `Client.Search` keeps reading only `fts` for display
  ID resolution.
- Output: a header naming the mode, then numbered results. Each shows its type, its label
  (`KEY-N` for a work item, "on `KEY-N`" for a comment or attachment, `KEY` for a project), a
  work item's status, the score for semantic hits, a snippet with whitespace collapsed, and the
  `url`. Each section holds at most `limit` results. Keyword hits already among the semantic
  hits are dropped (deduped by entity type and ID). The endpoint lists keyword hits grouped by
  source, so the tool interleaves them by type before the cap; otherwise `limit` work items
  would crowd out every team, queue and milestone hit. (Added after the branch review.)
- A query over 200 bytes (the endpoint's `MaxSearchQueryLen`, which it reports as an opaque
  500) is refused with a message telling the assistant to shorten it. The `project` description
  tells the assistant to pass `namespace` too, since keys repeat across namespaces. (Added after
  the branch review.)
- Fallback header: "Semantic search is turned off" or "Semantic search is unavailable right
  now", then "these are keyword matches" and the types keyword search can't return.
- The server registers the tool only when `WEAVER_ASSISTANT=1`.

### Assistant (`api/internal/assistant`)

- `MCPConfigJSON` sets `WEAVER_ASSISTANT=1` in the Weaver server's env.
- `semantic_search` goes into `assistant.ReadOnlyTools`, so both chat kinds run it without an
  approval.

### Tests and docs

- Handler tests send the real requests: namespace narrowing, 403 for an unknown or invisible
  namespace, no widening when a namespace resolves to nothing, `project` resolved inside
  `namespace`, and `url` per type, customer projects included.
- MCP tool tests against an `httptest` API: both sections with dedupe, each fallback,
  entity-type validation, the limit clamp, and registration only under `WEAVER_ASSISTANT=1`.
- Runner tests: the env var, and the tool in `ReadOnlyTools`.
- `docs/ARCHITECTURE.md`: the endpoint's new param and field, and the assistant-only tool.

## Left to the builder

- Snippet truncation length and the exact header wording.
- Where the customer mark lives on `model.SearchResult` (a field the JSON never shows).
