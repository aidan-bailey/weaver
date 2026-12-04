# Memory Audit Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Memories view for each repository where project members browse, audit (history, attribution, diffs) and edit Claude's memory files, and viewers read only.

**Architecture:** Two additive fields on `GET /api/v1/repositories/{repoId}/memories` (`can_write`, opt-in `deleted_files`). A new page `RepositoryMemoriesPage` at `/projects/:projectKey/repositories/:repoId/memories/*`: a sidebar file list plus a file view with Content | History tabs. All logic that can be wrong (path rules, frontmatter, diffs, tree grouping, previous-version choice, the write check decision) lives in pure, client-free modules with Vitest tests. UI flows are covered by one Playwright spec.

**Tech Stack:** Go 1.25 (chi, database/sql, Postgres), React 19 + Vite + TanStack Query 5 + i18next + react-router-dom 7 (`<BrowserRouter>`), react-markdown + remark-gfm, `diff` 9.0.0 (new), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-04-memory-audit-page-design.md`. Read it before any task: section numbers (§N) below refer to it.

## Global Constraints

- Commit messages start with `[ADEVT-87]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A`/`.`/`commit -a`.
- Toolchain: mise is absent on this machine. Run Go and npm through `nix develop -c …`. Heavy runs (go test, vitest, tsc, eslint, builds, E2E) go through `loom job run -d "<what>" -- <cmd>` (or `loom job submit`), never bare.
- API changes are additive only: `files`, `index`, `index_truncated` are unchanged; a tombstone never appears in `files` (Loom writes `files` to disk).
- Path rules mirror `validateMemoryPath` exactly: 1–255 bytes, ends `.md`, ≤4 `/`-segments, each `^[A-Za-z0-9_][A-Za-z0-9._-]*$`, root `MEMORY.md` (any case) → `memory_index_not_storable`, else `memory_path_invalid`.
- Content ≤ 256 KiB = 262144 UTF-8 bytes. History page size 50 (server max 100). `MEMORY.md` caps: 200 lines / 25,000 bytes.
- Every UI string in `web/src/i18n/en.json` under `memories.*` and translated in all nine locales (`ar de en es fr ja ko pt zh`), keeping `{{var}}` placeholders (enforced by `web/src/i18n/i18n.test.ts`, which also rejects values identical to English). The nine `errors.memory_*` keys already exist. Don't re-add them.
- API errors are shown with `getLocalizedError(err, t, 'memories.<fallback>')`. Destructive confirms use `<Modal>` (`web/src/components/ui/Modal.tsx`). Success uses an inline green lucide `<Check>` cleared after ~2 s, never a toast. No native `title` tooltips (use the `relative group/<name>` span pattern in `web/CLAUDE.md`). Times arrive in UTC and are shown in the user's timezone.
- Vitest has no DOM: unit-test pure modules only, in `*.test.ts` beside them. A tested module must not import `@/api/client` directly or transitively.
- Keep a component that observes a query mounted while the query is in error (`docs/claude/query-error-remount-loop.md`).
- "Saved edits reach Claude from the next session Loom launches" appears in the page subtitle, after every successful write, and in the delete confirmation.

## Review Focus

1. **A path that exists only as a deleted file, typed into New file.** Expect it to be allowed and to re-create the file with its old history continuing. It must not be refused as "already exists". Pinned in Task 3 (`isLivePath` only checks live files) and Task 9 E2E.
2. **Unicode content near the 256 KiB cap** (CJK, emoji). Expect the byte counter to count UTF-8 bytes, not `string.length`. Pinned in Task 3 `utf8ByteLength` tests.
3. **A history page boundary.** The selected version is the last row loaded, so its "previous" is on the next page. Expect the page to load more before diffing, not to diff against empty. Pinned in Task 4 `previousVersion` returning `'needs-more'`.
4. **Frontmatter with CRLF line endings or a BOM**, as files written on Windows have. Expect fields to parse the same as the server's `memoryFrontmatter`. Pinned in Task 3 tests.
5. **A viewer opening a deleted file.** Expect no Restore button, while History still works. Pinned in Task 7 (`canWrite` gating) and Task 9 viewer E2E.

---

### Task 1: API — `can_write` and `include_deleted` on `GET /memories`

**Files:**
- Modify: `api/internal/repository/memory.go` (add `listDeletedQuery`, `ListDeleted`)
- Modify: `api/internal/repository/memory_test.go`
- Modify: `api/internal/service/memory.go` (`MemoryStore` interface, `MemorySet`, `canWrite`, `List`)
- Modify: `api/internal/service/memory_test.go` (`memStore` fake gains `ListDeleted`)
- Modify: `api/internal/handler/memory.go` (`MemoryServicer.List` signature, `memoryListResponse`, `List`)
- Modify: `api/internal/handler/memory_test.go`
- Modify: `docs/superpowers/specs/2026-12-03-memory-store-design.md` (API section), `docs/ARCHITECTURE.md` "Repository memories" bullets

**Interfaces:**
- Produces (JSON, consumed by Task 5): `GET …/memories[?include_deleted=true]` → `{ files, index, index_truncated, can_write: boolean, deleted_files?: [{ path, version, version_id, author, deleted_at }] }`. `deleted_files` is present only when `include_deleted=true` (exact string). `deleted_at` is the tombstone version's `created_at`, RFC3339 UTC.
- Produces (Go): `(*MemoryRepository).ListDeleted(ctx, repoID uuid.UUID) ([]model.MemoryVersion, error)`, which returns tombstone current versions with Content nil, ordered by path. `MemoryStore` gains the same method. `MemorySet` gains `CanWrite bool` and `Deleted []model.MemoryVersion`. `(*MemoryService).List(ctx, info, repoID, includeDeleted bool)`. `MemoryServicer.List` gains the same `includeDeleted bool`.
- `canWrite` is split into `writeAllowed(ctx, info, repoID) (bool, error)`, where viewer → `(false, nil)` and a DB error → `(false, err)`. `canWrite` wraps it and returns the existing `memory_write_forbidden` keyed error on false. `List` calls `writeAllowed` after `canRead` succeeds.

- [ ] **Step 1: Write failing tests**
  - `repository/memory_test.go`: `TestMemoryQueries_DeletedSet`. `listDeletedQuery` contains `f.deleted_at IS NOT NULL`, `f.current_version_id = v.id`, `f.source_repository_id = $1`, `ORDER BY f.path`, and selects `NULL` instead of `v.content` (use `memoryVersionColumns("NULL")`).
  - `service/memory_test.go`:
    - `TestMemoryList_CanWriteForMember` (project member with write → `CanWrite == true`).
    - `TestMemoryList_CanWriteFalseForViewer` (`asProjectMember(false)` → `CanWrite == false`, err nil).
    - `TestMemoryList_CanWriteTrueForNamespaceMemberAndAdmin`.
    - `TestMemoryList_WriteCheckErrorFails` (`memAccess` write-access error → List returns error).
    - `TestMemoryList_DeletedOnlyWhenAsked` (`includeDeleted=false` → `Deleted` nil and `ListDeleted` not called; true → the fake's deleted list returned; `Files` unchanged either way).
  - `handler/memory_test.go`:
    - `TestMemoryHandler_ListCanWrite` (`fakeMemory.set.CanWrite` true and false → `data["can_write"]`).
    - `TestMemoryHandler_ListIncludeDeleted` (`?include_deleted=true` → fake receives `includeDeleted==true`; `deleted_files[0]` has `path`, `version`, `version_id`, `author`, `deleted_at` `"2026-12-03T17:00:00Z"`, and no `content` key).
    - `TestMemoryHandler_ListNoDeletedKeyByDefault` (no param, and `?include_deleted=1` → `deleted_files` key absent).
    - `TestMemoryHandler_ListFilesNeverTombstones` (a `Deleted` entry never appears in `files`).
  - Update `fakeMemory.List` to record `includeDeleted`, and keep every existing test passing.
- [ ] **Step 2: Run, expect compile failures/FAIL**
  `loom job run -d "memory api tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -run "Memory" -race'`
