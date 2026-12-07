# Memory Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let agents search every stored version of the repository memories they can read, across repositories, through two new MCP tools (`search_memories`, `read_memory`) backed by Postgres full-text search, with no Graphiti.

**Architecture:** A migration adds a generated `tsvector` column on `memory_file_versions`. One SQL query ranks matches, keeps one version per file, and filters to the caller's readable repositories. `MemoryService.Search` decides access: one repository through `resolveRepoAccess`, or every repository through `ProjectService.ResolveScope` plus namespace memberships. `GET /api/v1/memories/search` serves it, and `mcp/memories.go` wraps it and the existing read endpoints.

**Tech Stack:** Go (chi, database/sql, lib/pq), Postgres 16 FTS, mark3labs/mcp-go, Playwright (API-level).

**Spec:** `docs/superpowers/specs/2026-12-06-memory-search-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-231]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A` / `.` / `commit -a`.
- Run Go through the pinned toolchain: on this machine, `nix develop -c …` (mise is not installed). Run builds and tests through loom's queue: `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'` (Bash `run_in_background`) or `loom job submit …`.
- Layering `handler → service → repository`. Interfaces are declared in `service`. Wrap every returned error with `fmt.Errorf("…: %w", err)`. Log only through `log.Ctx(ctx)`.
- No change to existing routes or their JSON. New error keys (`model.NewKeyedError`) are avoided: handler parameter errors use `writeError(w, http.StatusBadRequest, CodeValidationError, "<message>")`.
- Index expression, verbatim: `to_tsvector('english', left(coalesce(content, ''), 100000))`.
- Query parsing, verbatim: `websearch_to_tsquery('english', $1)`. Rank, verbatim: `ts_rank(v.search_vector, q.tsq, 1)`.
- Snippet options, verbatim: `'StartSel=**, StopSel=**, MaxWords=35, MinWords=15, MaxFragments=2, FragmentDelimiter=" … "'`.
- Limits: `limit` default 10, max 50 (values ≤ 0 → default, > 50 → 50). `q` trimmed, 1..500 bytes.
- Statuses, verbatim: `current`, `superseded`, `deleted`.
- `mcp/` tests use `useServerURL(t, srv.URL)` / `codeAPIServer` / `callTool` (`mcp/repo_code_test.go`, `mcp/tools_test.go`) and never `t.Parallel()`.

## Review Focus

1. A query of only stop words (`the`) or stray syntax (`"unclosed`, `-`, `or`) must answer 200 with zero or some results, never 500 (`websearch_to_tsquery` yields an empty query, and Postgres only logs a NOTICE). Pinned in Task 5.
2. A repository soft-deleted after its memories were written must drop out of search immediately (`sr.deleted_at IS NULL`). Pinned in Task 1 (clause) and Task 5 (E2E).
3. A file deleted and re-created at the same path: the version from its earlier life that matches is `superseded` (the file is live again), with `current_version` the re-created version's number. Pinned in Task 5.
4. A hit whose author's user was deleted (`user_id` set NULL) answers `"user": null`, not a crash or an empty object. Pinned in Task 3.
5. An admin who is not a member still finds memories through `scope.AllProjects`. A non-admin outsider finds nothing for the same token, and a 404 when naming the repository. Pinned in Task 2 (service) and Task 5 (E2E).

---

### Task 1: Search index and query

**Files:**
- Create: `api/internal/database/migrations/000077_memory_search.up.sql`, `api/internal/database/migrations/000077_memory_search.down.sql` (create the pair with `make migrate-new name=memory_search`; use the number it prints)
- Modify: `api/internal/model/memory.go`
- Modify: `api/internal/repository/memory.go`
- Test: `api/internal/repository/memory_test.go`

