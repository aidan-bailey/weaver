# Assistant Access to Mirrored Repo Code Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the assistant (and any API client) list branches, list files, read files and search code in a mirrored repository, read-only, limited to repositories the caller can see.

**Architecture:** A read-only `gitmirror.Reader` runs an allowlisted `git` over the worker's bare mirrors, mounted read-only in `api`. `RepoCodeService` applies the visibility rule and mirror readiness, `RepoCodeHandler` serves `GET /api/v1/repositories/{repoId}/{branches,tree,file,search}`, and four MCP tools call those routes and join `assistant.ReadOnlyTools`.

**Tech Stack:** Go (chi, zerolog, `os/exec` git), mcp-go, Playwright (API-level E2E), Docker Compose.

**Spec:** `docs/superpowers/specs/2026-12-03-assistant-mirror-code-access-design.md`

## Global Constraints

- Every commit message starts with `[ADEVT-26]`. No `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage by path (`git add <paths>`), never `git add -A`/`.` or `commit -a`.
- Run Go through `nix develop -c` (mise is absent here). Heavy runs go through `loom job run -d "<what>" -- <cmd>`.
- `api/internal/vcs/gitmirror` stays the only code that runs git. The reader's allowlist is exactly `for-each-ref`, `rev-parse`, `symbolic-ref`, `ls-tree`, `cat-file`, `grep`, and is separate from the fetcher's `allowedSubcommands`.
- Reader git env: `PATH`, `HOME=os.TempDir()`, `LC_ALL=C`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_TERMINAL_PROMPT=0`, `GIT_LITERAL_PATHSPECS=1`, `GIT_NO_LAZY_FETCH=1`, plus `GIT_CONFIG_COUNT` config `safe.directory=*`. No token, no `insteadOf`, nothing from the API's own env.
- Limits: deadline 10 s per git call; 8 concurrent git processes per API (`mirror_busy` when no slot before the deadline); tree 10,000 entries; file refused over 10 MiB (`file_too_large`), content capped at 512 KiB cut at a line boundary; binary = NUL in the first 8,000 bytes; search query 1–500 bytes, 200 matches, 20 per file, match text cut to 500 characters; ref 1–255 bytes; path ≤ 4,096 bytes.
- Visibility: system admin, or namespace member (any role), or member of a non-deleted project in the repository's namespace that the repository is assigned to, in any role except `customer`. A system key and anyone else get 404. A deleted repository is 404.
- Error keys (each `errors.<key>` in `web/src/i18n/en.json` and every other locale): `mirror_unavailable`, `repo_not_mirrored`, `mirror_not_ready`, `mirror_busy`, `ref_not_found`, `path_not_found`, `invalid_ref`, `invalid_path`, `invalid_query`, `file_too_large`, `invalid_line_range`.
- Status codes: 404 `ref_not_found`/`path_not_found`/no access; 400 `invalid_ref`/`invalid_path`/`invalid_query`/`file_too_large`/`invalid_line_range`; 409 `repo_not_mirrored`/`mirror_not_ready`; 503 `mirror_unavailable`/`mirror_busy`; anything else a logged 500.
- Every code response carries `ref`, `commit` (resolved SHA) and `synced_at` (RFC 3339 UTC, the mirror's last successful sync).
- Keep `repomirrors` and `MIRROR_DIR` names.

## Review Focus

- A ref or path that git would read as an option or pathspec magic (`-x`, `--output=/tmp/x`, `:(glob)**`, `HEAD@{1}`, `a..b`) is refused or treated literally, never interpreted. Tests in Task 1 (refs) and Task 2 (paths).
- An empty mirror (fetched, no branches, `HEAD` unborn) answers `ref_not_found`/an empty branch list, not a 500. Tests in Task 1.
- A file with no trailing newline, a one-line file, and a range past the end (`start_line` > total lines) slice predictably. Tests in Task 2.
- A repository linked to a project in another namespace (assignment left behind by a project move) does not grant visibility through that project. Query-shape test in Task 3.
- A namespace slugged `repositories` would shadow the new routes; the slug is reserved. Covered by `TestCreateNamespace_ReservedSlug`, which loops over `reservedSlugs` (Task 4).

---

### Task 1: Reader core: runner, validation, refs and branches

**Files:**
- Create: `api/internal/model/repo_code.go`
- Create: `api/internal/vcs/gitmirror/reader.go`
- Create: `api/internal/vcs/gitmirror/reader_validate.go`
- Test: `api/internal/vcs/gitmirror/reader_test.go`, `api/internal/vcs/gitmirror/reader_validate_test.go`

**Interfaces:**
- Produces (model, `repo_code.go`; no JSON tags, the handler shapes JSON):
  - `type CodeBranch struct { Name, Commit string }`
  - `type CodeRef struct { Name, Commit string }` (Name: the branch or tag read)
  - `type CodeTreeEntry struct { Path, Type string; Size *int64 }` with `Type` one of `CodeEntryFile = "file"`, `CodeEntryDir = "dir"`, `CodeEntrySymlink = "symlink"`, `CodeEntrySubmodule = "submodule"`
  - `type CodeTree struct { Entries []CodeTreeEntry; Truncated bool }`
  - `type CodeFileRange struct { StartLine, EndLine int }` (0 = unset)
  - `type CodeFile struct { Size int64; Binary bool; Content string; TotalLines, StartLine, EndLine int; Truncated bool }`
  - `type CodeSearchOptions struct { Path string; Regex, IgnoreCase bool }`
  - `type CodeMatch struct { Path string; Line int; Text string }`
  - `type CodeSearchResult struct { Matches []CodeMatch; Truncated bool }`
- Produces (gitmirror):
  - Sentinels: `ErrRefNotFound`, `ErrPathNotFound`, `ErrInvalidRef`, `ErrInvalidPath`, `ErrInvalidQuery`, `ErrFileTooLarge`, `ErrBusy`, `ErrMirrorMissing`
  - `type ReaderOptions struct { Root, GitPath string; MaxConcurrent int; Timeout time.Duration }` (defaults: `"git"`, 8, 10 s)
  - `func NewReader(opts ReaderOptions) *Reader`
  - `func (r *Reader) Exists(repoID uuid.UUID) bool` (the `<Root>/<id>.git` directory exists)
  - `func (r *Reader) Branches(ctx context.Context, repoID uuid.UUID) ([]model.CodeBranch, string, error)` (branches by name, default branch)
  - `func (r *Reader) Resolve(ctx context.Context, repoID uuid.UUID, ref string) (model.CodeRef, error)`
  - `func ValidateRef(ref string) error`, `func CleanPath(path string) (string, error)` (returns the path without a trailing `/`; `""` is the root)

- [ ] **Step 1: Write the failing tests.** Fixture: a helper `newMirror(t) (root string, id uuid.UUID)` that builds `newUpstream(t)` (branches `main`, `feature`, tag `v1`), adds a commit on `main` with files `README.md` ("hello\n"), `src/a.go`, `src/b.go`, then `git clone --bare` into `<root>/<id>.git` via `gitT`. Tests:
  - `TestReader_Branches`: names `[feature main]`, default `main`, each commit is 40 hex.
  - `TestReader_Branches_EmptyMirror`: `git init --bare` only, so it returns no branches and default `main` (from `symbolic-ref --short HEAD`), with no error.
  - `TestReader_Resolve`: `""` gives `{main, <main sha>}`; `"feature"` gives the feature sha; `"v1"` gives the tag's commit (peeled, `^{commit}`); `"nope"` gives `ErrRefNotFound`; on the empty mirror `""` gives `ErrRefNotFound`.
  - `TestReader_MissingMirror`: an unknown id gives `ErrMirrorMissing` from `Branches` and `Resolve`, and `Exists` is false.
  - `TestReader_RejectsUnlistedSubcommands`: the reader's runner refuses `fetch`, `push`, `config` and `init` with `ErrSubcommandNotAllowed` and starts no process (use `fakeGit` that touches a file).
  - `TestReader_EnvHasNoCredentialsOrNetworkConfig`: the env contains `GIT_LITERAL_PATHSPECS=1`, `GIT_NO_LAZY_FETCH=1`, `safe.directory` = `*`, and no `http.extraHeader`/`insteadOf`; a `GIT_DIR`/`GITHUB_TOKEN` set with `t.Setenv` does not appear.
  - `TestReader_Busy`: `MaxConcurrent: 1` and `Timeout: 200ms`, with a `fakeGit` that sleeps 2 s holding the slot, so a second call returns `ErrBusy`.
  - `TestValidateRef`: accepts `main`, `feature/x`, `v1.2`, `release-2026`. Rejects with `ErrInvalidRef`: `""`, `-x`, `--output=/tmp/x`, `a..b`, `HEAD@{1}`, `@`, `a b`, `a~1`, `a^`, `a:b`, `a?`, `a*`, `a[`, `a\b`, `.hidden`, `a/.b`, `a/`, `a//b`, `a.lock`, `a.`, a 256-byte ref, and a ref containing `\x01`.
  - `TestCleanPath`: `""`→`""`, `src/`→`src`, `src/a.go`→`src/a.go`. Rejects with `ErrInvalidPath`: `/etc/passwd`, `../x`, `a/../b`, `./a`, `a//b`, `a\x00b`, and 4,097 bytes.

- [ ] **Step 2: Run them to see them fail.**
  Run: `cd api && nix develop -c go test ./internal/vcs/gitmirror/ -run 'TestReader|TestValidateRef|TestCleanPath' -race`
  Expected: build failure (undefined `NewReader`, `ValidateRef`, `CleanPath`, model types).

- [ ] **Step 3: Implement.** In `reader.go`, add a `readRunner` with its own `readAllowed` map (the six subcommands) and its own `env()` per Global Constraints. Reuse `killGroupOnCancel`, `waitDelay` and the `/bin/sh` OOM wrapper as `runner.run` does. Signature: `run(ctx, dir string, maxOut int, args ...string) (out []byte, truncated bool, exitCode int, err error)`. Stdout goes to a writer that stops storing at `maxOut`, sets `truncated` and cancels the command's context, so the process group dies. A non-zero exit returns its code with the stderr message, not a classified network error. The semaphore is a buffered channel acquired with `select` on `ctx.Done()` after applying `Timeout`. `Resolve` validates, then tries `refs/heads/<ref>` and then `refs/tags/<ref>` with `rev-parse --verify --quiet --end-of-options <full>^{commit}`. For `""` it uses `symbolic-ref --short HEAD` and then resolves that branch. Exit 1 with empty stdout means no match. `Branches` uses `for-each-ref --format=%(refname:short)%00%(objectname) refs/heads`. The repository directory is always `filepath.Join(Root, id.String()+".git")`, and `Exists` is checked first. Every method that takes a commit (Task 2) rejects anything that isn't 40 or 64 lowercase hex with `ErrInvalidRef`.

- [ ] **Step 4: Run them to see them pass.** Same command. Expected: PASS. Also run the whole package (`./internal/vcs/gitmirror/`) to confirm the fetcher's tests still pass.

- [ ] **Step 5: Commit.**
  `git add api/internal/model/repo_code.go api/internal/vcs/gitmirror/reader.go api/internal/vcs/gitmirror/reader_validate.go api/internal/vcs/gitmirror/reader_test.go api/internal/vcs/gitmirror/reader_validate_test.go`
  `git commit -m "[ADEVT-26] Add a read-only mirror reader: refs and branches"`

### Task 2: Reader tree, file and search

**Files:**
- Modify: `api/internal/vcs/gitmirror/reader.go`
- Test: `api/internal/vcs/gitmirror/reader_test.go`

**Interfaces:**
- Consumes: Task 1's `Reader`, `readRunner`, `CleanPath` and model types.
- Produces:
  - `func (r *Reader) Tree(ctx context.Context, repoID uuid.UUID, commit, path string, recursive bool) (model.CodeTree, error)`
  - `func (r *Reader) File(ctx context.Context, repoID uuid.UUID, commit, path string, rng model.CodeFileRange) (model.CodeFile, error)`
  - `func (r *Reader) Search(ctx context.Context, repoID uuid.UUID, commit, query string, opts model.CodeSearchOptions) (model.CodeSearchResult, error)`

- [ ] **Step 1: Write the failing tests.** Extend the fixture with `bin.dat` (contains `\x00`), `noeol.txt` ("a\nb", no trailing newline), a symlink `link -> README.md`, and `weird/:(glob)x.txt` (a name made of pathspec magic). Tests (each takes the commit from `Resolve(ctx, id, "")`):
  - `TestReader_Tree_Root`: entries include `README.md` (file, size 6), `src` (dir, nil size) and `link` (symlink); `Truncated` is false.
  - `TestReader_Tree_Subdir`: `"src"` lists `src/a.go` and `src/b.go`, with paths from the repository root.
  - `TestReader_Tree_Recursive`: `""` with `recursive=true` lists `src/a.go` and contains no `dir` entries.
  - `TestReader_Tree_FilePath`: `"README.md"` returns exactly its own entry.
  - `TestReader_Tree_Missing`: `"nope"` gives `ErrPathNotFound`.
  - `TestReader_Tree_Truncated`: with an unexported cap hook set to 2 (`r.maxEntries`), `Truncated` is true and it returns 2 entries.
  - `TestReader_File_Whole`: `README.md` gives `{Size: 6, Content: "hello\n", TotalLines: 1, StartLine: 1, EndLine: 1}`.
  - `TestReader_File_NoTrailingNewline`: `noeol.txt` gives `TotalLines` 2, and range `{2,2}` gives `"b"`.
  - `TestReader_File_RangePastEnd`: `{5,9}` on a 2-line file gives empty content, `StartLine: 5`, `EndLine: 4`, `TotalLines: 2` and no error. `{1,99}` clamps `EndLine` to 2.
  - `TestReader_File_Binary`: `bin.dat` gives `Binary: true` and empty `Content`.
  - `TestReader_File_Truncated`: with `r.maxContent` set to 10 and a 5-line file of 4 bytes per line, it returns the first 2 lines (8 bytes, cut at a line boundary), `EndLine: 2` and `Truncated: true`.
  - `TestReader_File_TooLarge`: with `r.maxBlob` set to 3, `README.md` gives `ErrFileTooLarge`.
  - `TestReader_File_Directory`: `"src"` gives `ErrPathNotFound`.
  - `TestReader_PathspecMagicIsLiteral`: `File` on `weird/:(glob)x.txt` returns its content, and `Search` with `Path: ":(glob)**"` finds nothing (it is literal and no such path exists).
  - `TestReader_Search_Fixed`: query `hello` gives `[{README.md 1 hello}]`. Query `a.b` (fixed) does not match `axb`. With `Regex: true` it does.
  - `TestReader_Search_IgnoreCase`: `HELLO` with `IgnoreCase` matches.
  - `TestReader_Search_PathFilter`: `Path: "src"` returns only `src/` matches.
  - `TestReader_Search_NoMatch`: no matches gives empty `Matches` and a nil error.
  - `TestReader_Search_Caps`: a file with 30 matching lines yields 20 matches (per-file cap). With `r.maxMatches` set to 5, it returns 5 and `Truncated: true`. A matching line of 600 `x` comes back as 500 characters.
  - `TestReader_Search_InvalidQuery`: `""` and 501 bytes give `ErrInvalidQuery`. An invalid regex (`(`, `Regex: true`) gives `ErrInvalidQuery`.
  - `TestReader_Search_DashQueryIsLiteral`: query `-e` (fixed) does not error.

- [ ] **Step 2: Run them to see them fail.**
  Run: `cd api && nix develop -c go test ./internal/vcs/gitmirror/ -run 'TestReader_(Tree|File|Search|Pathspec)' -race`
  Expected: build failure (undefined methods).

- [ ] **Step 3: Implement.** Give the `Reader` the unexported caps `maxEntries` (10,000), `maxContent` (512 KiB), `maxBlob` (10 MiB), `maxMatches` (200) and `maxPerFile` (20), set by `NewReader`.
  - **Tree:** `cat-file -t <commit>:<path>` (or `<commit>^{tree}` for the root). Missing gives `ErrPathNotFound`. A blob or commit returns its own entry from `ls-tree --long -z <commit> -- <path>`. A tree runs `ls-tree --long -z [-r] <commit>:<path>` and prefixes `path/`. Map modes: `040000`→dir, `120000`→symlink, `160000`→submodule, else file. Size comes from `--long` (`-` gives nil). Stop at `maxEntries` with `Truncated`, and drop a partial final record when the runner reports truncated output.
  - **File:** `cat-file -t` must be `blob`, else `ErrPathNotFound`. Then `cat-file -s`, where over `maxBlob` gives `ErrFileTooLarge`. Then `cat-file blob <commit>:<path>`. Binary is a NUL in the first 8,000 bytes. Slice lines 1-based inclusive, apply `maxContent` at the last `\n` within the cap, and set `EndLine` to the last whole line returned.
  - **Search:** `grep -n -I --no-color --null --max-count=<maxPerFile> (-F|-E) [-i] -e <query> <commit> [-- <path>]`. Exit 1 gives an empty result. Exit 128 with a regex error in stderr gives `ErrInvalidQuery`. Parse `<commit>:<path>\0<line>\0<text>\n`, strip the `<commit>:` prefix, and cut text at 500 runes on a valid UTF-8 boundary. Stop at `maxMatches` with `Truncated`. Cap stdout at 1 MiB, and treat truncated output as `Truncated`.

- [ ] **Step 4: Run them to see them pass.** Same command, then the whole package. Expected: PASS, with package coverage ≥80% (`-cover`).

- [ ] **Step 5: Commit.**
  `git add api/internal/vcs/gitmirror/reader.go api/internal/vcs/gitmirror/reader_test.go`
  `git commit -m "[ADEVT-26] Read trees, files and search results from mirrors"`

### Task 3: Visibility query and RepoCodeService

**Files:**
- Modify: `api/internal/repository/project_source_repo.go` (add method and query const)
- Create: `api/internal/repository/project_source_repo_test.go` (query shape)
- Create: `api/internal/service/repo_code.go`
- Test: `api/internal/service/repo_code_test.go`
- Modify: `web/src/i18n/en.json` and every other locale file in `web/src/i18n/` (error keys)

**Interfaces:**
- Consumes: Task 1/2 model types and the gitmirror sentinels; `model.SourceRepoMirror` (`Status`, `LastSyncedAt`).
- Produces (repository): `const userProjectAccessQuery`, `func (r *ProjectSourceRepoRepository) UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)`
- Produces (service):
  - Interfaces: `RepoCodeRepos { GetByID(ctx, id uuid.UUID) (*model.SourceRepo, error) }`; `RepoCodeNamespaceMembers { GetByNamespaceAndUser(ctx, namespaceID, userID uuid.UUID) (*model.NamespaceMember, error) }`; `RepoCodeProjectAccess { UserHasProjectAccess(ctx, userID, repoID uuid.UUID) (bool, error) }`; `RepoCodeMirrors { Statuses(ctx, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error) }`; `RepoCodeReader` with `Exists`, `Branches`, `Resolve`, `Tree`, `File`, `Search` as in Tasks 1–2.
  - `type RepoCodeDeps struct { Repos RepoCodeRepos; NamespaceMembers RepoCodeNamespaceMembers; ProjectAccess RepoCodeProjectAccess; Mirrors RepoCodeMirrors; Reader RepoCodeReader }` (nil `Reader` = mirroring off)
  - `func NewRepoCodeService(d RepoCodeDeps) *RepoCodeService`
  - `type RepoCodeBranches struct { DefaultBranch string; Branches []model.CodeBranch; SyncedAt *time.Time }`
  - `type RepoCodeAt struct { Ref, Commit string; SyncedAt *time.Time }`
  - `func (s *RepoCodeService) Branches(ctx, info *model.AuthInfo, repoID uuid.UUID) (*RepoCodeBranches, error)`
  - `func (s *RepoCodeService) Tree(ctx, info, repoID uuid.UUID, ref, path string, recursive bool) (*RepoCodeAt, *model.CodeTree, error)`
  - `func (s *RepoCodeService) File(ctx, info, repoID uuid.UUID, ref, path string, rng model.CodeFileRange) (*RepoCodeAt, *model.CodeFile, error)`
  - `func (s *RepoCodeService) Search(ctx, info, repoID uuid.UUID, ref, query string, opts model.CodeSearchOptions) (*RepoCodeAt, *model.CodeSearchResult, error)`

- [ ] **Step 1: Write the failing tests.**
  - `TestUserProjectAccessQuery_Shape` (repository; no Go test here reaches Postgres, see `repo_mirror_test.go`): the query contains `p.deleted_at IS NULL`, `p.namespace_id = sr.namespace_id`, `sr.deleted_at IS NULL`, `pm.role <> 'customer'`, `pm.user_id = $1` and `psr.source_repository_id = $2`.
  - Service tests with in-package fakes. `TestRepoCode_Visibility`, table-driven over `Branches`:
    - system admin → ok
    - namespace member (any role) → ok
    - project access true → ok
    - neither → `model.ErrNotFound`
    - system key (`KeyType: model.KeyTypeSystem`, `GlobalRole` empty) → `model.ErrNotFound`, and neither membership fake is called
    - `GetByID` returns `ErrNotFound` (deleted) → `ErrNotFound`
  - `TestRepoCode_MirrorStates`: nil Reader → `ErrUnavailable` with key `mirror_unavailable`; status `none` → `ErrConflict`/`repo_not_mirrored`; `LastSyncedAt` nil → `ErrConflict`/`mirror_not_ready`; `Exists` false → `mirror_not_ready`; status `error` with `LastSyncedAt` set → served.
  - `TestRepoCode_ErrorMapping`: each reader sentinel maps to its sentinel and key. `ErrRefNotFound`→`ErrNotFound`/`ref_not_found`, `ErrPathNotFound`→`ErrNotFound`/`path_not_found`, `ErrInvalidRef`→`ErrValidation`/`invalid_ref`, `ErrInvalidPath`→`ErrValidation`/`invalid_path`, `ErrInvalidQuery`→`ErrValidation`/`invalid_query`, `ErrFileTooLarge`→`ErrValidation`/`file_too_large`, `ErrBusy`→`ErrUnavailable`/`mirror_busy`. An unknown error passes through wrapped, not keyed. Check the key with `model.ErrorKey(err)` (returns key, params).
  - `TestRepoCode_PassesResolvedCommit`: `Tree`, `File` and `Search` call the reader with `Resolve`'s commit, never the raw ref. `RepoCodeAt` carries `Ref` = the resolved name, `Commit`, and `SyncedAt` = `LastSyncedAt`.
  - `TestRepoCode_FileRangeValidation`: `StartLine` < 0, `EndLine` < 0, or `EndLine` < `StartLine` with both set → `ErrValidation`/`invalid_line_range`, and the reader is not called.

- [ ] **Step 2: Run them to see them fail.**
  Run: `cd api && nix develop -c go test ./internal/service/ -run TestRepoCode -race && nix develop -c go test ./internal/repository/ -run TestUserProjectAccessQuery -race`
  Expected: build failure.

- [ ] **Step 3: Implement.** The query is `SELECT EXISTS (SELECT 1 FROM project_source_repositories psr JOIN source_repositories sr ON …  JOIN projects p ON … JOIN project_members pm ON pm.project_id = p.id WHERE …)` with the clauses the shape test pins. The service checks access in this order: admin; system key → 404; namespace member; project access. Then mirror state, then `Resolve`, then the call. Map errors with `model.NewKeyedError(sentinel, key, english, nil)`. Add the 11 keys to `en.json` under `errors` with English text, and to every other locale (translated, or English where the locale file's convention allows).

- [ ] **Step 4: Run them to see them pass.** Same commands, plus `cd web && nix develop -c npx vitest run src/i18n/i18n.test.ts`. Expected: PASS.

- [ ] **Step 5: Commit.**
  `git add api/internal/repository/project_source_repo.go api/internal/repository/project_source_repo_test.go api/internal/service/repo_code.go api/internal/service/repo_code_test.go web/src/i18n/`
  `git commit -m "[ADEVT-26] Add RepoCodeService with repository visibility and mirror readiness"`

### Task 4: Handler, routes and API wiring

**Files:**
- Create: `api/internal/handler/repo_code.go`
- Test: `api/internal/handler/repo_code_test.go`
- Modify: `api/cmd/server/main.go` (construct reader and service; routes)
- Modify: `api/internal/service/namespace.go:20-25` (reserve `repositories`)

**Interfaces:**
- Consumes: Task 3's `RepoCodeService` methods and result types.
- Produces: `func NewRepoCodeHandler(svc RepoCodeServicer) *RepoCodeHandler` with `Branches`, `Tree`, `File`, `Search` (`http.HandlerFunc`s), where `RepoCodeServicer` is a handler-side interface over the four service methods so tests use a fake. Route: inside the authenticated group in `main.go`, beside `/namespaces`: `r.Route("/"+handler.PathRepositories+"/{repoId}", …)` with `Get("/branches")`, `Get("/tree")`, `Get("/file")` and `Get("/search")`, outside `middleware.Namespace` and `ExcludeCustomer`.

- [ ] **Step 1: Write the failing tests** (wire a chi router the way `main.go` does; `AuthInfo` in the context):
  - `TestRepoCodeHandler_File`: `GET /repositories/<id>/file?path=README.md&ref=main&start_line=1&end_line=1` returns 200, and `data` has `ref`, `commit`, `path`, `size`, `binary`, `content`, `total_lines`, `start_line`, `end_line`, `truncated` and `synced_at` (RFC 3339, `Z`). The fake receives `CodeFileRange{1,1}`.
  - `TestRepoCodeHandler_Branches`, `TestRepoCodeHandler_Tree` (`recursive=true` parsed; entry `size` omitted for dirs) and `TestRepoCodeHandler_Search` (`q`, `path`, `regex=true` and `ignore_case=1` parsed): JSON shapes per the spec's API table.
  - `TestRepoCodeHandler_BadParams`: `file` without `path` → 400. `start_line=abc` → 400 with key `invalid_line_range`. `search` without `q` → 400 with key `invalid_query`. A malformed UUID → 404, and the service is not called.
  - `TestRepoCodeHandler_StatusCodes`: the fake returns each keyed error from Global Constraints, and the handler answers the listed status with `error_key` set. An unkeyed error → 500 with no internals in the body.

- [ ] **Step 2: Run them to see them fail.**
  Run: `cd api && nix develop -c go test ./internal/handler/ -run TestRepoCodeHandler -race`
  Expected: build failure.

- [ ] **Step 3: Implement.** Map errors in a `handleRepoCodeError` modelled on `handleAssistantError` (`api/internal/handler/assistant.go:48`): `ErrNotFound`→404, `ErrValidation`→400, `ErrConflict`→409, `ErrUnavailable`→503 (warn log), else 500 (error log). Response DTOs live in the handler file. In `main.go`, call `config.LoadMirror(os.Getenv)`. When `Enabled()`, set `Reader: gitmirror.NewReader(gitmirror.ReaderOptions{Root: cfg.Dir})`; otherwise leave the `Reader` field unset, so the interface is truly nil and not a typed nil `*Reader`. Pass `sourceRepoRepo`, `namespaceMemberRepo`, `projectSourceRepoRepo` and `repository.NewRepoMirrorRepository(db)`. Add `"repositories": true` to `reservedSlugs`.

- [ ] **Step 4: Run them to see them pass.** Same command, then `cd api && nix develop -c go build ./... && nix develop -c go test ./internal/service/ -run TestCreateNamespace_ReservedSlug -race`. Expected: PASS.

- [ ] **Step 5: Commit.**
  `git add api/internal/handler/repo_code.go api/internal/handler/repo_code_test.go api/cmd/server/main.go api/internal/service/namespace.go`
  `git commit -m "[ADEVT-26] Serve mirrored repository code at /repositories/{id}"`

### Task 5: MCP tools and the assistant's read-only list

**Files:**
- Create: `mcp/repo_code.go` (client methods, tool definitions, handlers)
- Test: `mcp/repo_code_test.go`
- Modify: `mcp/main.go` (register the four tools)
- Modify: `api/internal/assistant/types.go:114-120` (`ReadOnlyTools`)

**Interfaces:**
- Consumes: Task 4's routes and JSON shapes.
- Produces: tools `list_repository_branches(repository_id)`, `list_repository_files(repository_id, path?, ref?, recursive?)`, `read_repository_file(repository_id, path, ref?, start_line?, end_line?)` and `search_repository_code(repository_id, query, ref?, path?, regex?, ignore_case?)`. Client methods `RepoBranches`, `RepoTree`, `RepoFile` and `RepoSearch` build `"/api/v1/repositories/" + url.PathEscape(id) + "/…"` with `url.Values`, without `c.nsPrefix()`.

- [ ] **Step 1: Write the failing tests** (`useServerURL` with an `httptest` server that asserts path and query):
  - `TestReadRepositoryFile`: the request is `GET /api/v1/repositories/<id>/file` with `path`, `ref`, `start_line` and `end_line`. The output has a header naming the path, ref and short commit, and lines numbered from `start_line` (`"     3\tfoo"`). When `truncated` is set, the output ends with a note to continue with `start_line=<end_line+1>` of `<total_lines>`. When `binary` is set, it says the file is binary and prints no content.
  - `TestListRepositoryFiles`: renders `dir`/`file` entries with sizes and notes truncation.
  - `TestSearchRepositoryCode`: renders `path:line: text` per match, and gives a "no matches" line for an empty result.
  - `TestListRepositoryBranches`: marks the default branch.
  - `TestRepoTools_APIErrorSurfaced`: a 409 `{"error":{"message":"…not ready…"}}` comes back as a tool error that contains the message.
  - `TestRepoTools_MissingRequired`: no `repository_id`, or `read_repository_file` without `path`, gives a tool error and no request.
  - In `api/internal/assistant/runner/args_test.go`, the existing tests must still pass. Add `TestReadOnlyTools_IncludeRepoCodeTools`, asserting that all four names are in `assistant.ReadOnlyTools`.

- [ ] **Step 2: Run them to see them fail.**
  Run: `cd mcp && nix develop -c go test ./... -run 'Repo' -race`, and `cd api && nix develop -c go test ./internal/assistant/... -race`
  Expected: build failure in mcp, and FAIL for the new assistant test.

- [ ] **Step 3: Implement.** Each tool description says the repository ID comes from `list_project_repositories`, that `ref` is a branch or tag (default: the default branch), and that results come from Weaver's read-only mirror, so it reads the code without going to GitHub. Register the tools in `mcp/main.go` beside `listProjectRepositoriesTool()`, and append the four names to `ReadOnlyTools`.

- [ ] **Step 4: Run them to see them pass.** Same commands. Expected: PASS.

- [ ] **Step 5: Commit.**
  `git add mcp/repo_code.go mcp/repo_code_test.go mcp/main.go api/internal/assistant/types.go api/internal/assistant/runner/args_test.go`
  `git commit -m "[ADEVT-26] Give the assistant read-only tools for mirrored repo code"`

### Task 6: Deployment, E2E and docs

**Files:**
- Modify: `docker/Dockerfile.api` (runtime `apk add` gains `git`, with a comment like the worker's)
- Modify: `docker-compose.yml` (`api`: `MIRROR_DIR=${MIRROR_DIR-/var/lib/weaver/mirrors}`, volume `repomirrors:/var/lib/weaver/mirrors:ro`)
- Modify: `docker-compose.e2e.yml` (worker: replace the `tmpfs` entry with volume `e2e-repomirrors:/var/lib/weaver/mirrors`; api: same volume `:ro` and `MIRROR_DIR`; declare the volume)
- Create: `test/e2e/tests/projects/repo-code.spec.ts`
- Modify: `docs/ARCHITECTURE.md` ("Read-only mirrors": the API read path, the reader's allowlist, the routes; "AI assistant": the code tools)
- Modify: `MANUAL_INSTALL.md` (the API needs `git` ≥ 2.38 and read access to the worker's `MIRROR_DIR`)
- Modify: `api/CLAUDE.md` (one rule, below)

- [ ] **Step 1: Write the E2E spec.** Reuse `mirrorOf` from `repo-mirror.spec.ts` (copy or export it). Create a `weaver-e2e/<unique>` repository, assign it to `testProject` and poll until `mirror.status === 'ok'` (30 s). Then, with `testUser.token`:
  - `GET /api/v1/repositories/<id>/branches` → `default_branch` is `main`, and the branch names are `feature` and `main`.
  - `GET …/file?path=README.md` → `content` is `"mirrored by Weaver\n"` and `ref` is `main`.
  - `GET …/search?q=mirrored` → one match `{path: 'README.md', line: 1}`.
  - `GET …/file?path=README.md&ref=feature` → 404 with `error_key` `path_not_found` (README is only on `main`).
  Delete the repository in `finally`.

- [ ] **Step 2: Make the compose and image changes** listed above.

- [ ] **Step 3: Run the E2E spec.**
  Run: `loom job run -d "E2E repo code" -- make test-e2e` (this suite runs in Docker; `scripts/e2e-docker.sh` runs `down -v` before and after). If the full suite is too slow, run it once, then confirm `repo-code.spec.ts` and `repo-mirror.spec.ts` both pass in the report.
  Expected: both specs PASS.

- [ ] **Step 4: Docs.** Update `docs/ARCHITECTURE.md` and `MANUAL_INSTALL.md` as listed. Add to `api/CLAUDE.md` under "Layering and wiring":
  "**Run git only through `api/internal/vcs/gitmirror`, and add a subcommand to the reader's allowlist (`readAllowed`) only if it can neither write nor reach the network.** The API mounts the mirrors read-only and serves them to any caller who can see a repository, so a writing or fetching subcommand on the read path breaks the read-only promise. **Enforced** by `TestReader_RejectsUnlistedSubcommands` for the current list; **Convention** for additions — a read endpoint that can change a mirror or call an upstream."
  Check the budget with `cd tools && nix develop -c go run ./claudemd -root .. -v`.

- [ ] **Step 5: Run the docs lint and full gates.**
  Run: `loom job run -d "ADEVT-26 gates" -- nix develop -c make test`
  Expected: PASS (`test-api`, `test-mcp`, `test-web`, `lint-docs`, `lint-ci`).

- [ ] **Step 6: Commit.**
  `git add docker/Dockerfile.api docker-compose.yml docker-compose.e2e.yml test/e2e/tests/projects/repo-code.spec.ts docs/ARCHITECTURE.md MANUAL_INSTALL.md api/CLAUDE.md`
  `git commit -m "[ADEVT-26] Mount mirrors read-only in the API, E2E and docs"`