- [ ] **Step 3: Implement** the repository query and method, the service changes and the handler. Declare `DeletedFiles *[]memoryDeletedJSON \`json:"deleted_files,omitempty"\``: nil when not asked (key absent), and a pointer to a non-nil slice when asked (so `include_deleted=true` with no deleted files yields `[]`). Add a code comment by `ListDeleted` that the deleted set has no row cap or partial index, and to add one if it grows.
- [ ] **Step 4: Run, expect PASS.** Same command, then the whole of `./internal/...` for those three packages without `-run`, to keep coverage.
- [ ] **Step 5: Docs.** In the store spec's API section and `docs/ARCHITECTURE.md`'s memories bullets, add one line each for `can_write` and `include_deleted` → `deleted_files` (live `files` unchanged).
- [ ] **Step 6: Commit** `[ADEVT-87] Memory list: can_write and include_deleted`

### Task 2: Add `diff` and the shared memory types

**Files:**
- Modify: `web/package.json`, `web/package-lock.json` (`"diff": "9.0.0"`, exact pin, in `dependencies`)
- Create: `web/src/utils/memoryTypes.ts`

**Interfaces:**
- Produces: in `memoryTypes.ts` (client-free, types only):
  `export type MemoryAuthor = 'claude' | 'human' | 'curation'`;
  `MemoryFile { path; version; version_id; content; content_hash: string | null; author: MemoryAuthor; updated_at }`;
  `MemoryDeletedFile { path; version; version_id; author: MemoryAuthor; deleted_at }`;
  `MemoryList { files: MemoryFile[]; index: string; index_truncated: boolean; can_write: boolean; deleted_files?: MemoryDeletedFile[] }`;
  `MemoryUser { id; display_name }`;
  `MemoryVersion { id; path; version; deleted; content_hash: string | null; author: MemoryAuthor; user: MemoryUser | null; loom_workspace: string | null; loom_session: string | null; agent: string | null; created_at }`;
  `MemoryVersionWithContent = MemoryVersion & { content: string | null }`;
  `MemoryHistoryPage { versions: MemoryVersion[]; next_cursor: string | null }`.
  (All string fields unless shown otherwise.)

