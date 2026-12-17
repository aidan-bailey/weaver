# Send to GitHub Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A namespace owner or admin can send one branch of a GitHub repository's hosted copy to GitHub, as a fast-forward or a new branch, from the code page or a merged pull request, and see what will go and how it ended.

**Architecture:** The API computes a branch's state against GitHub's branch as last synced (new reads in the mirror reader), and records a send request in a new table after checking it. A worker task claims requests and pushes the confirmed commit through a new push-only git runner in `gitmirror`, then records the outcome. The web reads the state route, shows a dialog, and polls while a send runs.

**Tech Stack:** Go (chi, database/sql, zerolog), real `git` through `api/internal/vcs/gitmirror`, Postgres migrations, React with TanStack Query and i18next, Playwright E2E against the GitHub stand-in.

**Spec:** `docs/superpowers/specs/2026-12-17-send-to-github-design.md`. Read it with each task: it holds the tables of states, refusals, failure keys and texts that the tasks cite by section.

## Global Constraints

- **The promise, verbatim:** *Weaver writes to an upstream only when a namespace owner or admin presses Send to GitHub: one branch, the commit they confirmed, as a fast-forward or a new branch, never a force, a deletion or a tag.*
- **`allowedSubcommands` (the fetcher's list) stays at its eleven entries**, and `TestRunner_AllowsListedSubcommands` and `TestRunner_RejectsUnlistedSubcommands` stay untouched and green. The copy's `no-push://` push URL (`pushURL` in `gitmirror.go`) is never read, changed or removed.
- **The only push argv, ever:** `git push --porcelain <url> <commit>:refs/heads/<branch>`. No `--force`, `--force-with-lease`, `--delete`, `--mirror`, `--all`, `--tags`, `--follow-tags`, `--prune`, and no `+` in the refspec.
- **A credential never reaches argv, a log line, a stored error or `detail`, or a config file on disk.** The token goes only into `http.extraHeader` through `GIT_CONFIG_*`, and everything git prints passes through `scrub`.
- **Only a browser session may send:** `AuthInfo.KeyType == ""`. A `wvk_` user key and a system key are refused with 403 `send_requires_sign_in`, and `may_send` is false for them.
- **Who may send:** a system admin, or an owner or admin of the repository's namespace (`model.NamespaceRoleOwner`, `model.NamespaceRoleAdmin`). Who may read the state: anyone `resolveRepoAccess` lets read the repository.
- **Run git only through `api/internal/vcs/gitmirror`.** The service and the worker call its methods; neither builds a git command.
- **Error keys are new, stable snake_case, exactly as spec section 8 lists them**, and each gets `errors.<key>` in all nine files `web/src/i18n/{ar,de,en,es,fr,ja,ko,pt,zh}.json` with the English text of section 8. Edit locale files line by line; never reserialize one. A translated value equal to the English fails `i18n.test.ts` unless its key is in `SAME_VALUE_ALLOWED`.
- **Serialize through response structs that name their fields.** Never encode `model.SourceRepo`.
- **`api/CLAUDE.md` and `web/CLAUDE.md` have under 5 bytes of headroom:** add nothing to either. `api/internal/workers/CLAUDE.md` has room, but no line may pass 1,200 bytes (its longest is 1,102).
- **Times are UTC in the database and the API.**
- **No `Co-Authored-By` trailer.** Prefix every commit `[ADEVT-1406]`. Stage by path; never `git add -A` or `git commit -a`.
- **Toolchain on this machine:** mise is not installed. Run Go, make and npm through `nix develop -c`, and every build or test through loom's queue in the foreground, for example `loom job run --mem 3 -d "gitmirror send tests" -- nix develop -c sh -c 'cd api && go test ./internal/vcs/gitmirror/ -run TestSend -race'`. The commands below give the part after `sh -c`. `make test-db` runs alone, never beside another test job. E2E runs take `--lock weaver-e2e --mem 4` and `--workers=2`.
- **New or changed SQL is proved against real Postgres** with `scripts/pg-scratch.sh` and `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).

## Rulings made while planning (the spec was amended to match on 2026-12-17)

1. **The worker task runs every 15 seconds, not 5.** `Scheduler.execute` logs twice and writes a server-log row on every run; 15 s matches the fastest existing tasks.
2. **The state route answers 200 with only `blocked` set when the repository is not a GitHub one or its copy is not synced:** `commit`, `upstream_commit` and `relation` are null, `ahead` and `behind` 0, `commits` `[]`. With hosting off it answers as the code routes do (503 `mirror_unavailable`).
3. **A lease is identified by the row's `attempts` value**, so the table needs no token column: a result is recorded only where `state = 'sending' AND attempts = <the value the claim returned>`.

## Review Focus

1. **Two presses at once, or two admins in two tabs.** Expected: one send is recorded and the other press gets 409 `send_in_progress`; GitHub receives one push. Pinned in Task 3 (the unique index, on Postgres) and Task 5 (the route).
2. **A branch name that is not a plain word:** `feature/retry-floor`, and hostile ones (`+main`, `main:refs/tags/x`, `-f`, a name with a space). Expected: the first works end to end; the others are refused before git starts. Pinned in Tasks 1, 2 and 5.
3. **GitHub's refusal text holds the token** (a proxy or hook that echoes the request). Expected: neither the returned error nor the stored `detail` contains it, raw or base64. Pinned in Tasks 2 and 6.
4. **The worker stops in the middle of a push.** Expected: the row is claimed again after its lease, finds GitHub already at the commit and ends `sent`; a row abandoned three times ends `failed` with `send_failed`, never stuck in `sending`. Pinned in Tasks 2, 3 and 6.
5. **A repository whose copy never synced, or hosting switched off.** Expected: the code page shows no error and no button that fails; the state route answers per ruling 2. Pinned in Tasks 4, 5 and 7.

---

### Task 1: The reader's reads for a branch's state

**Files:**
- Create: `api/internal/vcs/gitmirror/reader_send.go`, `api/internal/vcs/gitmirror/reader_send_test.go`
- Read first: `docs/claude/adding-a-mirror-read.md`, `api/internal/vcs/gitmirror/reader_compare.go` (the pattern: `commitsTarget`, `runner.run`, `gitUnknownCommit`, the `rev-list --format` parse in `Commits`)

**Interfaces:**
- Produces:

```go
// BranchTips returns the commit of Weaver's branch (refs/heads/<branch>) and of
// upstream's as last synced (refs/upstream/heads/<branch>); each is "" when the
// ref is missing. Never a tag. The error wraps ErrInvalidRef or ErrMirrorMissing.
func (r *Reader) BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error)

// AheadBehind counts the commits reachable from local and not from upstream
// (ahead) and the reverse (behind). Both are full object IDs.
func (r *Reader) AheadBehind(ctx context.Context, repoID uuid.UUID, upstream, local string) (ahead, behind int, err error)

// NewBranchCommits lists the commits reachable from head and from none of
// upstream's branches (refs/upstream/heads/*), newest first and capped as
// Commits is, with their full count.
func (r *Reader) NewBranchCommits(ctx context.Context, repoID uuid.UUID, head string) (model.CodeCommitList, int, error)

