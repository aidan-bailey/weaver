# Repository Memory Store and API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Store each source repository's Claude memory topic files in Weaver as versioned, attributed files, and serve them over `/api/v1/repositories/{repoId}/memories` for Loom and, later, the audit page.

**Architecture:** A migration adds `memory_files` (one row per repository and path, pointing at its current version) and an append-only `memory_file_versions`. `repository.MemoryRepository` owns the transactions (row lock, version numbering, tombstones). `service.MemoryService` validates paths and content, resolves the author from the caller, applies the read and write access rules (read shared with `RepoCodeService` through an extracted helper), and builds the `MEMORY.md` index. `handler.MemoryHandler` serves six routes.

**Tech Stack:** Go (chi, database/sql on Postgres, zerolog), golang-migrate SQL migrations, Playwright E2E (API-only spec).

**Spec:** `docs/superpowers/specs/2026-12-03-memory-store-design.md`

## Global Constraints

- Layering `handler → service → repository`; interfaces declared in `service`; dependencies injected through constructors (api/CLAUDE.md).
- Wrap every returned error with context (`fmt.Errorf("…: %w", err)`); user-facing errors are `model.NewKeyedError(sentinel, key, msg, nil)`, sent with `writeErrorFromService`.
- New error keys, each added as `"errors.<key>"` to all nine `web/src/i18n/*.json` (ar, de, en, es, fr, ja, ko, pt, zh), translated: `memory_index_not_storable`, `memory_path_invalid`, `memory_content_too_large`, `memory_content_invalid`, `memory_metadata_too_long`, `memory_file_not_found`, `memory_version_not_found`, `memory_file_limit_reached`, `memory_write_forbidden`.
- Version IDs are UUIDv7 (`uuid.Must(uuid.NewV7())`), generated after the file row lock is taken. Times in UTC; JSON times are RFC 3339 UTC.
- Limits (spec values): path 1–255 bytes, at most 4 `/`-separated segments; each segment `^[A-Za-z0-9_][A-Za-z0-9._-]*$`; last segment ends in `.md`; content valid UTF-8, at most 262144 bytes (256 KiB); each metadata field trimmed, at most 200 bytes; at most 500 live files per repository; index at most 200 lines and 25000 bytes; history `limit` 1–100, default 50.
- Root `MEMORY.md`, compared case-insensitively, is refused with `memory_index_not_storable` (400) on every route that takes `path`. `sub/MEMORY.md` is an ordinary file.
- Author is set by the server only: the caller is the `LOOM_AGENT_USER` user → `claude`; anyone else → `human`. No route writes `curation`.
- Read access: system admin; namespace member (any role); member in any role but `customer` of a non-deleted project in the repository's namespace the repository is assigned to. Else, and for system keys and deleted repositories, bare `model.ErrNotFound` (404 "repository not found").
- Write access (PUT, DELETE): system admin; namespace member; project `owner`/`admin`/`member` as above. A project `viewer` gets 403 `memory_write_forbidden`.
- Order of checks: access (404) → `path` → body.
- Commit messages start with `[ADEVT-85]`; no `Co-Authored-By` trailer (rejected by `.githooks/commit-msg`). Stage by path only.
- Run Go through `nix develop -c` (mise is absent on this machine) and heavy commands through `loom job run`/`submit`, e.g. `loom job run -d "memory service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run Memory -race'`.

## Review Focus

1. **CRLF and BOM frontmatter** — a topic file saved with `\r\n` line endings or a UTF-8 BOM must still yield its `name`/`description` in the index (test in Task 3).
2. **Odd paths a client will send** — `./a.md`, `a//b.md`, `a.md/`, `A.MD`, `café.md`, `../a.md`, `.hidden.md`, a 256-byte path: each a 400 `memory_path_invalid`, never a 500 or a stored file (test in Task 3).
3. **Re-creating a deleted file with its old content** — must create a new version, not be swallowed as a no-op (repository logic in Task 2; proven in the Task 6 E2E spec).
4. **DELETE with no body or no Content-Type** — Loom's simplest call; must return 204 (test in Task 5).
5. **A cursor from another file or repository** — must not leak another file's history; 404 `memory_version_not_found` (test in Task 4).

---

### Task 1: Shared repository access helper and project write access

