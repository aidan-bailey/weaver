---
status: draft
item: ADEVT-231
builds_on: docs/superpowers/specs/2026-12-03-memory-store-design.md
---

# Memory search without Graphiti (ADEVT-231)

## Intent

Loom loads each session's `MEMORY.md` index and topic files at launch. An agent can't see
past that: older versions of a file, files that were deleted, or the memories of other
repositories. ADEVT-90 planned a Weaver MCP search tool answered by Graphiti, which waits on
ADEVT-88. This item ships memory search now, answered from Weaver's own memory store
(`memory_files`, `memory_file_versions`) with Postgres full-text search, filtered by the
caller's access.

## Goals

- An MCP tool, `search_memories`, that takes a query (and optionally one repository) and
  returns ranked hits across every repository the caller can read.
- Search covers every stored version, so older history and deleted files turn up. Each file
  appears at most once per search (rules below).
- An MCP tool, `read_memory`, that returns a file's full text: its current version or any
  version a search returned.
- Every hit passes the code-access rule. A repository the caller cannot read never shows up,
  not even as a count.

## Non-goals

- Repo knowledge (`CLAUDE.md`, `AGENTS.md`, docs from the mirror). Agreed with the owner:
  memories only. `search_memories`' description points agents to `search_repository_code` for
  committed docs.
- Graphiti, embeddings, Ollama, or semantic search of any kind.
- A web UI for search. The audit page is untouched.
- Fixing the namespace mismatch in `sourceReposAcrossQuery` (see Access).

## Anti-goals

- A search that leaks a repository's existence or content to someone who can't read it.
- A memory write that fails, or slows noticeably, because of the search index.
- Five near-identical hits for the same file, one for each version.

## Constraints

- Layering: handler → service → repository. Access is decided in `service`.
- A cross-namespace list resolves its project set through `ProjectService.ResolveScope` and
  filters with `= ANY(<ids>)`, never once per namespace or project (rule in `api/CLAUDE.md`).
- New API, not a change to an existing one: the existing memory routes and their JSON stay
  exactly as they are.
- `mcp/` is a client of the API. Build the tools against the endpoint as the API serves it,
  and test them with an `httptest` server (`useServer` in `mcp/tools_test.go`).
- No Go test reaches Postgres. SQL is pinned by clause tests in `api/internal/repository`,
  and real behaviour is proven by the API-level E2E spec `test/e2e/tests/projects/memories.spec.ts`.
- Content is at most 256 KiB (`MemoryMaxContentBytes`). A `tsvector` over 1 MB raises an
  error on insert, so the index expression must never get there (see Index).

## Approaches

The owner picked **a stored full-text column**.

1. **Stored generated `tsvector` column + GIN index (picked).** The pattern work items, teams,
   queues and milestones already use. Ranked with `ts_rank`, snippets with `ts_headline`. The
   migration rewrites the table once, and each write computes the vector.
2. **Expression GIN index, nothing stored.** No rewrite and a smaller table, but every query
   repeats the exact expression, ranking recomputes the vector for each matching row, and it
   departs from the codebase's pattern.
3. **`ILIKE` scan, no index.** No migration, but no stemming and no relevance ranking (date
   order only), and every query reads every version's full text.

## Design

### Index (migration `000077_memory_search`)

```sql
ALTER TABLE memory_file_versions ADD COLUMN search_vector tsvector
    GENERATED ALWAYS AS (to_tsvector('english', left(coalesce(content, ''), 100000))) STORED;
CREATE INDEX idx_memory_file_versions_search ON memory_file_versions USING GIN (search_vector);
```

The down migration drops the index and the column. It was renumbered from `000075` to `000077` at merge, after ADEVT-120 took `000075` and ADEVT-232's assistant skills took `000076`.
Create the pair with `make migrate-new name=memory_search` and take whatever number it gives.

- **Content only, not the path.** The path lives on `memory_files`, and a generated column can
  only read its own row. Claude's topic files carry their name and description in frontmatter,
  which is part of the content, so the topic's words are indexed anyway.