**Interfaces:**
- Produces, in `model`:
  ```go
  const (
      MemoryStatusCurrent    = "current"
      MemoryStatusSuperseded = "superseded"
      MemoryStatusDeleted    = "deleted"
  )
  // MemorySearch is a search the service has already authorized. RepoID set:
  // that one repository. Otherwise All, or the catalogs of NamespaceIDs and the
  // repositories linked to ProjectIDs. Limit is the number of rows to return.
  type MemorySearch struct {
      Query        string
      RepoID       *uuid.UUID
      All          bool
      NamespaceIDs []uuid.UUID
      ProjectIDs   []uuid.UUID
      Limit        int
  }
  // MemorySearchHit is the version that represents one file. Version.Content is nil.
  type MemorySearchHit struct {
      Version        MemoryVersion
      RepoID         uuid.UUID
      RepoName       string
      NamespaceSlug  string
      CurrentVersion int
      Status         string
      DeletedAt      *time.Time
      Snippet        string
      Rank           float64
  }
  ```
- Produces, in `repository`: `func (r *MemoryRepository) Search(ctx context.Context, s model.MemorySearch) ([]model.MemorySearchHit, error)`, the const `searchMemoriesQuery`, and `func memorySearchStatus(isCurrent bool, deletedAt *time.Time) string`.

- [ ] **Step 1: Write the migration pair**

Up:
```sql
-- Memory search (ADEVT-231): full-text search over every version. Only the
-- first 100,000 characters are indexed: past the 1 MB tsvector limit,
-- to_tsvector raises and the memory write itself would fail
-- (docs/superpowers/specs/2026-12-06-memory-search-design.md).
ALTER TABLE memory_file_versions ADD COLUMN search_vector tsvector
    GENERATED ALWAYS AS (to_tsvector('english', left(coalesce(content, ''), 100000))) STORED;
CREATE INDEX idx_memory_file_versions_search ON memory_file_versions USING GIN (search_vector);
```
Down: `DROP INDEX IF EXISTS idx_memory_file_versions_search;` then `ALTER TABLE memory_file_versions DROP COLUMN IF EXISTS search_vector;`.

- [ ] **Step 2: Write the failing tests** in `api/internal/repository/memory_test.go`

```go
func TestSearchMemoriesQuery_AccessPredicate(t *testing.T) {
	for _, want := range []string{
		"sr.deleted_at IS NULL",
		"f.source_repository_id = $2::uuid",
		"sr.namespace_id = ANY($4)",
		"psr.project_id = ANY($5)",
		"p.deleted_at IS NULL",
		"p.namespace_id = sr.namespace_id",
		"($2::uuid IS NULL AND ($3",
	} {
		if !strings.Contains(searchMemoriesQuery, want) {
			t.Errorf("searchMemoriesQuery lacks %q", want)
		}
	}
}

func TestSearchMemoriesQuery_OneVersionPerFile(t *testing.T) {
	for _, want := range []string{
		"DISTINCT ON (v.memory_file_id)",
		"ORDER BY v.memory_file_id, (v.id = f.current_version_id) DESC, v.version DESC",
		"websearch_to_tsquery('english', $1)",
		"ts_rank(v.search_vector, q.tsq, 1)",
		"LIMIT $6",
	} {
		if !strings.Contains(searchMemoriesQuery, want) {
			t.Errorf("searchMemoriesQuery lacks %q", want)
		}
	}
	// The snippet is computed only for the page: ts_headline comes after the limit.
	if strings.Index(searchMemoriesQuery, "ts_headline") < strings.Index(searchMemoriesQuery, "LIMIT $6") {
		t.Errorf("ts_headline runs before the limit")
	}
}

func TestMemorySearchStatus(t *testing.T) {
	now := time.Now()
	for _, c := range []struct {
		current bool
		deleted *time.Time
		want    string
	}{
		{true, nil, model.MemoryStatusCurrent},
		{false, nil, model.MemoryStatusSuperseded},
		{false, &now, model.MemoryStatusDeleted},
		{true, &now, model.MemoryStatusDeleted},
	} {
		if got := memorySearchStatus(c.current, c.deleted); got != c.want {
			t.Errorf("memorySearchStatus(%v, %v) = %q, want %q", c.current, c.deleted, got, c.want)
		}
	}
}
```

- [ ] **Step 3: Run them to verify they fail**

Run: `loom job run -d "memory search repo tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run "TestSearchMemoriesQuery|TestMemorySearchStatus" -v'`
Expected: build failure, `undefined: searchMemoriesQuery`.

