# Read-only Repository Mirrors Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The worker keeps a read-only bare git mirror of every catalog repository linked to a project, keeps it in step with upstream, and the API and UI show each mirror's status.

**Architecture:** A new `api/internal/vcs/gitmirror` package is the only code that runs `git`. A `repository.mirror` periodic task in the worker claims due mirrors under a database lease (table `repository_mirrors`), fetches them in a small background pool, records the outcome, and prunes mirrors no project links any more. `SourceRepoService` annotates catalog and project responses with mirror status, and the web app shows it as a badge.

**Tech Stack:** Go 1.25 (chi, database/sql + lib/pq, zerolog), the `git` CLI (Alpine 3.20 ships git 2.45), Postgres, React + TanStack Query + i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-03-read-only-repo-mirror-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-24]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A` / `git commit -a`.
- Run Go and npm through `nix develop -c` (mise is absent on this machine), e.g. `nix develop -c bash -c 'cd api && go test ./internal/vcs/gitmirror/... -race'`. Submit builds and test runs as `loom job run -d "<what>" -- <cmd>`.
- Only `api/internal/vcs/gitmirror` runs `git`. Its runner allows only `init`, `config`, `fetch`, `ls-remote`, `symbolic-ref`, `for-each-ref`, `rev-parse`, `count-objects`.
- A token never appears in argv, a URL, a git config file on disk, a log line or a stored error. It travels only in `GIT_CONFIG_COUNT`/`GIT_CONFIG_KEY_n`/`GIT_CONFIG_VALUE_n` as `http.extraHeader: Authorization: Basic base64("x-access-token:"+token)`.
- Refuse hosts that resolve to loopback or link-local (`127.0.0.0/8`, `::1`, `169.254.0.0/16`, `fe80::/10`, IPv4-mapped forms). Pin the checked IP with `http.curloptResolve`. Always set `http.followRedirects=false`.
- Mirror path: `<MIRROR_DIR>/<source_repository_id>.git`, bare, refspecs `+refs/heads/*:refs/heads/*` and `+refs/tags/*:refs/tags/*`, `remote.origin.pushurl=no-push://weaver-mirror-is-read-only`, `HEAD` a symref to upstream's default branch.
- Config: `MIRROR_DIR` (unset disables), `MIRROR_SYNC_INTERVAL` (default `15m`), `MIRROR_FETCH_TIMEOUT` (default `10m`), `MIRROR_CONCURRENCY` (default `2`), `MIRROR_POLL_INTERVAL` (default `1m`, the scheduler tick; E2E sets `2s`).
- Error keys, stable snake_case, translated as `errors.<key>` in all nine locale files (`web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json`): reuse `repo_not_found`, `repo_auth_failed`, `repo_fetch_failed`, `repo_app_unavailable`, `repo_rate_limited`; add `mirror_timeout` and `mirror_host_blocked`.
- Times UTC. A source repository is serialized only through `toSourceRepoResponse`, and `model.SourceRepo` gets no JSON tags. Wrap returned errors with `%w` context. Log through `log.Ctx(ctx)` in the service, and through the injected zerolog logger in workers. 80% coverage per package.
- **One change from the spec:** on catalog and project responses `mirror` is always present, and a repository that no project links reports `status: "none"` (not `null`). Work item repository responses leave `mirror` out, just as they already leave out `auth`. Task 8 records this in the spec.

## Review Focus

1. **A repository unlinked from its last project while its fetch runs.** The fetch finishes and its result write is a no-op (the token check). Pruning leaves the directory alone until the lease has expired. Task 4's `TestMirrorTask_PruneSkipsLeased` and Task 3's shape test pin this.
2. **A token in git's stderr** (`fatal: unable to access 'https://x-access-token:…'`, or curl echoing the header). The returned error and the log line carry `***` instead. Task 2's `TestFetch_ScrubsTokenFromErrors` pins this.
3. **Upstream force-pushes, deletes a branch or tag, or changes its default branch.** The mirror matches upstream exactly after one fetch. Task 2's `TestFetch_FollowsUpstream` pins this.
4. **Sync pressed while a fetch is running.** The request survives and the mirror is fetched again on the next tick. Task 3's claim predicate (`sync_requested_at > last_attempt_at`) and Task 1's `TestDeriveMirrorStatus` pin this.
5. **A catalog URL whose host resolves to 169.254.169.254 or 127.0.0.1, directly or through an IPv4-mapped IPv6 address.** It is refused with `mirror_host_blocked`, and git is never started. Task 2's `TestCheckHost` pins this.

---

### Task 1: Mirror model and migration

**Files:**
- Create: `api/internal/database/migrations/000069_create_repository_mirrors.up.sql`, `…down.sql`
- Create: `api/internal/model/repo_mirror.go`, `api/internal/model/repo_mirror_test.go`
- Modify: `api/internal/model/source_repo.go` (add a `Mirror *SourceRepoMirror` field to `SourceRepo`, with no JSON tag and a comment: nil = not annotated)

**Interfaces:**
- Produces:
  - `const MirrorStatusNone = "none"`, `MirrorStatusPending = "pending"`, `MirrorStatusSyncing = "syncing"`, `MirrorStatusOK = "ok"`, `MirrorStatusError = "error"`
  - `const SourceRepoErrMirrorTimeout = "mirror_timeout"`, `SourceRepoErrMirrorHostBlocked = "mirror_host_blocked"`
  - `type MirrorInfo struct { DefaultBranch, HeadSHA string; BranchCount int; SizeBytes int64 }`
  - `type SourceRepoMirror struct { Status string; ErrorKey, DefaultBranch, HeadSHA *string; BranchCount *int; SizeBytes *int64; LastSyncedAt, LastAttemptAt *time.Time }`
  - `type MirrorSyncResult struct { Status string /* ok|error */; ErrorKey *string; Info *MirrorInfo /* set when ok */ }`
  - `type MirrorClaim struct { Repo SourceRepo; Token uuid.UUID }`
  - `type MirrorState struct { Wanted, HasRow, LeaseActive bool; RowStatus string; SyncRequestedAt, LastAttemptAt *time.Time }` and `func DeriveMirrorStatus(s MirrorState) string`

- [ ] **Step 1: Write the migration.** The up file holds the spec's `CREATE TABLE repository_mirrors` exactly, including `lease_token UUID` and `sync_requested_at TIMESTAMPTZ`. Add `CREATE INDEX idx_repository_mirrors_attempt ON repository_mirrors (last_attempt_at NULLS FIRST);`. The down file is `DROP TABLE IF EXISTS repository_mirrors;`.
- [ ] **Step 2: Write the failing test `TestDeriveMirrorStatus`**, a table test over `MirrorState` with this precedence:

```go
{"not wanted wins", MirrorState{Wanted: false, HasRow: true, LeaseActive: true, RowStatus: "ok"}, "none"},
{"no row yet", MirrorState{Wanted: true}, "pending"},
{"lease active", MirrorState{Wanted: true, HasRow: true, LeaseActive: true, RowStatus: "error"}, "syncing"},
{"requested after attempt", MirrorState{Wanted: true, HasRow: true, RowStatus: "ok", SyncRequestedAt: &t2, LastAttemptAt: &t1}, "pending"},
{"request older than attempt", MirrorState{Wanted: true, HasRow: true, RowStatus: "ok", SyncRequestedAt: &t1, LastAttemptAt: &t2}, "ok"},
{"never attempted", MirrorState{Wanted: true, HasRow: true, RowStatus: "pending"}, "pending"},
{"error", MirrorState{Wanted: true, HasRow: true, RowStatus: "error", LastAttemptAt: &t1}, "error"},
```

- [ ] **Step 3: Run it and see it fail.** `nix develop -c bash -c 'cd api && go test ./internal/model/ -run TestDeriveMirrorStatus'`. Expected: FAIL to compile.
- [ ] **Step 4: Implement the types and `DeriveMirrorStatus`** in `repo_mirror.go`, with the precedence the table shows.
- [ ] **Step 5: Run it.** Same command. Expected: PASS.
- [ ] **Step 6: Commit.** `git add api/internal/database/migrations/000069_* api/internal/model/repo_mirror.go api/internal/model/repo_mirror_test.go api/internal/model/source_repo.go && git commit -m "[ADEVT-24] Add repository_mirrors table and mirror model"`

### Task 2: `gitmirror` package

**Files:**
- Create: `api/internal/vcs/gitmirror/gitmirror.go` (`Mirror`, `Ensure`, `Fetch`, `Inspect`, sentinels)
- Create: `api/internal/vcs/gitmirror/runner.go` (allow-list, env, the oom wrapper, scrubbing)
- Create: `api/internal/vcs/gitmirror/host.go` (`checkHost`)
- Create: `api/internal/vcs/gitmirror/gitmirror_test.go`, `runner_test.go`, `host_test.go`

**Interfaces:**
- Consumes: `model.MirrorInfo` (Task 1); `vcs.ErrNotFound`, `vcs.ErrAuth` (`api/internal/vcs/vcs.go`).
- Produces:
  - `var ErrHostBlocked = errors.New("mirror host blocked")`, `var ErrTimeout = errors.New("mirror fetch timed out")`, `var ErrSubcommandNotAllowed = errors.New("git subcommand not allowed")`
  - `type Resolver func(ctx context.Context, host string) ([]net.IP, error)`
  - `type Options struct { AllowFileProtocol bool /* tests only */; Resolve Resolver /* nil = net.DefaultResolver.LookupIP "ip" */; GitPath string /* "" = "git" */ }`
  - `func New(opts Options) *Mirror`
  - `func (m *Mirror) Ensure(ctx context.Context, dir, url string) error`
  - `func (m *Mirror) Fetch(ctx context.Context, dir, token string) error`
  - `func (m *Mirror) Inspect(ctx context.Context, dir string) (model.MirrorInfo, error)`

Behaviour the tests pin:
- `Ensure`, when `dir` is missing: `git init --bare` into `filepath.Dir(dir)/.tmp-<random>`. Then `config` sets `remote.origin.url`, a fetch refspec of `+refs/heads/*:refs/heads/*` (`config --add` for `+refs/tags/*:refs/tags/*`) and `remote.origin.pushurl`. Then `os.Rename` it into place. When `dir` exists and its `remote.origin.url` differs from `url`, `Ensure` sets the new one.
- `Fetch`:
  1. Gets the effective URL with `git ls-remote --get-url origin`, which applies `insteadOf`.
  2. Runs `checkHost` on it (skipped for `file://` when `AllowFileProtocol`).
  3. Runs `git fetch --prune --prune-tags origin`.
  4. Runs `git ls-remote --symref origin HEAD` and parses `ref: refs/heads/<b>\tHEAD`. When there is a symref, it runs `git symbolic-ref HEAD refs/heads/<b>`. When there is none (for example, a dumb-HTTP server) and `HEAD` is unborn, it points `HEAD` at `main` if that branch exists, else `master`, else the first branch `for-each-ref` lists. Add `TestFetch_NoSymrefFallsBack` for this, with a fake `GitPath` whose `ls-remote --symref` prints no `ref:` line.

  Both network commands get the `http.curloptResolve` pin. Errors map like this: stderr containing `Repository not found`, `not found`, or `returned error: 404` gives `vcs.ErrNotFound`; `Authentication failed`, `could not read Username`, `returned error: 401` or `403` gives `vcs.ErrAuth`; context deadline gives `ErrTimeout`; everything else gives a plain error. Each is wrapped with the scrubbed stderr.
- `Inspect` reads:
  - the default branch from `git symbolic-ref --short HEAD`, and the head SHA from `git rev-parse --verify HEAD^{commit}`. Both are left empty when `HEAD` is unborn;
  - the branch count from `git for-each-ref --format=x refs/heads`;
  - the size from `git count-objects -v`, as (`size` + `size-pack`) × 1024.
- Runner env: built from scratch, not inherited. It holds `PATH`, `HOME=<os.TempDir()>`, `GIT_CONFIG_GLOBAL=/dev/null`, `GIT_TERMINAL_PROMPT=0` and `GIT_ASKPASS=/bin/false`, plus `GIT_CONFIG_*` entries: `protocol.allow=never`, `protocol.https.allow=always`, `protocol.http.allow=always`, `protocol.file.allow=always` (only with `AllowFileProtocol`), `credential.helper=` (empty), `http.followRedirects=false`, `pack.threads=1`, and optionally `http.extraHeader` and `http.curloptResolve`. It does **not** set `GIT_CONFIG_NOSYSTEM`, because E2E relies on `/etc/gitconfig`.
- The runner execs `/bin/sh -c 'echo 1000 > /proc/self/oom_score_adj 2>/dev/null; exec "$0" "$@"' <git> <args…>`.

- [ ] **Step 1: Write the failing tests.** All of them use real `git` against upstreams built in `t.TempDir()` with `git init` and commits made by a test helper (the helper may call `exec.Command("git", …)` directly, and only in `_test.go`). They use `New(Options{AllowFileProtocol: true})` and `file://` upstream URLs.
  - `TestRunner_RejectsUnlistedSubcommands`: for each of `push`, `send-pack`, `clone`, `remote`, `gc`, `update-ref`, the runner returns `errors.Is(err, ErrSubcommandNotAllowed)` and never starts a process (assert with `GitPath` set to a path that doesn't exist: the error is still `ErrSubcommandNotAllowed`, not exec-not-found).
  - `TestEnsure_CreatesReadOnlyBareMirror`: after `Ensure`, `core.bare=true`. `remote.origin.pushurl` equals `no-push://weaver-mirror-is-read-only`. The fetch refspecs are exactly the two. `remote.origin.mirror` is unset. No `.tmp-*` sibling is left.
  - `TestEnsure_UpdatesChangedURL`.
  - `TestFetch_FollowsUpstream`: an initial fetch gives branches `main` and `feature` and tag `v1`. Then upstream force-pushes `main`, deletes `feature` and `v1`, adds `next`, and switches its HEAD to `next`. A second fetch gives `for-each-ref` equal to upstream's heads and tags exactly. `Inspect` gives `DefaultBranch == "next"`, `HeadSHA` equal to upstream's `next`, `BranchCount == 2`, and `SizeBytes > 0`.
  - `TestFetch_ScrubsTokenFromErrors`: the remote URL points at `file:///does/not/exist`, and the token is `"s3cr3t-token"`. The returned error's text contains neither the token nor its base64 header value.
  - `TestFetch_TokenOnlyInEnv`: with `GitPath` set to a fake script in `t.TempDir()` that dumps `"$@"`, the env and `config --list` to a file, a fetch with a token leaves the token only in the env dump (as the base64 header). It is absent from args and from the repo's config file.
  - `TestFetch_Timeout`: an already-cancelled context with `context.DeadlineExceeded` gives `errors.Is(err, ErrTimeout)`.
  - `TestCheckHost` (host.go, with an injected `Resolver`): `127.0.0.1`, `::1`, `169.254.169.254`, `fe80::1` and `::ffff:127.0.0.1` give `ErrHostBlocked`. A host resolving to `[10.0.0.5, 127.0.0.1]` also gives `ErrHostBlocked`. `10.0.0.5`, `192.168.1.2` and `140.82.112.3` are allowed, and the pin is `"<host>:443:<ip>"` for https and `"<host>:<port>:<ip>"` for an explicit port. An IP literal host skips the resolver.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "gitmirror tests" -- nix develop -c bash -c 'cd api && go test ./internal/vcs/gitmirror/... -race'`. Expected: FAIL to compile.
- [ ] **Step 3: Implement** `runner.go`, `host.go` and `gitmirror.go` to the behaviour above. `checkHost(ctx, rawURL string, resolve Resolver) (pin string, err error)` refuses an address when `ip.IsLoopback() || ip.IsLinkLocalUnicast()`, after `ip.To4()` normalisation. It pins the first allowed address.
- [ ] **Step 4: Run them.** Same command. Expected: PASS, with coverage ≥ 80% (`-cover`).
- [ ] **Step 5: Commit.** `git add api/internal/vcs/gitmirror && git commit -m "[ADEVT-24] Add gitmirror, the read-only git layer"`

### Task 3: Mirror repository (SQL)

**Files:**
- Create: `api/internal/repository/repo_mirror.go`, `api/internal/repository/repo_mirror_test.go`

**Interfaces:**
- Consumes: `sourceRepoColumns`, `scanSourceRepo` (`api/internal/repository/source_repo.go`); Task 1's types.
- Produces: `type RepoMirrorRepository struct{ db *sql.DB }`, `func NewRepoMirrorRepository(db *sql.DB) *RepoMirrorRepository`, with:
  - `ClaimDue(ctx context.Context, staleBefore time.Time, lease time.Duration) (*model.MirrorClaim, error)`. Returns `(nil, nil)` when nothing is due.
  - `RecordResult(ctx context.Context, id, token uuid.UUID, res model.MirrorSyncResult) error`. Returns `model.ErrNotFound` when no row has that id and token.
  - `ListPrunable(ctx context.Context) ([]uuid.UUID, error)`. Rows whose repository isn't wanted and whose lease is null or past.
  - `Delete(ctx context.Context, id uuid.UUID) error`. Deletes only while still not wanted and unleased; a no-op otherwise.
  - `ListIDs(ctx context.Context) (map[uuid.UUID]bool, error)`
  - `Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error)`. Has an entry for every id that exists, with the status from `model.DeriveMirrorStatus`.
  - `RequestSync(ctx context.Context, id uuid.UUID) (bool, error)`. Upserts `sync_requested_at = now()` only when the repo is wanted, and reports whether it wrote.

The wanted predicate is one unexported const used by every query:

```go
// mirrorWantedSQL is true for a non-deleted repository (alias sr) assigned to at
// least one non-deleted project in its own namespace.
const mirrorWantedSQL = `sr.deleted_at IS NULL AND EXISTS (
	SELECT 1 FROM project_source_repositories psr JOIN projects p ON p.id = psr.project_id
	WHERE psr.source_repository_id = sr.id AND p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id)`
```

`ClaimDue` is one statement: a CTE picks one wanted candidate whose lease is free and that is due. Due means no row, or `last_attempt_at IS NULL`, or `sync_requested_at > last_attempt_at`, or `last_attempt_at < $1`. Candidates are ordered `last_attempt_at NULLS FIRST`, `LIMIT 1`. The statement then runs `INSERT … ON CONFLICT (source_repository_id) DO UPDATE SET lease_token, lease_until = now() + make_interval(secs => $3), last_attempt_at = now(), updated_at = now() WHERE repository_mirrors.lease_until IS NULL OR repository_mirrors.lease_until < now() RETURNING …`, joins the returned id back to `source_repositories sr` and selects `sourceRepoColumns` plus the token. `RecordResult` on `ok` writes status, info, `last_synced_at = now()`, `error_key = NULL`, `lease_token = NULL` and `lease_until = NULL`. On `error` it writes only status, `error_key` and the cleared lease, and keeps the info and `last_synced_at`.

- [ ] **Step 1: Write the failing shape tests.** No Go test reaches Postgres here; see the precedent in `api/internal/repository/loom_session_test.go`. Hoist each query into a package-level const (`claimDueQuery`, `recordOKQuery`, `recordErrorQuery`, `listPrunableQuery`, `deleteMirrorQuery`, `mirrorStatusesQuery`, `requestSyncQuery`) and assert substrings:
  - `TestMirrorQueries_UseWantedPredicate`: every query except `recordOKQuery`, `recordErrorQuery` and `ListIDs`' query contains `p.deleted_at IS NULL AND p.namespace_id = sr.namespace_id`.
  - `TestClaimDueQuery_Shape`: contains `lease_until IS NULL OR repository_mirrors.lease_until < now()`, `sync_requested_at > m.last_attempt_at`, `NULLS FIRST` and `LIMIT 1`.
  - `TestRecordQueries_CheckToken`: both record queries contain `lease_token = $2`. `recordErrorQuery` does not contain `last_synced_at` or `head_sha`.
  - `TestPruneQueries_SkipLeased`: `listPrunableQuery` and `deleteMirrorQuery` contain `NOT (` + the wanted predicate, and `lease_until IS NULL OR m.lease_until < now()`.
  The real behaviour is covered end to end by Task 8's E2E spec.
- [ ] **Step 2: Run them and see them fail.** `nix develop -c bash -c 'cd api && go test ./internal/repository/ -run Mirror'`. Expected: FAIL to compile.
- [ ] **Step 3: Implement** `repo_mirror.go`. Store and send times in UTC.
- [ ] **Step 4: Run them.** Same command. Expected: PASS.
- [ ] **Step 5: Commit.** `git add api/internal/repository/repo_mirror.go api/internal/repository/repo_mirror_test.go && git commit -m "[ADEVT-24] Add the repository_mirrors store"`

### Task 4: Shared credentials and the `repository.mirror` worker task

**Files:**
- Create: `api/internal/workers/repo_credentials.go`, `api/internal/workers/repo_credentials_test.go`
- Modify: `api/internal/workers/repo_sync.go` (`resolveToken` moves into `RepoCredentials`, and `RepoSyncer` delegates to it)
- Create: `api/internal/workers/repo_mirror.go`, `api/internal/workers/repo_mirror_test.go`
- Modify: `api/internal/config/config.go` (+ its test) for the five `MIRROR_*` settings
- Modify: `api/cmd/worker/main.go`, `docker/Dockerfile.worker`, `docker-compose.yml`, `.env.template`

**Interfaces:**
- Consumes: Tasks 1–3.
- Produces:
  - `type CredentialError struct { Key string; Err error }` (`Error()`, `Unwrap() error`)
  - `type RepoCredentials struct{…}` with `func (c *RepoCredentials) Resolve(ctx context.Context, repo *model.SourceRepo) (string, error)`. A failure that has a key returns `*CredentialError`, and setting an installation's status stays a side effect here. `RepoSyncer` gains `func (s *RepoSyncer) Credentials() *RepoCredentials`. `NewRepoSyncer` and `SetGitHubApp` keep their signatures.
  - `type MirrorConfig struct { Dir string; SyncInterval, FetchTimeout time.Duration; Concurrency int }`
  - `func NewMirrorTask(store mirrorStore, git mirrorGit, creds credentialResolver, cfg MirrorConfig, logger zerolog.Logger) *MirrorTask`, `func (t *MirrorTask) Run(ctx context.Context) error`, `func (t *MirrorTask) Shutdown()`
  - Config fields `MirrorDir string`, `MirrorSyncInterval`, `MirrorFetchTimeout`, `MirrorPollInterval time.Duration`, `MirrorConcurrency int`, parsed like `REPO_SYNC_INTERVAL`, where an invalid or non-positive value keeps the default.

`MirrorTask.Run`:
1. Prunes. For each `ListPrunable` id it calls `os.RemoveAll(dir)` and then `store.Delete`. It removes `<uuid>.git` directories not in `ListIDs` and not in flight in this task. It removes `.tmp-*` entries whose mtime is older than `FetchTimeout`.
2. While the pool has a free slot (a buffered-channel semaphore of `Concurrency`), it calls `ClaimDue(ctx, now-SyncInterval, FetchTimeout+time.Minute)` and starts a goroutine for each claim. Then it returns at once.

Each goroutine:
- runs under `context.WithTimeout(t.baseCtx, FetchTimeout)`;
- calls `creds.Resolve`, then `git.Ensure(dir, repo.URL)`, then `git.Fetch(dir, token)`, then `git.Inspect`;
- records the result with `RecordResult(ctx, id, claim.Token, …)`, on `t.baseCtx`, so a timed-out fetch can still record. A `model.ErrNotFound` is logged at info and is not an error.

Errors map to keys in this order:
- `*CredentialError` gives its `.Key`;
- `gitmirror.ErrTimeout` gives `mirror_timeout`;
- `gitmirror.ErrHostBlocked` gives `mirror_host_blocked`;
- `vcs.ErrNotFound` gives `repo_not_found`;
- `vcs.ErrAuth` gives `repo_auth_failed`;
- anything else gives `repo_fetch_failed`.

`Shutdown` cancels `baseCtx` and waits on the WaitGroup.

- [ ] **Step 1: Write the failing tests.** The existing `repo_sync_test.go` must pass unchanged, which proves the refactor kept behaviour.
  - `TestRepoCredentials_Resolve`: the order is own token, then App installation, then none. A decrypt failure gives a `CredentialError` with key `repo_auth_failed` and `errors.Is(err, vcs.ErrAuth)`. A gone installation gives `repo_app_unavailable` and sets the status to removed.
  - `TestMirrorTask_RecordsSuccess`: fakes for store, git and creds. Ensure, Fetch and Inspect are called with `<Dir>/<id>.git`, the URL and the token. `RecordResult` gets the claim's token, `ok` and the info.
  - `TestMirrorTask_ErrorKeys`: a table over the mapping above. The recorded result has `Info == nil`.
  - `TestMirrorTask_RunDoesNotBlock`: a fake `Fetch` blocks on a channel. `Run` returns within 1 s while two fetches are in flight with `Concurrency: 2`. A third claim is not attempted until a slot frees.
  - `TestMirrorTask_PruneSkipsLeased`: prune removes only ids `ListPrunable` returned, and leaves in-flight directories alone. An orphan `<uuid>.git` not in `ListIDs` is removed. A fresh `.tmp-x` stays, and a stale one is removed.
  - `TestMirrorTask_StaleTokenWriteIsNoop`: `RecordResult` returns `model.ErrNotFound`, and `Run` logs it without returning an error.
  - `TestMirrorTask_ShutdownCancelsInFlight`.
  - `TestLoad_MirrorDefaults` / `TestLoad_MirrorOverrides` in config: the defaults are `""`, `15m`, `10m`, `1m` and `2`.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "worker+config tests" -- nix develop -c bash -c 'cd api && go test ./internal/workers/ ./internal/config/ -race'`. Expected: FAIL to compile.
- [ ] **Step 3: Implement** `repo_credentials.go`, the `repo_sync.go` delegation, `repo_mirror.go` and the config fields.
- [ ] **Step 4: Wire it up.**
  - In `api/cmd/worker/main.go`, after `repoSyncer` (and `SetGitHubApp`): if `cfg.MirrorDir != ""`, call `os.MkdirAll(cfg.MirrorDir, 0o750)`, build the task with `repository.NewRepoMirrorRepository(db)`, `gitmirror.New(gitmirror.Options{})` and `repoSyncer.Credentials()`, add `scheduler.Add(workers.PeriodicTask{Name: "repository.mirror", Interval: cfg.MirrorPollInterval, Fn: mirrorTask.Run})`, and call `mirrorTask.Shutdown()` after `scheduler.Shutdown()`. Otherwise log `"repository mirroring disabled: MIRROR_DIR is unset"` at info.
  - `docker/Dockerfile.worker` runtime stage: `apk add --no-cache ca-certificates tzdata git`.
  - `docker-compose.yml` `worker`: add `- MIRROR_DIR=${MIRROR_DIR-/var/lib/weaver/mirrors}` to `environment` and `- repomirrors:/var/lib/weaver/mirrors` to `volumes`, plus `repomirrors:` under top-level `volumes`.
  - `.env.template`: a commented block for the `MIRROR_*` variables, which notes that `MIRROR_DIR=` (empty) opts out.
- [ ] **Step 5: Run them.** The Step 2 command, then `loom job run -d "api build+vet" -- nix develop -c bash -c 'cd api && go build ./... && go vet ./...'`. Expected: PASS, with workers coverage ≥ 80%.
- [ ] **Step 6: Commit.** `git add api/internal/workers/repo_credentials.go api/internal/workers/repo_credentials_test.go api/internal/workers/repo_sync.go api/internal/workers/repo_mirror.go api/internal/workers/repo_mirror_test.go api/internal/config/config.go api/internal/config/config_test.go api/cmd/worker/main.go docker/Dockerfile.worker docker-compose.yml .env.template && git commit -m "[ADEVT-24] Mirror project-linked repositories in the worker"` (stage the config test file under the name it actually has).

### Task 5: Mirror status in the API and the Sync action

**Files:**
- Modify: `api/internal/service/source_repo.go` (+ `source_repo_test.go`)
- Modify: `api/internal/handler/source_repo.go` (+ `source_repo_test.go`)
- Modify: `api/cmd/server/main.go`

**Interfaces:**
- Consumes: `RepoMirrorRepository.Statuses` and `.RequestSync` (Task 3).
- Produces:
  - In service: `type SourceRepoMirrors interface { Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]model.SourceRepoMirror, error); RequestSync(ctx context.Context, id uuid.UUID) (bool, error) }` and `func (s *SourceRepoService) SetMirrors(m SourceRepoMirrors)`.
  - In handler: `type mirrorResponse struct { Status string \`json:"status"\`; Error *string \`json:"error"\`; DefaultBranch *string \`json:"default_branch"\`; HeadSHA *string \`json:"head_sha"\`; BranchCount *int \`json:"branch_count"\`; SizeBytes *int64 \`json:"size_bytes"\`; LastSyncedAt *time.Time \`json:"last_synced_at"\`; LastAttemptAt *time.Time \`json:"last_attempt_at"\` }`, and `sourceRepoResponse.Mirror *mirrorResponse \`json:"mirror,omitempty"\``, filled from `r.Mirror` in `toSourceRepoResponse` (times `.UTC()`).

Service behaviour:
- `annotateMirrors(ctx, repos []model.SourceRepo)` is called in `ListNamespaceRepos`, `ListProjectRepos` and `ListAvailableProjectRepos`, and its single-repo form in `GetNamespaceRepo`, `CreateNamespaceRepo`, `UpdateNamespaceRepo` and `AssignProjectRepo`. It is a no-op when `SetMirrors` was never called. A `Statuses` error is logged with `log.Ctx(ctx).Warn()` and leaves `Mirror` nil; it never fails the request.
- `SyncNamespaceRepo`: a GitHub repo behaves as today, plus `RequestSync` (its error wrapped and returned). A generic repo calls `RequestSync`. If that wrote, the call returns nil with no metadata change and no publish. If it didn't write, it returns the existing `repo_sync_unsupported` keyed error.

- [ ] **Step 1: Write the failing tests.**
  - Service: `TestListNamespaceRepos_AnnotatesMirrors` (a mock `SourceRepoMirrors` returning `ok` for one id and `none` for another sets `Mirror` on each). `TestListNamespaceRepos_MirrorErrorIsNotFatal`. `TestSyncNamespaceRepo_GitHubRequestsMirror`. `TestSyncNamespaceRepo_GenericWanted` (no `Update`, no publish, `RequestSync` called). `TestSyncNamespaceRepo_GenericNotWanted` (`repo_sync_unsupported`).
  - Handler, through a chi router as the existing handler tests do: `TestListNamespace_MirrorField`. For a repo annotated with `syncing` and `head_sha`, the JSON has `mirror.status == "syncing"` and `mirror.head_sha`. For an unannotated repo, the `mirror` key is absent. `TestSyncNamespace_GenericWantedReturnsSuccess`, which sends `POST /api/v1/namespaces/{slug}/repositories/{id}/sync` for a generic repo and gets the same success status as a GitHub repo.
- [ ] **Step 2: Run them and see them fail.** `loom job run -d "service+handler tests" -- nix develop -c bash -c 'cd api && go test ./internal/service/ ./internal/handler/ -run "Mirror|SyncNamespace" -race'`. Expected: FAIL.
- [ ] **Step 3: Implement** the service and handler changes. In `api/cmd/server/main.go`, call `sourceRepoService.SetMirrors(repository.NewRepoMirrorRepository(db))` next to `SetAuthSources`.
- [ ] **Step 4: Run them**, then the packages in full: `loom job run -d "service+handler full" -- nix develop -c bash -c 'cd api && go test ./internal/service/ ./internal/handler/ -race -cover'`. Expected: PASS, with coverage held.
- [ ] **Step 5: Commit.** `git add api/internal/service/source_repo.go api/internal/service/source_repo_test.go api/internal/handler/source_repo.go api/internal/handler/source_repo_test.go api/cmd/server/main.go && git commit -m "[ADEVT-24] Show mirror status in repository responses"`

### Task 6: Mirror status in the web app

**Files:**
- Modify: `web/src/api/repositories.ts`, `web/src/utils/sourceRepo.ts`, `web/src/utils/sourceRepo.test.ts`
- Create: `web/src/components/repositories/MirrorStatusBadge.tsx`
- Modify: `web/src/components/repositories/RepositorySummary.tsx`, `web/src/hooks/useRepositories.ts`
- Modify: all nine `web/src/i18n/*.json`

**Interfaces:**
- Produces:
  - `export type RepoMirrorStatus = 'none' | 'pending' | 'syncing' | 'ok' | 'error'`
  - `export interface RepoMirror { status: RepoMirrorStatus; error: string | null; default_branch: string | null; head_sha: string | null; branch_count: number | null; size_bytes: number | null; last_synced_at: string | null; last_attempt_at: string | null }`
  - `SourceRepo.mirror?: RepoMirror`, documented: "Set on catalog and project responses; absent on work item responses."
  - `export function mirrorErrorI18nKey(m: Pick<RepoMirror, 'status' | 'error'>): string | null`
  - `hasPendingSync` also returns true for any repo whose `mirror?.status` is `'pending'` or `'syncing'`.

Strings, under `repositories.mirror` (English; translate them into each other locale):
- `pending`: "Mirror pending"
- `syncing`: "Mirroring…"
- `ok`: "Mirrored"
- `error`: "Mirror error"
- `lastSynced`: "synced {{time}}"
- `lastGood`: "last good {{time}}"
- `details`: "{{branch}} @ {{sha}} · {{count}} branches · {{size}}"

Also add `errors.mirror_timeout` ("The mirror fetch timed out") and `errors.mirror_host_blocked` ("This repository's host is not allowed").

- [ ] **Step 1: Write the failing Vitest tests** in `sourceRepo.test.ts`: `mirrorErrorI18nKey` returns `'errors.mirror_timeout'` for `{status:'error', error:'mirror_timeout'}` and null for `ok`. `hasPendingSync` is true for `[{sync_status:'ok', mirror:{status:'syncing',…}}]` and false for `mirror.status` `'none'` or `'ok'`.
- [ ] **Step 2: Run them and see them fail.** `nix develop -c bash -c 'cd web && npx vitest run src/utils/sourceRepo.test.ts'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `MirrorStatusBadge({ mirror }: { mirror: RepoMirror })` renders nothing for `none`. Otherwise it renders a `Badge` coloured yellow for pending, blue for syncing, green for ok and red for error, followed by:
    - for `ok`: `lastSynced` with `last_synced_at`;
    - for `error`: the translated error key, plus `lastGood` when `last_synced_at` is set.
    
    Its `title` attribute is `details`, shown when `head_sha` is set, with the first 7 characters of the SHA and the size formatted by the existing `web/src/utils/fileSize.ts` helper. Times are displayed with `toLocaleString()`, as `SyncStatusBadge` does.
  - `RepositorySummary` renders `{repo.mirror && <MirrorStatusBadge mirror={repo.mirror} />}` in the metadata row, whatever `showSync` is set to.
  - In `useRepositories.ts`, the project repositories query gets the same `refetchInterval` as the catalog query.
- [ ] **Step 4: Run them**, then the whole web gate: `loom job run -d "web tests+lint+typecheck" -- nix develop -c bash -c 'cd web && npm test && npm run lint && npm run typecheck'`. Expected: PASS, including the `i18n completeness` suite.
- [ ] **Step 5: Commit.** `git add web/src/api/repositories.ts web/src/utils/sourceRepo.ts web/src/utils/sourceRepo.test.ts web/src/components/repositories/MirrorStatusBadge.tsx web/src/components/repositories/RepositorySummary.tsx web/src/hooks/useRepositories.ts web/src/i18n/*.json && git commit -m "[ADEVT-24] Show mirror status on repository rows"`

### Task 7: E2E git fixture and spec

**Files:**
- Create: `test/e2e/fixtures/git/make-fixture.sh` (builds `/fixtures/weaver-e2e/web.git` with branches `main` and `feature`, tag `v1`, and `HEAD` → `main`; then runs `git update-server-info`)
- Create: `test/e2e/fixtures/git/gitconfig`, which holds `[url "http://github-stub:8090/git/"]` with `insteadOf = https://github.com/`
- Modify: `test/e2e/stubs/github/server.mjs` (serve `GET /git/<owner>/<repo>/<path>` as static files from `/fixtures/<owner>/<repo>.git/<path>`, 404 otherwise, refusing `..`)
- Modify: `docker-compose.e2e.yml`:
  - a one-shot `git-fixture` service (`image: alpine/git`, entrypoint `sh /fixture/make-fixture.sh`, volume `git-fixtures:/fixtures`);
  - `github-stub` depends on it with `service_completed_successfully` and mounts `git-fixtures:/fixtures:ro`;
  - `worker` gets `MIRROR_DIR: "/var/lib/weaver/mirrors"`, `MIRROR_POLL_INTERVAL: "2s"`, a `tmpfs: [/var/lib/weaver/mirrors]` entry and the volume `./test/e2e/fixtures/git/gitconfig:/etc/gitconfig:ro`;
  - `git-fixtures:` goes under `volumes`.
- Create: `test/e2e/tests/projects/repo-mirror.spec.ts`

- [ ] **Step 1: Write the spec**, `Repository mirror › a project-linked repository is mirrored`. It uses the `test/e2e/lib/api.ts` helpers: `createProject`, `createNamespaceRepository` with url `weaver-e2e/web`, and `assignProjectRepository`. It opens the project's Repositories page and expects `getByText('Mirrored', { exact: true })` to be visible within 30 s, with the row's `title` matching `/main @ [0-9a-f]{7} · 2 branches/`. Clean up with `deleteProject` and `deleteNamespaceRepository`. If another spec already registers `weaver-e2e/web` in the default namespace (URLs are unique per namespace), create the repository in a fresh namespace, the way `namespace-repositories.spec.ts` does.
- [ ] **Step 2: Run it.** Submit `loom job submit -d "e2e full" --lock e2e-stack -- make test-e2e` (a full-suite run; another worktree's run shares the stack name, hence the lock). Expected: the new spec PASSes, and the existing repository specs (`namespace-repositories`, `repositories`, `github-app`, `agent-session`) still PASS. If an existing spec breaks because the new badge text duplicates a locator, tighten that locator; don't rename the strings.
- [ ] **Step 3: Commit.** `git add test/e2e/fixtures/git test/e2e/stubs/github/server.mjs test/e2e/tests/projects/repo-mirror.spec.ts docker-compose.e2e.yml && git commit -m "[ADEVT-24] E2E: mirror a project-linked repository"`

### Task 8: Docs

**Files:**
- Modify: `docs/ARCHITECTURE.md` (Source repositories: mirrors, the on-disk contract, `repository.mirror`, the host policy and the `MIRROR_*` variables; add `repository.mirror` to the periodic task list at line 48)
- Modify: `api/internal/workers/CLAUDE.md`
- Modify: `MANUAL_INSTALL.md` (the `MIRROR_*` variables and the `repomirrors` volume), `RELEASE_NOTES.md` (upgrading starts mirroring project-linked repos, and `MIRROR_DIR=` opts out)
- Modify: `docs/superpowers/specs/2026-12-03-read-only-repo-mirror-design.md` (record the `status: "none"` / absent-on-work-items change from Global Constraints)

- [ ] **Step 1: Add the rule** to `api/internal/workers/CLAUDE.md`, in the rule shape: **Run `git` only through `api/internal/vcs/gitmirror`, and keep its runner's subcommand allow-list free of anything that writes to a remote.** A mirror that can push breaks the read-only promise silently. **Enforced** by `TestRunner_RejectsUnlistedSubcommands` (`api/internal/vcs/gitmirror/runner_test.go`).
- [ ] **Step 2: Write the ARCHITECTURE, install, release-note and spec changes.**
- [ ] **Step 3: Run the docs lint.** `loom job run -d "lint-docs" -- nix develop -c make lint-docs`. Expected: PASS. The lint checks that the test name and paths resolve.
- [ ] **Step 4: Commit.** `git add docs/ARCHITECTURE.md api/internal/workers/CLAUDE.md MANUAL_INSTALL.md RELEASE_NOTES.md docs/superpowers/specs/2026-12-03-read-only-repo-mirror-design.md && git commit -m "[ADEVT-24] Document repository mirrors"`

### Final gate

- [ ] `loom job run -d "make test" -- nix develop -c make test`. Expected: PASS (API, MCP, web, lint-docs, lint-ci).
- [ ] The E2E run from Task 7 is green on the final commit.
