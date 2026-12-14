# Graph page, piece 5: merged state — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver learns whether an agent session's branch has been merged to its repository's default branch, and the graph draws the amber halo on an open item whose latest session is merged and finished, so the owner no longer checks `main` by hand.

**Architecture:**
- **Storing the branch.** `loom_sessions` gains `branch`, `merged_at` and `merge_commit`. Every read of loom's session (`applyState`) stores loom's `branch` once.
- **Finding merges.** A new budgeted worker task, `loom.merges`, groups pending sessions by repository. For each repository it makes one `git rev-list --first-parent --merges` read of the mirror's default branch, and matches `Merge branch '<branch>'` subjects in Go.
- **The API.** The session JSON carries the three fields. The All-level list gains `include_ended=true`, which returns each item's latest session.
- **The web.** A pure function decides which rule makes a node ready. The canvas gets the merged-ready node set beside the marks and restyles a node when either changes.

**Tech Stack:** Go 1.x (chi, pgx, zerolog), Postgres 16, git ≥ 2.38 (`--since-as-filter` needs 2.37), React 19 + TypeScript + TanStack Query, Sigma 4.0.6, i18next, Vitest (pure modules only), Playwright E2E.

**Spec:**
- `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`, section "Piece 5: merged state" (approved), and its Testing floor for piece 5.
- ADEVT-590. Pieces 1–4 are merged. Nothing here changes their behaviour except the halo rule.

## Global Constraints

- **Commits.**
  - Each message starts with `[ADEVT-590]` and carries **no `Co-Authored-By` trailer**. The repo forbids it, and the commit-msg hook is not installed in loom worktrees, so nothing stops you.
  - Stage and commit by path, never `git add -A`, `git add .` or `git commit -a`.
- **Edit only under this worktree's absolute path:** `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-590-graph-page-5-merge_18f1193e9269f6b6`. Never edit the main checkout.
- **API changes are additive.** Nothing existing changes shape:
  - three nullable columns;
  - three new nullable JSON fields;
  - an opt-in `include_ended=true` on `GET /api/v1/agent-sessions`. Without it the endpoint answers byte-for-byte as today.
- **git and the mirror.**
  - git runs only through `api/internal/vcs/gitmirror`.
  - The runner's `allowedSubcommands` is unchanged.
  - The session branch is only compared with commit subjects in Go and never reaches a git argument. The only git arguments built from data are a full commit OID (from `Resolve`) and an integer Unix time.
- **Go style.**
  - Wrap errors with context (`fmt.Errorf("...: %w", err)`).
  - Log through `log.Ctx(ctx)`.
  - Times go to the database in UTC.
  - Interfaces are declared in the consuming package (`service`).
  - Service tests use hand-written in-package fakes, as `asFakeSessions` (`api/internal/service/agent_session_test.go`) is.
  - Handler tests go through a chi router.
- **Every new or changed repository query** is `PREPARE`d against `scripts/pg-scratch.sh` before its commit (`docs/claude/checking-sql-against-postgres.md`). The SQL file lives outside the worktree, e.g. `/tmp/adevt590-*.sql`.
- **Web rules.**
  - Every UI string is a flat key in `web/src/i18n/en.json` and in the eight other locale files (ar, de, es, fr, ja, ko, pt, zh), translated, with the same `{{var}}` placeholders.
  - No Sigma style value is a function.
  - Unit tests cover pure modules only, free of `@/api/client` (type-only imports are fine).
  - No native `title` tooltips and no `eslint-disable`.
  - Times are converted to the user's timezone only in the web.
- **Toolchain: mise is not installed on this machine.** Run Go, Node and `make` through `nix develop -c`, and run every build or test through loom's queue in the **foreground** (`loom job run`, wait for it):
  - one Go package: `loom job run --mem 3 -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/ -race -run <Pattern>'`
  - DB tests: `loom job run --mem 3 -d "TestDB" -- nix develop -c make test-db`
  - SQL check: `loom job run -d "check SQL" -- scripts/pg-scratch.sh /tmp/adevt590-<name>.sql`
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - one E2E spec: the procedure in `docs/claude/e2e-one-spec-docker.md`, under compose project `weaver-e2e-adevt590`, auth dir `/tmp/e2e-auth-adevt590`, `--workers=2`, through `loom job run --mem 4`. Never run `npm ci` while an E2E build copies `web/`.
  - full suites: `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`, and `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e`.

## Calls made in this plan (the spec left them to the builder)

- **The task:** `loom.merges`, `AgentMergeService.Advance` (`api/internal/service/agent_merge.go`).
  - Budget: `agentMergeBudget = time.Minute`, checked before each repository.
  - Interval: `LOOM_MERGE_INTERVAL`, default 5 minutes (`config.Loom.MergeInterval`). E2E sets `2s`.
  - Registered inside the worker's loom block only when `MIRROR_DIR` is set.
- **The history subcommand: `rev-list`.**
  - Arguments: `rev-list --first-parent --merges --since-as-filter=<unix> --format=%H%x00%ct%x00%s --end-of-options <oid>`.
  - `--since-as-filter` filters without stopping the walk. `--since`/`--max-age` stop at the first older commit, so a fast-forward of an old-dated commit onto `main` hides every merge behind it. This was checked on git 2.55: `--max-age` lost the earlier merge, `--since-as-filter` kept it.
  - `rev-list` is plumbing: no pager, no textconv.
  - **It does write a file when given `--output=<file>`** (checked). So `readRunner.run` gains a guard that refuses any argument starting with `--output`, and a test pins the exact arguments `MergeCommits` passes.
- **How the worker gets a reader:** `gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir})`, as `api/cmd/server/main.go` builds the API's. The worker's `mirrorCfg` is hoisted out of its `if`.
- **"Began" is `loom_sessions.created_at`** (the row has no `started_at`).
- **"Committed after"** means the commit's committer time is strictly after `created_at`.
- **A branch merged twice keeps its first merge:** the oldest matching commit after the session began.
- **The opt-in parameter: `include_ended=true`**, parsed `== "true"` like `include_archived` and `include_completed`.
  - It returns each item's latest session (`DISTINCT ON (work_item_id)`, ordered as `LatestForProject` orders), keyset-paged by `(created_at, id)` outside the `DISTINCT ON`, with the same cursor, limit and response shape as today.