- [ ] **Step 1:** `loom job run -d "add diff" -- nix develop -c sh -c 'cd web && npm install --save-exact diff@9.0.0'`. Confirm `package.json` shows `"diff": "9.0.0"` and that no `@types/diff` was added (v8+ ships types).
- [ ] **Step 2:** Write `memoryTypes.ts`.
- [ ] **Step 3:** `loom job run -d "web typecheck" -- nix develop -c sh -c 'cd web && npm run typecheck'`. Expect PASS.
- [ ] **Step 4: Commit** `[ADEVT-87] Add diff and memory types`

### Task 3: Pure modules — path rules and frontmatter

**Files:**
- Create: `web/src/utils/memoryPath.ts`, `web/src/utils/memoryPath.test.ts`
- Create: `web/src/utils/memoryFrontmatter.ts`, `web/src/utils/memoryFrontmatter.test.ts`

**Interfaces:**
- Produces (`memoryPath.ts`):
  - `MEMORY_MAX_CONTENT_BYTES = 262144`.
  - `validateMemoryPath(p: string): 'memory_path_invalid' | 'memory_index_not_storable' | null`.
  - `memoryPathConflict(p: string, livePaths: readonly string[]): 'parent_is_file' | 'is_directory' | null`. This is the ADEVT-99 guard: `parent_is_file` when some proper prefix directory of `p` (e.g. `a.md` for `a.md/b.md`) is in `livePaths`; `is_directory` when some live path starts with `p + '/'`.
  - `isLivePath(p: string, livePaths: readonly string[]): boolean`.
  - `utf8ByteLength(s: string): number` (via `new TextEncoder().encode(s).length`).