// HasLayout reports whether the repository's mirror is in the fork layout.
func (r *Reader) HasLayout(repoID uuid.UUID) bool
```

- [ ] **Step 1: Write the failing tests** in `reader_send_test.go`, over a real mirror built the way `reader_compare_test.go` builds one (a `file://` upstream fetched with `Mirror.Fetch`, then commits pushed or written to `refs/heads/*`):

```go
func TestReader_BranchTips(t *testing.T)
// main synced and untouched: local == upstream, both 40 hex.
// a branch only in Weaver ("topic"): upstream == "".
// a branch only upstream that Weaver deleted: local == "".
// "feature/retry-floor" resolves (a slash in the name).
// a tag named "v1" and no branch "v1": both "" (never reads refs/tags).
// "+main", "-f", "a b", "main:refs/tags/x": the error wraps ErrInvalidRef.
//   ("+main" passes ValidateRef today, so BranchTips refuses a leading '+' itself.)

func TestReader_AheadBehind(t *testing.T)
// local two commits past upstream: (2, 0). The reverse: (0, 2).
// one commit each side of a fork: (1, 1). Equal: (0, 0).
// a commit the mirror lacks: the error wraps ErrRefNotFound.
// a short hash: the error wraps ErrInvalidRef.

func TestReader_NewBranchCommits(t *testing.T)
// a branch two commits past upstream's main: two commits, newest first, count 2.
// a branch pointing at a commit upstream has: empty list, count 0.
// a mirror with no refs/upstream/heads/* at all: every commit of head.

func TestReader_HasLayout(t *testing.T) // true for a fetched mirror, false for a missing one
```

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/vcs/gitmirror/ -run 'TestReader_(BranchTips|AheadBehind|NewBranchCommits|HasLayout)' -race`. Expected: a compile error naming the four methods.
- [ ] **Step 3: Implement the four methods.** `BranchTips` validates with `ValidateRef` plus the leading-`+` refusal and reads both refs with `revParseCommit`. `AheadBehind` runs `rev-list --left-right --count --end-of-options <upstream>...<local>` (git prints the upstream-side count first). `NewBranchCommits` runs `rev-list` twice with `--not --glob=refs/upstream/heads/* --not` placed before `--end-of-options`: once with `--count`, once with `Commits`' format and cap. Use only subcommands already in `readAllowed`.
- [ ] **Step 4: Run the package's reader tests.** `cd api && go test ./internal/vcs/gitmirror/ -run 'TestReader|TestReadRunner' -race`. Expected: PASS, including `TestReader_RejectsUnlistedSubcommands`.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Mirror reader: a branch's tip in Weaver and upstream, ahead and behind, and the commits a new branch would add`.

---

### Task 2: The push-only runner and `Mirror.Send`

**Files:**
- Create: `api/internal/vcs/gitmirror/send.go`, `api/internal/vcs/gitmirror/send_test.go`
- Modify: `api/internal/vcs/gitmirror/gitmirror.go` (the package comment; `Mirror` gains its push runner in `New`), `api/internal/vcs/gitmirror/runner.go` (the comment on `allowedSubcommands` only), `api/internal/workers/CLAUDE.md` (the git rule)
- Read first: spec sections 4 and 5; `runner.go` (`run`, `env`, `scrub`, `classify`); `gitmirror.go` (`fetchRefs`, `hostCheck`); `follow.go` (`applyFollow`'s `update-ref` with the old value, `exitCode`, the `merge-base --is-ancestor` call)

**Interfaces:**
- Produces:

```go
// SendRequest is one confirmed send of a branch to the upstream.
type SendRequest struct {
	Branch           string // Weaver's branch, and the branch on the upstream
	Commit           string // the commit confirmed, a full object ID
	ExpectedUpstream string // upstream's tip as confirmed; "" for a branch upstream lacks
}

var (
	ErrSendBranchMoved   = errors.New("branch moved since the send was confirmed")
	ErrSendUpstreamMoved = errors.New("upstream branch moved since the send was confirmed")
	ErrSendNoWriteAccess = errors.New("credential cannot write to the upstream")
)

// SendRejectedError is the upstream refusing the ref: a protected branch, a
// ruleset, a hook. Detail is the upstream's "remote:" lines, scrubbed of the
// token, without control characters, at most MaxSendDetail characters.
type SendRejectedError struct {
	Protected bool
	Detail    string
}

const MaxSendDetail = 500

// Send pushes req.Commit to refs/heads/<req.Branch> of dir's upstream. See
// spec section 5, steps 2 to 6. An upstream already at req.Commit counts as
// sent. A failure before the push comes back as the fetch runner's errors do
// (vcs.ErrAuth, vcs.ErrNotFound, ErrHostBlocked, ErrTimeout).
func (m *Mirror) Send(ctx context.Context, dir, token string, req SendRequest) error

// pushArgs builds the one argv a send may run, or refuses the input.
func pushArgs(url, branch, commit string) ([]string, error)
```

- [ ] **Step 1: Write the failing tests** in `send_test.go`, with real git and `file://` upstreams (`Options{AllowFileProtocol: true}`), as `follow_test.go` sets them up:

```go
func TestPushRunner_RejectsEverythingButPush(t *testing.T)
// "fetch", "send-pack", "receive-pack", "remote", "config", "update-ref", "": ErrSubcommandNotAllowed.

func TestPushArgs(t *testing.T)
// ("file:///u.git", "main", "<40 hex>") == []string{"push", "--porcelain", "file:///u.git", "<40 hex>:refs/heads/main"}
// branch "feature/retry-floor" is accepted.
// branch "+main", "main:refs/tags/x", "-f", "a b", "": refused.
// commit "abc123", "HEAD", "<40 hex> ", "+<40 hex>": refused.
// no element of the result starts with "--force", "--delete", "--mirror", "--all", "--tags", "--prune" or "+".

func TestSend_FastForward(t *testing.T)   // upstream main at A, Weaver main at C: after Send upstream main == C,
                                          // refs/upstream/heads/main == C, and `git config remote.origin.pushurl` is still pushURL.
func TestSend_NewBranch(t *testing.T)     // ExpectedUpstream "": the branch exists upstream at Commit afterwards.
func TestSend_SendsTheCommitNotTheBranch(t *testing.T) // Weaver's branch moved on to D after the request for C: upstream gets C.
func TestSend_BranchRewound(t *testing.T) // Commit is no longer the tip nor an ancestor of it: ErrSendBranchMoved, upstream unchanged.
func TestSend_UpstreamMoved(t *testing.T) // upstream moved to X (even one the push would fast-forward): ErrSendUpstreamMoved, upstream unchanged.
                                          // Also: ExpectedUpstream "" but the branch now exists; and ExpectedUpstream set but the branch is gone.
func TestSend_AlreadyThere(t *testing.T)  // upstream already at Commit: nil, no push, refs/upstream/heads/<b> == Commit.
func TestSend_Diverged(t *testing.T)      // ExpectedUpstream matches but Commit is not its descendant: git refuses, ErrSendUpstreamMoved, upstream unchanged.
func TestSend_Rejected(t *testing.T)      // a non-bare upstream with the target branch checked out (git answers
                                          // "[remote rejected] ... (branch is currently checked out)"): a *SendRejectedError,
                                          // Protected false, Detail holding "refusing to update checked out branch"; upstream unchanged.
                                          // (A hook on a file:// upstream is no use here: the pusher's environment, with
                                          // core.hooksPath=/dev/null, reaches the local receive-pack. Hook texts are covered below.)
func TestSendDetail(t *testing.T)         // from stderr with "remote: error: GH006: Protected branch update failed", other
                                          // lines and progress noise: only the remote lines, without the "remote: " prefix.
                                          // The token and its base64 in a remote line: neither is in the result.
                                          // Control characters (\x1b, \r) removed; 2,000 characters of remote text cut to MaxSendDetail.
func TestSend_HostBlocked(t *testing.T)   // with hostCheck returning ErrHostBlocked: that error, and no push process ran.
func TestSend_TokenNeverInArgvOrError(t *testing.T) // a fake git on GitPath records its argv and env and fails echoing them:
                                          // the token is in no argv, only in GIT_CONFIG_VALUE_n, and not in the returned error.
func TestClassifyPush(t *testing.T)
// "! <c>:refs/heads/main [rejected] (fetch first)" and "(non-fast-forward)": ErrSendUpstreamMoved.
// "! ... [remote rejected] (protected branch hook declined)", and any rejection whose stderr holds
//   "GH006" or "protected branch": SendRejectedError{Protected: true}.
// "! ... [remote rejected] (push declined due to repository rule violations)": SendRejectedError{Protected: false}.
// stderr "The requested URL returned error: 403" or "remote: Permission to o/r.git denied to x": ErrSendNoWriteAccess.
// anything else: a plain error, none of the above.
```

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/vcs/gitmirror/ -run 'TestPush|TestSend|TestClassifyPush' -race`. Expected: compile errors.
- [ ] **Step 3: Implement `send.go`.** A second runner type with its own allow-list (`pushAllowed`, exactly `push`), whose environment is the fetcher's entries plus `core.hooksPath=/dev/null` and `pack.windowMemory=32m`, and whose `run` returns stdout and stderr so a refusal can be classified. `Send` in order: validate; read `refs/heads/<branch>` and refuse with `ErrSendBranchMoved` unless `Commit` is the tip or an ancestor of it; read the effective URL with `ls-remote --get-url origin`, pass it through `m.hostCheck` and pin it (skipped for `file://` under `allowFile`, as `fetchRefs` does); `ls-remote <url> refs/heads/<branch>` through the fetch runner with the token and pin; compare with `ExpectedUpstream`; push; then `update-ref refs/upstream/heads/<branch> <Commit> <ExpectedUpstream or all zeros>` through the fetch runner, logging and ignoring a failure of that last step.
- [ ] **Step 4: Reword the two comments and the rule.** The package comment in `gitmirror.go` and the comment on `allowedSubcommands` say the new promise: the fetcher still starts nothing that writes to a remote, and `Send` is the one place a write to a remote starts. In `api/internal/workers/CLAUDE.md` the git rule becomes: run `git` only through `gitmirror`; keep `allowedSubcommands` free of anything that writes to a remote; the push-only runner is the one place such a write may start, in the one argv `pushArgs` builds; **Enforced** by the existing three tests plus `TestPushRunner_RejectsEverythingButPush` and `TestPushArgs`. Split it into two bullets if one line would pass 1,200 bytes.
- [ ] **Step 5: Run the package and the docs lint.** `cd api && go test ./internal/vcs/gitmirror/ -race` then `make lint-docs`. Expected: PASS; `TestRunner_AllowsListedSubcommands` still asserts eleven.
- [ ] **Step 6: Commit.** `[ADEVT-1406] gitmirror: a push-only runner and Mirror.Send, the one place Weaver writes to an upstream`.

---

### Task 3: The record of sends

**Files:**
- Create: `api/internal/database/migrations/000117_repository_sends.up.sql` and `.down.sql` (check `ls api/internal/database/migrations | tail -2` first and take the next number if 000117 is taken), `api/internal/model/repo_send.go`, `api/internal/repository/repo_send.go`, `api/internal/repository/repo_send_test.go`, `api/internal/repository/repo_send_db_test.go`
- Read first: spec section 3; `api/internal/database/CLAUDE.md`; `api/internal/repository/loom_setup.go` and `loom_setup_db_test.go` (the pattern, and how a `TestDB_` test opens its database); `api/internal/repository/item_check.go` lines 45-65 (the one `FOR UPDATE SKIP LOCKED` in the tree)

**Interfaces:**
- Produces:

```go
// package model
const (
	RepoSendPending = "pending"
	RepoSendSending = "sending"
	RepoSendSent    = "sent"
	RepoSendFailed  = "failed"

	RepoSendMaxAttempts = 3

	SendRelationNew      = "new"
	SendRelationAhead    = "ahead"
	SendRelationSame     = "same"
	SendRelationBehind   = "behind"
	SendRelationDiverged = "diverged"
)

// The send error keys, one constant per key of spec section 8, named
// SendErr<CamelCase of the key without "send_">: SendErrRequiresSignIn =
// "send_requires_sign_in", SendErrProviderUnsupported, SendErrNotSynced,
// SendErrNoCredential, SendErrInProgress, SendErrBranchMoved,
// SendErrUpstreamMoved, SendErrDiverged, SendErrNothingToSend,
// SendErrBranchNotFound, SendErrNoWriteAccess, SendErrBranchProtected,
// SendErrRefused, SendErrTimeout, SendErrFailed.

// RepoSend is one request to send a branch to its upstream, and its outcome.
type RepoSend struct {
	ID               uuid.UUID
	RepositoryID     uuid.UUID
	Branch           string
	Commit           string
	ExpectedUpstream *string
	State            string
	ErrorKey         *string
	Detail           string
	RequestedBy      *uuid.UUID
	RequestedByName  string // the requester's display name; "" once the user is gone. Set by Latest only.
	RequestedAt      time.Time
	StartedAt        *time.Time
	FinishedAt       *time.Time
	Attempts         int
}

// package repository
func NewRepoSendRepository(db *sql.DB) *RepoSendRepository
// Create inserts a pending send. A send of the same branch already pending or
// sending makes it return an error wrapping model.ErrConflict.
func (r *RepoSendRepository) Create(ctx context.Context, s *model.RepoSend) error
// Latest returns the branch's most recently requested send, or model.ErrNotFound.
func (r *RepoSendRepository) Latest(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
// Claim fails every sending row whose lease expired with RepoSendMaxAttempts
// claims behind it (send_failed), then takes the oldest row that is pending,
// or sending with an expired lease, for lease. nil, nil when there is none.
func (r *RepoSendRepository) Claim(ctx context.Context, lease time.Duration) (*model.RepoSend, error)
// Finish records a claimed send's outcome. model.ErrNotFound when the claim
// was lost (the row is no longer sending with these attempts).
func (r *RepoSendRepository) Finish(ctx context.Context, id uuid.UUID, attempts int, state string, errorKey *string, detail string) error
```

- [ ] **Step 1: Write the migration.** Columns as spec section 3, with `id` defaulting to `gen_random_uuid()`, `state` checked against the four values, `attempts` default 0, `requested_at` default `now()`, `detail` default `''`. The partial unique index: `CREATE UNIQUE INDEX repository_sends_one_active ON repository_sends (repository_id, branch) WHERE state IN ('pending', 'sending')`. A second index on `(repository_id, branch, requested_at DESC)` for `Latest`. The down file drops the table.
- [ ] **Step 2: Write the failing tests.** In `repo_send_test.go`, the query-text tests the package's other files have. In `repo_send_db_test.go`:

```go
func TestDB_RepoSend_OneActivePerBranch(t *testing.T)
// Create(main) ok; Create(main) again wraps model.ErrConflict; Create(topic) ok.
// After Finish(main, sent): Create(main) ok again.
func TestDB_RepoSend_Claim(t *testing.T)
// With one pending row: Claim returns it with State sending, Attempts 1, StartedAt set.
// A second Claim at once: nil, nil (the lease holds).
// With lease_until set in the past: Claim returns it again with Attempts 2.
// With lease_until in the past and attempts 3: Claim returns nil and the row is failed, error_key send_failed, finished_at set.
// The oldest pending row is claimed first.
func TestDB_RepoSend_FinishNeedsTheClaim(t *testing.T)
// Finish with the claimed attempts: recorded, finished_at set.
// Finish with attempts-1 (a claim that was lost): model.ErrNotFound, the row unchanged.
func TestDB_RepoSend_LatestCarriesTheRequester(t *testing.T)
// Latest returns the newest of two rows, with RequestedByName; after the user row is deleted, RequestedBy nil and the name "".
```

- [ ] **Step 3: Run and see them fail.** `cd api && go test ./internal/repository/ -run RepoSend -race` (compile error). The `TestDB_` tests run in Step 6.
- [ ] **Step 4: Implement the model and the repository.** `Claim` is two statements: the abandon `UPDATE`, then `UPDATE repository_sends SET … WHERE id = (SELECT id FROM repository_sends WHERE state = 'pending' OR (state = 'sending' AND lease_until < now()) ORDER BY requested_at LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING <the row's own columns>`. `Latest` left-joins `users` for the display name, with the user's soft-delete filter in the `ON` clause if `users` has one.
- [ ] **Step 5: Prove the SQL on Postgres.** Run each of the four statements through `scripts/pg-scratch.sh` with `PREPARE`, as `docs/claude/checking-sql-against-postgres.md` shows, and confirm all 117 migrations apply.
- [ ] **Step 6: Run the tests.** `cd api && go test ./internal/repository/ ./internal/database/ -race`, then alone `make test-db`. Expected: PASS, including `TestMigrations_NoTwoShareAVersion` and the four `TestDB_RepoSend_*`.
- [ ] **Step 7: Commit.** `[ADEVT-1406] repository_sends: the record of each send, one active per branch, claimed under a lease`.

---

### Task 4: `RepoSendService`: the state and the request

**Files:**
- Create: `api/internal/service/repo_send.go`, `api/internal/service/repo_send_test.go`
- Read first: spec sections 1 and 2; `api/internal/service/repo_code.go` (`RepoCodeDeps`, `mirrorReady`, `mapRepoCodeError`), `api/internal/service/repo_access.go` (`resolveRepoAccess`), `api/internal/workers/repo_credentials.go` (`Resolve`, whose order the credential check mirrors)

**Interfaces:**
- Consumes: Task 1's four reader methods and the existing `Reader.Exists` and `Reader.Commits`; Task 3's `RepoSendRepository.Create` and `Latest`, `model.RepoSend`, the relation and error-key constants.
- Produces:

```go
type RepoSendReader interface {
	Exists(repoID uuid.UUID) bool
	HasLayout(repoID uuid.UUID) bool
	BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error)
	AheadBehind(ctx context.Context, repoID uuid.UUID, upstream, local string) (ahead, behind int, err error)
	Commits(ctx context.Context, repoID uuid.UUID, base, head string) (model.CodeCommitList, error)
	NewBranchCommits(ctx context.Context, repoID uuid.UUID, head string) (model.CodeCommitList, int, error)
}
type RepoSendStore interface {
	Create(ctx context.Context, s *model.RepoSend) error
	Latest(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
}
// RepoSendInstallations finds a namespace's active granted GitHub App
// installation for an owner (*repository.GitHubInstallationRepository).
type RepoSendInstallations interface {
	FindActiveGrantedInstallation(ctx context.Context, namespaceID uuid.UUID, owner string) (*model.GitHubInstallation, error)
}
type RepoSendDeps struct {
	Repos            RepoCodeRepos
	NamespaceMembers RepoCodeNamespaceMembers
	ProjectAccess    RepoCodeProjectAccess
	Mirrors          RepoCodeMirrors
	Reader           RepoSendReader        // nil with hosting off
	Sends            RepoSendStore
	Installations    RepoSendInstallations // nil unless the GitHub App is configured
}
func NewRepoSendService(d RepoSendDeps) *RepoSendService

const repoSendMaxCommits = 50

// RepoSendState is spec section 2's GET answer. Commit, UpstreamCommit and
// Relation are "" where the answer has null.
type RepoSendState struct {
	Branch           string
	Commit           string
	UpstreamCommit   string
	Relation         string
	Ahead, Behind    int
	Commits          []model.CodeCommit
	CommitsTruncated bool
	SyncedAt         *time.Time
	MaySend          bool
	Blocked          string // an error key, or ""
	Send             *model.RepoSend
}
func (s *RepoSendService) State(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, branch string) (*RepoSendState, error)

type RepoSendInput struct {
	Branch         string
	Commit         string
	UpstreamCommit *string
}
func (s *RepoSendService) Request(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, in RepoSendInput) (*model.RepoSend, error)
```

- [ ] **Step 1: Write the failing tests** in `repo_send_test.go` with in-package mocks:

```go
func TestRepoSend_State_Relations(t *testing.T)
// One row per relation of spec section 1, from mocked tips and counts:
// upstream "" -> new (commits from NewBranchCommits, Ahead its count); L == U -> same;
// (2,0) -> ahead (commits from Commits(U, L)); (0,2) -> behind; (1,1) -> diverged.
// 60 commits ahead: len(Commits) == 50, CommitsTruncated true, Ahead 60.
func TestRepoSend_State_Blocked(t *testing.T)
// In spec order, the first that applies wins: a generic-provider repository -> send_provider_unsupported
// (and Commit "", Relation "", Commits empty, per ruling 2); no mirror row, LastSyncedAt nil, the directory
// missing, or HasLayout false -> send_not_synced (same empty shape); no token and no installation -> send_no_credential;
// latest send pending or sending -> send_in_progress; diverged -> send_diverged; same and behind -> send_nothing_to_send;
// ahead and new with a token -> "".
// An installation makes send_no_credential go away only when Installations is set and finds one for vcs.GitHubOwner(repo.URL).
func TestRepoSend_State_MaySend(t *testing.T)
// namespace owner, namespace admin, system admin with a JWT: true.
// namespace member, a project member who is no namespace member: false.
// a namespace owner's user API key (KeyType "user"): false.
func TestRepoSend_State_Access(t *testing.T)
// a caller resolveRepoAccess refuses, and a system key: model.ErrNotFound with no key.
// Reader nil: the error wraps model.ErrUnavailable with key mirror_unavailable.
// a branch Weaver lacks (local ""): model.ErrNotFound keyed send_branch_not_found.
// a malformed branch: model.ErrValidation.
func TestRepoSend_Request_Refusals(t *testing.T)
// Each row of spec section 2's POST table, in order, each asserting the sentinel and the key, and that Create was not called:
// user key -> ErrForbidden send_requires_sign_in (checked before anything is loaded);
// namespace member -> ErrForbidden; a non-reader -> ErrNotFound;
// then send_provider_unsupported, send_not_synced, send_no_credential, send_in_progress (the latest send is pending),
// send_branch_moved (L != in.Commit), send_upstream_moved (U != in.UpstreamCommit, including nil vs a commit),
// send_diverged, send_nothing_to_send: all ErrConflict.
// A commit that is not 40 lowercase hex, an upstream commit likewise: ErrValidation.
func TestRepoSend_Request_Creates(t *testing.T)
// ahead: Create receives Branch, Commit, ExpectedUpstream == U, RequestedBy == info.UserID, State pending.
// new: ExpectedUpstream nil.
// Create returning model.ErrConflict (the race the index catches): ErrConflict keyed send_in_progress.
```

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/service/ -run TestRepoSend -race`.
- [ ] **Step 3: Implement the service.** One private function computes the state for a loaded repository, and both `State` and `Request` use it, so the two can never disagree about a relation or a block. Keyed errors through `model.NewKeyedError` with the English texts of spec section 8.
- [ ] **Step 4: Run the package.** `cd api && go test ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] RepoSendService: a branch's state against GitHub, and the checked request to send it`.

---

### Task 5: The two routes

**Files:**
- Create: `api/internal/handler/repo_send.go`, `api/internal/handler/repo_send_test.go`
- Modify: `api/cmd/server/main.go` (construct the service beside `repoCodeService`, near line 402; routes beside `r.Get("/branches", …)`, near line 1051)
- Read first: `api/internal/handler/repo_code.go` (`begin`, `handleRepoCodeError`, `repoCodeCommitJSON`, `repoCodeTime`), `api/internal/handler/response.go`

**Interfaces:**
- Consumes: Task 4's `RepoSendService`, `RepoSendState`, `RepoSendInput`.
- Produces: `GET` and `POST /api/v1/repositories/{repoId}/send`, with the JSON of spec section 2. The send object:

```go
type repoSendJSON struct {
	ID          string            `json:"id"`
	State       string            `json:"state"`
	Commit      string            `json:"commit"`
	ErrorKey    *string           `json:"error_key"`
	Detail      *string           `json:"detail,omitempty"` // only for a caller who may send, and only when not empty
	RequestedBy *repoSendUserJSON `json:"requested_by"`     // {id, display_name}; null once the user is gone
	RequestedAt string            `json:"requested_at"`
	FinishedAt  *string           `json:"finished_at"`
}
```

- [ ] **Step 1: Write the failing tests** in `repo_send_test.go`, through a chi router with the real service over mocks (as `repo_code_test.go` wires `RepoCodeHandler`):

```go
func TestRepoSend_GetState(t *testing.T)
// 200 for ahead: every field of spec section 2's example present with its JSON name; commits in repoCodeCommitJSON's shape.
// new: "upstream_commit": null. Blocked by provider: "commit": null, "relation": null, "commits": [].
// "send": null with no send; with one, the object above.
// "detail" present for a namespace admin on a failed send that has one, absent for a plain member.
// ?branch missing: 400. An unknown repository and a malformed id: 404 "repository not found".
// A branch Weaver lacks: 404 with error_key send_branch_not_found. Hosting off: 503 mirror_unavailable.
func TestRepoSend_Post(t *testing.T)
// 202 with the send object for a namespace admin's JWT, and Create called once.
// A second POST while the first is pending: 409 send_in_progress.
// A user API key of that same admin: 403 send_requires_sign_in, Create not called.
// A project member who is not a namespace owner or admin: 403. A stranger: 404.
// Stale commit: 409 send_branch_moved. Stale upstream_commit: 409 send_upstream_moved.
// Diverged: 409 send_diverged. Same: 409 send_nothing_to_send.
// branch "+main" and commit "abc": 400. A body that is not JSON: 400.
```

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/handler/ -run TestRepoSend -race`.
- [ ] **Step 3: Implement the handler and wire it.** Its error writer is `handleRepoCodeError`'s cases plus `model.ErrForbidden` → 403 through `writeErrorFromService`; do not change `handleRepoCodeError` itself. In `main.go`: `Reader` is the same `mirrorReader` the code service gets, set only inside `if mirrorCfg.Enabled()`; `Installations` is `repository.NewGitHubInstallationRepository(db)`, set only where the GitHub App is configured (beside `githubAppDeps`); both stay nil interfaces otherwise, never typed nils.
- [ ] **Step 4: Run handler, service and a build.** `cd api && go build ./... && go vet ./... && go test ./internal/handler/ ./internal/service/ -race`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Routes: GET and POST /repositories/{repoId}/send`.

---

### Task 6: The worker task

**Files:**
- Create: `api/internal/workers/repo_send.go`, `api/internal/workers/repo_send_test.go`
- Modify: `api/cmd/worker/main.go` (inside `if mirrorCfg.Enabled()`, beside `mirrorTask`; and its `Shutdown` beside `mirrorTask.Shutdown()`)
- Read first: spec section 5; `api/internal/workers/repo_mirror.go` (`Run`, `start`, `claimNext`, `sync`, `Shutdown`, `mirrorErrorKey`) and its tests' fakes

**Interfaces:**
- Consumes: Task 2's `gitmirror.SendRequest`, `Mirror.Send` and its errors; Task 3's `Claim`, `Finish`, the state and key constants; the existing `credentialResolver`, `CredentialError`, `(*repository.RepoMirrorRepository).RequestSync`, `(*repository.SourceRepoRepository).GetByID`.
- Produces:

```go
type SendConfig struct {
	Dir         string        // MIRROR_DIR
	Timeout     time.Duration // one push; the sync's FetchTimeout
	Concurrency int           // pushes at once
}
func NewSendTask(store sendStore, repos sendRepos, git sendGit, creds credentialResolver, syncs sendSyncer, cfg SendConfig, logger zerolog.Logger) *SendTask
// Run claims sends for every free pool slot and returns without waiting for them.
func (t *SendTask) Run(ctx context.Context) error
// Shutdown cancels the running pushes and waits. A cancelled send records nothing; its lease expires.
func (t *SendTask) Shutdown()
// sendErrorKey names a failed send: the key to store and, for a refusal by the upstream, its detail.
func sendErrorKey(err error) (key, detail string)
```

The four small interfaces (`sendStore`, `sendRepos`, `sendGit`, `sendSyncer`) are declared in this file, as `mirrorStore` and `mirrorGit` are.

- [ ] **Step 1: Write the failing tests** in `repo_send_test.go` with fakes:

```go
func TestSendErrorKey(t *testing.T)
// One row per line of spec section 5's failure table:
// &CredentialError{Key: "repo_app_unavailable"} -> that key; vcs.ErrAuth -> repo_auth_failed;
// gitmirror.ErrSendNoWriteAccess -> send_no_write_access; ErrSendUpstreamMoved -> send_upstream_moved;
// ErrSendBranchMoved -> send_branch_moved; &SendRejectedError{Protected: true, Detail: "x"} -> (send_branch_protected, "x");
// Protected false -> (send_refused, "x"); gitmirror.ErrTimeout -> send_timeout; gitmirror.ErrHostBlocked -> mirror_host_blocked;
// vcs.ErrNotFound -> repo_not_found; errors.New("boom") -> send_failed. detail is "" for all but the two rejections.
func TestSendTask_Sent(t *testing.T)
// One claimed row: git.Send got dir "<Dir>/<repo id>.git", the resolved token and the row's branch, commit and expected upstream
// ("" for nil); Finish(id, attempts, sent, nil, ""); RequestSync(repo id) called once.
func TestSendTask_NoCredential(t *testing.T)      // Resolve returns "": Finish(failed, send_no_credential); git.Send not called.
func TestSendTask_NotGitHub(t *testing.T)         // a generic repository: Finish(failed, send_provider_unsupported); git.Send not called.
func TestSendTask_RepositoryGone(t *testing.T)    // GetByID returns model.ErrNotFound: Finish(failed, repo_not_found).
func TestSendTask_UpstreamMovedRequestsASync(t *testing.T) // Finish(failed, send_upstream_moved) and RequestSync called.
func TestSendTask_RejectionKeepsDetail(t *testing.T)       // Finish(failed, send_refused, detail).
func TestSendTask_RunDoesNotWait(t *testing.T)    // git.Send blocks on a channel: Run returns within 1 s; after release, Finish is recorded.
func TestSendTask_PoolIsBounded(t *testing.T)     // Concurrency 2 and three pending rows: at most two Sends run at once, and the third starts when one ends.
func TestSendTask_ShutdownRecordsNothing(t *testing.T) // Shutdown during a blocked Send: its context is cancelled, Finish is never called.
func TestSendTask_LostClaimIsNotAnError(t *testing.T)  // Finish returns model.ErrNotFound: logged, the pool goes on to the next row.
func TestSendTask_PushTimeout(t *testing.T)       // a Send that outlives cfg.Timeout: Finish(failed, send_timeout).
```

- [ ] **Step 2: Run and see them fail.** `cd api && go test ./internal/workers/ -run 'TestSend' -race`.
- [ ] **Step 3: Implement `SendTask`** on `MirrorTask`'s shape: `slots`, a base context cancelled by `Shutdown`, a pool goroutine that keeps its slot and claims the next row until none is due. The lease passed to `Claim` is `cfg.Timeout + time.Minute`. The result is recorded with the base context, not the push's, so a push that timed out is still recorded.
- [ ] **Step 4: Wire it in `api/cmd/worker/main.go`:**

```go
sendTask = workers.NewSendTask(
	repository.NewRepoSendRepository(db), sourceRepoRepo, gitmirror.New(gitmirror.Options{}), repoSyncer.Credentials(),
	repository.NewRepoMirrorRepository(db),
	workers.SendConfig{Dir: mirrorCfg.Dir, Timeout: mirrorCfg.FetchTimeout, Concurrency: 2}, log.Logger)
scheduler.Add(workers.PeriodicTask{Name: "repository.sends", Interval: 15 * time.Second, Fn: sendTask.Run})
```

with `var sendTask *workers.SendTask` declared beside `mirrorTask`, and `if sendTask != nil { sendTask.Shutdown() }` beside the mirror task's shutdown.
- [ ] **Step 5: Run the package and a build.** `cd api && go build ./... && go vet ./... && go test ./internal/workers/ -race`. Expected: PASS.
- [ ] **Step 6: Commit.** `[ADEVT-1406] Worker: repository.sends pushes each requested send and records how it ended`.

---

### Task 7: Web: the client, the view logic and the texts

**Files:**
- Create: `web/src/api/repoSend.ts`, `web/src/hooks/useRepoSend.ts`, `web/src/utils/repoSend.ts`, `web/src/utils/repoSend.test.ts`
- Modify: the nine `web/src/i18n/*.json`
- Read first: spec sections 6, 7 and 8; `web/src/api/repoCode.ts`, `web/src/hooks/useRepositories.ts` (`useRepoLoomState`, its mutations), `web/src/utils/repoLoom.ts` and its test (the pattern: a pure module with type-only imports, because a unit test must not import `@/api/client`), `web/src/utils/apiError.ts`

**Interfaces:**
- Consumes: Task 5's routes.
- Produces:

```ts
// web/src/api/repoSend.ts
export type SendRelation = 'new' | 'ahead' | 'same' | 'behind' | 'diverged'
export interface RepoSend {
  id: string
  state: 'pending' | 'sending' | 'sent' | 'failed'
  commit: string
  error_key: string | null
  detail?: string
  requested_by: { id: string; display_name: string } | null
  requested_at: string
  finished_at: string | null
}
export interface RepoSendState {
  branch: string
  commit: string | null
  upstream_commit: string | null
  relation: SendRelation | null
  ahead: number
  behind: number
  commits: { hash: string; author: string; authored_at: string; subject: string }[]
  commits_truncated: boolean
  synced_at: string | null
  may_send: boolean
  blocked: string | null
  send: RepoSend | null
}
export function getRepoSendState(repoId: string, branch: string): Promise<RepoSendState>
export function requestRepoSend(repoId: string, input: { branch: string; commit: string; upstream_commit: string | null }): Promise<RepoSend>

// web/src/hooks/useRepoSend.ts
export const SEND_POLL_MS = 2000
export function useRepoSendState(repoId: string, branch: string | undefined, enabled: boolean)
// refetchInterval SEND_POLL_MS while data.send is pending or sending; staleTime 0.
export function useRequestRepoSend(repoId: string)
// invalidates the branch's state on success and on error.

// web/src/utils/repoSend.ts (pure; type-only imports)
export type SendDialogBody =
  | { kind: 'sending'; commit: string }
  | { kind: 'ahead' | 'new'; canSend: true }
  | { kind: 'same' | 'behind' | 'diverged' }
  | { kind: 'blocked'; errorKey: string }
export interface SendDialogView {
  body: SendDialogBody
  sent: RepoSend | null    // the latest send, when it is sent and the branch still reads same
  failed: RepoSend | null  // the latest send, when it failed
}
export function sendDialogView(state: RepoSendState): SendDialogView
/** Whether the code page shows the button: the caller may send and the repository is one Weaver can send from. */
export function showSendButton(state: RepoSendState | undefined): boolean
/** Whether a merged pull request shows the send notice for its base branch. */
export function showPullRequestSendNotice(prState: string, landedInBase: boolean | null | undefined, state: RepoSendState | undefined): boolean
```

- [ ] **Step 1: Write the failing tests** in `repoSend.test.ts`:

```ts
describe('sendDialogView', () => {
  // one case per row of spec section 6's table:
  // ahead, blocked null -> body {kind:'ahead', canSend:true}; new likewise.
  // same / behind / diverged (blocked send_nothing_to_send / send_diverged) -> that kind, no canSend.
  // blocked send_not_synced, send_no_credential, send_provider_unsupported -> {kind:'blocked', errorKey}.
  // send pending or sending -> {kind:'sending', commit: send.commit} whatever the relation says.
  // latest send sent and relation same -> sent set; latest sent but relation ahead again -> sent null.
  // latest send failed and relation ahead -> failed set and body {kind:'ahead', canSend:true} (it can be tried again).
  // relation null with blocked null (never sent by the API) -> {kind:'blocked', errorKey:'send_not_synced'}.
})
describe('showSendButton', () => {
  // undefined -> false; may_send false -> false; blocked send_provider_unsupported -> false;
  // may_send true with any other blocked value, or none -> true.
})
describe('showPullRequestSendNotice', () => {
  // merged, landedInBase true, may_send, blocked null, relation ahead or new -> true.
  // open or closed; landedInBase false or null; may_send false; blocked set; relation same -> false.
})
```

- [ ] **Step 2: Run and see them fail.** `cd web && npx vitest run src/utils/repoSend.test.ts`.
- [ ] **Step 3: Implement the three modules.**
- [ ] **Step 4: Add the texts to all nine locale files.** The fifteen `errors.send_*` keys with section 8's English, and under `repositories.send.`:

| Key | English |
|---|---|
| `button` | Send to GitHub |
| `title` | Send {{branch}} to GitHub |
| `aheadCount_one` / `aheadCount_other` | {{count}} commit GitHub's {{branch}} doesn't have / {{count}} commits GitHub's {{branch}} doesn't have |
| `moreCommits` | and {{count}} more |
| `upstreamAt` | GitHub's {{branch}} is at {{commit}}, synced {{when}}. |
| `pusher` | GitHub shows the push as the repository's token or the Weaver GitHub App. Commits keep their authors. |
| `new` | GitHub has no branch {{branch}}. Sending creates it. |
| `newNoCommits` | GitHub already has all of its commits. |
| `same` | GitHub already has everything on {{branch}}. |
| `behind` | GitHub's {{branch}} is ahead of Weaver's. The next sync brings Weaver's up to date. |
| `diverged_one` / `diverged_other` | GitHub's {{branch}} has {{count}} commit Weaver's doesn't. Merge GitHub's branch into it first, then send. / …{{count}} commits… |
| `sending` | Sending {{commit}} to GitHub… |
| `sent` | Sent {{commit}} to GitHub {{when}}, by {{name}}. |
| `sentNoName` | Sent {{commit}} to GitHub {{when}}. |
| `failed` | The last send failed. |
| `confirm` | Send |
| `stateFailed` | Couldn't read the branch's state. |
| `actionFailed` | Couldn't request the send. |
| `prNotice_one` / `prNotice_other` | {{branch}} has {{count}} commit GitHub doesn't have. / {{branch}} has {{count}} commits GitHub doesn't have. |

Follow each locale's plural forms as its existing `_one`/`_other` (and `_zero`, `_two`, `_few`, `_many` for Arabic) keys do.
- [ ] **Step 5: Run the web checks.** `cd web && npx vitest run && npm run lint && npm run typecheck`. Expected: PASS, including the `i18n completeness` suite.
- [ ] **Step 6: Commit.** `[ADEVT-1406] Web: the send state client, the dialog's view logic and the texts in nine locales`.