**Files:**
- Create: `api/internal/service/repo_access.go`
- Create: `api/internal/service/repo_access_test.go`
- Modify: `api/internal/service/repo_code.go:167-200` (`visibleRepo` delegates)
- Modify: `api/internal/repository/project_source_repo.go:75-94` (add the write query and method)
- Modify: `api/internal/repository/project_source_repo_test.go` (query-shape test)

**Interfaces:**
- Consumes: `RepoCodeRepos`, `RepoCodeNamespaceMembers`, `RepoCodeProjectAccess` (existing, `repo_code.go`).
- Produces:
  - `type repoReach int` with constants `reachAdmin`, `reachNamespace`, `reachProject`.
  - `func resolveRepoAccess(ctx context.Context, repos RepoCodeRepos, members RepoCodeNamespaceMembers, access RepoCodeProjectAccess, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, repoReach, error)`: the body of today's `visibleRepo`, returning how the caller matched; error cases unchanged (bare `model.ErrNotFound`).
  - `func (r *ProjectSourceRepoRepository) UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)`, running `userProjectWriteAccessQuery`: `userProjectAccessQuery` with `pm.role NOT IN ('customer', 'viewer')` in place of `pm.role <> 'customer'`.

- [ ] **Step 1: Write the failing tests**

`repo_access_test.go`, with in-package fakes for the three interfaces:
- `TestResolveRepoAccess_Admin`: `GlobalRole: model.RoleAdmin` → reach `reachAdmin`, members never called.
- `TestResolveRepoAccess_NamespaceMember` → `reachNamespace`.
- `TestResolveRepoAccess_ProjectMember`: members return `model.ErrNotFound`, access returns true → `reachProject`.
- `TestResolveRepoAccess_Outsider`: access false → `errors.Is(err, model.ErrNotFound)` and `err == model.ErrNotFound` (bare).
- `TestResolveRepoAccess_SystemKey`: `KeyType: model.KeyTypeSystem` → bare `model.ErrNotFound`.
- `TestResolveRepoAccess_DeletedRepo`: repos return `model.ErrNotFound` → bare `model.ErrNotFound`.

`project_source_repo_test.go`: `TestUserProjectWriteAccessQuery_ExcludesViewerAndCustomer` asserts `userProjectWriteAccessQuery` contains `pm.role NOT IN ('customer', 'viewer')`, `sr.deleted_at IS NULL`, `p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "repo access tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/repository/ -run "ResolveRepoAccess|ProjectWriteAccess" -race'`
Expected: FAIL (undefined `resolveRepoAccess`, `userProjectWriteAccessQuery`).

- [ ] **Step 3: Implement `resolveRepoAccess`, `UserHasProjectWriteAccess`, and make `RepoCodeService.visibleRepo` call `resolveRepoAccess` and drop the reach**

- [ ] **Step 4: Run them, plus the existing repo-code tests, to verify they pass**

Run: `loom job run -d "repo access tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/repository/ ./internal/handler/ -race'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/repo_access.go api/internal/service/repo_access_test.go api/internal/service/repo_code.go api/internal/repository/project_source_repo.go api/internal/repository/project_source_repo_test.go
git commit -m "[ADEVT-85] Share the repository access check and add project write access"
```

---

### Task 2: Migration, model and MemoryRepository

**Files:**
- Create: `api/internal/database/migrations/000070_create_memory_store.up.sql`, `000070_create_memory_store.down.sql` (use `make migrate-new name=create_memory_store`; if another branch has taken 000070 by merge time, renumber)
- Create: `api/internal/model/memory.go`
- Create: `api/internal/repository/memory.go`
- Create: `api/internal/repository/memory_test.go`

**Interfaces:**
- Produces (`model/memory.go`):
  ```go
  const (
      MemoryAuthorClaude   = "claude"
      MemoryAuthorHuman    = "human"
      MemoryAuthorCuration = "curation"
  )
  // MemoryVersion is one version of a memory file. Content is nil on a
  // tombstone and in history lists.
  type MemoryVersion struct {
      ID, FileID      uuid.UUID
      Path            string
      Version         int
      Deleted         bool
      Content         *string
      ContentHash     *string
      Author          string
      UserID          *uuid.UUID
      UserDisplayName *string
      LoomWorkspace, LoomSession, Agent *string
      CreatedAt       time.Time
  }
  type MemoryWriteMeta struct{ LoomWorkspace, LoomSession, Agent *string }
  type MemoryWrite struct {
      RepoID       uuid.UUID
      Path         string
      Content      string
      ContentHash  string
      Author       string
      UserID       *uuid.UUID
      Meta         MemoryWriteMeta
      MaxLiveFiles int
  }
  type MemoryDelete struct {
      RepoID uuid.UUID
      Path   string
      Author string
      UserID *uuid.UUID
      Meta   MemoryWriteMeta
  }
  ```