- [ ] **Step 4: Add the model types, then `searchMemoriesQuery`, `memorySearchStatus` and `Search`**

Parameters: `$1` query text, `$2` repository ID or NULL, `$3` all, `$4` namespace IDs, `$5` project IDs, `$6` limit. The query (the algorithm the tests only sample):

```sql
WITH q AS (SELECT websearch_to_tsquery('english', $1) AS tsq),
best AS (
	SELECT DISTINCT ON (v.memory_file_id)
		v.id, v.memory_file_id, f.path, v.version, v.content, v.author, v.user_id, v.agent, v.created_at,
		f.source_repository_id, sr.name AS repo_name, ns.slug AS namespace_slug,
		cv.version AS current_version, f.deleted_at, (v.id = f.current_version_id) AS is_current,
		ts_rank(v.search_vector, q.tsq, 1) AS rank
	FROM q
	JOIN memory_file_versions v ON v.search_vector @@ q.tsq
	JOIN memory_files f ON f.id = v.memory_file_id
	JOIN memory_file_versions cv ON cv.id = f.current_version_id
	JOIN source_repositories sr ON sr.id = f.source_repository_id
	JOIN namespaces ns ON ns.id = sr.namespace_id
	WHERE sr.deleted_at IS NULL
	  AND (($2::uuid IS NOT NULL AND f.source_repository_id = $2::uuid)
	    OR ($2::uuid IS NULL AND ($3
	      OR sr.namespace_id = ANY($4)
	      OR EXISTS (SELECT 1 FROM project_source_repositories psr
	                 JOIN projects p ON p.id = psr.project_id
	                 WHERE psr.source_repository_id = sr.id AND psr.project_id = ANY($5)
	                   AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id))))
	ORDER BY v.memory_file_id, (v.id = f.current_version_id) DESC, v.version DESC
),
page AS (SELECT * FROM best ORDER BY rank DESC, created_at DESC, id DESC LIMIT $6)
SELECT page.id, page.memory_file_id, page.path, page.version, page.author, page.user_id, u.display_name,
	page.agent, page.created_at, page.source_repository_id, page.repo_name, page.namespace_slug,
	page.current_version, page.deleted_at, page.is_current, page.rank,
	ts_headline('english', page.content, q.tsq, 'StartSel=**, StopSel=**, MaxWords=35, MinWords=15, MaxFragments=2, FragmentDelimiter=" … "')
FROM page CROSS JOIN q
LEFT JOIN users u ON u.id = page.user_id
ORDER BY page.rank DESC, page.created_at DESC, page.id DESC
```

Pass `$4`/`$5` with `pq.Array(...)` of non-nil slices (`[]uuid.UUID{}` when empty), as `SourceRepoRepository.ListAcross` does. `Search` scans each row into a `MemorySearchHit` (`Version.Content` stays nil) and sets `Status` with `memorySearchStatus(isCurrent, deletedAt)`. Wrap errors as `searching memories: %w`. Comment the query with why it copies `userProjectAccessQuery`'s `p.namespace_id = sr.namespace_id` (code access denies links from a project that moved namespace).

- [ ] **Step 5: Run the tests to verify they pass**