- **English config only.** The other searches also OR in a `'simple'` query, but against an
  English vector that arm can never match anything the English query misses (stop words are
  absent from the vector, and every other token normalizes the same way). It is left out.
- Tombstones have NULL content and get an empty vector.
- **The 1 MB limit, and why only the first 100,000 characters are indexed.** `to_tsvector`
  raises `string is too long for tsvector` when its lexemes and positions pass 1,048,575 bytes,
  and a raised error here fails the memory write itself. This was measured on
  `pgvector/pgvector:pg16` during planning. 256 KiB of distinct short hyphenated words reached
  787 KB, and the same pattern built from a character that grows when lowercased (`Ⱥ`, U+023A)
  reached 899 KB, 86% of the limit. Ordinary prose stays near 2× its size. For 1-2-byte text
  the cap of 100,000 characters holds the worst measured pattern to about 350 KB. The cap does
  not bind for 4-byte text, where 256 KiB is only about 65,000 characters: that is bounded by
  the 256 KiB content cap itself, and the worst measured pattern (hyphenated pairs of distinct
  4-byte ideographs, `A-B `, about 262,140 bytes) makes about 750 KB of lexemes and positions,
  72% of the limit, so the insert still succeeds. Topic files are a few KB
  (`MEMORY.md` itself is capped at 25 KB), so the cap costs nothing in practice. Text past the
  first 100,000 characters of a file is not searchable. `left()` is immutable, as a generated
  column needs. The E2E spec pins both halves (below).

### Which version represents a file

Among a file's versions that match the query:

1. If the current version matches, it is the hit.
2. Otherwise, the hit is the newest matching version.

Each hit has a status:

| status | when | shown as |
|---|---|---|
| `current` | the hit is `memory_files.current_version_id` | `v4 (current)` |
| `superseded` | the file is live and the hit is an older version | `v2 of 5 (superseded)` |
| `deleted` | `memory_files.deleted_at IS NOT NULL` | `v3 (deleted 2026-11-01)` |

A deleted file's current version is its tombstone, which the query excludes from matching (`NOT v.deleted`: an empty
vector would otherwise satisfy a negation-only query such as `-foo`), so rule 2 always
applies to it.

### Ranking and limits

- The query is parsed with `websearch_to_tsquery('english', q)`: words are ANDed, `"quoted
  phrases"` and `or` work, and `-word` excludes. This is a change from the other searches'
  `plainto_tsquery`, chosen because agents benefit from phrases and `or`.
- Rank is `ts_rank(search_vector, query, 1)` (normalization 1 divides by the log of the
  document's length, so a long file doesn't win on length alone). Order hits by rank
  descending, then `created_at` descending, then version ID.
- The snippet is `ts_headline('english', content, query, 'StartSel=**, StopSel=**, MaxWords=35,
  MinWords=15, MaxFragments=2, FragmentDelimiter=" … "')`, computed only for the rows on the
  page (in the outer query, after the limit). It is slow on large text.
- `limit` defaults to 10, maximum 50. The store fetches `limit + 1` to report `truncated`.
- A query of only stop words parses to an empty tsquery. Postgres matches nothing and logs a
  NOTICE. Treat that as zero results, not an error.

### Access

Two modes:

- **`repository_id` given.** The service calls `resolveRepoAccess` (as every memory read does).
  No access, an unknown ID and a deleted repository all return a bare 404. Then it searches that
  one repository.
