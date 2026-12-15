# Hosted Repository Copy Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver's mirror of each repository becomes a repository Weaver hosts: it keeps GitHub's branches beside its own, and serves `git clone`, `fetch` and `push` over HTTP with a Weaver API key.

**Architecture:** The worker's sync fetches upstream into `refs/upstream/heads/*` and then moves Weaver's `refs/heads/*` only where they hold nothing upstream lacks, by compare-and-swap. The API gains `/git/{repoId}/{name}.git/…` routes that run `git upload-pack` and `git receive-pack` through a third `gitmirror` runner, behind its own Basic-auth check and the repository access rule.

**Tech Stack:** Go (chi, `os/exec`, the `git` CLI ≥ 2.38), Postgres (no migration), React + i18n, nginx, Docker Compose, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-15-hosted-repository-copy-design.md`. Read it first; this plan names files, signatures and tests, and the spec holds the reasons.

## Global Constraints

- Run git only through `api/internal/vcs/gitmirror`. Each runner keeps a fixed allowlist: the fetcher gains `update-ref`, `merge-base`, `rev-list` and nothing that writes to a remote; the serving runner allows exactly `upload-pack` and `receive-pack`; `readAllowed` is not touched.
- Weaver never writes to an upstream. `pushURL` and `protocol.allow` stay as they are.
- A credential never reaches git's argv, a config file on disk, a log line or a stored error.
- Every write the sync makes under `refs/heads/` is `git update-ref` with the old value given.
- No database migration. The code names `gitmirror`, `MIRROR_*`, `repository_mirrors` and `mirror` stay.
- Errors on the git routes are plain text, not JSON: git prints nothing else usefully.
- Wrap returned errors with context; log with `log.Ctx(ctx)`; `context.Context` first.
- Every user-facing string goes in `web/src/i18n/en.json` and every other locale file.
- Commit messages start `[ADEVT-1406]` and carry no `Co-Authored-By` trailer. Stage by path.
- Edit only under this worktree's path.
- **Running tests on this machine:** mise is not installed. Go and make run through `nix develop -c`, and anything that compiles goes through loom's queue in the foreground, for example
  `loom job run --mem 3 -d "gitmirror tests" -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -race -run TestName'`.
  Where a step says `go test <pkg> -run <name>`, wrap it that way. E2E jobs add `--lock weaver-e2e --mem 4`.

## Review Focus

1. **A client that disconnects mid-clone.** Git's whole process group must die and the serving slot must free, or two abandoned clones lock everyone out. (Task 4)
2. **A push past the cap sent chunked or gzipped,** with no `Content-Length` to refuse up front. The push must fail and no ref may move. (Task 7)
3. **A repository name that is awkward in a URL** (a space, uppercase, a name ending `.git`). The clone URL must be escaped and must clone. (Tasks 6 and 8)
4. **A branch name that can't coexist with an upstream one** (Weaver has `feat`, upstream creates `feat/x`). That branch is skipped with a warning and the sync still succeeds. (Task 2)
5. **An empty repository.** A clone of a copy with no branches works, and the first push creates the branch. (Task 7)

---

## File Structure

| File | Responsibility |
|---|---|
| `api/internal/vcs/gitmirror/gitmirror.go` (modify) | layout constants, `HasLayout`, `Ensure`'s conversion, `Fetch`'s new order |
| `api/internal/vcs/gitmirror/follow.go` (create) | the follow step and `HasOwnWork` |
| `api/internal/vcs/gitmirror/serve.go` (create) | `Server`: the serving runner |
| `api/internal/vcs/gitmirror/runner.go` (modify) | the fetcher's allowlist |
| `api/internal/workers/repo_mirror.go` (modify) | `prune` keeps copies with own work |
| `api/internal/config/mirror.go` (modify) | three serving settings |
| `api/internal/service/repo_access.go` (modify) | the shared write rule |
| `api/internal/service/git.go` (create) | `GitService`: authentication, access, readiness |
| `api/internal/middleware/faillimit.go` (create) | a limiter that counts only failures |
| `api/internal/handler/git.go` (create) | the three git routes |
| `api/cmd/server/main.go` (modify) | wiring and the `/git` routes |
| `api/internal/service/source_repo.go`, `api/internal/handler/source_repo.go`, `api/internal/model/source_repo.go` (modify) | `clone_url` |
| `web/src/components/repositories/CloneUrl.tsx` (create) and its users | the clone URL display |
| `docker/nginx.conf`, `docker-compose.yml`, `docker-compose.e2e.yml`, `web/vite.config.ts`, `docker/Dockerfile.api` (modify) | deployment |
| `test/e2e/tests/projects/repo-git-hosting.spec.ts` (create) | the end-to-end proof |

---

### Task 1: The copy's layout and converting an existing mirror

**Files:**
- Modify: `api/internal/vcs/gitmirror/gitmirror.go`, `api/internal/vcs/gitmirror/runner.go`
- Test: `api/internal/vcs/gitmirror/gitmirror_test.go`, `api/internal/vcs/gitmirror/runner_test.go`

**Interfaces:**
- Produces:
  ```go
  const LayoutFile = "weaver-layout" // holds layoutVersion
  const layoutVersion = "2"
  const upstreamHeadsPrefix = "refs/upstream/heads/"
  const oldHeadsRefspec = "+refs/heads/*:refs/heads/*"
  var fetchRefspecs = []string{"+refs/heads/*:refs/upstream/heads/*", "+refs/tags/*:refs/tags/*"}
  func HasLayout(dir string) bool // LayoutFile exists in dir and holds layoutVersion
  ```
- `allowedSubcommands` gains `"update-ref"`, `"merge-base"`, `"rev-list"`.

- [ ] **Step 1: Write the failing tests** in `gitmirror_test.go`:

| Test | Setup | Asserts |
|---|---|---|
| `TestEnsure_NewMirrorHasNewLayout` | `Ensure` on a fresh dir | `config --get-all remote.origin.fetch` equals `fetchRefspecs`; `HasLayout(dir)` is true; `remote.origin.pushurl` is still `pushURL` |
| `TestEnsure_ConvertsOldLayout` | build an old mirror by hand with `gitT` (`init --bare`, the old two refspecs, `fetch origin` from `newUpstream`), no layout file; call `Ensure` | `refs/upstream/heads/main` and `/feature` equal `refs/heads/main` and `/feature`; refspecs are `fetchRefspecs`; `HasLayout` true; `refs/heads/*` unchanged |
| `TestEnsure_FinishesConversionCutShort` | three subtests: old mirror with (a) nothing done, (b) refs copied but old refspec, (c) new refspecs and `refs/upstream/heads/main` moved to another commit, no layout file | after `Ensure`: `HasLayout` true and refspecs new in all three; in (c) `refs/upstream/heads/main` still holds the moved commit (step 1 was skipped) |
| `TestEnsure_ConvertedMirrorIsLeftAlone` | `Ensure` twice on a new mirror, moving `refs/upstream/heads/main` between | the ref is not rewritten |

  In `runner_test.go`, extend the allowlist test so `update-ref`, `merge-base` and `rev-list` run and `push`, `send-pack`, `receive-pack` and `upload-pack` are still refused with `ErrSubcommandNotAllowed`. Update `TestEnsure_CreatesReadOnlyBareMirror`'s refspec assertion to `fetchRefspecs`.