Same command as Step 3. Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000077_memory_search.up.sql api/internal/database/migrations/000077_memory_search.down.sql api/internal/model/memory.go api/internal/repository/memory.go api/internal/repository/memory_test.go
git commit -m "[ADEVT-231] Index memory versions for full-text search"
```

---

### Task 2: Service search with access

**Files:**
- Modify: `api/internal/service/memory.go`
- Modify: `api/internal/service/memory_rules.go` (constants)
- Modify: `api/cmd/server/main.go` (`memoryDeps`, ~line 358)
- Test: `api/internal/service/memory_test.go`

**Interfaces:**
- Consumes: `model.MemorySearch`, `model.MemorySearchHit` (Task 1).
- Produces:
  ```go
  const (
      MemorySearchDefaultLimit  = 10
      MemorySearchMaxLimit      = 50
      MemorySearchMaxQueryBytes = 500
  )
  // MemoryScope resolves the caller's cross-namespace project scope (*ProjectService).
  type MemoryScope interface {
      ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error)
  }
  // MemoryNamespaceIDs lists the namespaces a user has a namespace_members row in
  // (*repository.NamespaceMemberRepository).
  type MemoryNamespaceIDs interface {
      ListNamespaceIDsByUser(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error)
  }
  // MemorySearchResult is one page of hits, best first. Truncated says more files matched.
  type MemorySearchResult struct {
      Hits      []model.MemorySearchHit
      Truncated bool
  }
  func (s *MemoryService) Search(ctx context.Context, info *model.AuthInfo, query string, repoID *uuid.UUID, limit int) (*MemorySearchResult, error)
  ```
  `MemoryStore` gains `Search(ctx context.Context, s model.MemorySearch) ([]model.MemorySearchHit, error)`. `MemoryDeps` gains `Scope MemoryScope` and `NamespaceIDs MemoryNamespaceIDs`.

- [ ] **Step 1: Write the failing tests**

Extend `memStore` with `searchHits []model.MemorySearchHit`, `searchErr error`, `searchCalls int`, `lastSearch model.MemorySearch` and a `Search` method. Add mocks `memScope{scope *model.ProjectScope; err error; calls int}` and `memNSIDs{ids []uuid.UUID; err error; calls int}`. Add them to `memEnv` as the fields `scope *memScope` and `nsIDs *memNSIDs`, and pass them to `NewMemoryService` as `Scope` and `NamespaceIDs` in `newMemEnv` (default: `&model.ProjectScope{}`, no namespaces). Tests (`e := newMemEnv("")`):

- `TestMemorySearch_RepoModeChecksAccess`: `e.members.member, e.members.err = nil, model.ErrNotFound` (and `e.access.read` false). `Search(ctx, e.info, "x", &e.repoID, 0)` returns an error that `errors.Is(err, model.ErrNotFound)`, and `e.store.searchCalls == 0`.
- `TestMemorySearch_RepoModeSearchesOneRepo`: no error. `*e.store.lastSearch.RepoID == e.repoID`, `lastSearch.All == false`, `e.scope.calls == 0`.
- `TestMemorySearch_ScopedPassesScope`: scope `{Projects: [{ProjectID: p1}, {ProjectID: p2}]}`, nsIDs `[n1]`. `Search(ctx, e.info, "rollback", nil, 0)` → `lastSearch.Query == "rollback"`, `RepoID == nil`, `All == false`, `ProjectIDs == [p1 p2]`, `NamespaceIDs == [n1]`.
- `TestMemorySearch_ScopedAllForAdmin`: `e.info.GlobalRole = model.RoleAdmin`, scope `{AllProjects: true}` → `lastSearch.All == true`, `e.nsIDs.calls == 0`.
- `TestMemorySearch_SystemKeyGetsNothing`: `e.info.KeyType = model.KeyTypeSystem` (role user) → `len(res.Hits) == 0`, `!res.Truncated`, `e.scope.calls == 0`, `e.store.searchCalls == 0`.
- `TestMemorySearch_NoScopeSkipsStore`: empty scope, no namespaces → zero hits, `e.store.searchCalls == 0`.
- `TestMemorySearch_LimitDefaultAndClamp`: limits `0 → store Limit 11`, `-3 → 11`, `7 → 8`, `500 → 51` (repo mode).
- `TestMemorySearch_Truncated`: limit 2, store returns 3 hits → `len(res.Hits) == 2`, `res.Truncated`. Store returns 2 → not truncated.
- `TestMemorySearch_ErrorsWrapped`: scope error, nsIDs error and store error, each a sentinel `errBoom`. The returned error satisfies `errors.Is(err, errBoom)` and is not identical to `errBoom` (wrapped).

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "memory search service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestMemorySearch -v'`
Expected: build failure, `e.svc.Search undefined` / `memStore does not implement MemoryStore`.

- [ ] **Step 3: Implement `Search`**