- **No `repository_id`.** The service resolves the caller's scope with
  `ProjectService.ResolveScope(ctx, info, model.ScopeQuery{})` and their namespace memberships
  with `ListNamespaceIDsByUser`, then filters in SQL:

  ```sql
  sr.deleted_at IS NULL AND (
      $all                                        -- scope.AllProjects (admin who doesn't hide non-member projects)
      OR sr.namespace_id = ANY($namespaces)       -- namespace member: the whole catalog
      OR EXISTS (
          SELECT 1 FROM project_source_repositories psr
          JOIN projects p ON p.id = psr.project_id
          WHERE psr.source_repository_id = sr.id
            AND psr.project_id = ANY($projects)   -- scope.IDs(): non-customer memberships
            AND p.deleted_at IS NULL
            AND p.namespace_id = sr.namespace_id))
  ```

  The `p.namespace_id = sr.namespace_id` clause copies `userProjectAccessQuery`
  (`api/internal/repository/project_source_repo.go`). `sourceReposAcrossQuery` (the global
  repositories page) leaves it out, so it lists repositories that a project linked before it
  moved namespace. `resolveRepoAccess` denies those, and search must too. That mismatch on the
  repositories page is out of scope here.

  This set equals `resolveRepoAccess`'s, with one deliberate narrowing: an admin who set
  `hide_non_member_projects` sees only what their memberships give them, as on every other
  cross-namespace list.
- A system key that is not an admin gets an empty result without a query (`resolveRepoAccess`
  refuses system keys). With `repository_id`, it gets the same 404 as on every memory read.

### API

`GET /api/v1/memories/search?q=<text>&repository_id=<uuid>&limit=<n>`, registered in
`api/cmd/server/main.go` beside the `/repositories/{repoId}/memories` routes, with read
permission.

- `q` is required, trimmed, 1 to 500 bytes. `repository_id` is optional and must be a UUID.
  `limit` must be an integer if present; values ≤ 0 mean the default and values over 50 clamp to
  50, as `Versions` does.
- Parameter errors use the handler's existing `CodeValidationError` responses. Any new
  `model.NewKeyedError` key must go into `web/src/i18n/en.json` and every other locale
  (`api/CLAUDE.md`).

Response (`200`):

```json
{
  "data": {
    "results": [
      {
        "repository": { "id": "…", "name": "weaver", "namespace_slug": "aidan" },
        "path": "feedback/migrations.md",
        "version_id": "…",
        "version": 4,
        "current_version": 4,
        "status": "current",
        "author": "claude",
        "user": { "id": "…", "display_name": "Loom Agent" },
        "agent": "claude-code",
        "created_at": "2026-11-20T10:00:00Z",
        "deleted_at": null,
        "snippet": "…never edit a shipped **migration**; add a new one…"
      }
    ],
    "truncated": false
  }
}
```