- [ ] **Step 2: Run them and see them fail.** `go test ./internal/vcs/gitmirror/ -race -run 'TestEnsure|TestRunner'`. Expected: FAIL (undefined `HasLayout`, old refspec).

- [ ] **Step 3: Implement.**
  - `initBare`: write `fetchRefspecs` (first with `config`, the rest with `config --add`), then write `LayoutFile` (mode 0644) as its last step, before `Ensure` renames the temp directory into place.
  - `Ensure` on an existing directory: keep the URL update, stop returning early, then call `m.convert(ctx, dir)` when `!HasLayout(dir)`.
  - `func (m *Mirror) convert(ctx context.Context, dir string) error`, in this order: read `config --get-all remote.origin.fetch`; if it contains `oldHeadsRefspec`, read `for-each-ref --format=%(refname:lstrip=2) %(objectname) refs/heads` and `update-ref refs/upstream/heads/<name> <oid>` for each; `config --replace-all remote.origin.fetch <fetchRefspecs[0]>` then `config --add` the rest; write `LayoutFile`.
  - Update the package comment and `allowedSubcommands`' comment: the mirror is no longer read-only to Weaver's own pushes, and still can't write to a remote.

- [ ] **Step 4: Run the package's tests.** `go test ./internal/vcs/gitmirror/ -race`. A fetch now fills `refs/upstream/heads/*` and nothing creates `refs/heads/*` until Task 2, so the existing tests that read branches after a `Fetch` (`TestFetch_FollowsUpstream`, `TestFetch_NoSymrefFallsBack`, the reader tests' set-up if it goes through `Fetch`) fail. Give each exactly `t.Skip("needs the follow step: ADEVT-1406 plan, Task 2")`, list them in the commit message body, and change nothing else in them. Expected: PASS with those skipped.

- [ ] **Step 5: Commit.** `git add api/internal/vcs/gitmirror && git commit -m "[ADEVT-1406] gitmirror: fork layout, layout marker and in-place conversion" -- api/internal/vcs/gitmirror`

---

### Task 2: The sync's follow step

**Files:**
- Create: `api/internal/vcs/gitmirror/follow.go`, `api/internal/vcs/gitmirror/follow_test.go`
- Modify: `api/internal/vcs/gitmirror/gitmirror.go` (`Fetch`, `Mirror` struct)
- Test: also `api/internal/vcs/gitmirror/gitmirror_test.go`

**Interfaces:**
- Consumes: Task 1's constants and allowlist.
- Produces:
  ```go
  type followOp int
  const ( followNone followOp = iota; followCreate; followMove; followDelete )
  // decideFollow applies the spec's table. o, u, l are commit IDs, "" when the ref is missing.
  // ancestor is called only when l != "" and l != u and l != o and u != "".
  func decideFollow(o, u, l string, isDefault bool, ancestor func() (bool, error)) (followOp, error)
  func (m *Mirror) refs(ctx context.Context, dir, prefix string) (map[string]string, error) // short name → commit ID
  const followedPrefix = "refs/weaver/followed/" // per branch, the upstream tip it was last judged against (O)
  func (m *Mirror) follow(ctx context.Context, dir string, defaultBranch string) error
  // HasOwnWork: some branch in refs/heads reaches a commit no refs/upstream/heads ref does.
  func (m *Mirror) HasOwnWork(ctx context.Context, dir string) (bool, error)
  ```
- `Mirror` gains a test hook `afterFollowRead func()` (nil in production), called after `follow` has read U and L and before its first write.

- [ ] **Step 1: Write the failing tests.**

  `TestDecideFollow` (table, in `follow_test.go`), one row per line of the spec's table plus two:

  | o | u | l | isDefault | ancestor | want |
  |---|---|---|---|---|---|
  | "" | A | "" | false | – | create |
  | A | B | "" | false | – | none |
  | A | B | "" | true | – | create |
  | A | B | B | false | – | none |
  | A | B | A | false | – | move |
  | A | B | C | false | true | move |
  | A | B | C | false | false | none |
  | "" | B | C | false | true | move |
  | A | "" | A | false | – | delete |
  | A | "" | C | false | – | none |
  | A | "" | "" | false | – | none |
  | A | A | "" | false | – | none |

  A row marked `–` passes an `ancestor` that fails the test if called.

  Integration tests with real git (`newUpstream`, `testMirror`, `Ensure` + `Fetch`; "Weaver pushes" means `gitT(t, clone, "push", fileURL(mirrorDir), …)` from a clone of the mirror):

  | Test | Scenario | Asserts after the second `Fetch` |
  |---|---|---|
  | `TestFetch_FollowsUpstream` (existing, update) | fresh mirror | `refs/heads/main`, `/feature` and `refs/upstream/heads/*` equal upstream's; `HEAD` → `refs/heads/main` |
  | `TestFetch_UntouchedBranchFollowsForcePush` | upstream rewrites `feature` | `refs/heads/feature` equals upstream's new tip |
  | `TestFetch_BehindBranchFastForwards` | Weaver's `feature` reset to an ancestor by push `--force`, upstream advances | equals upstream's tip |
  | `TestFetch_AheadBranchIsKept` | Weaver pushes a commit onto `main`; upstream unchanged, then advances | `refs/heads/main` still Weaver's commit both times; `refs/upstream/heads/main` is upstream's |
  | `TestFetch_UpstreamDeleteRemovesUntouchedBranch` | upstream deletes `feature` | `refs/heads/feature` gone |
  | `TestFetch_UpstreamDeleteKeepsBranchWithOwnWork` | Weaver pushes onto `feature`, upstream deletes it | `refs/heads/feature` is Weaver's commit |
  | `TestFetch_BranchDeletedInWeaverStaysDeleted` | Weaver deletes `feature` by push; upstream advances it | no `refs/heads/feature` |
  | `TestFetch_SessionBranchSurvivesPrune` | Weaver pushes new branch `aidanb/x`; upstream deletes `feature` | `refs/heads/aidanb/x` unchanged |
  | `TestFetch_DefaultBranchRecreated` | Weaver deletes `feature`; upstream makes `feature` its default (`symbolic-ref HEAD` in a bare upstream) | `refs/heads/feature` exists at upstream's tip; `HEAD` → `refs/heads/feature` |
  | `TestFetch_PushDuringFollowWins` | upstream advances `feature`; `afterFollowRead` pushes a commit onto Weaver's `feature` | `Fetch` returns nil; `refs/heads/feature` is the pushed commit |
  | `TestFetch_ConflictingBranchNameIsSkipped` | Weaver pushes branch `feat`; upstream creates `feat/x` and advances `main` | `Fetch` returns nil; `refs/heads/feat` kept, no `refs/heads/feat/x`, `refs/heads/main` advanced |
  | `TestFetch_SHA256Repository` | upstream made with `init --object-format=sha256`; skip if this git can't | new upstream branch is created in Weaver's branches |
  | `TestHasOwnWork` | fresh mirror → false; after Weaver pushes a commit on a new branch → true; after upstream gains that commit and a `Fetch` → false | as stated |