- Produces (`memoryFrontmatter.ts`):
  - `type Frontmatter = { status: 'none' } | { status: 'malformed' } | { status: 'ok'; fields: { key: string; value: string }[]; name: string; description: string }`.
  - `splitMemory(content: string): { frontmatter: Frontmatter; body: string }`.
  - Rules: strip a leading U+FEFF and normalize CRLF→LF first. `none` when the first line, trimmed, isn't `---` (body = whole content). `malformed` when it is but no closing `---` line follows (body = whole content). Otherwise `ok`: `fields` is every top-level key line `^([A-Za-z0-9_.-]+):\s*(.*)$` in order, and indented continuation lines are appended to the previous field's value, joined with `\n`, raw. `name`/`description` use exactly the server's `memoryScalar` rules (trim; `> | >- |- >+ |+` → `''`; strip one pair of matching surrounding `"`/`'`; trim). Body = text after the closing line, with one leading blank line removed.

- [ ] **Step 1: Write failing tests.**
  - `memoryPath.test.ts`, `describe('validateMemoryPath')`: one table that ports every row of `TestValidateMemoryPath` and `TestValidateMemoryPath_LongestAllowed` in `api/internal/service/memory_rules_test.go`, with the same expected key. Add these rows if they aren't already there:
    `'a.md'→null`, `'d1/d2/d3/f.md'→null`, `'d1/d2/d3/d4/f.md'→'memory_path_invalid'`, `'MEMORY.md'→'memory_index_not_storable'`, `'memory.MD'→'memory_index_not_storable'`, `'sub/MEMORY.md'→null`, `'.hidden.md'→'memory_path_invalid'`, `'a.txt'→'memory_path_invalid'`, `''→'memory_path_invalid'`, `'a//b.md'→'memory_path_invalid'`, `'/a.md'→'memory_path_invalid'`, `'a b.md'→'memory_path_invalid'`, `'x'.repeat(253)+'.md'→'memory_path_invalid'` (256 bytes), `'x'.repeat(252)+'.md'→null`.
  - `memoryPathConflict`: `('a.md/b.md', ['a.md'])→'parent_is_file'`, `('a.md', ['a.md/b.md'])→'is_directory'`, `('a/b.md', ['a.md'])→null`, `('ab.md', ['a.md/x.md'])→null`.
  - `isLivePath('old.md', [])→false` (a deleted-only path is not live; Review Focus 1).
  - `utf8ByteLength('é')→2`, `('日本')→6`, `('😀')→4`, and `'a'.repeat(262144)` → exactly `MEMORY_MAX_CONTENT_BYTES`.
  - `memoryFrontmatter.test.ts`:
    - `none` for `'# Title'`.
    - `malformed` for `'---\nname: x\n'`.
    - `ok` with `name 'A'` and `description 'B'` for `'---\nname: "A"\ndescription: \'B\'\n---\n\nbody'`, with body `'body'`.
    - The same result for the CRLF + BOM variant (Review Focus 4).
    - `description: >` → `''`.
    - Nested `metadata:\n  type: user` → field `{key:'metadata', value:'\n  type: user'}` kept raw, with `fields` order preserved.
    - A body containing a later `---` line is not cut.
- [ ] **Step 2: Run, expect FAIL.** `loom job run -d "vitest memory path/frontmatter" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryPath.test.ts src/utils/memoryFrontmatter.test.ts'`
- [ ] **Step 3: Implement** both modules.
- [ ] **Step 4: Run, expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-87] Memory path rules and frontmatter parsing`

### Task 4: Pure modules — tree, history, diff, write check

**Files:**
- Create: `web/src/utils/memoryTree.ts` (+ `.test.ts`)
- Create: `web/src/utils/memoryHistory.ts` (+ `.test.ts`)
- Create: `web/src/utils/memoryDiff.ts` (+ `.test.ts`)
- Create: `web/src/utils/memoryWriteCheck.ts` (+ `.test.ts`)

**Interfaces:**
- Consumes: `memoryTypes.ts` (Task 2).
- Produces:
  - `memoryTree.ts`: `type MemoryTreeRow = { kind: 'dir'; path: string; name: string; depth: number } | { kind: 'file'; path: string; name: string; depth: number; deleted: boolean; file?: MemoryFile; deletedFile?: MemoryDeletedFile }`. `buildMemoryTree(files: MemoryFile[], deleted: MemoryDeletedFile[] = []): MemoryTreeRow[]` returns depth-first rows sorted by path segment (directories and files interleaved by name, as in `ls`). A directory row is emitted once before its first child, and deleted files are merged in place. A path that is both live and in `deleted` (can't happen; defend anyway) shows once, as live.
  - `memoryHistory.ts`: `previousVersion(versions: MemoryVersion[], selectedId: string, hasMore: boolean): { kind: 'version'; version: MemoryVersion } | { kind: 'empty'; reason: 'first' | 'recreated' } | { kind: 'needs-more' } | { kind: 'none' }`. Rules: selected is a tombstone → `none`. Walk older from the selected row: the first older row that is a tombstone → `empty/recreated`; the first older non-tombstone → `version`. No older rows loaded: `hasMore` → `needs-more`, else (v1) → `empty/first`. Also `lastLiveVersion(versions: MemoryVersion[]): MemoryVersion | null` (the newest non-tombstone; used for a deleted file).
  - `memoryDiff.ts`: `type DiffLine = { kind: 'add' | 'del' | 'same'; text: string; oldNo: number | null; newNo: number | null }`; `type DiffBlock = { kind: 'lines'; lines: DiffLine[] } | { kind: 'collapsed'; lines: DiffLine[] }`. `diffMemory(oldText: string, newText: string, context = 3): DiffBlock[]` uses `diffLines` from `diff` and splits each change's `value` into lines (drop the trailing empty string produced by a final `\n`). An unchanged run longer than `2*context` lines becomes `lines`(first `context`) + `collapsed`(middle) + `lines`(last `context`). A leading or trailing unchanged run keeps only the `context` lines nearest the change. Identical inputs → `[]`. Also `diffStats(blocks): { added: number; removed: number }`.
  - `memoryWriteCheck.ts`: `type WriteCheck = { kind: 'ok' } | { kind: 'changed'; current: MemoryVersionWithContent } | { kind: 'gone' } | { kind: 'exists'; current: MemoryVersionWithContent }`. `decideWrite(intent: 'update' | 'create', expectedVersionId: string | null, fresh: MemoryVersionWithContent | null): WriteCheck`. For update: `fresh` null → `gone`; `fresh.id !== expectedVersionId` → `changed`; else `ok`. For create: `fresh` null → `ok`; else `exists`.

- [ ] **Step 1: Write failing tests** for each module:
  - `memoryTree`:
    - `['b.md','a/x.md','a/y.md']` → rows `dir a`, `file a/x.md (depth 1)`, `file a/y.md`, `file b.md`.
    - A deleted `a/z.md` slots after `a/y.md` with `deleted: true`.
    - Empty input → `[]`.
  - `memoryHistory` (Review Focus 3):
    - `[v3,v2,v1]` select v3 → v2.
    - Select v1, `hasMore=false` → `empty/first`.
    - Select the last loaded row with `hasMore=true` → `needs-more`.
    - `[v4, v3(tombstone), v2]` select v4 → `empty/recreated`.
    - Select v3 (tombstone) → `none`.
    - `lastLiveVersion([v3 tomb, v2, v1])` → v2.
  - `memoryDiff`:
    - Identical → `[]`.
    - `'a\nb\nc\n'`→`'a\nB\nc\n'` gives del `b`, add `B`, line numbers old 2 / new 2.
    - 20 identical lines with a change at line 10 and `context=3` gives exactly one `collapsed` block before and one after, and the visible `same` lines number 6.
    - Old `''` → all `add`.
    - A missing trailing newline doesn't produce a phantom empty line.
    - `diffStats` counts.
  - `memoryWriteCheck`: all five branches above.
- [ ] **Step 2: Run, expect FAIL.** `loom job run -d "vitest memory pure modules" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryTree.test.ts src/utils/memoryHistory.test.ts src/utils/memoryDiff.test.ts src/utils/memoryWriteCheck.test.ts'`
- [ ] **Step 3: Implement** the four modules.
- [ ] **Step 4: Run, expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-87] Memory tree, history, diff and write-check helpers`

### Task 5: API client and hooks

**Files:**
- Create: `web/src/api/memories.ts`
- Create: `web/src/hooks/useMemories.ts`

**Interfaces:**
- Consumes: `memoryTypes.ts`, `memoryWriteCheck.ts`; `api` from `./client` (pattern: `web/src/api/repoCode.ts`; the routes take no namespace prefix: `/repositories/${repoId}/memories…`).
- Produces (`memories.ts`):
  - `memoriesApi.list(repoId, includeDeleted: boolean): Promise<MemoryList>`
  - `memoriesApi.getFile(repoId, path): Promise<MemoryVersionWithContent>`
  - `memoriesApi.putFile(repoId, path, content): Promise<{ created: boolean; version: MemoryVersionWithContent }>` (`created = status === 201`)
  - `memoriesApi.deleteFile(repoId, path): Promise<void>`
  - `memoriesApi.listVersions(repoId, path, cursor?: string): Promise<MemoryHistoryPage>` (`limit=50`)
  - `memoriesApi.getVersion(repoId, versionId): Promise<MemoryVersionWithContent>`
  - `memoriesApi.freshFile(repoId, path): Promise<MemoryVersionWithContent | null>` (GET file; a 404 with `error_key` `memory_file_not_found` → `null`; other errors rethrown).
- Produces (`useMemories.ts`):
  - query keys `memoryKeys.all(repoId)`, `.list(repoId, includeDeleted)`, `.file(repoId, path)`, `.versions(repoId, path)`, `.version(repoId, id)`
  - `useMemoryList(repoId, includeDeleted)`
  - `useMemoryFile(repoId, path, enabled)`
  - `useMemoryVersions(repoId, path, enabled)`, a `useInfiniteQuery` with `getNextPageParam: (p) => p.next_cursor ?? undefined`
  - `useMemoryVersion(repoId, versionId | null)`
  - `useMemoryWrite(repoId)` → `{ checkThenPut(path, content, intent: 'update'|'create', expectedVersionId: string|null, force?: boolean): Promise<WriteResult>, checkThenDelete(path, expectedVersionId: string, force?: boolean): Promise<WriteResult> }`, where `type WriteResult = { kind: 'done'; created: boolean } | { kind: 'blocked'; check: WriteCheck }`. Unless `force`, each method first calls `freshFile` and then `decideWrite`, returning `blocked` on anything but `ok`. On success it invalidates `memoryKeys.all(repoId)`. Errors are thrown (the caller shows them with `getLocalizedError`). On a 403 `memory_write_forbidden` it also invalidates the list so `can_write` refreshes.

- [ ] **Step 1: Implement** both files. They import the client, so no unit test (the decision logic is already tested in Task 4); they are covered by Task 9 E2E.
- [ ] **Step 2:** `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint'`. Expect PASS.
- [ ] **Step 3: Commit** `[ADEVT-87] Memory API client and hooks`