- Produces (`repository/memory.go`), `type MemoryRepository struct{ db *sql.DB }`, `NewMemoryRepository(db *sql.DB) *MemoryRepository`:
  - `ListCurrent(ctx, repoID uuid.UUID) ([]model.MemoryVersion, error)`: live files' current versions with content, ordered by path.
  - `GetCurrent(ctx, repoID uuid.UUID, path string) (*model.MemoryVersion, error)`: `model.ErrNotFound` when missing or deleted.
  - `Put(ctx, w model.MemoryWrite) (*model.MemoryVersion, bool, error)`: bool is "created".
  - `Delete(ctx, d model.MemoryDelete) (*model.MemoryVersion, error)`: `model.ErrNotFound` when missing or already deleted.
  - `ListVersions(ctx, repoID uuid.UUID, path string, beforeVersion, limit int) ([]model.MemoryVersion, error)`: newest first, `version < beforeVersion` when `beforeVersion > 0`, no content selected.
  - `GetVersion(ctx, repoID, versionID uuid.UUID) (*model.MemoryVersion, error)`: with content; `model.ErrNotFound` unless the version's file belongs to `repoID`.
  - Every read joins `LEFT JOIN users u ON u.id = v.user_id` for `UserDisplayName`.

- [ ] **Step 1: Write the migration** exactly as the spec's Schema section (both tables, `memory_files_current_version_fk`, `idx_memory_files_repo_live`; the FK need not be deferred, since the file row is inserted with a NULL `current_version_id` and updated after its first version); the down migration drops the FK constraint, then `memory_file_versions`, then `memory_files`.

- [ ] **Step 2: Write the failing query-shape tests** (no Go test reaches Postgres here, as `repo_mirror_test.go` explains; the E2E spec in Task 6 exercises the queries). Name the SQL as package constants and assert:
  - `TestMemoryQueries_CurrentSetFiltersDeleted`: `listCurrentQuery` and `getCurrentQuery` contain `f.deleted_at IS NULL` and join on `f.current_version_id = v.id`.
  - `TestMemoryPut_LocksFileRow`: `upsertFileQuery` contains `ON CONFLICT (source_repository_id, path) DO NOTHING`; `lockFileQuery` ends in `FOR UPDATE`.
  - `TestMemoryQueries_NextVersion`: `nextVersionQuery` contains `COALESCE(MAX(version), 0) + 1`.
  - `TestMemoryQueries_LiveCount`: `countLiveQuery` contains `deleted_at IS NULL AND current_version_id IS NOT NULL`.
  - `TestMemoryQueries_VersionScopedToRepo`: `getVersionQuery` contains `f.source_repository_id = $1`.

- [ ] **Step 3: Run them to verify they fail**

Run: `loom job run -d "memory repo tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run Memory -race'`
Expected: FAIL (undefined constants).

- [ ] **Step 4: Implement the model and `MemoryRepository`**