- [ ] **Step 2: Run them and see them fail.** `go test ./internal/vcs/gitmirror/ -race -run 'TestDecideFollow|TestFetch_|TestHasOwnWork'`. Expected: FAIL.

- [ ] **Step 3: Implement `follow.go`.**
  - `refs`: `for-each-ref --format=%(refname) %(objectname) <prefix>`, names with the prefix cut.
  - `follow`: read O (`followedPrefix`), U (`upstreamHeadsPrefix`) and L (`refs/heads/`), call `afterFollowRead` if set, then for each name in `O ∪ U` call `decideFollow` with `ancestor` = `merge-base --is-ancestor <l> <u>` (exit 1 is false, not an error) and `isDefault = name == defaultBranch`.
  - Writes: create `update-ref refs/heads/<n> <u> <zero>`, where `<zero>` is `strings.Repeat("0", len(u))`; move `update-ref refs/heads/<n> <u> <l>`; delete `update-ref -d refs/heads/<n> <l>`.
  - After a branch is judged and its write, if any, succeeded or lost a race, set `refs/weaver/followed/<n>` to `u` (`update-ref`), or delete it when `u` is `""`; skip the write when it already holds `u`. A branch whose write failed for another reason keeps its old value. `follow` returns `ctx.Err()` as soon as the context is done. `convert` (Task 1's) also copies every `refs/heads/X` to `refs/weaver/followed/X`.
  - On a failed write, re-read the ref (`rev-parse --verify --quiet refs/heads/<n>`): if it no longer holds `l`, log at debug (a push won) and continue; otherwise log a warning naming the branch and continue. `follow` returns an error only when reading refs fails or the context is done.
  - `HasOwnWork`: `rev-list -n 1 --branches --not --glob=refs/upstream/heads/*`; any output is true.

- [ ] **Step 4: Reorder `Fetch`:** `openToReaders` → `fetchRefs` (with the `.git` retry as today) → `ls-remote --symref` for the default branch → `m.follow(ctx, dir, branch)` (branch may be `""`) → `fallbackHead` when the branch is `""` → `symbolic-ref HEAD`, only when `refs/heads/<branch>` exists (else `HEAD` stays). Update `Fetch`'s comment. Two more tests: `TestFetch_FailedSyncLosesNothing` (upstream creates `new`, deletes `feature` and force-pushes `main`; a `Fetch` whose `ls-remote` fails, then a clean `Fetch`: `refs/heads/new` exists, `refs/heads/feature` is gone, `refs/heads/main` is upstream's) and `TestFetch_ConflictingBranchIsRetried` (after `TestFetch_ConflictingBranchNameIsSkipped`'s scenario, Weaver deletes `feat`; the next `Fetch` creates `refs/heads/feat/x`).

- [ ] **Step 5: Remove every `t.Skip` Task 1 added, then run the package.** `go test ./internal/vcs/gitmirror/ -race -cover`. Expected: PASS with no skip naming this plan (`grep -rn "ADEVT-1406 plan" api/` prints nothing), coverage ≥ 80%.

- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-1406] gitmirror: follow upstream only where Weaver's branches hold nothing it lacks" -- api/internal/vcs/gitmirror`

---

### Task 3: Cleanup never deletes unsent work

**Files:**
- Modify: `api/internal/workers/repo_mirror.go`
- Test: `api/internal/workers/repo_mirror_test.go`

**Interfaces:**
- Consumes: `(*gitmirror.Mirror).HasOwnWork(ctx, dir) (bool, error)`.
- Produces: `mirrorGit` gains `HasOwnWork(ctx context.Context, dir string) (bool, error)`.