### Task 6: Page shell — route, entry points, sidebar, MEMORY.md, Content view

**Files:**
- Create: `web/src/pages/RepositoryMemoriesPage.tsx`
- Create under `web/src/components/repositories/memories/`: `MemorySidebar.tsx`, `MemoryIndexPanel.tsx`, `MemoryContentView.tsx` (frontmatter definition list + Rendered/Raw body; also used read-only by Tasks 7/8), `MemoryAuthorBadge.tsx`, `MemoryEmptyState.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (route `repositories/:repoId/memories/*` declared before `repositories/:repoId/*`)
- Modify: `web/src/components/repositories/code/RepoHeader.tsx` (optional `active?: 'code' | 'memories'` and `base?: string`; when `base` is given, render Code / Memories links with `aria-current="page"` on the active one). Modify `web/src/pages/RepositoryPage.tsx` to pass `active="code"` and `base`.
- Modify: `web/src/pages/ProjectRepositoriesPage.tsx` (a "Memories" link per row, to `p(\`/projects/${key}/repositories/${repo.id}/memories\`)`)
- Modify: all nine `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Tasks 2–5. `RepoMarkdown` (`web/src/components/repositories/code/RepoMarkdown.tsx`) for rendered bodies; `useProjectRepos`; `useNamespacePath`.
- Produces: URL state, read with `useParams` splat (`'*'` = memory path, `''` = index) and `useSearchParams`: `tab` (`'history'` or absent), `v`, `compare` (`'current'` or absent = previous), `deleted` (`'1'`), `edit` (`'1'`), `new` (`'1'`). A helper `memoriesPath(base: string, path: string, params?: Record<string,string>)` lives in `web/src/utils/memoryUrls.ts` (client-free; test `memoryUrls.test.ts`: encodes each path segment, keeps `/`, and omits empty params). Later tasks use `MemoryContentView` with props `{ content: string; defaultMode?: 'rendered' | 'raw' }`.
- The page passes `canWrite` (from `list.data.can_write`, false while loading) down. Tasks 7 and 8 add controls gated on it.

- [ ] **Step 1: Write failing test** `memoryUrls.test.ts`: `memoriesPath('/p/x/repositories/r', 'a b/c.md')` = `'/p/x/repositories/r/memories/a%20b/c.md'`; `memoriesPath(base, '', { deleted: '1' })` = `base + '/memories?deleted=1'`; empty params are dropped.
- [ ] **Step 2: Run, expect FAIL**, then implement `memoryUrls.ts`, then expect PASS. `loom job run -d "vitest memoryUrls" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryUrls.test.ts'`
- [ ] **Step 3: Implement** the page and components per §2–§3:
  - The page doesn't gate on the mirror. The repo is missing from `useProjectRepos`, or the list query errors 404 → render `RepoCodeState` with no props (its not-found state).
  - The subtitle carries the "next session" sentence.
  - Sidebar: `MEMORY.md` pinned first with a "generated" marker. Rows come from `buildMemoryTree`, with deleted rows struck through and a "deleted" badge. The tooltip shows description, `v{n}`, author and relative time. A Show deleted checkbox toggles `deleted=1`. The mobile Show/Hide files button mirrors `RepositoryPage`'s.
  - Index panel: `<pre>` of `index`, the "generated, not stored" note, and an amber warning when `index_truncated`.
  - Content tab for a live file (from `list.files`, no extra fetch): header with path, `v{n}`, `MemoryAuthorBadge` and relative time; `MemoryContentView`; notes for `none`/`malformed` frontmatter. Leave the body in a `flex` row with a single child (room for facts).
  - A path not found in the list, deleted or live → when `deleted=1` and the path is in `deleted_files`, render the deleted placeholder that Task 7 fills in; otherwise show "This memory file doesn't exist" with a link to the memories root.
  - Empty state per §3.
  - The Content | History tab bar is rendered now. History shows a placeholder until Task 7.
- [ ] **Step 4: Strings.** Add every new `memories.*` key to `en.json` and translate it into the eight other locales.
- [ ] **Step 5:** `loom job run -d "web tests" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expect PASS (including the i18n completeness suite).
- [ ] **Step 6: Commit** `[ADEVT-87] Memories page: browse files and MEMORY.md`

### Task 7: History tab, diffs, restore, deleted-file view

**Files:**
- Create under `web/src/components/repositories/memories/`: `MemoryHistory.tsx`, `MemoryVersionDetail.tsx`, `MemoryDiffView.tsx`, `MemoryDeletedView.tsx`, `ChangedSinceModal.tsx` (shared with Task 8)
- Modify: `web/src/pages/RepositoryMemoriesPage.tsx`, all nine locale files

**Interfaces:**
- Consumes: `useMemoryVersions`, `useMemoryVersion`, `useMemoryWrite`, `previousVersion`, `lastLiveVersion`, `diffMemory`, `diffStats`, `MemoryContentView`, `MemoryAuthorBadge`.
- Produces: `ChangedSinceModal` with props `{ open: boolean; check: WriteCheck; onOverwrite(): void; onCancel(): void; onReview?(): void }`. It names who changed the file and when, from `check.current`. The `exists` variant offers "Open file" via `onCancel` plus navigation in the caller. Task 8 reuses it.

- [ ] **Step 1: Implement** per §4:
  - Rows, author badge, user name or "deleted user".
    - Show "deleted user" only when `user === null && author === 'human'`.
    - Show agent, workspace and session only when present, with relative/absolute time.
  - Tombstone rows read "Deleted".
  - "Load more" uses `fetchNextPage`.
  - Selecting a row sets `v`. The detail shows the version's content via `MemoryContentView`, plus a Changes toggle (`compare`).
  - "vs previous" resolves via `previousVersion`; on `needs-more` it calls `fetchNextPage` and shows a spinner until resolved. "vs current" diffs against the file's live content and is disabled for a deleted file or the current version.
  - `MemoryDiffView` renders `diffMemory` blocks with a `+N −M` summary. Collapsed blocks render an "N unchanged lines" button that expands in place.
  - Restore (only when `canWrite`, not a tombstone, not current) opens a `<Modal>` naming `v{n}`, then calls `checkThenPut(path, content, 'update', currentVersionId)`. If it's `blocked`, show `ChangedSinceModal` (Overwrite → `force`).
    - `created` → success `<Check>` + "next session" note, and select the new top row.
    - `!created` → the "already current; no new version was made" note (not styled as an error).
  - `MemoryDeletedView` (§3 "A deleted file selected"): a banner reading "Deleted by {user display name, or Claude/Weaver curation by author} {time}", from the tombstone (the first history row), over `lastLiveVersion`'s content fetched with `useMemoryVersion`.
    - When `canWrite`, a "Restore this file" button calls `checkThenPut(path, content, 'create', null)`; `exists` → `ChangedSinceModal`.
    - Edit and Delete are not rendered.
- [ ] **Step 2: Strings** in all nine locales.
- [ ] **Step 3:** Same web gate command as Task 6 Step 5. Expect PASS.
- [ ] **Step 4: Commit** `[ADEVT-87] Memories page: history, diffs and restore`

### Task 8: Edit, create, delete, unsaved-changes guard, read-only state

**Files:**
- Create under `web/src/components/repositories/memories/`: `MemoryEditor.tsx` (textarea + Edit/Preview + byte counter + frontmatter warning), `MemoryNewFile.tsx`, `DeleteMemoryModal.tsx`, `DiscardChangesModal.tsx`
- Create: `web/src/hooks/useDirtyGuard.ts`
- Modify: `web/src/pages/RepositoryMemoriesPage.tsx`, `MemorySidebar.tsx` (route clicks through the guard), all nine locale files
- Modify: `docs/claude/INDEX.md` + create `docs/claude/unsaved-changes-guard.md` (the repo's router is `<BrowserRouter>`, so `useBlocker` throws; use `useDirtyGuard`)

**Interfaces:**
- Consumes: `useMemoryWrite`, `validateMemoryPath`, `memoryPathConflict`, `isLivePath`, `utf8ByteLength`, `MEMORY_MAX_CONTENT_BYTES`, `splitMemory`, `ChangedSinceModal`, `diffMemory`/`MemoryDiffView`.
- Produces: `useDirtyGuard(dirty: boolean): { guard(action: () => void): void; modal: ReactNode }`. When dirty it holds the action and renders `DiscardChangesModal`; Discard runs the action. It also registers a `beforeunload` listener while dirty.

- [ ] **Step 1: Implement** per §5:
  - Edit (`edit=1`, only when `canWrite`): the textarea holds `file.content`; the edit remembers `file.version_id` at entry.
    - The byte counter turns red and Save is disabled above `MEMORY_MAX_CONTENT_BYTES`.
    - When `splitMemory` returns `malformed`, show an amber warning, and keep Save enabled.
    - Save → `checkThenPut(path, draft, 'update', startedVersionId)`. `blocked/changed` → `ChangedSinceModal` with Review (shows `MemoryDiffView` of `check.current.content` → draft, then Save anyway / Keep editing), Overwrite, and Keep editing. `blocked/gone` → the modal's "Save anyway (re-creates the file)" calls `checkThenPut(..., 'create', null, true)`.
    - `created` → leave edit mode and show `<Check>` + the next-session note. `!created` → leave edit mode and show "No changes to save". An error keeps edit mode and the draft, with a message from `getLocalizedError(err, t, 'memories.saveFailed')`.
  - New file (`new=1`, only when `canWrite`): a path input labelled "Path", and the editor prefilled with `'---\nname: \ndescription: \n---\n\n'`. Inline path error, in this order:
    1. `validateMemoryPath` → `t('errors.<key>')`
    2. `isLivePath` → "already exists — edit it instead" with a link
    3. `memoryPathConflict` → `memories.pathConflictsWithFile` / `memories.pathIsDirectory`
    
    A path in `deleted_files` is allowed (Review Focus 1). Create → `checkThenPut(path, draft, 'create', null)`, and `exists` → `ChangedSinceModal` with "Open file". On success, navigate to the new file.
  - Delete (only when `canWrite`, live file): `DeleteMemoryModal` names the path and states the next-session and history-kept facts → `checkThenDelete(path, file.version_id)`. `changed` → `ChangedSinceModal`. On 204, navigate to the memories root.
  - With a dirty draft, the guard intercepts every in-page navigation: sidebar rows, New file, tabs, Show deleted, the header's Code/Memories links, Cancel.
  - Read-only: when `!canWrite`, show the "Read only" note in the file header and render no New file, Edit, Delete or Restore controls.
  - Write the `docs/claude/unsaved-changes-guard.md` guide (≤25 lines: the fact, the hook, the limitation that app-level navigation is unguarded) and list it in `INDEX.md`.
- [ ] **Step 2: Strings** in all nine locales.
- [ ] **Step 3:** Run the web gate command, plus `loom job run -d "lint docs" -- nix develop -c make lint-docs`. Expect PASS.
- [ ] **Step 4: Commit** `[ADEVT-87] Memories page: edit, create, delete`

### Task 9: E2E spec

**Files:**
- Create: `test/e2e/tests/projects/repo-memories.spec.ts`

**Interfaces:**
- Consumes: `test`, `expect`, `getAdminToken` from `../../lib/fixtures`; `api.createNamespaceRepository`, `api.assignProjectRepository`, `api.deleteNamespaceRepository`, `api.addMember`; `createLoggedInUser` from `../../lib/loom`. Seed memories with `request.put(\`${BASE_URL}/api/v1/repositories/${id}/memories/file?path=…\`, { headers, data: { content } })`, the same pattern as `memories.spec.ts`.
- Repository fixture: `createNamespaceRepository(request, adminToken, 'default', { url: \`https://git.example.test/e2e/memui-${suffix}\`, name })` + `assignProjectRepository`, **without** waiting for the mirror, and delete it in `finally`. A second user's browser: `browser.newContext({ storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: token }] }] } })` (follow `test/e2e/lib/fixtures.ts`'s storageState shape).
- Locators: `getByRole('dialog')` unnamed, then `getByRole('heading', { name, exact: true })` inside it. Fields use `getByLabel(…, { exact: true })`.

- [ ] **Step 1: Write the tests** (each one creates its own repository):
  1. `browses files and the generated index on an unsynced repository`: seed `user.md` (with frontmatter `name: User role`, `description: Who the user is`) and `feedback/tests.md`. Open from the Repositories page's Memories link → the URL ends `/memories`, the index panel shows `- [User role](user.md) — Who the user is`, and `feedback` and `tests.md` are listed. Open `user.md` → the definition list shows `name` / `User role`, and the Raw toggle shows the `---` text.
  2. `shows an empty state for a repository with no memories`.
  3. `editing saves a new human version that history attributes and diffs`: Edit → change a line → Save → `v2` and the next-session note. In History, the top row is `v2` with the badge `human` and the testUser's display name. Selecting it shows the added and removed lines.
  4. `restoring an older version writes it back as a new version`: seed v1 `one`, v2 `two` via API. In History, select v1 → Restore → confirm → the top row is `v3`, and the Content shows `one`. Restore v3's equal content (select v1 again → Restore) → the "already current" note, and still `v3`.
  5. `creates and deletes files, and deleted files keep their history`: New file with `MEMORY.md` → the translated `memory_index_not_storable` message. Then `notes/new.md` → it is created and listed. Delete → modal → confirm → gone from the list. Show deleted → listed struck through → open → the "Deleted by" banner and the last content, History lists `Deleted` above `v1`, and Restore this file → live again.
  6. `warns before overwriting a change made while editing`: open Edit, then PUT new content via the API, then Save → the dialog heading "This file changed while you were editing" (exact copy from en.json) → Overwrite → the content is the draft, and History has 3 versions.
  7. `a project viewer reads but cannot change memories, and an outsider gets not found`: viewer added with role `viewer` in a new context. They see content and History, and no Edit, New file, Delete or Restore buttons (`toHaveCount(0)`); they see the Read only note. The outsider's context opening the memories URL sees whatever `RepoCodeState` renders for the project-repos error, and no memory path, content or index text (`getByText('user.md')` has count 0).
- [ ] **Step 2: Run** against the dev stack (`docs/claude/e2e-dev-server.md`; the worktree needs its own `.env` `COMPOSE_PROJECT_NAME`/`POSTGRES_PORT`, per `docs/claude/worktree-dev-stack.md`): `loom job run -d "e2e repo-memories" --lock port:5173 -- nix develop -c sh -c 'cd test/e2e && BASE_URL=http://localhost:5173 npx playwright test tests/projects/repo-memories.spec.ts tests/projects/memories.spec.ts tests/projects/repo-viewer.spec.ts'`. Expect all PASS (the latter two guard the API spec and the code viewer route against the new route's ordering).
- [ ] **Step 3: Commit** `[ADEVT-87] E2E: memories page`

### Task 10: Final gates

- [ ] `loom job submit -d "make test" -- nix develop -c make test`. Expect PASS (test-api, test-mcp, test-web, lint-docs, lint-ci).
- [ ] `loom job submit -d "make test-e2e" -- nix develop -c make test-e2e`. Expect PASS for the full suite in Docker.
- [ ] Comment on ADEVT-87 with a summary, the branch, and any PR.