Order: normalize the limit (≤ 0 → `MemorySearchDefaultLimit`, > `MemorySearchMaxLimit` → max). In repo mode, `s.canRead` and then search `{RepoID: repoID}`. In scoped mode: a system key that is not an admin returns an empty result. Otherwise `ResolveScope(ctx, info, model.ScopeQuery{})`. If `AllProjects`, set `All`. Otherwise `ListNamespaceIDsByUser(ctx, info.UserID)` and `scope.IDs()`, and with neither, return empty without a store call. The store gets `Limit: limit + 1`. Trim to `limit` and set `Truncated`. Return `Hits` as a non-nil slice. Wrap errors: `resolving memory search scope: %w`, `listing namespace memberships: %w`, `searching memories: %w`. Doc comment: the scoped set equals `resolveRepoAccess`'s, except that an admin with `hide_non_member_projects` sees only their memberships.

Wire in `main.go`: `memoryDeps.Scope = projectService`, `memoryDeps.NamespaceIDs = namespaceMemberRepo`.

- [ ] **Step 4: Run the tests to verify they pass**, plus the package (`go test ./internal/service/ -run 'TestMemory' -v`) and `go build ./...` in `api`.

Expected: PASS, build clean.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/memory.go api/internal/service/memory_rules.go api/internal/service/memory_test.go api/cmd/server/main.go
git commit -m "[ADEVT-231] Search memories across readable repositories"
```

---

### Task 3: `GET /api/v1/memories/search`

**Files:**
- Modify: `api/internal/handler/memory.go`
- Modify: `api/cmd/server/main.go` (register beside `r.Get("/search", search.Search)`, ~line 615)
- Test: `api/internal/handler/memory_test.go`

**Interfaces:**
- Consumes: `service.MemorySearchResult`, `(*MemoryService).Search` (Task 2).
- Produces: `func (h *MemoryHandler) Search(w http.ResponseWriter, r *http.Request)`. `MemoryServicer` gains `Search(ctx context.Context, info *model.AuthInfo, query string, repoID *uuid.UUID, limit int) (*service.MemorySearchResult, error)`. The route is `r.Get("/"+handler.PathMemories+"/search", memories.Search)`. The JSON is as in the spec's "API" section: `{"data":{"results":[…],"truncated":bool}}`, each result `repository{id,name,namespace_slug}`, `path`, `version_id`, `version`, `current_version`, `status`, `author`, `user` (`memoryUserJSON` or null), `agent`, `created_at`, `deleted_at` (string or null), `snippet`. Times go through `memoryTime`.

- [ ] **Step 1: Write the failing tests**

Give `fakeMemory` the fields `query string`, `searchRepo *uuid.UUID`, `search *service.MemorySearchResult` and a `Search` method recording `calls`, `query`, `searchRepo`, `limit`. Add `r.Get("/api/v1/"+PathMemories+"/search", h.Search)` to `serveMemory`'s router.

- `TestMemoryHandler_Search`: the fake returns three hits. (a) Current, with user "Loom Agent", agent "claude-code", `CreatedAt` 2026-12-03 19:00 +02:00, snippet `"a **rollback**"`. (b) Superseded, version 2, current 5. (c) Deleted, `DeletedAt` set, `UserID` nil. `GET /api/v1/memories/search?q=%20migration%20rollback%20` → 200, `f.query == "migration rollback"`, `f.searchRepo == nil`, `f.limit == 0`. `results[0]`: `repository.id/name/namespace_slug`, `path`, `version_id`, `version`, `current_version`, `status == "current"`, `user.display_name == "Loom Agent"`, `agent`, `created_at == "2026-12-03T17:00:00Z"`, `deleted_at == nil`, `snippet`. `results[2]`: `status == "deleted"`, `deleted_at` is a string, `user == nil` (Review Focus 4). `truncated == false`.
- `TestMemoryHandler_SearchEmptyIsArray`: no hits → body contains `"results":[]`.
- `TestMemoryHandler_SearchPassesRepoAndLimit`: `?q=x&repository_id=<uuid>&limit=5` → `*f.searchRepo == id`, `f.limit == 5`. The fake's `Truncated: true` → `truncated == true`.
- `TestMemoryHandler_SearchBadParams`: table of missing `q`, `q=%20%20`, `q` of 501 bytes, `repository_id=nope`, `limit=abc`. Each → 400 with error code `CodeValidationError`, and `f.calls == 0`.
- `TestMemoryHandler_SearchNotFound`: fake error `model.ErrNotFound` → 404.
- `TestMemoryHandler_SearchNoAuth`: `noAuth` → 401.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "memory search handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestMemoryHandler_Search -v'`
Expected: build failure, `h.Search undefined`.