---

### Task 8: Web: the dialog, the code page's button and the pull request notice

**Files:**
- Create: `web/src/components/repositories/SendToGitHubDialog.tsx`, `web/src/components/repositories/SendToGitHubButton.tsx`, `web/src/components/pullRequests/PullRequestSendNotice.tsx`
- Modify: `web/src/pages/RepositoryPage.tsx` (beside `RefSwitcher`, near line 126), `web/src/pages/PullRequestPage.tsx` (beside `PullRequestNotices`)
- Read first: spec sections 6 and 7; `web/CLAUDE.md` (Components and feedback); `web/src/components/repositories/RepositoryLoomState.tsx` (how it shows a failed read and a failed action), `web/src/components/ui/Modal.tsx`, `web/src/components/pullRequests/PullRequestNotices.tsx`, `web/src/utils/relativeTime.ts`, `shortHash` in `web/src/utils/pullRequests.ts`

**Interfaces:**
- Consumes: everything Task 7 produces.
- Produces:

```tsx
// Reads the branch's state, renders nothing unless showSendButton, and owns the dialog's open state.
export function SendToGitHubButton(props: { repoId: string; branch: string }): JSX.Element | null
// The dialog of spec section 6 for one branch. It keeps reading the state while open.
export function SendToGitHubDialog(props: { repoId: string; branch: string; open: boolean; onClose: () => void }): JSX.Element
// Spec section 7's notice with its button, or nothing.
export function PullRequestSendNotice(props: { repoId: string; base: string; prState: string; landedInBase: boolean | null | undefined }): JSX.Element | null
```