`user` and `agent` are null when unknown. `current_version` is the version number of
`current_version_id` (the tombstone's number for a deleted file). Times are UTC RFC 3339, as
the other memory routes send them.

### Layers

- **model:** `MemorySearch` (query, single repository ID or scope arrays plus the all flag,
  limit) and `MemorySearchHit` (repository ID, name and namespace slug, the version's
  fields, status, current version number, deleted-at time, snippet, rank).
- **repository:** `MemoryRepository.Search(ctx, model.MemorySearch) ([]model.MemorySearchHit, error)`,
  one query. `DISTINCT ON (v.memory_file_id) … ORDER BY v.memory_file_id, (v.id =
  f.current_version_id) DESC, v.version DESC` picks the representing version. An outer query
  orders by rank, applies the limit and computes `ts_headline`.
- **service:** `MemoryService.Search(ctx, info, query, repoID *uuid.UUID, limit)`. New
  dependencies on `MemoryDeps`: a scope resolver (`ResolveScope`) and a namespace-membership
  lister (`ListNamespaceIDsByUser`), each as an interface declared in `service`.
- **handler:** `MemoryHandler.Search`, which parses and validates the parameters and shapes
  the JSON above.

### MCP tools (`mcp/`, new file `mcp/memories.go`)

Both call the API with `getClient()` (repository-scoped and global routes carry no namespace
prefix), like the code tools in `mcp/repo_code.go`.

**`search_memories(query, repository_id?, limit?)`**: description says it searches the
repository memories (Claude's memory topic files) of every repository the caller can read,
including older versions and deleted files, beyond the `MEMORY.md` loaded at session start.
For committed docs and `CLAUDE.md`, use `search_repository_code`. Output:

```
Found 3 memories for "migration rollback":

1. aidan/weaver · feedback/migrations.md · v4 (current) · claude · 2026-11-20
   repository_id: 0193… · version_id: 0193…
   …never edit a shipped **migration**; add a new one and test the **rollback**…
2. aidan/loom · project_db.md · v2 of 5 (superseded) · human · 2026-10-02
   repository_id: 0193… · version_id: 0193…
   …**rollback** used to run by hand before the deploy script…
```

Dates are shown as the date part of `created_at` (UTC). Snippet whitespace collapses to single
spaces. When `truncated`, end with "More matches exist; narrow the query or raise limit (max
50)." With no results: "No memories match "<q>". Use distinctive keywords; common words are
ignored."

**`read_memory(repository_id, path?, version_id?)`**: exactly one of `path` or `version_id`.
Neither, or both, is a tool error. `path` reads the live file (`GET
/repositories/{id}/memories/file?path=`). `version_id` reads that version (`GET
/repositories/{id}/memories/versions/{versionId}`). Output: one header line (path, version,
author, date) and then the full content, uncut. Topic files are short in practice, and a cut
would hide the rest with no way to page. A tombstone says the file was deleted at that version.

The two endpoints answer in different shapes, and neither changes. `/file` sends `updated_at`
and no `user`, `agent` or `deleted`. `/versions/{id}` sends `created_at`, `deleted`, `user`, and
`content: null` on a tombstone. So the header's date is `updated_at` in path mode and
`created_at` in version mode. Version mode also adds the user's display name when it is present.

Add both tools to `assistant.ReadOnlyTools` (`api/internal/assistant/types.go`). They are
read-only, so the admin assistant can use them, like the code tools.

### Tests

- **repository:** clause tests for the search query: the access predicate (including
  `p.namespace_id = sr.namespace_id`, `p.deleted_at IS NULL`, `sr.deleted_at IS NULL`), the
  `DISTINCT ON` ordering, `websearch_to_tsquery('english'`, and `ts_headline` sitting outside the
  limited subquery.
- **service:** with mocks: the `repository_id` mode calls `resolveRepoAccess` and maps denial to
  not found; the scoped mode passes the scope's project IDs, namespace IDs and all flag; a
  non-admin system key returns nothing without calling the store; limit defaulting and
  clamping.
- **handler:** `httptest` requests for missing or overlong `q`, a bad `repository_id`, a bad
  `limit`, a 404 from the service, and the response shape (status values, nulls).
- **mcp:** both tools against an `httptest` API: output formatting for each status, truncated
  and empty results, `read_memory`'s path and version modes, and the neither/both errors.
- **E2E** (`test/e2e/tests/projects/memories.spec.ts`, API only): each test's content uses a
  random token, so other tests' memories never match its queries:
  - a current match, a superseded match (word only in v1 of a two-version file), and a deleted
    file's match, each with the right status and one hit per file;
  - a file whose current and older versions both match returns the current one only;
  - an outsider's search returns nothing for the same token, and their `repository_id` search
    is 404;
  - the `repository_id` filter excludes another readable repository's match;
  - a worst-case file just under 256 KiB (distinct `Ⱥ`-based hyphenated words) writes
    successfully (201). A token at its start is found, and a token at its end (past 100,000
    characters) is not. That second check fails if the cap is ever dropped.
- Coverage of each touched package stays at 80%+.

### Docs

- `docs/ARCHITECTURE.md`, "Repository memories": a paragraph on search (the index column,
  per-file representation, the access predicate and why it copies `userProjectAccessQuery`).
- The assistant code-tools bullet in `docs/ARCHITECTURE.md` gains the two memory tools.

## Left to the builder

- Exact SQL text, struct field names and file placement inside each package.
- Whether `MemorySearchHit` reuses `model.MemoryVersion` by embedding.
- How the handler names its parse helpers and validation messages.
- The `ts_headline` option values beyond those named, if output reads badly in practice.