`Put` in one `BeginTx`: `upsertFileQuery`; `lockFileQuery` (returns `id`, `current_version_id`, `deleted_at`, and the current version's `content_hash` via a LEFT JOIN on `current_version_id`); if live and the hash equals `w.ContentHash`, return the current version with `false`; if the file is new (no current version) or deleted, run `countLiveQuery` and refuse at `>= w.MaxLiveFiles` with `model.NewKeyedError(model.ErrConflict, "memory_file_limit_reached", "the repository has the maximum number of memory files", nil)`; else `nextVersionQuery`, insert the version with `uuid.Must(uuid.NewV7())`, `UPDATE memory_files SET current_version_id, deleted_at = NULL, updated_at = now()`, commit, return `true`. The cap is soft under concurrent creates of different paths (each locks only its own row); note that in a comment. `Delete`: lock the row; missing or deleted → `model.ErrNotFound`; insert a tombstone (`content`/`content_hash` NULL, `deleted` true); set `current_version_id` and `deleted_at = now()`.

- [ ] **Step 5: Run the tests to verify they pass**

Run: `loom job run -d "memory repo tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run Memory -race && go vet ./...'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/database/migrations/000070_create_memory_store.up.sql api/internal/database/migrations/000070_create_memory_store.down.sql api/internal/model/memory.go api/internal/repository/memory.go api/internal/repository/memory_test.go
git commit -m "[ADEVT-85] Add the memory store tables and repository"
```

---

### Task 3: Path, content and metadata validation and the MEMORY.md index

**Files:**
- Create: `api/internal/service/memory_rules.go`
- Create: `api/internal/service/memory_rules_test.go`

**Interfaces:**
- Produces:
  - Constants `MemoryMaxPathBytes = 255`, `MemoryMaxSegments = 4`, `MemoryMaxContentBytes = 256 << 10`, `MemoryMaxMetaBytes = 200`, `MemoryMaxLiveFiles = 500`, `MemoryIndexMaxLines = 200`, `MemoryIndexMaxBytes = 25000`, `MemoryHistoryDefaultLimit = 50`, `MemoryHistoryMaxLimit = 100`.
  - `func validateMemoryPath(p string) error`: keyed `model.ErrValidation` errors `memory_index_not_storable` or `memory_path_invalid`.
  - `func validateMemoryContent(c string) error`: `memory_content_too_large` (over `MemoryMaxContentBytes` bytes) or `memory_content_invalid` (not valid UTF-8).
  - `func normalizeMemoryMeta(m model.MemoryWriteMeta) (model.MemoryWriteMeta, error)`: trims each field, turns empty into nil, `memory_metadata_too_long` past `MemoryMaxMetaBytes`.
  - `func memoryContentHash(c string) string`: lowercase hex SHA-256.
  - `func buildMemoryIndex(files []model.MemoryVersion) (index string, truncated bool)`.

- [ ] **Step 1: Write the failing tests**

- `TestValidateMemoryPath` (table): valid `a.md`, `feedback_tests.md`, `sub/dir/x.md`, `a/b/c/d.md`, `sub/MEMORY.md`, `1.md`, `_x.md`; `memory_index_not_storable` for `MEMORY.md`, `memory.md`, `Memory.MD`; `memory_path_invalid` for `""`, `/a.md`, `a\b.md`, `./a.md`, `../a.md`, `a//b.md`, `a.md/`, `.hidden.md`, `a.txt`, `A.MD`, `café.md`, `a/b/c/d/e.md`, `strings.Repeat("a", 253) + ".md"` (256 bytes). Assert with `model.ErrorKey(err)`.
- `TestValidateMemoryContent`: `""` ok; exactly 262144 bytes ok; 262145 → `memory_content_too_large`; `"\xff"` → `memory_content_invalid`.
- `TestNormalizeMemoryMeta`: `"  weaver "` → `"weaver"`; `"   "` → nil; 201 bytes → `memory_metadata_too_long`.
- `TestMemoryContentHash`: `memoryContentHash("test")` == `"9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"`.
- `TestBuildMemoryIndex_Frontmatter`: files `b.md` (`---\nname: Bee\ndescription: "the b one"\n---\nbody`) and `a.md` (no frontmatter) → `"- [a](a.md)\n- [Bee](b.md) — the b one\n"` (sorted by path, quotes stripped, path stem fallback, no ` — ` without a description).
- `TestBuildMemoryIndex_CRLFAndBOM`: `"﻿---\r\nname: Crlf\r\ndescription: d\r\n---\r\n"` → line `- [Crlf](c.md) — d`.
- `TestBuildMemoryIndex_BlockScalarIgnored`: `description: >` → no description part.
- `TestBuildMemoryIndex_Truncates`: 201 files → 200 lines, `truncated == true`; files whose lines total over 25000 bytes → output ≤ 25000 bytes, ends on a whole line, `truncated == true`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "memory rules tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "MemoryPath|MemoryContent|MemoryMeta|MemoryIndex" -race'`
Expected: FAIL (undefined).

- [ ] **Step 3: Implement the functions in `memory_rules.go`**

Frontmatter: strip a leading BOM, normalize `\r\n` to `\n`, require the first line `---` and a closing `---` line; read only lines matching `^(name|description):\s*(.*)$`; strip one pair of matching `"`/`'`; a value of `>`, `|`, `>-`, `|-` or empty counts as absent.

- [ ] **Step 4: Run them to verify they pass** (same command). Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/memory_rules.go api/internal/service/memory_rules_test.go
git commit -m "[ADEVT-85] Validate memory paths and content and build the MEMORY.md index"
```

---

### Task 4: MemoryService

**Files:**
- Create: `api/internal/service/memory.go`
- Create: `api/internal/service/memory_test.go`

**Interfaces:**
- Consumes: `resolveRepoAccess`, `reach*` (Task 1); `model.Memory*` and the `MemoryRepository` method set (Task 2); Task 3's functions and constants.
- Produces:
  ```go
  type MemoryStore interface { /* the six MemoryRepository methods, same signatures */ }
  type MemoryProjectAccess interface {
      UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
      UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
  }
  type MemoryUsers interface {
      GetByEmail(ctx context.Context, email string) (*model.User, error)
  }
  type MemoryDeps struct {
      Store            MemoryStore
      Repos            RepoCodeRepos
      NamespaceMembers RepoCodeNamespaceMembers
      ProjectAccess    MemoryProjectAccess
      Users            MemoryUsers
      AgentUserEmail   string // "" when Loom is not configured
  }
  type MemorySet struct {
      Files          []model.MemoryVersion
      Index          string
      IndexTruncated bool
  }
  type MemoryVersionPage struct {
      Versions   []model.MemoryVersion
      NextCursor *uuid.UUID
  }
  func NewMemoryService(d MemoryDeps) *MemoryService
  func (s *MemoryService) List(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*MemorySet, error)
  func (s *MemoryService) Get(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*model.MemoryVersion, error)
  func (s *MemoryService) Put(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path, content string, meta model.MemoryWriteMeta) (*model.MemoryVersion, bool, error)
  func (s *MemoryService) Delete(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, meta model.MemoryWriteMeta) error
  func (s *MemoryService) Versions(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string, cursor *uuid.UUID, limit int) (*MemoryVersionPage, error)
  func (s *MemoryService) Version(ctx context.Context, info *model.AuthInfo, repoID, versionID uuid.UUID) (*model.MemoryVersion, error)
  ```

- [ ] **Step 1: Write the failing tests** (in-package fakes for every interface; the store fake records its last `MemoryWrite`/`MemoryDelete`):
- `TestMemoryList_BuildsIndex`: store returns two files → `Files` passed through, `Index` equals `buildMemoryIndex` of them.
- `TestMemory_ReadAccessDenied`: outsider, system key, deleted repo → every method returns bare `model.ErrNotFound`, store never called.
- `TestMemoryPut_ViewerForbidden`: reach project, `UserHasProjectWriteAccess` false → keyed `model.ErrForbidden` `memory_write_forbidden`, store not called; `Delete` likewise.
- `TestMemoryPut_ProjectMemberAllowed`, `TestMemoryPut_NamespaceMemberAllowed` (write access not queried), `TestMemoryPut_AdminAllowed`.
- `TestMemoryPut_AuthorClaudeForAgentUser`: `Users.GetByEmail("loom-agent@x")` returns a user whose ID equals `info.UserID` → `MemoryWrite.Author == model.MemoryAuthorClaude`, `UserID` set.
- `TestMemoryPut_AuthorHumanForOthers`, `TestMemoryPut_AuthorHumanWhenLoomUnconfigured` (`AgentUserEmail == ""`, `GetByEmail` never called), `TestMemoryPut_AuthorHumanWhenAgentUserMissing` (`model.ErrNotFound`); a `GetByEmail` error other than not-found is returned wrapped.
- `TestMemoryPut_PassesHashAndCap`: `ContentHash == memoryContentHash(content)`, `MaxLiveFiles == MemoryMaxLiveFiles`, metadata trimmed.
- `TestMemoryPut_CheckOrder`: an outsider with an invalid path gets `model.ErrNotFound`, not a validation error; a member with an invalid path and invalid content gets the path error.
- `TestMemoryGet_IndexPathRefused`: `Get(…, "MEMORY.md")` → `memory_index_not_storable`.
- `TestMemoryGet_NotFoundKeyed` and `TestMemoryDelete_NotFoundKeyed`: store `model.ErrNotFound` → keyed `memory_file_not_found`.
- `TestMemoryVersions_FirstPageEmptyIsNotFound`: no cursor, store returns none → `memory_file_not_found`.
- `TestMemoryVersions_Cursor`: cursor resolves via `GetVersion` to version 7 of the same path → `ListVersions` called with `beforeVersion 7`; limit 0 → 50, 500 → 100; a full page sets `NextCursor` to the last ID, a short page leaves it nil (fetch `limit+1` to decide).
- `TestMemoryVersions_ForeignCursor`: cursor whose version has a different `Path`, or `GetVersion` returns `model.ErrNotFound` → `memory_version_not_found`.
- `TestMemoryVersion_NotFoundKeyed` → `memory_version_not_found`.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "memory service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run Memory -race'`
Expected: FAIL.

- [ ] **Step 3: Implement `MemoryService`** following the Global Constraints' check order. The agent user is looked up per write (no cache).

- [ ] **Step 4: Run the tests to verify they pass, with coverage**

Run: `loom job run -d "memory service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race -cover'`
Expected: PASS; package coverage not below its current figure.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/memory.go api/internal/service/memory_test.go
git commit -m "[ADEVT-85] Add the memory service"
```

---

### Task 5: Handler, routes and error keys

**Files:**
- Create: `api/internal/handler/memory.go`
- Create: `api/internal/handler/memory_test.go`
- Modify: `api/internal/handler/paths.go` (add `PathMemories = "memories"`)
- Modify: `api/cmd/server/main.go:293-302` (build `repository.NewMemoryRepository(db)` and `service.NewMemoryService`, with `AgentUserEmail: loomCfg.AgentUser` when `loomCfg != nil`; `loomCfg` is loaded at line 305, so construct the memory service after it) and `:579-584` (routes)
- Modify: `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` (the nine keys)

**Interfaces:**
- Consumes: `MemoryService` methods (Task 4) through `type MemoryServicer interface` declared in `handler/memory.go` with the same six signatures.
- Produces: `NewMemoryHandler(svc MemoryServicer) *MemoryHandler` and handlers `List`, `GetFile`, `PutFile`, `DeleteFile`, `ListVersions`, `GetVersion`, routed inside the existing `r.Route("/"+handler.PathRepositories+"/{repoId}", …)`:
  ```go
  r.Route("/"+handler.PathMemories, func(r chi.Router) {
      r.Get("/", memories.List)
      r.Get("/file", memories.GetFile)
      r.Put("/file", memories.PutFile)
      r.Delete("/file", memories.DeleteFile)
      r.Get("/versions", memories.ListVersions)
      r.Get("/versions/{versionId}", memories.GetVersion)
  })
  ```
- JSON (inside the `writeData` envelope), exactly the spec's API section: list `{files:[{path, version, version_id, content, content_hash, author, updated_at}], index, index_truncated}`; version object `{id, path, version, deleted, content_hash, author, user:{id, display_name}|null, loom_workspace, loom_session, agent, created_at, content?}` with `content` present (null on a tombstone) only from `GetFile`, `GetVersion` and `PutFile`; history `{versions:[…], next_cursor}`. PUT body `{content, loom_workspace?, loom_session?, agent?}`; DELETE takes the same three metadata fields as an optional body.

- [ ] **Step 1: Write the failing tests** (fake `MemoryServicer`; requests through a chi router with the auth-info middleware, like `serveRepoCode` in `repo_code_test.go`):
- `TestMemoryHandler_List`: 200, body shape, `updated_at` RFC 3339 UTC.
- `TestMemoryHandler_PutCreated` → 201 with the version and `content`; `TestMemoryHandler_PutUnchanged` (service returns `false`) → 200; the `path` query and the three metadata fields reach the service.
- `TestMemoryHandler_PutMissingContent`: `{}` → 400 `memory_content_invalid`, service not called; malformed JSON → 400.
- `TestMemoryHandler_DeleteNoBody`: no body, no Content-Type → 204; `TestMemoryHandler_DeleteWithMeta`: metadata reaches the service.
- `TestMemoryHandler_ListVersions`: `cursor` parsed and passed; `limit=abc` → passed as 0; malformed `cursor` → 404 `memory_version_not_found`, service not called; `content` absent from each entry.
- `TestMemoryHandler_GetVersionTombstone`: `content` is JSON `null`, `deleted` true.
- `TestMemoryHandler_Errors` (table): bare `model.ErrNotFound` → 404 "repository not found" with no key; keyed not-found → 404 with key; validation → 400; `ErrForbidden` keyed → 403 `memory_write_forbidden`; `ErrConflict` → 409; other → 500.
- `TestMemoryHandler_BadRepoID` → 404; no auth info → 401.

- [ ] **Step 2: Run them to verify they fail**

Run: `loom job run -d "memory handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run Memory -race'`
Expected: FAIL.

- [ ] **Step 3: Implement the handler, the routes and the wiring; add the nine error keys to every locale file**

JSON decoding (malformed body, missing `content`) is answered by the handler before the service runs; that is the one exception to "access first", and it reveals nothing about the repository.

- [ ] **Step 4: Run the API tests, the build and the i18n suite**

Run: `loom job run -d "api tests and i18n" -- nix develop -c sh -c 'cd api && go build ./... && go test ./internal/handler/ ./internal/service/ -race -cover && cd ../web && npx vitest run src/i18n/i18n.test.ts'`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/handler/memory.go api/internal/handler/memory_test.go api/internal/handler/paths.go api/cmd/server/main.go web/src/i18n/*.json
git commit -m "[ADEVT-85] Serve repository memories under /repositories/{repoId}/memories"
```

---

### Task 6: E2E API spec and architecture docs

**Files:**
- Create: `test/e2e/tests/projects/memories.spec.ts`
- Modify: `test/e2e/lib/api.ts` (only if a helper is missing; reuse `createNamespaceRepository`, `updateNamespaceRepository`, `assignProjectRepository`, `addMember`, `createWorkItem`)
- Modify: `docs/ARCHITECTURE.md` (a "Repository memories" subsection after "Read-only mirrors")

**Interfaces:**
- Consumes: the routes and JSON of Task 5; `ensureLoomAgent`, `createLoggedInUser`, `stubSessions`, `LOOM_WORKSPACE` from `test/e2e/lib/loom.ts`.

- [ ] **Step 1: Write the spec.** Set up as `setUp` in `test/e2e/tests/workitems/agent-session.spec.ts` does (generic repo `https://git.example.test/e2e/mem-<suffix>`, mapped to `LOOM_WORKSPACE`, assigned to `testProject`, bot a `member`), with the same cleanup. Tests:
  - **versions across delete and re-create:** `testUser` PUTs `a.md` "one" → 201, `version` 1, `author` "human"; PUTs "one" again → 200, `version` 1; PUTs "two" → 201, `version` 2; DELETE → 204; GET `file?path=a.md` → 404 `error.error_key` `memory_file_not_found`; GET list excludes `a.md`; PUT "two" → 201, `version` 4; `versions?path=a.md` → versions `[4,3,2,1]`, entry 3 `deleted` true, no entry has `content`; `versions?path=a.md&limit=2` → `[4,3]` and a `next_cursor`, following it → `[2,1]` and `next_cursor` null.
  - **MEMORY.md refused:** PUT `MEMORY.md` and `memory.md` → 400 `memory_index_not_storable`.
  - **access:** a viewer (`createLoggedInUser` + `addMember(..., 'viewer')`) GETs the list → 200, PUTs → 403 `memory_write_forbidden`; a user outside the project GETs → 404.
  - **Loom Agent writes as Claude:** start an agent session through the API on an item linked to the repo (as `agents-page.spec.ts` does with `request.post(sessionUrl, …)`), read `WEAVER_API_KEY` from `stubSessions`, PUT `b.md` with `---\nname: Bee\ndescription: the b one\n---\n` and `loom_workspace` `LOOM_WORKSPACE` → 201, `author` "claude", `user.display_name` "Loom Agent", `loom_workspace` echoed; GET the list as `testUser` → `index` contains `- [Bee](b.md) — the b one`.

- [ ] **Step 2: Run the spec in the Docker stack** with the per-spec procedure in `docs/claude/e2e-one-spec-docker.md` (compose project `weaver-e2e-adevt85`, spec path `tests/projects/memories.spec.ts`), through `loom job run`.
Expected: the four tests pass. Then the full suite: `loom job submit -d "full e2e" --lock weaver-e2e -- make test-e2e`; expected: no new failures.

- [ ] **Step 3: Write the ARCHITECTURE subsection:** the two tables and what `deleted_at` means on `memory_files`; tombstones; last write wins by row lock and the no-op write; author from the caller (`LOOM_AGENT_USER` → `claude`); read vs write access; `MEMORY.md` never stored, generated on fetch from frontmatter; the routes; link the spec.

- [ ] **Step 4: Run the docs lint and the full API gate**

Run: `loom job run -d "lint-docs and test-api" -- nix develop -c make lint-docs test-api`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add test/e2e/tests/projects/memories.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-85] Test the memory API end to end and document the store"
```