- [ ] **Step 3: Implement `Search`**, response structs and the route

Use `strings.TrimSpace` on `q`. Messages: `"q is required"`, `"q must be at most 500 bytes"` (compare with `service.MemorySearchMaxQueryBytes`), `"repository_id must be a UUID"`, `"limit must be an integer"`. An absent `limit` passes 0. Service errors go through `handleMemoryError(w, r, err, "searching repository memories")`. Results start as `make([]…, 0, n)` so empty encodes `[]`.

- [ ] **Step 4: Run the tests to verify they pass**, plus `go test ./internal/handler/ -run TestMemoryHandler -v` and `go build ./...`.

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/memory.go api/internal/handler/memory_test.go api/cmd/server/main.go
git commit -m "[ADEVT-231] Serve memory search at /api/v1/memories/search"
```

---

### Task 4: MCP tools `search_memories` and `read_memory`

**Files:**
- Create: `mcp/memories.go`
- Create: `mcp/memories_test.go`
- Modify: `mcp/main.go` (register after `searchRepositoryCodeTool`)
- Modify: `api/internal/assistant/types.go` (`ReadOnlyTools`)
- Test: `api/internal/assistant/runner/args_test.go`

**Interfaces:**
- Consumes: the Task 3 endpoint and its JSON; `GET /api/v1/repositories/{id}/memories/file?path=` (JSON `path, version, version_id, content, content_hash, author, updated_at`); `GET /api/v1/repositories/{id}/memories/versions/{versionId}` (JSON `id, path, version, deleted, author, user{id,display_name}|null, created_at, content|null`).
- Produces: `searchMemoriesTool() mcp.Tool`, `handleSearchMemories`, `readMemoryTool() mcp.Tool`, `handleReadMemory`. Client methods `SearchMemories(query, repoID string, limit int)`, `MemoryFile(repoID, path string)` and `MemoryVersion(repoID, versionID string)`. The two read methods go through `c.repoGet(repoID, "memories/file", q, &out)` and `c.repoGet(repoID, "memories/versions/"+url.PathEscape(versionID), nil, &out)`. Search uses `c.doRequest("GET", "/api/v1/memories/search?"+q.Encode(), nil)` with no namespace prefix.

Tool descriptions (exact copy):
- `search_memories`: `"Search repository memories (Claude's memory topic files) across every repository you can read, including older versions and deleted files, beyond the MEMORY.md loaded at session start. Use a few distinctive keywords; \"quoted phrases\", or, and -exclude work. Each file appears once: its current version if that matches, else the newest matching older version. For committed docs and CLAUDE.md, use search_repository_code. Read a hit in full with read_memory."` Params: `query` (required), `repository_id` ("Only search this repository (UUID from list_project_repositories or a previous result)"), `limit` ("Most files to return (default 10, max 50)").
- `read_memory`: `"Read a repository memory file in full: its current version by path, or any version by version_id (from search_memories)."` Params: `repository_id` (required), `path`, `version_id`.

- [ ] **Step 1: Write the failing tests** in `mcp/memories_test.go` (use `codeAPIServer`, `useServerURL`, `callTool`)

- `TestSearchMemories`: wants path `/api/v1/memories/search` and query `{"q": "migration rollback", "repository_id": repoTestID, "limit": "5"}`. The body has three hits (current v4/4 `aidan/weaver` `feedback/migrations.md` claude created `2026-11-20T10:00:00Z`, snippet `"never edit\n  a shipped **migration**"`; superseded v2 of 5 `aidan/loom` `project_db.md` human `2026-10-02T…`; deleted v3, current 4, `deleted_at` `2026-11-01T08:00:00Z`, `aidan/weaver` `old_notes.md` claude `2026-09-14T…`). The text contains, verbatim:
  - `Found 3 memories for "migration rollback":`
  - `1. aidan/weaver · feedback/migrations.md · v4 (current) · claude · 2026-11-20`
  - `   repository_id: ` + the hit's repository ID + ` · version_id: ` + its version ID
  - `   never edit a shipped **migration**` (whitespace collapsed)
  - `2. aidan/loom · project_db.md · v2 of 5 (superseded) · human · 2026-10-02`
  - `3. aidan/weaver · old_notes.md · v3 (deleted 2026-11-01) · claude · 2026-09-14`
  - and not `More matches exist`.
- `TestSearchMemories_Truncated`: one hit, `truncated: true` → the text ends with `More matches exist; narrow the query or raise limit (max 50).\n`.
- `TestSearchMemories_Empty`: no hits → `No memories match "zzz". Use distinctive keywords; common words are ignored.`
- `TestSearchMemories_Errors`: missing `query` → `result.IsError`. The API answering 404 → `result.IsError` and the text contains `Failed to search memories`.
- `TestReadMemory_ByPath`: path `/api/v1/repositories/<id>/memories/file`, query `path=a.md`, body version 3, author claude, `updated_at` `2026-12-03T17:00:00Z`, content `"# A\nbody\n"` → text `"a.md · v3 · claude · 2026-12-03\n\n# A\nbody\n"`.
- `TestReadMemory_ByVersion`: path `/api/v1/repositories/<id>/memories/versions/<vid>`, version 2, author human, user display name `Ada`, `created_at` `2026-11-01T…`, content `"old"` → text `"a.md · v2 · human (Ada) · 2026-11-01\n\nold"`.
- `TestReadMemory_Tombstone`: `deleted: true`, `content: null`, version 4, `created_at` `2026-11-02T…` → text `a.md was deleted at v4 (2026-11-02).`
- `TestReadMemory_Args`: no `repository_id`; neither `path` nor `version_id`; both. Each → `result.IsError`, and the last two say `exactly one of path or version_id`.

In `api/internal/assistant/runner/args_test.go`: `TestReadOnlyTools_IncludeMemoryTools` asserts `search_memories` and `read_memory` are in `assistant.ReadOnlyTools`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "mcp memory tool tests" -- nix develop -c sh -c 'cd mcp && go test ./... -run "TestSearchMemories|TestReadMemory" -v && cd ../api && go test ./internal/assistant/... -run TestReadOnlyTools -v'`
Expected: build failure, `undefined: handleSearchMemories`.