- **The branch is stored from every loom read** (`applyState`: `loom.sync`, the item view's read, the prompt read and `loom.close`), not only `loom.sync`. It is stored only while the column is null, so the first read wins.
- **Paint.** `nodePaint` gains a `merged` flag and a `readyRule` attribute (`'subItems' | 'merged' | null`).
  - The canvas takes a `mergedReady` set beside `agentMarks`.
  - A node restyles when its mark **or** its merged flag changes, decided by a pure `nodeNeedsRestyle`.
  - `GraphNode.readyToClose` stays the sub-items rule, so the graph model is unchanged.
- **Words (English):**
  - "Ready to close: all sub-items done"
  - "Ready to close: branch merged, agent finished"
  - "`<branch>` · Merged `<date>`" (date as `14 Dec 2026` in the UI language and the browser's timezone)
  - "`<branch>` · Not merged yet"
  - Each shows in the tooltip and the selection card. The zoom card keeps its 64 px height: it carries the rule in sr-only text and "Merged `<date>`" or "Not merged yet" at the end of its agent row.
  - A session with no branch shows no branch line.
- **E2E: a second fixture repository, `merged.git`.** The GitHub stub serves it for repositories named `merged-*`.
  - Its `main` ends in a `--no-ff` merge of `e2e/merged-work`, subject `[E2E-1] Merge branch 'e2e/merged-work'`, **committed 2099-01-01**. The fixture is built when the stack starts, before any session begins, so only a future-dated merge can be "after the session began".
  - The loom stub gains `PUT /__stub/branches {title_prefix, branch}`, so a spec chooses the branch of its own session.

## Review Focus

- **A re-run, and a branch merged twice.**
  - A second `Advance` writes nothing.
  - A branch with two matching merges records the older one, still after the session began.
  - Covered by Task 3's `TestAgentMerge_KeepsFirstMergeAndRerunWritesNothing`.
- **Subjects that must not match.**
  - `Merge branch 'main' into aidanb/x` must not match `aidanb/x`.
  - A branch whose name is a prefix of another (`aidanb/adevt-12` against `Merge branch 'aidanb/adevt-12-foo'`) must not match.
  - Covered by Task 3's `TestAgentMerge_SubjectMustNameTheBranchInQuotes`.
- **An old-dated commit fast-forwarded onto `main`.** A merge behind it is still found. Covered by Task 2's `TestReader_MergeCommits_PastAnOldDatedCommit`.
- **A poll that makes an item ready by the merged rule while its mark stays "finished".**
  - The halo appears in place, without a new layout. The restyle effect today compares marks only.
  - Covered by Task 5's `nodeNeedsRestyle` unit tests and the canvas effect that uses it.
- **Ended sessions, and unknown.**
  - An ended session (badge `ended`, no mark) whose branch is merged still makes its item ready.
  - A session with no branch shows no branch line.
  - An item with unfinished sub-items is never ready by the merged rule.
  - Covered by Task 5's `readyRule` and `branchLine` unit tests.

---

### Task 1: Store the session's branch

**Files:**
- Create: `api/internal/database/migrations/000101_loom_session_merge.up.sql`, `api/internal/database/migrations/000101_loom_session_merge.down.sql` (with `make migrate-new name=loom_session_merge` through `nix develop -c`, or by hand with the same numbering)
- Modify: `api/internal/loom/client.go` (`SessionState`, `Client.Session`), `api/internal/loom/client_test.go`
- Modify: `api/internal/model/loom_session.go` (`LoomSession`)
- Modify: `api/internal/repository/loom_session.go` (`loomSessionColumns`, `scanLoomSession`, new `SetBranch`), `api/internal/repository/loom_session_test.go`
- Modify: `api/internal/service/agent_session.go` (`AgentSessionRepository`, `applyState`, new `storeBranch`), `api/internal/service/agent_session_test.go`
- Modify: `api/internal/handler/agent_session_test.go` (the `ashSessions` fake gains `SetBranch`)
- Create: `api/internal/repository/loom_session_merge_db_test.go`

**Interfaces:**
- Produces:
  - Columns `loom_sessions.branch TEXT`, `merged_at TIMESTAMPTZ`, `merge_commit TEXT`, all nullable, and the partial index `idx_loom_sessions_pending_merge ON loom_sessions (source_repository_id, created_at) WHERE branch IS NOT NULL AND merged_at IS NULL`. The down file drops the index, then the three columns.
  - `model.LoomSession` fields `Branch *string`, `MergedAt *time.Time`, `MergeCommit *string`, read by every query that uses `loomSessionColumns`. Append the three columns after `usage`, before `created_at`, in both the list and the `Scan`.
  - `loom.SessionState.Branch string`, decoded from loom's `branch` (`""` when absent).
  - `(*repository.LoomSessionRepository).SetBranch(ctx context.Context, id uuid.UUID, branch string) error`, query const `setBranchQuery`: `UPDATE loom_sessions SET branch = $2, updated_at = now() WHERE id = $1 AND branch IS NULL`.
  - `AgentSessionRepository` gains `SetBranch(ctx context.Context, id uuid.UUID, branch string) error`.

- [ ] **Step 1: Write the failing tests**
  - `api/internal/loom/client_test.go`:
    - `TestSession_DecodesBranch`: the stub's session JSON carries `"branch":"aidanb/adevt-12-x"`, and `st.Branch == "aidanb/adevt-12-x"`.
    - Keep `TestSession`'s JSON free of `branch`, so its `want` still compares equal (with `Branch: ""`).
  - `api/internal/service/agent_session_test.go`:
    - `TestSync_StoresBranchOnce`. A row with `Branch == nil`, and loom reporting `Branch: "agent/7"`. The first `Sync` calls `SetBranch(rowID, "agent/7")` once.
    - The fake's row then has `Branch` set. A second `Sync`, with loom now reporting `"agent/other"`, makes no `SetBranch` call and leaves the row's branch `"agent/7"`.
    - Give `asFakeSessions` a `setBranchCalls []string`, and a `SetBranch` that sets `rows[id].Branch` only when it is nil, as the SQL does.
  - `TestSync_EmptyBranchStoresNothing`: loom reports `Branch: ""`, and there is no `SetBranch` call.
  - `TestSync_BranchWriteFailureKeepsState`: `SetBranch` returns an error, `Sync` still returns nil, and `UpdateState` was applied. The branch write is best-effort, like `storeUsage`.
  - `api/internal/repository/loom_session_test.go`, `TestSetBranchQuery_Shape`: `setBranchQuery` contains `branch IS NULL`, and `loomSessionColumns` contains `branch, merged_at, merge_commit`.
  - `api/internal/repository/loom_session_merge_db_test.go`, `TestDB_SetBranch_StoresOnce`. On `dbtest.Migrated(t)`, seed a project, an item and a session the way `loom_session_document_db_test.go` does.
    - `SetBranch(id, "a")` then `SetBranch(id, "b")`.
    - `GetForItem` (or any `loomSessionColumns` read) returns `Branch == "a"`, `MergedAt == nil` and `MergeCommit == nil`.

- [ ] **Step 2: Run them and watch them fail**
  - Run: `loom job run --mem 3 -d "loom+service tests" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/service/ ./internal/repository/ -race -run "TestSession_DecodesBranch|TestSync_.*Branch|TestSetBranchQuery_Shape"'`
  - Expected: a compile failure (`st.Branch` and `SetBranch` undefined).

- [ ] **Step 3: Implement**
  - Write the migration pair. The up file gets a short comment on what each column holds and that `branch` is never overwritten.
  - Decode `branch` in `Client.Session`'s anonymous struct.
  - Add the model fields, the columns and the scan.
  - Add `SetBranch`.
  - In `applyState`, after `UpdateState` succeeds, call `s.storeBranch(ctx, row, st.Branch)`:

    ```go
    // storeBranch keeps the branch loom first reported for the session; a stored branch is never
    // overwritten (the write is WHERE branch IS NULL). Best-effort: a failure is logged, never returned.
    func (s *AgentSessionService) storeBranch(ctx context.Context, row *model.LoomSession, branch string)
    ```

    It does nothing when `row.Branch != nil || branch == ""`. On success it sets `row.Branch`.
  - Add `SetBranch` to the handler fake `ashSessions`, and to any other `AgentSessionRepository` fake the compiler names.
  - `PREPARE` `setBranchQuery` and one `loomSessionColumns` select on pg-scratch.

- [ ] **Step 4: Run the tests, then the packages**
  - Run the Step 2 command, then `loom job run --mem 3 -d "api pkgs" -- nix develop -c sh -c 'cd api && go test ./internal/loom/ ./internal/service/ ./internal/repository/ ./internal/handler/ -race'`, then `make test-db` as in Global Constraints.
  - Expected: PASS, and `TestDB_SetBranch_StoresOnce` PASS.

- [ ] **Step 5: Commit**
  - `git add` the migration pair, the client and model files, the repository and service files with their tests, and the handler test.
  - Message: `[ADEVT-590] Store each agent session's branch once`.

---

### Task 2: Read a branch's first-parent merges from the mirror

**Files:**
- Modify: `api/internal/vcs/gitmirror/reader.go` (`readAllowed`, `Reader`, `NewReader`, `readRunner.run`, new `MergeCommits`)
- Modify: `api/internal/vcs/gitmirror/reader_test.go`, `api/internal/vcs/gitmirror/helpers_test.go`
- Modify: `api/internal/model/repo_code.go`
- Modify: `api/internal/workers/CLAUDE.md` (the gitmirror rule), `docs/ARCHITECTURE.md` (the reader's allowlist line, near "The reader's allowlist (`readAllowed`")

**Interfaces:**
- Produces:
  - In `api/internal/model/repo_code.go`:

    ```go
    // MergeCommit is a merge commit on a branch's first-parent line: its full hash, committer time (UTC) and subject.
    type MergeCommit struct { Hash string; CommittedAt time.Time; Subject string }
    // MergeCommitList holds merges newest first; Truncated when git's output hit the reader's cap (the oldest are missing).
    type MergeCommitList struct { Commits []MergeCommit; Truncated bool }
    ```

  - `func (r *Reader) MergeCommits(ctx context.Context, repoID uuid.UUID, ref string, since time.Time) (model.MergeCommitList, error)`:
    - `ref == ""` means the mirror's default branch.
    - It resolves through `Resolve`, so the errors are `ErrMirrorMissing`, `ErrInvalidRef` and `ErrRefNotFound`.
    - It returns merges committed at or after `since`'s second, newest first.

- [ ] **Step 1: Write the failing tests** (`reader_test.go`)
  - **A helper in `helpers_test.go`:** `gitAtT(t, dir, date string, args ...string) string`. It is `gitT` with `GIT_COMMITTER_DATE` and `GIT_AUTHOR_DATE` set to `date` (RFC 3339 UTC).
  - **A builder, `newMergeMirror(t) (root string, id uuid.UUID, hashes map[string]string)`.** It makes an upstream, then `clone --bare` it to `<root>/<id>.git`, as `newMirror` does. The upstream holds:
    1. `first` @ 2026-01-01T00:00:00Z on `main`.
    2. Branch `aidanb/x` with a commit @ 01-02, plus `Merge branch 'main' into aidanb/x` on the branch (a non-first-parent merge) @ 01-02T06:00.
    3. On `main`, `--no-ff` merge `[A-1] Merge branch 'aidanb/x'` @ 01-03.
    4. Branch `old` with a commit dated **2025-06-01**, fast-forwarded onto `main` (`merge --ff-only old`).
    5. Branch `aidanb/y` @ 01-04, then a `--no-ff` merge on `main`, `[A-2] Merge branch 'aidanb/y'` @ 01-05.
    - `hashes` maps `"A-1"` and `"A-2"` to their full hashes (`rev-parse`).
  - **`TestReader_MergeCommits`:** `MergeCommits(ctx, id, "", 2026-01-01T12:00:00Z)` returns exactly:
    - `{Hash: hashes["A-2"], CommittedAt: 2026-01-05T00:00:00Z, Subject: "[A-2] Merge branch 'aidanb/y'"}`, then the same for A-1, in that order;
    - `Truncated == false`;
    - every `CommittedAt.Location() == time.UTC`;
    - no commit whose subject contains `into aidanb/x`.
  - **`TestReader_MergeCommits_PastAnOldDatedCommit`:** the same call still includes A-1. That merge lies behind the 2025 fast-forwarded commit, and `--max-age` would lose it.
  - **`TestReader_MergeCommits_Since`:** `since = 2026-01-04T00:00:00Z` returns only A-2.
  - **`TestReader_MergeCommits_Errors`:**
    - `ref "no-such"` → `errors.Is(err, ErrRefNotFound)`;
    - `ref "-x"` → `ErrInvalidRef`;
    - an ID with no mirror → `ErrMirrorMissing`.
  - **`TestReader_MergeCommits_Truncated`:** a reader whose `maxLogOut` is set (in-package) to just past A-2's record. It returns `Commits` = `[A-2]` only, with `Truncated == true`, and never a half-parsed record.
  - **`TestReader_MergeCommits_PinsItsArguments`:**
    - Set `GitPath: fakeGit(t, ...)` to a script that records `"$@"` one per line to a file. The script answers `symbolic-ref` with `refs/heads/main` and `rev-parse` with a 40-hex OID, and prints nothing for `rev-list`.
    - Assert the recorded `rev-list` argument vector equals exactly `rev-list`, `--first-parent`, `--merges`, `--since-as-filter=<since.Unix()>`, `--format=%H%x00%ct%x00%s`, `--end-of-options` and `<oid>`.
  - **`TestReadRunner_RefusesOutputOption`:** `r.runner.run(ctx, dir, 1024, "rev-list", "--output=/tmp/x", "HEAD")` returns `ErrSubcommandNotAllowed` and starts no process (the `fakeGit` marker file is absent).
  - **Update `TestReader_RejectsUnlistedSubcommands`:**
    - `listed` gains `"rev-list"`.
    - Its "six" and "a seventh" comment becomes seven and eight.
    - Its refused list gains `"log"`.

- [ ] **Step 2: Run them and watch them fail**
  - Run: `loom job run --mem 3 -d "gitmirror tests" -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -race -run "MergeCommits|RefusesOutput|RejectsUnlisted"'`
  - Expected: a compile failure (`MergeCommits` and `maxLogOut` undefined).

- [ ] **Step 3: Implement**
  - Add `"rev-list": true` to `readAllowed`, with its comment: a read of the object database's history, no pager, no network (`GIT_NO_LAZY_FETCH=1`); `--output` is refused by `run`.
  - Add `maxLogOut int` to `Reader`, defaulting to `1 << 20` in `NewReader`.
  - In `readRunner.run`, after the subcommand check, refuse any `args[i]` with prefix `--output` with `ErrSubcommandNotAllowed`, before a slot is taken.
  - Write `MergeCommits`:
    - Call `Resolve(ctx, repoID, ref)`. It validates the ref and picks the default branch for `""`.
    - Run the pinned `rev-list` vector against `ref.Commit` with `r.maxLogOut`.
    - Parse as `listRefs` does. Keep only lines that split on `"\x00"` into three fields with `validCommit(hash)` true and a base-10 `%ct`. On truncation, drop the last partial line.
    - `CommittedAt` is `time.Unix(ct, 0).UTC()`.
    - The `commit <hash>` header lines that `rev-list --format` prints carry no NUL, so they are skipped.
  - Docs:
    - `api/internal/workers/CLAUDE.md`, the gitmirror rule: add one sentence saying the reader's allow-list (`readAllowed`) may hold read-only history subcommands (`rev-list`), and that `readRunner.run` refuses `--output`, the one option of theirs that writes. Keep the line under 1,200 bytes.
    - `docs/ARCHITECTURE.md`'s allowlist line gains `rev-list` and the `--output` guard.

- [ ] **Step 4: Run the package and the docs lint**
  - Run: `loom job run --mem 3 -d "gitmirror pkg" -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -race -cover'`, then `loom job run --mem 2 -d "lint-docs" -- nix develop -c make lint-docs`.
  - Expected: PASS, coverage ≥ 80%, and the lint green.

- [ ] **Step 5: Commit**
  - Stage `reader.go`, `reader_test.go`, `helpers_test.go`, `repo_code.go`, the workers `CLAUDE.md` and `ARCHITECTURE.md`.
  - Message: `[ADEVT-590] Read a branch's first-parent merge commits from a mirror`.

---

### Task 3: The `loom.merges` task

**Files:**
- Create: `api/internal/service/agent_merge.go`, `api/internal/service/agent_merge_test.go`
- Modify: `api/internal/model/loom_session.go` (`PendingMerge`)
- Modify: `api/internal/repository/loom_session.go` (`PendingMerges`, `SetMerged`), `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_merge_db_test.go`
- Modify: `api/internal/config/loom.go`, `api/internal/config/loom_test.go`
- Modify: `api/cmd/worker/main.go`
- Modify: `docker-compose.e2e.yml` (worker env `LOOM_MERGE_INTERVAL: "2s"`)
- Modify: `api/internal/workers/CLAUDE.md` (the own-task list), `docs/ARCHITECTURE.md` (the Scheduler's task list, and a `loom.merges` bullet after the `loom.sync` bullet)

**Interfaces:**
- Consumes: `model.MergeCommit`, `model.MergeCommitList`, `(*gitmirror.Reader).MergeCommits` and `Exists` (Task 2); the `loom_sessions` columns (Task 1).
- Produces:
  - `model.PendingMerge{ SessionID uuid.UUID; RepositoryID uuid.UUID; Branch string; StartedAt time.Time }`, where `StartedAt` is `created_at`.
  - `(*repository.LoomSessionRepository).PendingMerges(ctx context.Context, endedAfter time.Time) ([]model.PendingMerge, error)`, const `pendingMergesQuery`:
    - It selects `id, source_repository_id, branch, created_at`.
    - It reads `FROM loom_sessions ls JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL`.
    - Filter: `WHERE ls.branch IS NOT NULL AND ls.merged_at IS NULL AND (ls.ended_at IS NULL OR ls.ended_at > $1)`.
    - Order: `ORDER BY ls.source_repository_id, ls.created_at, ls.id`.
  - `(*repository.LoomSessionRepository).SetMerged(ctx context.Context, id uuid.UUID, at time.Time, commit string) error`, const `setMergedQuery`: `UPDATE loom_sessions SET merged_at = $2, merge_commit = $3, updated_at = now() WHERE id = $1 AND merged_at IS NULL`.
  - In `api/internal/service/agent_merge.go`:

    ```go
    const (
        agentMergeBudget = time.Minute          // one Advance's work; the rest waits for the next tick
        agentMergeWindow = 30 * 24 * time.Hour  // a session ended longer ago is no longer checked
    )
    type AgentMergeStore interface {
        PendingMerges(ctx context.Context, endedAfter time.Time) ([]model.PendingMerge, error)
        SetMerged(ctx context.Context, id uuid.UUID, at time.Time, commit string) error
    }
    type MirrorHistory interface {
        Exists(repoID uuid.UUID) bool
        MergeCommits(ctx context.Context, repoID uuid.UUID, ref string, since time.Time) (model.MergeCommitList, error)
    }
    type AgentMergeService struct { sessions AgentMergeStore; mirror MirrorHistory; now func() time.Time }
    func NewAgentMergeService(sessions AgentMergeStore, mirror MirrorHistory) *AgentMergeService
    func (s *AgentMergeService) Advance(ctx context.Context) error
    ```

  - `config.Loom.MergeInterval time.Duration` from `LOOM_MERGE_INTERVAL`, default `DefaultLoomMergeInterval = 5 * time.Minute`. An unparsable or non-positive value is an error, as `LOOM_TRANSITION_OUTPUT_TIMEOUT` is.

`Advance`'s algorithm (the spec fixes the rules; the order is this plan's):

```
now := s.now(); deadline := now.Add(agentMergeBudget)
rows, err := PendingMerges(ctx, now.Add(-agentMergeWindow))   // error → return wrapped
for each repository's run of rows (rows arrive grouped by repository, oldest first):
    if ctx.Err() != nil || !s.now().Before(deadline) { return nil }
    if !s.mirror.Exists(repo) { continue }                      // no mirror: merged state stays unknown
    list, err := s.mirror.MergeCommits(ctx, repo, "", oldest.StartedAt)
    ErrMirrorMissing / ErrRefNotFound → continue quietly; any other error → log warn with repo id, continue
    list.Truncated → log warn, and match what was read
    for each row: if c, ok := firstMerge(row, list.Commits); ok { SetMerged(ctx, row.SessionID, c.CommittedAt.UTC(), c.Hash) }
                  (a SetMerged error is logged and the loop goes on)
return nil
```

`firstMerge(p model.PendingMerge, commits []model.MergeCommit) (model.MergeCommit, bool)` returns the **oldest** commit with `CommittedAt.After(p.StartedAt)` whose `Subject` contains `"Merge branch '" + p.Branch + "'"`. The commits arrive newest first, so it keeps the last match.

- [ ] **Step 1: Write the failing tests** (`agent_merge_test.go`, with in-package fakes `amFakeStore` and `amFakeMirror` that record their calls; `svc.now` is pinned)
  - **`TestAgentMerge_MatchSetsMergedAt`:** one pending session `{branch "aidanb/x", StartedAt T}` and a commit `{h1, T+1h, "[A-1] Merge branch 'aidanb/x'"}`.
    - `SetMerged` is called once, with `(id, T+1h in UTC, "h1")`.
    - `MergeCommits` is called with `ref ""` and `since T`.
  - **`TestAgentMerge_OneReadPerRepository`:**
    - Repository R1 has three sessions with StartedAt T+2h, T and T+1h, handed over in the query's order (T, T+1h, T+2h).
    - Repository R2 has one session.
    - `MergeCommits` is called exactly twice: R1 with `since T` (its oldest), and R2.
  - **`TestAgentMerge_SubjectMustNameTheBranchInQuotes`:** branch `aidanb/x`, with the commits `Merge branch 'main' into aidanb/x`, `Merge branch 'aidanb/x-2'` and `Merge branch aidanb/x` (no quotes). No `SetMerged` call.
  - **`TestAgentMerge_MergeBeforeSessionBeganSetsNothing`:** a commit at StartedAt−1m, and another at exactly StartedAt. No `SetMerged` call.
  - **`TestAgentMerge_NoMirrorSetsNothing`:** `Exists` is false. No `MergeCommits` call and no `SetMerged` call.
  - **`TestAgentMerge_WindowIs30Days`:** `PendingMerges` receives `endedAfter == now − 30×24h`. The SQL's use of it is proven by the DB test below.
  - **`TestAgentMerge_KeepsFirstMergeAndRerunWritesNothing`:**
    - Two matching commits, at T+3h then T+1h (newest first). `SetMerged` uses the T+1h commit.
    - The fake store drops a merged row from its pending list, as the query's `merged_at IS NULL` does. A second `Advance` makes no `SetMerged` call.
  - **`TestAgentMerge_OneRepositoryFailingKeepsTheOthers`:** R1's `MergeCommits` returns a plain error. R2 is still read and its match written, and `Advance` returns nil.
  - **`TestAgentMerge_StopsAtBudget`:** a `now` that jumps past the budget after the first repository. The second repository is not read.
  - **`TestAgentMerge_PendingListErrorReturned`:** `PendingMerges` fails, and `Advance` returns an error wrapping it.
  - **`api/internal/repository/loom_session_test.go`:**
    - `TestPendingMergesQuery_Shape`: contains `merged_at IS NULL`, `branch IS NOT NULL`, `ended_at > $1` and `sr.deleted_at IS NULL`.
    - `TestSetMergedQuery_Shape`: contains `merged_at IS NULL`.
  - **`loom_session_merge_db_test.go`, `TestDB_PendingMerges_AndSetMergedOnce`.** Seed sessions on one repository:
    - (a) live, with a branch;
    - (b) ended 2 days ago, with a branch;
    - (c) ended 40 days ago, with a branch;
    - (d) live, with no branch;
    - (e) live, with a branch, on a soft-deleted repository;
    - (f) live, with no repository.
    - `PendingMerges(now−30d)` returns exactly a and b, in `created_at` order.
    - `SetMerged(a, t1, "h1")` then `SetMerged(a, t2, "h2")` leaves `merged_at == t1` and `merge_commit == "h1"`. A later `PendingMerges` returns only b.
  - **`api/internal/config/loom_test.go`:**
    - `TestLoadLoom_MergeInterval`: unset gives 5m; `"2s"` gives 2s.
    - `"0"`, `"-1m"` and `"soon"` are errors.

- [ ] **Step 2: Run them and watch them fail**
  - Run: `loom job run --mem 3 -d "merge task tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/repository/ ./internal/config/ -race -run "AgentMerge|PendingMerges|SetMerged|MergeInterval"'`
  - Expected: a compile failure.

- [ ] **Step 3: Implement**
  - Add the model, the two repository methods, the service and the config, as Interfaces says. `PREPARE` both queries on pg-scratch.
  - Worker (`api/cmd/worker/main.go`):
    - Hoist `mirrorCfg := config.LoadMirror(os.Getenv)` above the mirror block (which becomes `if mirrorCfg.Enabled()`).
    - Inside the loom block, beside `loom.documents`, add:

      ```go
      // Its own task, so a slow history read never delays loom.sync; only with the mirror on, which it reads.
      if mirrorCfg.Enabled() {
          merges := service.NewAgentMergeService(loomSessions, gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir}))
          scheduler.Add(workers.PeriodicTask{Name: "loom.merges", Interval: loomCfg.MergeInterval, Fn: merges.Advance})
      }
      ```

  - `docker-compose.e2e.yml`, the worker's environment: `LOOM_MERGE_INTERVAL: "2s"`.
  - Docs:
    - `api/internal/workers/CLAUDE.md`: the own-task list gains `loom.merges` (`AgentMergeService.Advance`, bounded by `agentMergeBudget`). Keep that line under 1,200 bytes.
    - `docs/ARCHITECTURE.md`'s Scheduler list gains "`loom.merges` when loom and `MIRROR_DIR` are both set".
    - Add a bullet after the `loom.sync` bullet covering:
      - the branch stored once from every loom read;
      - the pending set (branch, no `merged_at`, a repository, live or ended within 30 days);
      - one `rev-list` per repository, and the `Merge branch '<branch>'` match after `created_at`;
      - the write only while `merged_at` is null;
      - `LOOM_MERGE_INTERVAL` (5 min);
      - the accepted limits: squash, fast-forward, rewritten subject, a merge into another branch, and work after the merge.

- [ ] **Step 4: Run the packages, the DB tests and the worker build**
  - Run: `loom job run --mem 3 -d "api pkgs" -- nix develop -c sh -c 'cd api && go test ./internal/service/ ./internal/repository/ ./internal/config/ ./cmd/... -race -cover'`, then `make test-db`, then `make lint-docs`.
  - Expected: PASS, `agent_merge.go` covered, and the lint green.

- [ ] **Step 5: Commit**
  - Stage the new service files, the model, repository and config files with their tests, `api/cmd/worker/main.go`, `docker-compose.e2e.yml`, the workers `CLAUDE.md` and `ARCHITECTURE.md`.
  - Message: `[ADEVT-590] Find each session's merge on its mirror's default branch`.

---

### Task 4: The API: session fields and `include_ended`

**Files:**
- Modify: `api/internal/handler/agent_session.go` (`agentSessionResponse`, `toAgentSessionResponse`)
- Modify: `api/internal/handler/global.go` (`GlobalHandler.AgentSessions`), `api/internal/handler/global_test.go`, `api/internal/handler/agent_session_test.go`
- Modify: `api/internal/repository/loom_session.go` (`LatestAcross`), `api/internal/repository/loom_session_test.go`, `api/internal/repository/loom_session_merge_db_test.go`
- Modify: `api/internal/service/agent_session.go` (`AgentSessionRepository.LatestAcross`, `ListLatestAcross`), `api/internal/service/agent_session_test.go`
- Modify: `docs/ARCHITECTURE.md` (the `GET /api/v1/agent-sessions` description, and the session fields)

**Interfaces:**
- Consumes: the `model.LoomSession` fields (Task 1).
- Produces:
  - JSON fields `"branch": string|null`, `"merged_at": RFC 3339 UTC|null` and `"merge_commit": string|null` on every session response built by `toAgentSessionResponse`. `merged_at` goes through the existing `utc` closure.
  - `(*repository.LoomSessionRepository).LatestAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)`, const `latestAcrossQuery`.
    - It is `activeAcrossQuery`'s select, joins and keyset `WHERE`/`ORDER BY`/`LIMIT`, over a `DISTINCT ON` subquery that replaces `loom_sessions ls`:

      ```sql
      FROM (SELECT DISTINCT ON (s.work_item_id) s.* FROM loom_sessions s
            JOIN work_items wi ON wi.id = s.work_item_id
            WHERE wi.project_id = ANY($1) AND wi.deleted_at IS NULL
            ORDER BY s.work_item_id, (s.ended_at IS NULL) DESC, s.created_at DESC) ls
      ```

    - The outer `WHERE` drops `ls.ended_at IS NULL`. It clamps the limit and fetches limit+1, as `ActiveAcross` does.
  - `(*service.AgentSessionService).ListLatestAcross(ctx context.Context, scope *model.ProjectScope, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)`, gated exactly as `ListActiveAcross` is (loom off, or an empty scope, gives an empty list with no query).
  - `GET /api/v1/agent-sessions?include_ended=true` calls `ListLatestAcross`. Any other value, or none, calls `ListActiveAcross` as today.

- [ ] **Step 1: Write the failing tests**
  - **`agent_session_test.go`, `TestAgentSessionHandler_ListProject_MergeFields`:**
    - Through the existing project route, two rows: one with `Branch "agent/7"`, `MergedAt` 2026-12-01T10:00:00+02:00 and `MergeCommit "abc"`, and one with all three nil.
    - The JSON has `"branch":"agent/7"`, `"merged_at":"2026-12-01T08:00:00Z"` and `"merge_commit":"abc"`.
    - The second row has the three keys present with `null`.
  - **`global_test.go`.** Give `ashSessions` the fields `latestRows`, `latestHasMore`, `latestCalls`, `latestIDs`, `latestCursor` and `latestLimit`, and a `LatestAcross`.
    - `TestGlobalAgentSessions_IncludeEnded`: `?include_ended=true&limit=2&cursor=<uuid>`.
      - `latestCalls == 1` and `acrossCalls == 0`; the scope's project IDs, the cursor and the limit are passed through.
      - An ended row (with `ended_at` and `merged_at` set) is in `data`.
      - `meta.cursor` is the last row's id, and `has_more` follows `latestHasMore`.
    - `TestGlobalAgentSessions_WithoutIncludeEndedUnchanged`: no param, `include_ended=false` and `include_ended=1`.
      - Each gives `acrossCalls == 1` and `latestCalls == 0`.
      - `data` holds the `acrossRows`, and `meta` carries `cursor` and `has_more` as today.
    - `TestGlobalAgentSessions_IncludeEndedLoomDisabledEmpty`: loom off gives `data: []` and no `LatestAcross` call.
  - **`agent_session_test.go` (service), `TestListLatestAcross_EmptyScopeNoQuery`.**
  - **`TestLatestAcrossQuery_Shape`:** contains `DISTINCT ON (s.work_item_id)`, `(s.ended_at IS NULL) DESC` and `wi.deleted_at IS NULL`. It does not contain `ls.ended_at IS NULL AND`.
  - **`TestDB_LatestAcross`:**
    - Item A has an ended session and, created later, another ended session. Item B has a live session, and an ended session created after it.
    - Item C, in a project outside the scope, has a session. Item D is soft-deleted and has a session.
    - It returns A's later session and B's live one, newest `created_at` first.
    - `limit 1` gives one row with `hasMore` true. The cursor at that row gives the other row with `hasMore` false.

- [ ] **Step 2: Run them and watch them fail**
  - Run: `loom job run --mem 3 -d "api list tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ ./internal/repository/ -race -run "MergeFields|IncludeEnded|LatestAcross"'`
  - Expected: a compile failure.

- [ ] **Step 3: Implement**
  - Add the response fields, the repository method, the interface method (plus the service fake's), the service method and the handler branch. Name the param `include_ended` beside `parseCursorLimit` in `AgentSessions`.
  - `PREPARE` `latestAcrossQuery` on pg-scratch.
  - Update the handler's doc comment and `docs/ARCHITECTURE.md`'s description of the endpoint, and name the three session fields there.

- [ ] **Step 4: Run the packages and the DB tests**
  - Run: `loom job run --mem 3 -d "api pkgs" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ ./internal/repository/ -race -cover'`, then `make test-db`, then `make lint-docs`.
  - Expected: PASS.

- [ ] **Step 5: Commit**
  - Stage the handler, repository and service files with their tests, and `ARCHITECTURE.md`.
  - Message: `[ADEVT-590] Send sessions' merged state, and latest sessions at the All level`.

---

### Task 5: The web: the wider rule, its words and the All level's latest sessions

**Files:**
- Modify: `web/src/api/agentSessions.ts` (`AgentSession`), `web/src/api/global.ts` (`listGlobalAgentSessions`)
- Modify: `web/src/hooks/useGlobal.ts` (`useGlobalAgentSessions`, `useGlobalAgentSessionsByItem`), `web/src/pages/GlobalGraphPage.tsx`
- Modify: `web/src/utils/workItemGraphAgents.ts` and its `.test.ts`, `web/src/utils/workItemGraphPaint.ts` and its `.test.ts`, `web/src/utils/localTime.ts` (and its test, if one exists)
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`, `WorkItemGraphView.tsx`, `GraphZoomCard.tsx`, `GraphSelectionCard.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Modify: `test/e2e/lib/workItemGraph.ts` (`NodeState` gains `readyRule`)
- Modify: every `AgentSession` literal the typecheck names (test factories such as `workItemGraphAgents.test.ts`'s `session`)

**Interfaces:**
- Consumes: the JSON fields and `include_ended=true` (Task 4).
- Produces:
  - `AgentSession` gains `branch: string | null`, `merged_at: string | null` and `merge_commit: string | null`.
  - `listGlobalAgentSessions(scope: GlobalScope, opts: { cursor?: string; includeEnded?: boolean } = {})`. It sends `include_ended: 'true'` only when `includeEnded` is set.
  - `useGlobalAgentSessions(scope: GlobalScope, enabled: boolean, includeEnded = false)`, with the query key `includeEnded ? ['global', 'agent-sessions', scope, 'include-ended'] : ['global', 'agent-sessions', scope]`. Today's key stays as it is.
  - `useGlobalAgentSessionsByItem(scope: GlobalScope, opts: { includeEnded?: boolean } = {})`. `GlobalGraphPage` passes `{ includeEnded: true }`; `GlobalItemsPage` and `GlobalAgentsPage` are unchanged.
  - In `web/src/utils/workItemGraphAgents.ts`:

    ```ts
    export type ReadyRule = 'subItems' | 'merged'
    /** The merged rule: an open, loaded item whose session's branch is merged, whose session has ended or whose agent reports done, with no unfinished sub-items. */
    export function mergedReady(node: GraphNode, agent: NodeAgent | undefined): boolean
    /** Which rule makes a node ready to close: the sub-items rule first, else the merged rule; null for neither. */
    export function readyRule(node: GraphNode, agent: NodeAgent | undefined): ReadyRule | null
    /** The nodes only the merged rule makes ready, by ID: the canvas's input beside the marks. */
    export function mergedReadyNodes(graph: WorkItemGraph, agents: ReadonlyMap<string, NodeAgent>): Set<string>
    export function readyLine(rule: ReadyRule, t: Translate): string
    /** "<branch> · Merged <date>" or "<branch> · Not merged yet"; null for a session with no branch. */
    export function branchLine(session: AgentSession, t: Translate, formatDate: (iso: string) => string): string | null
    /** "Merged <date>" or "Not merged yet", without the branch (the zoom card's short form); null for a session with no branch. */
    export function mergeState(session: AgentSession, t: Translate, formatDate: (iso: string) => string): string | null
    ```

    - `mergedReady` is true when every one of these holds:
      - `!node.standIn`;
      - `node.category` is `todo` or `in_progress`;
      - `agent?.session.merged_at` is set;
      - `agent.badge` is `'ended'` or `'done'`;
      - `node.subItems === null || node.subItems.completed === node.subItems.total`.
    - `Translate` is the local `(key: string, opts?: Record<string, unknown>) => string`, as `agentSession.ts` declares it.
  - `localDateFormatter(language: string): (iso: string) => string` in `web/src/utils/localTime.ts`: `new Date(iso).toLocaleDateString(language, { day: 'numeric', month: 'short', year: 'numeric' })`.
  - In `web/src/utils/workItemGraphPaint.ts`:
    - `nodePaint(colors, node, agentMark: AgentMark | null = null, merged = false)`.
    - `NodePaint` gains `readyRule: ReadyRule | null`, which is `node.readyToClose ? 'subItems' : merged && !node.standIn ? 'merged' : null`.
    - `gapColor` and `haloColor` follow `readyRule !== null`.
    - Also there:

      ```ts
      /** Whether a drawn node needs new colours: its agent mark or its merged flag changed. */
      export function nodeNeedsRestyle(drawn: { agentMark: AgentMark | null; readyRule: ReadyRule | null }, mark: AgentMark | null, merged: boolean): boolean
      ```

      It returns `drawn.agentMark !== mark || (drawn.readyRule === 'merged') !== merged`.
  - The canvas prop `mergedReady: ReadonlySet<string>`. The test handle's `node()` gains `readyRule: ReadyRule | null`, and reports `readyToClose: a.readyRule !== null`.
  - Zoom card attributes: `data-ready={String(rule !== null)}`, `data-ready-rule={rule ?? ''}`.
  - Test IDs:
    - `work-item-graph-tooltip-ready`, `work-item-graph-tooltip-branch`;
    - `work-item-graph-card-ready`, `work-item-graph-card-branch`;
    - `work-item-graph-zoom-card-ready`, `work-item-graph-zoom-card-branch`.
  - Keys (`en.json`):
    - `"workitems.graph.ready.subItems": "Ready to close: all sub-items done"`
    - `"workitems.graph.ready.merged": "Ready to close: branch merged, agent finished"`
    - `"workitems.graph.branch.merged": "{{branch}} · Merged {{date}}"`
    - `"workitems.graph.branch.notMerged": "{{branch}} · Not merged yet"`
    - `"workitems.graph.mergeState.merged": "Merged {{date}}"`
    - `"workitems.graph.mergeState.notMerged": "Not merged yet"`
  - **The zoom card keeps its three lines.** `ZOOM_CARD` (`web/src/utils/workItemGraphZoom.ts`) is `{ w: 224, h: 64 }`, and the cards-by-zoom rule judges spacing from it, so a taller card overlaps where the rule expects room.
    - The rule's words go in the card's sr-only text: `readyLine(rule, t)`, replacing today's "Ready to close", with test ID `work-item-graph-zoom-card-ready`.
    - The merge state ends the agent row as ` · <mergeState(...)>`, in a span with test ID `work-item-graph-zoom-card-branch`. The agent text truncates before the merge state does.

- [ ] **Step 1: Write the failing unit tests**
  - **`workItemGraphAgents.test.ts`:**
    - `session()` gains `branch: null, merged_at: null, merge_commit: null`.
    - `readyRule` with sub-items: an open parent whose `subItems` is `{3,3}`, with no agent, gives `'subItems'`. With a merged, done agent it is still `'subItems'`: the sub-items rule wins.
    - `readyRule` merged: an open item with `{0,0}` sub-items and `merged_at` set:
      - verdict done (`session_group 'your_turn', verdict 'done'`) gives `'merged'`;
      - ended (`ended_at` set) gives `'merged'`;
      - `session_group 'working'` gives `null`.
    - `readyRule` with unfinished sub-items: `{2,3}`, merged and done, gives `null`.
    - `readyRule` not merged: `merged_at: null`, done, gives `null`.
    - A closed item: category `done`, merged and done, gives `null`.
    - A stand-in, merged, gives `null`, and `mergedReadyNodes` omits it.
    - `mergedReadyNodes` holds only the nodes whose rule is `'merged'`, never a `'subItems'` one.
    - `branchLine`:
      - `branch: null` gives `null`;
      - `{branch 'agent/7', merged_at: null}` gives `t('workitems.graph.branch.notMerged', {branch: 'agent/7'})`;
      - merged gives `t('workitems.graph.branch.merged', {branch, date: formatDate(merged_at)})`.
      - Use a `t` that echoes the key and its options as JSON, and a `formatDate` that returns `'D:' + iso`.
    - `readyLine('merged', t)` gives the `workitems.graph.ready.merged` key's text.
    - `mergeState`:
      - `branch: null` gives `null`;
      - not merged gives `t('workitems.graph.mergeState.notMerged')`;
      - merged gives `t('workitems.graph.mergeState.merged', {date: formatDate(merged_at)})`.
  - **`workItemGraphPaint.test.ts`:**
    - `nodePaint(colors, openLeaf, 'finished', true)` gives `readyRule 'merged'` and `haloColor === colors.halo`.
    - `nodePaint(colors, openLeaf, 'finished', false)` gives `readyRule null` and `haloColor 'transparent'`.
    - A stand-in with `merged: true` gives `null`.
    - `nodeNeedsRestyle({agentMark: 'finished', readyRule: null}, 'finished', true)` is `true`.
    - `({agentMark: 'finished', readyRule: 'merged'}, 'finished', true)` is `false`.
    - `({agentMark: 'finished', readyRule: 'subItems'}, 'finished', false)` is `false`.
    - `({agentMark: null, readyRule: null}, 'working', false)` is `true`.

- [ ] **Step 2: Run them and watch them fail**
  - Run: `loom job run --mem 3 -d "web unit" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run src/utils/workItemGraphAgents.test.ts src/utils/workItemGraphPaint.test.ts'`
  - Expected: FAIL (`readyRule`, `branchLine` and `nodeNeedsRestyle` are not exported).

- [ ] **Step 3: Implement the pure modules, then wire them**
  - Types and API: the `AgentSession` fields, the `listGlobalAgentSessions` param, the hooks and `GlobalGraphPage`.
  - `WorkItemGraphView.tsx`: `const mergedReady = useMemo(() => (graph ? mergedReadyNodes(graph, agents) : NO_MERGED), [graph, agents])`, where `NO_MERGED` is a module-level empty `Set`. Pass `mergedReady={mergedReady}` to the canvas.
  - `WorkItemGraphCanvas.tsx`:
    - Keep `mergedReady` in a ref, as `marksRef` keeps the marks.
    - `nodeColors(colors, node, mark, merged)` and the `paint` and `mergeGraph` helpers take the set too. Every call site passes `merged.has(id)`.
    - The restyle effect depends on `[agentMarks, mergedReady]` and restyles a node when `nodeNeedsRestyle(a, mark, mergedReady.has(id))`. Keep it declared before the data effect, with its comment updated.
    - The handle reports `readyRule`.
  - Tooltip (`NodeTooltip`):
    - Under the first row, when `readyRule(node, agent)` is set: `<div data-testid="work-item-graph-tooltip-ready" className="text-amber-300">{readyLine(rule, t)}</div>`.
    - Inside the agent block, after the state lines, the branch line (`work-item-graph-tooltip-branch`), when `branchLine` gives one.
  - Selection card (`CardState`):
    - The ready line (`work-item-graph-card-ready`, amber text).
    - The branch line inside the agent block (`work-item-graph-card-branch`, `MUTED`, `break-all` so a long branch wraps).
    - The early `return null` also requires no rule.
  - Zoom card, keeping its three lines and `ZOOM_CARD`'s height:
    - The outline, `data-ready` and `data-ready-rule` follow `readyRule(node, agent)`.
    - The sr-only text becomes `readyLine(rule, t)` (`work-item-graph-zoom-card-ready`).
    - The agent row ends with ` · ` and `mergeState(...)` in a `shrink-0` span (`work-item-graph-zoom-card-branch`), while the agent text keeps `truncate`.
  - Format dates with `localDateFormatter(i18n.language)`, memoised per language.
  - Strings: the six keys in `en.json` and translated into the eight other locales. Keep `{{branch}}` and `{{date}}` in each. Keep the branch first only where the language reads naturally that way: placeholders can move, but both must stay.
  - `test/e2e/lib/workItemGraph.ts`: `NodeState.readyRule: 'subItems' | 'merged' | null`.

- [ ] **Step 4: Run the web checks**
  - Run: the web checks command from Global Constraints, with `src/utils/workItemGraphAgents.test.ts src/utils/workItemGraphPaint.test.ts src/i18n/i18n.test.ts`.
  - Expected: PASS, with lint and typecheck green.
  - Then look at it: run the app per `docs/claude/worktree-dev-stack.md`, or wait for Task 6's stack. Hover and select a merged item, and zoom into cards, in both themes. Check that the amber line and the branch line fit the zoom card's width without breaking its height budget.

- [ ] **Step 5: Commit**
  - Stage the files listed under Files that you changed, by path.
  - Message: `[ADEVT-590] Widen "ready to close" to merged, finished sessions on the graph`.

---

### Task 6: E2E: a merged, finished session draws the halo and says Merged

**Files:**
- Modify: `test/e2e/fixtures/git/make-fixture.sh`, `test/e2e/stubs/github/server.mjs` (`serveGit` and its route)
- Modify: `test/e2e/stubs/loom/server.mjs` (the `PUT /__stub/branches` hook, and its line in the header comment)
- Modify: `test/e2e/lib/loom.ts` (`setStubBranch`, `MERGED_BRANCH`, `setUpMergedAgentItem`)
- Create: `test/e2e/tests/workitems/graph-merged.spec.ts`

**Interfaces:**
- Consumes:
  - the zoom card, tooltip and card test IDs, and `NodeState.readyRule` (Task 5);
  - `LOOM_MERGE_INTERVAL: "2s"` (Task 3);
  - `include_ended=true` (Task 4).
- Produces:
  - `/fixtures/weaver-e2e/merged.git`, served for any `weaver-e2e/merged-*` repository.
    - Its `main` is the base fixture's `main`, plus a `--no-ff` merge of branch `e2e/merged-work` (one empty commit, "merged work").
    - The merge's subject is `[E2E-1] Merge branch 'e2e/merged-work'`, with `GIT_COMMITTER_DATE=2099-01-01T00:00:00Z`.
    - The script's comment says why the date is in the future.
    - HEAD is on main. The branch is deleted before the bare clone, so only `main` and `feature` show.
  - `serveGit(res, owner, repo, rest)` serves `merged.git` when `repo.toLowerCase().startsWith('merged-')`, and `fixture.git` otherwise. The route regex captures the repository name.
  - Loom stub: `PUT /__stub/branches` with `{title_prefix, branch}` sets the branch of the next sessions whose title starts with the prefix; `branch: ''` clears it. Without one, a session's branch stays `agent/<id>`.
  - `setStubBranch(request: APIRequestContext, titlePrefix: string, branch: string): Promise<void>`.
  - `export const MERGED_BRANCH = 'e2e/merged-work'`.
  - `setUpMergedAgentItem(request, testUser, project): Promise<{ repo, item, displayId }>`. It works as `setUpAgentItem` does, except:
    - the repository is `api.createNamespaceRepository(..., { url: \`weaver-e2e/merged-${suffix}\`, name: \`merged-${suffix}\` })`, with `loom_workspace` set to the stub's workspace and assigned to the project;
    - it waits up to 30 s for the mirror's status to be `ok` (`GET /api/v1/namespaces/default/repositories`, `.mirror.status`), as `repo-mirror.spec.ts` polls;
    - it calls `setStubBranch(request, \`[${displayId}]\`, MERGED_BRANCH)` before returning.

- [ ] **Step 1: Write the spec** (`graph-merged.spec.ts`, `test.setTimeout(120_000)` per test)
  - **Test 1: "a merged, finished session's item draws the halo, and its tooltip and cards say Merged".**
    - Setup:
      - `setUpMergedAgentItem`;
      - a second item related to it with `relates_to`, so the graph has a line, as `agentItems` in `graph-agents.spec.ts` relates its items;
      - `startAgentAndWait`, then `driveAgent(..., 'finished')`.
    - Poll `GET /api/v1/default/projects/<key>/agent-sessions` (up to 60 s) until the item's row has `branch === MERGED_BRANCH` and a non-null `merged_at`.
    - Open the project's graph page (the URL `graph-agents.spec.ts` uses), then `waitReady`. Expect:
      - `nodeState(page, displayId)` matches `{ readyToClose: true, readyRule: 'merged', agentMark: 'finished' }`;
      - after `hoverNode`, `getByTestId('work-item-graph-tooltip-ready')` has the text `Ready to close: branch merged, agent finished`;
      - `getByTestId('work-item-graph-tooltip-branch')` contains `e2e/merged-work` and `Merged`.
    - `selectNode`. The selection card's `work-item-graph-card-branch` contains `Merged`, and `work-item-graph-card-ready` is visible.
    - `zoomIntoCards(page, displayId)`. `zoomCard(page, displayId)` has `data-ready="true"` and `data-ready-rule="merged"`, and its `work-item-graph-zoom-card-branch` contains `Merged`.
    - The All level:
      - arm `page.waitForRequest` for a path `/api/v1/agent-sessions` whose search contains `include_ended=true`, then `page.goto('/d/graph')`;
      - the request is seen;
      - `nodeState(page, displayId)` matches `{ readyRule: 'merged' }`.
  - **Test 2: "an unmerged session's branch reads Not merged yet, with no halo".**
    - Setup: `setUpAgentItem` (an unmirrored repository, branch `agent/<id>`), a related second item, `startAgentAndWait` and `driveAgent(..., 'finished')`.
    - Expect:
      - `nodeState` matches `{ readyToClose: false, readyRule: null }`;
      - the tooltip's `work-item-graph-tooltip-branch` contains `Not merged yet`;
      - `work-item-graph-tooltip-ready` has count 0. Arm a `waitForResponse` for the project's `agent-sessions` before the `goto`, per `test/e2e/CLAUDE.md`.

- [ ] **Step 2: Watch it fail against the old stub and fixture**
  - Build and bring up the stack per `docs/claude/e2e-one-spec-docker.md` (Tasks 1–5 are in the tree).
  - Run `--project=setup`, then `--project=chromium-setup --no-deps`, then `--project=chromium --no-deps --workers=2 tests/workitems/graph-merged.spec.ts`.
  - Expected: test 1 FAILS at `setUpMergedAgentItem` or the `merged_at` poll, because there is no `merged.git` and no branch hook.

- [ ] **Step 3: Implement the fixture, the stubs and the helpers**
  - The fixture and the stubs are bind-mounted. After the edit:
    - re-run the `git-fixture` service (`$C up git-fixture`);
    - `$C restart github-stub`;
    - bring the stack down with `-v` and up again before re-running. The loom stub reuses session IDs after a restart; see the guide's trap.
  - Then `$C build playwright` for the spec and helper edits.

- [ ] **Step 4: Run the spec, then the graph specs beside it**
  - Run: the spec, then `tests/workitems/graph-agents.spec.ts tests/workitems/graph-zoom-cards.spec.ts tests/workitems/graph-view.spec.ts tests/projects/repo-mirror.spec.ts`, with `--workers=2`.
  - Expected: all PASS. `repo-mirror.spec.ts` must still see `2 branches` on the base fixture.
  - Typecheck the E2E files you changed with `web/node_modules/.bin/tsc --noEmit -p test/e2e`, reading only your files, as the guide says. Delete the E2E `node_modules` before the next `$C build playwright`.
  - Bring the stack down: `$C down -v --rmi local --remove-orphans`.

- [ ] **Step 5: Commit**
  - Stage the two stubs, the fixture script, `lib/loom.ts` and the new spec.
  - Message: `[ADEVT-590] E2E: a merged, finished session's item is ready to close`.

---

### Task 7: Final gates

- [ ] **Step 1:** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`. Expected: PASS (Go with `-race`, MCP, web, `lint-docs`, `lint-ci`).
- [ ] **Step 2:** `loom job run --mem 3 -d "TestDB" -- nix develop -c make test-db`. Expected: PASS, including `TestDB_SetBranch_StoresOnce`, `TestDB_PendingMerges_AndSetMergedOnce` and `TestDB_LatestAcross`.
- [ ] **Step 3:** `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e`. Expected: PASS. A failure in an unrelated spec is checked against `main` before it is called flaky (`docs/claude/e2e-one-spec-docker.md`'s last trap).
- [ ] **Step 4:** Check `cd tools && go run ./claudemd -root .. -v` (through `nix develop -c`) for the workers `CLAUDE.md`'s headroom.
- [ ] **Step 5:** Decide whether anything learned belongs in `docs/claude/`. A candidate is the E2E fixture's future-dated merge and the stub branch hook, if a later piece will need a merged repository. If it does, add the guide to `docs/claude/INDEX.md` and commit it with `[ADEVT-590]`.