Test ids, which Task 9 uses: `send-to-github` (the button), `send-dialog-commits` (the list), `send-dialog-status` (the line that says sending, sent or failed), `send-dialog-detail` (GitHub's words), `send-dialog-confirm`, `pull-request-send-notice`.

- [ ] **Step 1: Build the dialog** from `sendDialogView`: one block per `body.kind`, the `failed` line with `errors.<error_key>` (through `t`, falling back to `repositories.send.failed`) and its `detail` in a `<pre>` beneath, the `sent` line, then the commits (subject, author, relative time, short hash; `moreCommits` when truncated, with `ahead - commits.length`). Confirm calls `await mutateAsync({branch, commit: state.commit, upstream_commit: state.upstream_commit})` and shows a refusal with `getLocalizedError(err, t, 'repositories.send.actionFailed')`. The dialog stays open after a press and shows the result. A failed state read shows `repositories.send.stateFailed` with the component still mounted.
- [ ] **Step 2: Put the button on the code page.** Rendered when the page shows a branch (`refParam` is absent or names one of `refList.branches`; never a tag or a commit), with `branch` the shown branch or `refList.default_branch`.
- [ ] **Step 3: Put the notice on the pull request page**, after `PullRequestNotices`, with `repoId` the pull request's repository, `base` its base branch and `landedInBase` the compare's value. It reads the base branch's state only for a merged pull request.
- [ ] **Step 4: Run the web checks.** `cd web && npx vitest run && npm run lint && npm run typecheck && npm run build`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Web: Send to GitHub on the code page and on a merged pull request`.

---

### Task 9: E2E: a GitHub stand-in that accepts a push, and the spec

**Files:**
- Create: `test/e2e/stubs/github/Dockerfile`, `test/e2e/tests/projects/repo-send.spec.ts`
- Modify: `test/e2e/stubs/github/server.mjs`, `docker-compose.e2e.yml` (the `github-stub` service), `test/e2e/lib/api.ts` (helpers the spec needs and that do not exist yet)
- Read first: `test/e2e/CLAUDE.md`; `test/e2e/tests/projects/repo-git-hosting.spec.ts` (cloning from Weaver and pushing with real git from the test runner, `repoOf`, `withKey`, `withRunnerOrigin`); `docs/claude/e2e-one-spec-docker.md`; `api/internal/vcs/gitmirror/serve.go` (how smart HTTP is served by spawning git with `--stateless-rpc`, and the `info/refs` advertisement)

**Interfaces:**
- Consumes: the whole feature; Task 8's test ids.
- Produces, in the stand-in:
  - Repositories whose name starts with `send-` are writable: on first use the stand-in copies `fixture.git` to its own directory (`/tmp/send/<name>.git`) and serves that copy over smart HTTP, both `git-upload-pack` and `git-receive-pack` (`GET …/info/refs?service=…`, `POST …/git-upload-pack`, `POST …/git-receive-pack`), by spawning `git`.
  - A push needs a Basic credential (401 without one). A repository whose name starts with `send-denied-` answers 403 to `git-receive-pack`, its `info/refs` included, and still serves fetches.
  - `GET /__stub/git/<owner>/<name>/refs` answers `{ "<refname>": "<commit>" }` for the copy.
  - Every other repository is served exactly as before.

- [ ] **Step 1: Give the stand-in git.** `test/e2e/stubs/github/Dockerfile` is `FROM node:22-alpine` plus `RUN apk add --no-cache git`; the compose service builds it (`build: ./test/e2e/stubs/github`) and keeps its mounts and command.
- [ ] **Step 2: Add the routes above to `server.mjs`**, leaving `serveGit` for all other names.
- [ ] **Step 3: Write the spec.** Each test connects its own repository (`send-<uuid8>` or `send-denied-<uuid8>`), created with a token (any non-empty string) so Weaver has a credential, assigned to `testProject`, and waits for its mirror to be `ok`. If creating a repository with a token needs the stand-in's `GET /repos/<owner>/<name>` to know the name, make it answer for `send-` names as it does for `ci-` names:

```ts
test('an owner sends a branch that is ahead, and GitHub has it', …)
// testUser made a namespace admin of 'default' (api helper). Clone from Weaver with an API key, commit on main, push to Weaver.
// Code page: click send-to-github; the dialog lists the commit's subject; click send-dialog-confirm.
// send-dialog-status reads "Sent …" within 60 s; GET /__stub/git/weaver-e2e/<name>/refs has refs/heads/main == the commit.
// Reopen the dialog: "GitHub already has everything on main." and no send-dialog-confirm.
// test.setTimeout above the waits added up.
test('a branch GitHub lacks is created', …)        // push refs/heads/e2e/topic to Weaver; send it; the stand-in has refs/heads/e2e/topic.
test('a push GitHub refuses says why', …)          // send-denied-: status shows errors.send_no_write_access's English text.
test('a project member who is not a namespace admin sees no button', …)
// arm page.waitForResponse on the send state GET before goto, then expect send-to-github toHaveCount(0).
test("an owner's API key cannot send", …)          // POST /repositories/{id}/send with a wvk_ key: 403, error_key send_requires_sign_in.
test('a merged pull request offers to send its base', …)
// Build on the existing merged pull request spec's set-up (find it under test/e2e/tests with `grep -rl "pull-request-notice" test/e2e/tests`):
// after the merge, push the landed commit to Weaver's base so landed_in_base is true; pull-request-send-notice shows; its button opens the dialog.
// If the existing helpers cannot reach a merged pull request on a send- repository, report it as a concern with what is missing; do not drop the test silently.
```

- [ ] **Step 4: Run the spec in Docker**, per `docs/claude/e2e-one-spec-docker.md`, with `--lock weaver-e2e --mem 4` and `--workers=2`, together with `repo-git-hosting.spec.ts` and one spec that fetches the fixture over the old path (`tests/projects/repo-code.spec.ts` if present, else any that reads a mirror). Expected: all pass, with no retry needed for the new spec.
- [ ] **Step 5: Commit.** `[ADEVT-1406] E2E: the GitHub stand-in accepts a push; Send to GitHub from the code page and a merged pull request`.

---

### Task 10: Docs, rules and release notes

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `docs/claude/changing-the-hosted-copy.md`, `docs/claude/INDEX.md` (only if a guide's listed scope changes), `MANUAL_INSTALL.md`, `README.md`, `.env.template`, `RELEASE_NOTES.md`, `docs/superpowers/specs/2026-12-15-hosted-repository-copy-design.md`, `docs/superpowers/specs/2026-12-17-send-to-github-design.md`
- Read first: spec section 9, which lists each change; the recon table of every statement of the old promise is reproduced below.

- [ ] **Step 1: Reword every general statement of the old promise** outside history to the new one (Global Constraints, verbatim) or narrow it to what it is about:

| Where | Change |
|---|---|
| `docs/ARCHITECTURE.md` near "so Weaver never writes to an upstream. Each mirror's push URL is also unusable." | the new promise; the push URL stays unusable and Send names its URL itself |
| `docs/ARCHITECTURE.md` "**Not built yet**" (sending a branch; ahead and diverged) | drop the send; ahead and diverged on lists remain |
| `docs/ARCHITECTURE.md` issue and CI sections, `MANUAL_INSTALL.md` (issues, CI), `README.md` (CI bullet), `.env.template` (issues, CI) "Weaver never writes to GitHub" | "The sync only reads" (or the sentence's equivalent) |
| `MANUAL_INSTALL.md` and `.env.template` "Weaver never pushes to an upstream." | the new promise, in a sentence |
| `docs/claude/changing-the-hosted-copy.md` "Three runners, three allowlists … holds nothing that writes to a remote" | four runners; the fetcher's list still holds nothing that writes to a remote |
| `api/CLAUDE.md` | no change (no bytes to spare; its rule is about the REST clients and still holds) |
| old specs, plans, `RELEASE_NOTES.md` entries | untouched |

- [ ] **Step 2: Write the new parts.** `docs/ARCHITECTURE.md`: a "Send to GitHub" part in the hosted-copy section (the state, the two routes, `repository_sends`, the task `repository.sends` and its 15 s interval, the failure keys). `docs/claude/changing-the-hosted-copy.md`: a section on Send (the steps; why the commit and not the branch is sent; the `refs/upstream/heads/*` write after a push and why a lost race there is harmless; that a repository's own token wins over an App installation; what the gates don't prove: that a real GitHub accepts the push, and the exact strings behind `send_branch_protected`). `MANUAL_INSTALL.md`: what Send needs (a fine-grained token with read and write access to Contents; a classic token with `repo`; the GitHub App's Contents permission at read and write, accepted by each installation). `RELEASE_NOTES.md`: a new entry. The hosting design: one line under its Order that project 3 is built, linking its design.
- [ ] **Step 3: Check the spec still matches what was built**, and correct any passage that does not (its status stays `approved`).
- [ ] **Step 4: Lint the docs.** `make lint-docs`. Expected: PASS.
- [ ] **Step 5: Commit.** `[ADEVT-1406] Docs: Send to GitHub, and the promise reworded from "never writes" to "only when sent"`.

---

## After the last task

Merge `main` into the branch and run the gates on the merged tree (`docs/claude/merging-main-before-a-pull-request.md`): `make test` (`--mem 4`, `GOFLAGS=-p=2`), then `make test-db` alone, then the full E2E suite. Check the migration number is still free after the merge.

The hand check on `warper` (spec, Tests) is the owner's or a later session's: a real GitHub repository, a token that can write and one that can't, and a protected branch.