- [ ] **Step 1: Write the failing tests** (the file's existing fake `mirrorGit` gains a `hasOwnWork map[string]bool` and an error to return):

| Test | Setup | Asserts |
|---|---|---|
| `TestMirrorTask_Prune_KeepsMirrorWithOwnWork` | a prunable ID whose directory exists and whose fake answers true | directory still exists; `store.Delete` not called |
| `TestMirrorTask_Prune_RemovesMirrorWithoutOwnWork` | same, fake answers false | directory removed; `Delete` called |
| `TestMirrorTask_Prune_KeepsMirrorWhenTheCheckFails` | fake returns an error | directory kept; `Delete` not called; `prune` returns an error that wraps it |
| `TestMirrorTask_Prune_KeepsOrphanWithOwnWork` | a `<uuid>.git` directory with no row, fake answers true | directory kept |
| `TestMirrorTask_Prune_MissingDirectoryStillDeletesRow` | a prunable ID with no directory | `HasOwnWork` not called; `Delete` called |

- [ ] **Step 2: Run and see them fail.** `go test ./internal/workers/ -race -run TestMirrorTask_Prune`.

- [ ] **Step 3: Implement** `func (t *MirrorTask) holdsOwnWork(ctx context.Context, dir string) (bool, error)` (false, nil when `dir` doesn't exist, and when `!gitmirror.HasLayout(dir)`: an old-layout mirror has no `refs/upstream/*`, so every branch would look like own work, and it never took a push; add `TestMirrorTask_Prune_RemovesOldLayoutMirror`) and call it before each `os.RemoveAll` of a mirror in both of `prune`'s loops (not the `.tmp-` one). A kept mirror is logged at info with its ID. Update `prune`'s and `MirrorTask`'s comments.

- [ ] **Step 4: Run.** `go test ./internal/workers/ -race`. Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-1406] Mirror cleanup keeps a copy that holds commits upstream lacks" -- api/internal/workers`

---

### Task 4: The serving runner and its settings

**Files:**
- Create: `api/internal/vcs/gitmirror/serve.go`, `api/internal/vcs/gitmirror/serve_test.go`
- Modify: `api/internal/config/mirror.go`, `api/internal/config/mirror_test.go`, `.env.template`

**Interfaces:**
- Produces:
  ```go
  // gitmirror
  var ErrServeBusy = errors.New("mirror serve busy")
  const ServiceUploadPack, ServiceReceivePack = "upload-pack", "receive-pack"
  type ServerOptions struct {
      Root          string // directory holding <repo id>.git
      GitPath       string // default "git"
      MaxConcurrent int    // git processes at once, default 2
      PushMaxBytes  int64  // receive.maxInputSize, default 1 << 30
  }
  type ServeRequest struct {
      RepoID        uuid.UUID
      Service       string    // ServiceUploadPack or ServiceReceivePack
      AdvertiseRefs bool      // the info/refs form
      Protocol      string    // the Git-Protocol header; dropped unless it matches ^[a-z0-9=:]{1,64}$
      In            io.Reader // nil for AdvertiseRefs
      Out           io.Writer
  }
  func NewServer(o ServerOptions) *Server
  func (s *Server) Serve(ctx context.Context, req ServeRequest) error
  func (s *Server) Exists(repoID uuid.UUID) bool
  func (s *Server) HasLayout(repoID uuid.UUID) bool
  func (s *Server) Writable(repoID uuid.UUID) bool // the directory exists and this process may write it:
      // unix.Access(dir, W_OK) in a _unix.go file, as procgroup_unix.go / procgroup_other.go split; true elsewhere
  func (s *Server) RootWritable() bool
  // config.Mirror
  ServeTimeout     time.Duration // MIRROR_SERVE_TIMEOUT, default 30m
  ServeConcurrency int           // MIRROR_SERVE_CONCURRENCY, default 2
  PushMaxBytes     int64         // MIRROR_PUSH_MAX_BYTES, default 1 << 30
  ```

- [ ] **Step 1: Write the failing tests** in `serve_test.go` (`fakeGit` prints or sleeps as needed):

| Test | Asserts |
|---|---|
| `TestServer_RejectsUnlistedSubcommands` | `Service` of `"fetch"`, `"push"`, `"gc"`, `""` each return an error wrapping `ErrSubcommandNotAllowed`, and the fake git's marker file was never written |
| `TestServer_Argv` | upload: `upload-pack --stateless-rpc <dir>`; advertise: `upload-pack --stateless-rpc --advertise-refs <dir>`; same for `receive-pack`; `<dir>` is `<Root>/<id>.git` |
| `TestServer_EnvCarriesPushRules` | the fake prints its environment: `GIT_CONFIG_NOSYSTEM=1`, `GIT_CONFIG_GLOBAL=/dev/null`, no variable from the test's own environment but `PATH`, and the `GIT_CONFIG_KEY_n`/`VALUE_n` pairs hold, in order, `receive.hideRefs=refs/` before `receive.hideRefs=!refs/heads/`, plus `core.hooksPath=/dev/null`, `receive.denyDeleteCurrent=refuse`, `receive.autogc=false`, `receive.maxInputSize=<PushMaxBytes>`, `pack.threads=1`, `pack.windowMemory=32m`, `uploadpack.allowFilter=true`, `uploadpack.hideRefs=refs/weaver`; no `receive.fsckObjects` |
| `TestServer_ProtocolHeader` | `"version=2"` sets `GIT_PROTOCOL=version=2`; `"version=2;rm -rf"`, a 65-character value and `""` set none |
| `TestServer_BusyBeyondConcurrency` | with `MaxConcurrent: 1` and one `Serve` blocked in a sleeping fake, a second returns `ErrServeBusy` at once |
| `TestServer_KillsGitOnCancel` | the fake starts a child `sleep 60` and writes both PIDs; cancelling the context returns within `waitDelay`+1 s, both PIDs are gone, and a following `Serve` gets the slot |
| `TestServer_StreamsStdinAndStdout` | a fake running `cat` copies `In` to `Out` |
| `TestServer_StderrStaysOutOfOut` | a fake that writes to stderr and exits 1: `Out` is empty, and the error text holds at most 8 KiB of stderr |
| `TestServer_Writable` | true for a 0755 directory; false after `chmod 0555` (skip when running as root) and for a missing directory |

  In `mirror_test.go`: `TestLoadMirror_ServeDefaults` (30m, 2, 1<<30) and `TestLoadMirror_ServeOverrides` (`MIRROR_SERVE_TIMEOUT=5m`, `MIRROR_SERVE_CONCURRENCY=3`, `MIRROR_PUSH_MAX_BYTES=1048576`; an invalid or non-positive value keeps the default).

- [ ] **Step 2: Run and see them fail.** `go test ./internal/vcs/gitmirror/ ./internal/config/ -race -run 'TestServer|TestLoadMirror'`.

- [ ] **Step 3: Implement.** `Serve` takes a slot without waiting, starts git under `oomWrapper` with `killGroupOnCancel` and `WaitDelay = waitDelay` as `runner.run` does, with `cmd.Stdin = req.In`, `cmd.Stdout = req.Out` and stderr in a buffer capped at 8 KiB. Its environment is `PATH`, `HOME=os.TempDir()`, `LC_ALL=C`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0`, the optional `GIT_PROTOCOL`, and the configuration pairs the test lists. Add the three `.env.template` entries beside the other `MIRROR_*` lines, commented out with their defaults.

- [ ] **Step 4: Run.** `go test ./internal/vcs/gitmirror/ ./internal/config/ -race -cover`. Expected: PASS.

- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-1406] gitmirror: a serving runner for upload-pack and receive-pack" -- api/internal/vcs/gitmirror api/internal/config .env.template`

---

### Task 5: The shared write rule

**Files:**
- Modify: `api/internal/service/repo_access.go`, `api/internal/service/memory.go`
- Test: `api/internal/service/repo_access_test.go` (create if absent)

**Interfaces:**
- Produces:
  ```go
  // RepoWriteProjectAccess is RepoCodeProjectAccess plus the write check.
  type RepoWriteProjectAccess interface {
      UserHasProjectAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
      UserHasProjectWriteAccess(ctx context.Context, userID, repoID uuid.UUID) (bool, error)
  }
  // resolveRepoWriteAccess: the repository when the caller may read it, and whether they may
  // also write (a system admin, a namespace member, or a project owner, admin or member).
  func resolveRepoWriteAccess(ctx context.Context, repos RepoCodeRepos, members RepoCodeNamespaceMembers,
      access RepoWriteProjectAccess, info *model.AuthInfo, repoID uuid.UUID) (*model.SourceRepo, bool, error)
  ```

- [ ] **Step 1: Write `TestResolveRepoWriteAccess`** (table, in-package mocks): system admin → repo, true; namespace member → true; project member with write → true; project viewer (read access, no write access) → repo, false, nil; stranger → `model.ErrNotFound`; system key → `model.ErrNotFound`; the write query failing → a wrapped error.
- [ ] **Step 2: Run and see it fail.** `go test ./internal/service/ -race -run TestResolveRepoWriteAccess`.
- [ ] **Step 3: Implement it** from `MemoryService.writeAllowed`'s body, and make `writeAllowed` call it. `MemoryProjectAccess` stays as it is (it satisfies the new interface).
- [ ] **Step 4: Run.** `go test ./internal/service/ -race -run 'TestResolveRepoWriteAccess|Memory'`. Expected: PASS, memory's tests unchanged.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-1406] Share the repository write rule between memories and pushes" -- api/internal/service`

---

### Task 6: GitService

**Files:**
- Create: `api/internal/service/git.go`, `api/internal/service/git_test.go`

**Interfaces:**
- Consumes: Task 4's `ServeRequest`, `Server` methods; Task 5's `resolveRepoWriteAccess`; `RepoCodeMirrors.Statuses`.
- Produces:
  ```go
  type GitKeys interface { ValidateAPIKey(ctx context.Context, key string) (*model.AuthInfo, error) }
  type GitMirror interface {
      Exists(repoID uuid.UUID) bool
      HasLayout(repoID uuid.UUID) bool
      Writable(repoID uuid.UUID) bool
      Serve(ctx context.Context, req gitmirror.ServeRequest) error
  }
  type GitDeps struct {
      Keys             GitKeys
      Repos            RepoCodeRepos
      NamespaceMembers RepoCodeNamespaceMembers
      ProjectAccess    RepoWriteProjectAccess
      Mirrors          RepoCodeMirrors
      Mirror           GitMirror // a nil interface when MIRROR_DIR is unset
  }
  // GitError is an answer for a git client: plain text, never JSON.
  type GitError struct {
      Status    int
      Message   string
      Challenge bool // send WWW-Authenticate: Basic realm="Weaver"
      BadKey    bool // a credential was presented and failed (the rate limiter counts it)
  }
  func (e *GitError) Error() string
  func NewGitService(d GitDeps) *GitService
  func (s *GitService) Authenticate(ctx context.Context, authorization string) (*model.AuthInfo, error)
  func (s *GitService) Open(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string, push bool) error
  func (s *GitService) Serve(ctx context.Context, req gitmirror.ServeRequest) error
  ```

- [ ] **Step 1: Write the failing tests** in `git_test.go`.

  `TestGitService_Authenticate`:

  | `authorization` | want |
  |---|---|
  | `""` | `GitError{Status: 401, Challenge: true, BadKey: false}` |
  | `Basic ` + base64(`x:wvk_good`) | the key's `AuthInfo` |
  | `Basic ` + base64(`:wvk_good`) (empty username) | the key's `AuthInfo` |
  | `Bearer wvk_good` | the key's `AuthInfo` |
  | `Basic ` + base64(`x:wvk_bad`) | 401, Challenge, `BadKey: true` |
  | `Basic !!!` and `Basic ` + base64(`nocolon`) | 401, Challenge, `BadKey: true` |
  | `Bearer wvks_system` and `Basic ` + base64(`x:wvks_system`) | 401, Challenge, `BadKey: true`; `ValidateAPIKey` not called |
  | `Bearer eyJ…` (a JWT) | 401, Challenge, `BadKey: true` |

  `TestGitService_Open` (repository named `My Repo`, mirror status `ok` with `LastSyncedAt` set, unless the row says otherwise):

  | Case | `push` | want |
  |---|---|---|
  | member, name `My Repo` | false | nil |
  | stranger | false | `Status: 404`, message `repository not found` |
  | member, name `other` | false | 404, same message |
  | viewer | true | 403, `you can read this repository but not push to it` |
  | member with a read-only key (`Permissions: [read]`) | true | 403, `this API key is read-only` |
  | member with a read-only key | false | nil |
  | `Mirror` nil | false | 503, `repository hosting is not available` |
  | mirror status `none` or absent | false | 409, `this repository is not used by any project, so Weaver holds no copy of it` |
  | `LastSyncedAt` nil, or `Exists` false | false | 409, `Weaver's copy is not ready yet` |
  | `HasLayout` false | true | 409, `Weaver's copy is not ready for pushes yet; it converts at its next sync` |
  | `HasLayout` false | false | nil |
  | `Writable` false | true | 503, `the API's mirror mount is read-only` |
  | a stranger while `Mirror` is nil | false | 404 (access is checked first) |

  `TestGitService_Serve_MapsBusy`: the mirror returning `gitmirror.ErrServeBusy` becomes `GitError{Status: 503, Message: "Weaver's copy is busy, try again"}`.

- [ ] **Step 2: Run and see them fail.** `go test ./internal/service/ -race -run TestGitService`.
- [ ] **Step 3: Implement** in the order the `Open` table implies: access (`resolveRepoWriteAccess`), name (compared to `repo.Name` exactly), for a push the key (`info.HasPermission(http.MethodPost)`) then the role, then `Mirror` nil, mirror status, `Exists`, and for a push `HasLayout` then `Writable`. Any other error from a dependency is returned wrapped, not as a `GitError`.
- [ ] **Step 4: Run.** `go test ./internal/service/ -race -run TestGitService`. Expected: PASS.
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-1406] GitService: who may clone and push, and when a copy is ready" -- api/internal/service`