- [ ] **Step 3: Implement `mcp/memories.go`**, register both tools in `mcp/main.go`, and add both names to `ReadOnlyTools`

Dates are the first 10 characters of the RFC 3339 string. The repository label is `namespace_slug + "/" + name`. Collapse snippet whitespace with `strings.Join(strings.Fields(s), " ")`. The status label: `v<version> (current)`, `v<version> of <current_version> (superseded)`, or `v<version> (deleted <deleted_at date>)`. Tool errors use `mcp.NewToolResultError`, as `mcp/repo_code.go` does: `Failed to search memories: %v`, `Failed to read memory: %v`.

- [ ] **Step 4: Run the tests to verify they pass**, then all of `mcp` (`go test ./... -race`) and `api/internal/assistant/...`.

Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add mcp/memories.go mcp/memories_test.go mcp/main.go api/internal/assistant/types.go api/internal/assistant/runner/args_test.go
git commit -m "[ADEVT-231] Add search_memories and read_memory MCP tools"
```

---

### Task 5: Prove it on Postgres, and document it

**Files:**
- Modify: `test/e2e/tests/projects/memories.spec.ts`
- Modify: `docs/ARCHITECTURE.md` ("Repository memories" section ~line 147; the assistant code-tools bullet ~line 300)

**Interfaces:**
- Consumes: the Task 3 endpoint. The spec's existing helpers are `setUp`, `memories`, `auth`, `put`, `createLoggedInUser`, `api.createNamespaceRepository`, `api.assignProjectRepository`, `api.deleteNamespaceRepository` and `getAdminToken`.

- [ ] **Step 1: Write the E2E tests** in a new `test.describe('Repository memory search API', …)`

Add the helper `search(request, token, params: Record<string, string>)` → `request.get(\`${BASE_URL}/api/v1/memories/search?${new URLSearchParams(params)}\`, { headers: auth(token) })`. Each test uses the token ``const tok = `zq${suffix}` `` (suffix from `setUp`) and deletes its repositories in `finally`.

- `'finds current, superseded and deleted files once each'`: put `cur.md` = `alpha ${tok}`; `old.md` v1 = `${tok} beta`, then v2 = `gamma`; `both.md` v1 = `${tok} one`, then v2 = `${tok} two`; `del.md` = `${tok} delta`, then DELETE it. Search `q=tok` as `testUser` → exactly 4 results, one per path. `cur.md` is `current` v1/1, and its snippet contains `**${tok}**`. `old.md` is `superseded` v1, `current_version` 2. `both.md` is `current` v2. `del.md` is `deleted` v1, `current_version` 2, `deleted_at` truthy. Then PUT `del.md` = `epsilon` and search again: `del.md` is `superseded` v1, `current_version` 3, `deleted_at` null (Review Focus 3).
- `'an outsider finds nothing, an admin finds all, repository_id narrows, deleted repositories drop out'`: repo A from `setUp`. Repo B is created and assigned like `setUp` does. Put `a.md` = `${tok}` in A and `b.md` = `${tok}` in B. `testUser` → 2 results, and with `repository_id=A.id` → 1 (`a.md`). An outsider (`createLoggedInUser`) → 200 with 0 results, and with `repository_id=A.id` → 404. The admin token → 2. Delete repo B, then `testUser` → 1 (Review Focus 2, 5).
- `'stop words and stray syntax return 200, and a missing q is 400'`: as `testUser`, `q=the` → 200 with `results` `[]`. `q="unclosed`, `q=-` and `q=or` → 200 each. No `q` → 400.
- `'a worst-case file near 256 KiB is written and indexed up to 100,000 characters'`: ``const head = `zqh${suffix}`, tail = `zqt${suffix}` ``. The content is `head + ' '`, then words ``Ⱥ${i.toString(16)}-Ⱥq${i.toString(16)}`` joined by spaces (i = 1, 2, …) while `Buffer.byteLength(content + ' ' + tail, 'utf8') <= 262000`, then `' ' + tail`. PUT → 201. Search `head` → 1 result. Search `tail` → 0 results (the tail sits past 100,000 characters; this check fails if the index cap is dropped).

- [ ] **Step 2: Run the full E2E suite** (its compose project name is fixed, so take the lock)

Run: `loom job submit -d "E2E suite with memory search" --lock weaver-e2e -- nix develop -c make test-e2e`
Expected: the suite passes, including the four new tests. On failure, read `test/e2e/playwright-report` and fix the owning task's code, not the test's expectations, unless the spec says otherwise.

- [ ] **Step 3: Document it in `docs/ARCHITECTURE.md`**

In "Repository memories", add a bullet covering several points: search (`GET /api/v1/memories/search`, MCP `search_memories` / `read_memory`); the generated `search_vector` over the first 100,000 characters and why (the 1 MB tsvector limit fails writes); one hit per file (current if it matches, else the newest matching version; statuses `current` / `superseded` / `deleted`); and access (one repository via `resolveRepoAccess`, otherwise `ResolveScope` plus namespace memberships, copying `userProjectAccessQuery`'s same-namespace clause). Add `search_memories` and `read_memory` to the assistant code-tools bullet's list of read-only tools.

- [ ] **Step 4: Run the docs lint**

Run: `loom job run -d "docs lint" -- nix develop -c make lint-docs`
Expected: `Docs lint passed`.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/tests/projects/memories.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-231] Prove memory search on Postgres and document it"
```

---

### Final gates

- [ ] `loom job submit -d "API tests" -- nix develop -c make test-api` → PASS, and the coverage of `service` and `handler` does not drop below 80%.
- [ ] `loom job submit -d "MCP tests" -- nix develop -c make test-mcp` → PASS.
- [ ] Task 5's E2E run and docs lint are green on the final commit.