---

### Task 7: The git routes

**Files:**
- Create: `api/internal/middleware/faillimit.go`, `api/internal/middleware/faillimit_test.go`, `api/internal/handler/git.go`, `api/internal/handler/git_test.go`
- Modify: `api/cmd/server/main.go`, `api/internal/middleware/activity_test.go`

**Interfaces:**
- Consumes: `GitService` (Task 6), `gitmirror.Server` (Task 4), `config.Mirror`'s serving fields.
- Produces:
  ```go
  // middleware: counts only what the caller reports as a failure, per clientIP.
  type FailureLimiter struct{ … }
  func NewFailureLimiter(rps rate.Limit, burst int, trustedProxies []netip.Prefix) *FailureLimiter
  func (l *FailureLimiter) Blocked(r *http.Request) bool // the address has no token left
  func (l *FailureLimiter) Fail(r *http.Request)         // spend one token
  // handler
  type gitService interface { // *service.GitService
      Authenticate(ctx context.Context, authorization string) (*model.AuthInfo, error)
      Open(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, name string, push bool) error
      Serve(ctx context.Context, req gitmirror.ServeRequest) error
  }
  type GitHandlerOptions struct { Timeout time.Duration; UploadMaxBytes, PushMaxBytes int64 }
  func NewGitHandler(svc gitService, limiter *middleware.FailureLimiter, o GitHandlerOptions) *GitHandler
  func (h *GitHandler) Routes(r chi.Router) // mounts the three routes under /git/{repoId}/{name}
  ```

- [ ] **Step 1: Write the failing limiter tests.** `TestFailureLimiter_BlocksAfterBurst` (burst 2: two `Fail`s, then `Blocked` is true; another address is not blocked), `TestFailureLimiter_NeverBlocksWithoutFail` (1,000 `Blocked` calls stay false), `TestFailureLimiter_KeysByClientIP` (a spoofed `X-Forwarded-For` doesn't change the key; `X-Real-IP` counts only from a trusted peer).

- [ ] **Step 2: Write the failing handler tests** in `git_test.go`. A helper `newGitTestServer(t)` builds: a bare upstream and a mirror made by `gitmirror.Mirror` (`Ensure` + `Fetch`) under a temp root, a real `gitmirror.Server`, a real `service.GitService` over in-package mocks, a chi router with the app's `middleware.BodyLimit` and `h.Routes`, and an `httptest.Server`. A helper `gitClient(t, dir, args...)` runs the real `git` with `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_CONFIG_NOSYSTEM=1`, `GIT_TERMINAL_PROMPT=0`. URLs carry the key as `http://x:<key>@host/git/<id>/<name>.git`.

  | Test | Asserts |
  |---|---|
  | `TestGit_CloneFetchPush` | clone succeeds and has upstream's `main`; a pushed new branch is at the pushed commit in the mirror (`refs/heads/work`); a second commit fast-forwards it; `push --force` rewinds it; `push --delete` removes it |
  | `TestGit_ProtocolV2` | `git -c protocol.version=2 ls-remote` succeeds, and the `info/refs` response the server sent has no `# service=` line; with `protocol.version=0` it starts `001e# service=git-upload-pack\n0000` |
  | `TestGit_GzipBody` | a raw `POST …/git-upload-pack` with `Content-Encoding: gzip` (a gzipped `0000`) answers 200; with `UploadMaxBytes: 1 << 10`, a 200-byte gzip body that inflates to 1 MiB reaches git as at most 1 KiB (a fake git counts its stdin) |
  | `TestGit_FetchUpstreamRefs` | `git fetch <url> refs/upstream/heads/main` succeeds; `git ls-remote <url>` lists no `refs/weaver/` ref |
  | `TestGit_PushRefusals` | each fails and leaves the mirror's refs unchanged: a push to `refs/upstream/heads/main`, to `refs/tags/v9`, to `refs/notes/x`; `push --delete main` (stderr holds `deletion of the current branch prohibited`) |
  | `TestGit_EmptyRepository` | a mirror of an upstream with no commits: clone succeeds (empty); a first push of `main` creates `refs/heads/main` |
  | `TestGit_AwkwardName` | a repository named `My Repo.git`: the URL `/git/<id>/My%20Repo.git.git` clones |
  | `TestGit_NoCredentials` | raw `GET info/refs?service=git-upload-pack`: 401, `WWW-Authenticate: Basic realm="Weaver"`, `Content-Type: text/plain; charset=utf-8` |
  | `TestGit_AccessAnswers` | bad key 401; stranger 404; viewer push 403 on both `info/refs?service=git-receive-pack` and the `POST`; read-only key clone 200 and push 403 |
  | `TestGit_RouteShape` | 404 for a `{name}` without `.git`, for an unparseable `{repoId}` and for `service=git-foo`; 403 for `info/refs` with no `service`; 405 for `GET …/git-upload-pack` |
  | `TestGit_PushOverCap` | `PushMaxBytes: 64 << 10`: a push of a 1 MiB blob fails with `Content-Length` set, and again with `-c http.postBuffer=1024` (chunked); `refs/heads/big` doesn't exist after either. A raw `POST` with `Content-Length` over the cap answers 413 |
  | `TestGit_Busy` | the service returning 503 busy: the response has `Retry-After: 5` |
  | `TestGit_RateLimit` | burst 3: four requests with bad keys → the fourth is 429; ten requests with no credentials are all 401; a good key from the blocked address is 429 too |
  | `TestGit_ClientGone` | cancel a clone of a mirror served through a slow fake git: the handler returns and the server's slot frees (a following request isn't 503) |
  | `TestGit_ResponseHeaders` | upload `POST`: `Content-Type: application/x-git-upload-pack-result`, `Cache-Control: no-cache`; advertisement: `application/x-git-upload-pack-advertisement` |

  In `activity_test.go`, extend `TestLogging_NeverStoresSecrets` with a request to `/git/{repoId}/{name}/info/refs` carrying `Authorization: Basic <base64 of x:SECRETKEY>`: the entry holds neither `SECRETKEY` nor the base64 text.

- [ ] **Step 3: Run and see them fail.** `go test ./internal/handler/ ./internal/middleware/ -race -run 'TestGit_|TestFailureLimiter|TestLogging_NeverStoresSecrets'`.

- [ ] **Step 4: Implement `faillimit.go`** over the per-address buckets `ratelimit.go` already keeps (share its map, cleanup and `clientIP`; `Blocked` reads `Tokens() < 1`, `Fail` calls `Allow()`).

- [ ] **Step 5: Implement `git.go`.** Every route does, in order:
  1. parse `{repoId}` (404 on failure) and cut `.git` from `{name}` (404 when absent). chi hands back the escaped segment when `r.URL.RawPath` is set, so unescape `{name}` with `url.PathUnescape` in that case (404 when it fails);
  2. when `Authorization` is non-empty and `limiter.Blocked(r)`: 429, `too many failed attempts, try again later`;
  3. `Authenticate`; on a `GitError` with `BadKey`, `limiter.Fail(r)`;
  4. `Open` with `push` true for `git-receive-pack`;
  5. lift the deadlines: `http.NewResponseController(w)`, `SetReadDeadline` and `SetWriteDeadline` to now + `Timeout` (ignore `http.ErrNotSupported`), and a context with the same timeout;
  6. `Serve`, writing through a writer that flushes after each write.

  `InfoRefs`: `service` must be `git-upload-pack` or `git-receive-pack` (missing → 403 `the dumb HTTP protocol is not supported`; anything else → 404). It writes the pkt-line `# service=git-<service>\n` and `0000` first, except for `git-upload-pack` when the `Git-Protocol` header contains `version=2`. `Protocol` is passed to `Serve` for `upload-pack` only.

  `UploadPack` and `ReceivePack`: `Content-Length` over the route's cap → 413 before git starts. A body with `Content-Encoding: gzip` is read through `gzip.NewReader`, and the decompressed stream through a reader that fails past the cap.

  `writeGitError(w, err)`: a `*service.GitError` becomes its status and message as `text/plain; charset=utf-8`, with `WWW-Authenticate: Basic realm="Weaver"` when `Challenge` and `Retry-After: 5` on a 503; any other error is logged with `log.Ctx` and answered `500 internal error`. An error after git started writing is only logged.

  `Routes`: `GET /info/refs`; `POST /git-upload-pack` with `middleware.MaxBodySize(o.UploadMaxBytes)`; `POST /git-receive-pack` with `middleware.MaxBodySize(o.PushMaxBytes)`.

- [ ] **Step 6: Wire `main.go`.** Beside the reader's wiring: when `mirrorCfg.Enabled()`, `gitServer := gitmirror.NewServer(gitmirror.ServerOptions{Root: mirrorCfg.Dir, MaxConcurrent: mirrorCfg.ServeConcurrency, PushMaxBytes: mirrorCfg.PushMaxBytes})` goes in `GitDeps.Mirror` (a nil interface otherwise), and a warning is logged once when `!gitServer.RootWritable()`. Build `service.NewGitService` with `authService` as `Keys` and the repositories `repoCodeDeps` uses. Mount `r.Route("/git/{repoId}/{name}", gitHandler.Routes)` on the root router beside `/metrics`, outside `/api/v1`, with `UploadMaxBytes: 32 << 20` and a `FailureLimiter` at `rate.Limit(cfg.AuthRateLimit)/60`, `cfg.AuthRateBurst`, `cfg.TrustedProxies`.

- [ ] **Step 7: Run.** `go test ./internal/handler/ ./internal/middleware/ ./cmd/... -race`. Expected: PASS.

- [ ] **Step 8: Commit.** `git commit -m "[ADEVT-1406] Serve clone, fetch and push from /git/{repoId}/{name}.git" -- api/internal/handler api/internal/middleware api/cmd/server`

---

### Task 8: The clone URL, in the API and the UI

**Files:**
- Modify: `api/internal/model/source_repo.go`, `api/internal/service/source_repo.go`, `api/internal/handler/source_repo.go`, `api/cmd/server/main.go`, `web/src/api/repositories.ts`, `web/src/components/repositories/RepositoryCatalog.tsx` (and wherever else `MirrorStatusBadge` is rendered), every file in `web/src/i18n/`
- Create: `web/src/components/repositories/CloneUrl.tsx`
- Test: `api/internal/service/source_repo_test.go`, `api/internal/handler/source_repo_test.go`

**Interfaces:**
- Produces:
  ```go
  // model.SourceRepo (no JSON tag)
  CloneURL *string // Weaver's git URL for the copy; nil when hosting is off or the response isn't annotated
  // service
  func (s *SourceRepoService) SetCloneURLBase(baseURL string) // "" = off
  func cloneURL(baseURL string, repo *model.SourceRepo) string
      // strings.TrimRight(baseURL, "/") + "/git/" + repo.ID + "/" + url.PathEscape(repo.Name) + ".git"
  // handler: sourceRepoResponse
  CloneURL *string `json:"clone_url"`
  ```
  ```ts
  // web/src/api/repositories.ts, on the repository type
  clone_url?: string | null
  ```

- [ ] **Step 1: Write the failing tests.** `TestCloneURL` (`http://localhost:3000/` + a repository named `My Repo` → `http://localhost:3000/git/<id>/My%20Repo.git`); `TestListNamespaceRepos_SetsCloneURL` (set with a base, nil without, on catalog and project lists and `ListAcross`); a handler test that the JSON carries `clone_url`, and `null` when unset.
- [ ] **Step 2: Run and see them fail.** `go test ./internal/service/ ./internal/handler/ -race -run 'CloneURL'`.
- [ ] **Step 3: Implement the API side.** Set `CloneURL` wherever `annotateMirrors`, `annotateRepo` and `annotateRows` annotate, independent of the mirror's status. `main.go` calls `SetCloneURLBase(cfg.BaseURL)` only when `mirrorCfg.Enabled()`.
- [ ] **Step 4: Implement `CloneUrl.tsx`:** props `{ url: string }`; a read-only monospace field with the URL, a copy button (the codebase's existing copy-to-clipboard pattern and toast), and the hint below. Render it beside `MirrorStatusBadge` when `repo.clone_url` is set and `repo.mirror` exists with a status other than `none`. Keys, in every locale file: `repositories.cloneUrl.label` ("Clone URL"), `repositories.cloneUrl.copy` ("Copy clone URL"), `repositories.cloneUrl.copied` ("Clone URL copied"), `repositories.cloneUrl.hint` ("Use any username and a Weaver API key as the password.").
- [ ] **Step 5: Run.** `go test ./internal/service/ ./internal/handler/ -race`, then `loom job run --mem 4 -d "web lint, typecheck, unit" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`. Expected: PASS, including `i18n completeness`.
- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-1406] Show each repository's clone URL" -- api web`

---

### Task 9: Deployment and the end-to-end proof

**Files:**
- Modify: `docker-compose.yml`, `docker-compose.e2e.yml`, `docker/nginx.conf`, `docker/Dockerfile.api`, `web/vite.config.ts`, `test/e2e/Dockerfile` (only if it lacks git)
- Create: `test/e2e/tests/projects/repo-git-hosting.spec.ts`

- [ ] **Step 1: Write the spec first.** Read `test/e2e/CLAUDE.md`, `test/e2e/tests/projects/repo-mirror.spec.ts` (how it registers a fixture repository, links it to a project and waits for the mirror) and `docs/claude/e2e-one-spec-docker.md`. One test, `clones from Weaver, pushes a branch, and a sync keeps it`:
  1. register a fixture repository, link it to a project, wait for `mirror.status === 'ok'`;
  2. create a user API key through the API;
  3. `git clone` the repository's `clone_url` (key in the URL) into a temp directory with `execFileSync`, using the env `GIT_TERMINAL_PROMPT=0`, `GIT_CONFIG_GLOBAL=/dev/null`; commit a file on a new branch `e2e/hosted-<random>`; `git push origin` it;
  4. `GET /api/v1/repositories/{id}/branches` lists the branch at the pushed commit;
  5. `POST` the repository's sync, wait until `mirror.last_attempt_at` moves, and assert the branch is still listed at the same commit and the default branch's commit is unchanged;
  6. a clone with a wrong key fails;
  7. the Repositories page shows the clone URL (`getByText` on the URL).

  The clone URL's host must be the web container's origin as the test runner reaches it (the stack's `BASE_URL`); if the runner's base URL differs, rewrite the origin of `clone_url` to the runner's and say so in a comment.
- [ ] **Step 2: Make the deployment changes.**
  - Both compose files: the `api` service's `repomirrors` (or `e2e-repomirrors`) mount loses `:ro`; update the comments that call the mirrors read-only.
  - `docker/nginx.conf`, before the SPA fallback:
    ```nginx
    # Git over HTTP, served by the API (clone, fetch and push of Weaver's copies).
    # The pattern needs the repository's UUID, so a namespace named "git" keeps its pages.
    location ~ "^/git/[0-9a-fA-F-]{36}/" {
        proxy_pass http://api:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header Connection "";
        proxy_buffering off;
        proxy_request_buffering off;
        client_max_body_size 1g;
        proxy_read_timeout 1800s;
        proxy_send_timeout 1800s;
    }
    ```
    The static-asset `location ~*` must not catch a git path: put the git location above it (nginx takes the first matching regex).
  - `web/vite.config.ts`: proxy `/git` to `http://localhost:8080` as `/api` is.
  - `docker/Dockerfile.api`: the comment says the API serves the mirrors and writes them only through a push.
  - `test/e2e/Dockerfile`: add `git` only if `docker run --rm mcr.microsoft.com/playwright:v1.58.2-noble git --version` fails.
- [ ] **Step 3: Run the spec in the Docker stack** as `docs/claude/e2e-one-spec-docker.md` says, through `loom job run --lock weaver-e2e --mem 4 …`, with `--workers=2`. Expected: 1 passed.
- [ ] **Step 4: Run the existing mirror and pull request specs** the same way: `repo-mirror.spec.ts`, `repo-viewer.spec.ts`, `pull-requests.spec.ts`, `agent-push-mirror-sync.spec.ts`, `graph-merged.spec.ts`. Expected: all pass unchanged (a workspace that pushes to the upstream still reaches Weaver's copy).
- [ ] **Step 5: Commit.** `git commit -m "[ADEVT-1406] Deploy the git routes: API mount read-write, nginx location, E2E proof" -- docker-compose.yml docker-compose.e2e.yml docker web/vite.config.ts test/e2e`

---

### Task 10: Rules and docs

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `api/CLAUDE.md`, `api/internal/workers/CLAUDE.md`, `README_DEV.md` and `.env.template` where they describe the mirror, `docs/claude/INDEX.md`, `docs/claude/adding-a-mirror-read.md` (only where it says the API never writes)
- Create: `docs/claude/changing-the-hosted-copy.md`

- [ ] **Step 1: `docs/ARCHITECTURE.md`.** Retitle "Read-only mirrors" to "Hosted copies (mirrors)" and rewrite its bullets to the spec's sections 1 to 6: the layout table, conversion, the follow step, the git routes with their limits and settings, authentication and access, the prune rule, `clone_url`. Correct every sentence that says the API never writes or mounts read-only (also in the Code intelligence and Pull requests sections if they say it). Keep the 1,200-byte line limit in mind for the root file only; this file has none, but keep lines wrapped as its neighbours are.
- [ ] **Step 2: `api/CLAUDE.md`.** Rewrite the git rule: git runs only through `gitmirror`; `readAllowed` as today; the serving runner allows exactly `upload-pack` and `receive-pack` and the API writes a mirror only through `receive-pack`. **Enforced** by `TestReader_RejectsUnlistedSubcommands`, `TestReadRunner_RefusesOutputOption` and `TestServer_RejectsUnlistedSubcommands`. Add one rule: a push may change only `refs/heads/*`, through `receive.hideRefs` in the serving runner's environment, **Enforced** by `TestGit_PushRefusals` and `TestServer_EnvCarriesPushRules`. Check the file's budget with `cd tools && go run ./claudemd -root .. -v` before adding; move context into the guide if it doesn't fit.
- [ ] **Step 3: `api/internal/workers/CLAUDE.md`.** The allowlist rule names `update-ref`, `merge-base` and `rev-list` as local-only; add: the sync moves `refs/heads/*` only with `update-ref` and the old value, **Enforced** by `TestFetch_PushDuringFollowWins`; and `prune` never removes a copy with own work, **Enforced** by `TestMirrorTask_Prune_KeepsMirrorWithOwnWork`.
- [ ] **Step 4: `docs/claude/changing-the-hosted-copy.md`** in the guides' shape (Symptom, Cause, Rule, procedure, traps, "What the gates won't tell you"): the two writers and compare-and-swap; why hide-then-unhide order matters; the layout file as the conversion trigger; the hand setup of a loom workspace on Weaver and the memory-sync gap (spec section 7); fresco's vendored compose. List it in `INDEX.md`.
- [ ] **Step 5: Run** `loom job run --mem 4 -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS. (A `.claude/scheduled_tasks.lock` in the worktree makes it fail on `.claude/…` names; remove the file if it exists.)
- [ ] **Step 6: Commit.** `git commit -m "[ADEVT-1406] Docs and rules for the hosted copy" -- docs api/CLAUDE.md api/internal/workers/CLAUDE.md README_DEV.md .env.template`

---

### Task 11: Whole-branch verification

- [ ] **Step 1:** `loom job run --mem 4 -d "make test" -- nix develop -c env GOFLAGS=-p=2 make test`. Expected: PASS, each touched Go package at ≥ 80% coverage.
- [ ] **Step 2:** `make test-db` the same way if the branch changed any repository query (it should not have).
- [ ] **Step 3:** the full E2E suite: `loom job run --lock weaver-e2e --mem 4 -d "make test-e2e" -- nix develop -c make test-e2e`. Expected: PASS.
- [ ] **Step 4:** by hand against the dev stack (`docs/claude/worktree-dev-stack.md`): clone a mirrored repository from its clone URL, push a branch, and open the code viewer on that branch.
