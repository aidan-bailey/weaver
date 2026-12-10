# GitHub Issues 1: Sync and Read API Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver keeps a read-only copy of the issues and comments of every project-linked GitHub repository, and serves it through a per-project API.

**Architecture:** Three new tables hold issues, comments and per-repository sync state. A leased periodic worker task (`repository.issues`), shaped like `workers.MirrorTask`, polls GitHub by `updated` timestamp through a new GET-only client in `api/internal/vcs/github`. A new `GitHubIssueService` reads the copy for a project's repositories behind four endpoints under `/api/v1/{namespace}/projects/{projectKey}/issues`.

**Tech Stack:** Go (chi, database/sql with lib/pq, zerolog), Postgres, Playwright for the E2E spec, a Node stub for GitHub.

**Spec:** `docs/superpowers/specs/2026-12-09-github-issues-design.md` (sections 1 to 6, 11 to 13). This plan covers story 1 and story 2's endpoints. It leaves out `work`, `items`, links, search, the web pages, MCP and assistant tags; later plans add them. The Integrations page's note about "Issues: read" (spec section 13) is a web change and moves to the second plan.

## Global Constraints

- **Read-only:** `api/internal/vcs/github` sends only `GET`. Nothing in this plan writes to GitHub.
- **Run Go through the pinned toolchain** (`mise exec -- <cmd>`; on this machine `nix develop -c <cmd>`), and submit every test or build as a loom job in the foreground: `loom job run -d "<what>" -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -run <Name> -race'`. The commands in the steps are the part after `sh -c`.
- **Commits:** prefix every message with `[ADEVT-12]`. Never add a `Co-Authored-By` trailer. Stage by path (`git add <paths>`, `git commit -- <paths>`).
- **Layering:** `handler → service → repository`. `service` declares the repository interfaces it consumes; `workers` declares its own store and client interfaces.
- **Errors:** wrap every returned error (`fmt.Errorf("listing issues: %w", err)`); error keys are stable snake_case, added as `errors.<key>` to all nine files in `web/src/i18n/`.
- **Logging:** zerolog only; `log.Ctx(ctx)` in request paths, the task's own `zerolog.Logger` in the worker.
- **Times:** UTC in the database and in responses (`.UTC()`).
- **Soft deletes:** every query touching `source_repositories` or `projects` filters `deleted_at IS NULL`; in a `LEFT JOIN`, in the `ON` clause.
- **Repository tests do not reach Postgres.** They pin the clauses a query's guarantees rest on by substring, as `api/internal/repository/repo_mirror_test.go` does. The E2E spec in Task 8 runs the queries for real.
- **Coverage:** 80% per package; a skipped path carries its reason in the test file.
- **Spec values:** `ISSUE_SYNC_INTERVAL` 5m (`0` turns sync off), `ISSUE_SYNC_ANON_INTERVAL` 30m, `ISSUE_SYNC_CONCURRENCY` 2, `ISSUE_SYNC_TIMEOUT` 2m, `ISSUE_SYNC_POLL_INTERVAL` 1m; request budget 30 with a credential and 10 without; anonymous reserve 20; thread reconcile 20 issues per run; page size 100.
- **New error keys:** `repo_issues_forbidden`, `repo_issues_disabled`. Existing keys reused: `repo_not_found`, `repo_auth_failed`, `repo_rate_limited`, `repo_app_unavailable`, `repo_fetch_failed`.

## Review Focus

1. **A NUL character in an issue or comment body.** Postgres `TEXT` rejects `\x00`, so one such body would fail its batch and stall that repository's sync at the same cursor forever. Expected: the client strips NUL from every string it maps. Pinned in Task 3.
2. **Null fields from GitHub:** a deleted author (`"user": null`), `"body": null`, `"milestone": null`. Expected: empty strings and a nil milestone, never a failed page. Pinned in Task 3.
3. **A hundred or more rows sharing one `updated_at` second** (a bulk label edit). Expected: the sync pages by number for that second and then moves on; it never loops on the same page. Pinned in Task 5.
4. **A lease lost mid-sync** (the sync outlived it, or the repository was deleted). Expected: the sync stops at the next save and records nothing more. Pinned in Task 5.
5. **A `q` that looks like a number but overflows** (`#99999999999999999999`), or holds tsquery operators. Expected: a text search with no match, never a 500. Pinned in Tasks 6 and 7.

---

### Task 1: Schema

**Files:**
- Create: `api/internal/database/migrations/<next>_create_github_issues.up.sql` and `.down.sql`, with `make migrate-new name=create_github_issues` (the number comes from the tool; it is 000085 on this branch today)

**Interfaces:**
- Produces: tables `github_issues`, `github_issue_comments`, `github_issue_syncs` with the columns below. Later tasks use these names verbatim.

- [ ] **Step 1: Create the migration pair** with `make migrate-new name=create_github_issues`.

- [ ] **Step 2: Write the up migration**

```sql
-- Read-only copy of GitHub issues, one set per catalog repository.
CREATE TABLE github_issues (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    github_id            BIGINT NOT NULL,
    number               INTEGER NOT NULL,
    title                TEXT NOT NULL,
    body                 TEXT NOT NULL DEFAULT '',
    state                TEXT NOT NULL CHECK (state IN ('open', 'closed')),
    state_reason         TEXT,
    author_login         TEXT NOT NULL DEFAULT '',
    author_avatar_url    TEXT NOT NULL DEFAULT '',
    labels               JSONB NOT NULL DEFAULT '[]',
    assignees            JSONB NOT NULL DEFAULT '[]',
    milestone_title      TEXT,
    comment_count        INTEGER NOT NULL DEFAULT 0,
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    closed_at            TIMESTAMPTZ,
    thread_synced_at     TIMESTAMPTZ, -- github_updated_at when the whole thread was last fetched
    search_vector        tsvector GENERATED ALWAYS AS (
        setweight(to_tsvector('english', coalesce(title, '')), 'A') ||
        setweight(to_tsvector('english', left(coalesce(body, ''), 200000)), 'B')
    ) STORED,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, number)
);
CREATE INDEX idx_github_issues_list ON github_issues (source_repository_id, state, github_updated_at DESC, id DESC);
CREATE INDEX idx_github_issues_search ON github_issues USING GIN(search_vector);

CREATE TABLE github_issue_comments (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    issue_id             UUID NOT NULL REFERENCES github_issues(id) ON DELETE CASCADE,
    source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE,
    github_id            BIGINT NOT NULL,
    author_login         TEXT NOT NULL DEFAULT '',
    author_avatar_url    TEXT NOT NULL DEFAULT '',
    body                 TEXT NOT NULL DEFAULT '',
    html_url             TEXT NOT NULL,
    github_created_at    TIMESTAMPTZ NOT NULL,
    github_updated_at    TIMESTAMPTZ NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (source_repository_id, github_id)
);
CREATE INDEX idx_github_issue_comments_issue ON github_issue_comments (issue_id, github_created_at, id);

-- One row per synced repository; the shape of repository_mirrors.
CREATE TABLE github_issue_syncs (
    source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ok', 'error')),
    error_key         TEXT,
    issues_cursor     TIMESTAMPTZ,
    comments_cursor   TIMESTAMPTZ,
    issues_etag       TEXT,
    comments_etag     TEXT,
    caught_up         BOOLEAN NOT NULL DEFAULT false,
    anonymous         BOOLEAN NOT NULL DEFAULT false, -- the last sync ran without a credential
    last_synced_at    TIMESTAMPTZ,
    last_attempt_at   TIMESTAMPTZ,
    lease_until       TIMESTAMPTZ,
    lease_token       UUID,
    sync_requested_at TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

- [ ] **Step 3: Write the down migration:** `DROP TABLE IF EXISTS` for `github_issue_syncs`, `github_issue_comments`, `github_issues`, in that order.

- [ ] **Step 4: Verify it applies.** Follow `docs/claude/worktree-dev-stack.md` to give this worktree its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT`, then run `make migrate` and `psql "$DATABASE_URL" -c '\d github_issue_syncs'`. Expected: the table prints with 16 columns. If no dev stack is available, say so in the report; Task 8's E2E run applies the migration.

- [ ] **Step 5: Commit** `[ADEVT-12] Schema: GitHub issue copy and sync state`.

---

### Task 2: Model types and configuration

**Files:**
- Create: `api/internal/model/github_issue.go`, `api/internal/model/github_issue_test.go`
- Create: `api/internal/config/issue_sync.go`, `api/internal/config/issue_sync_test.go`
- Modify: `api/internal/vcs/vcs.go` (two sentinels beside `ErrRateLimited`)

**Interfaces:**
- Produces, in `model`:

```go
const (
    IssueSyncPending = "pending"
    IssueSyncSyncing = "syncing" // derived, never stored
    IssueSyncOK      = "ok"
    IssueSyncError   = "error"

    SourceRepoErrIssuesForbidden = "repo_issues_forbidden"
    SourceRepoErrIssuesDisabled  = "repo_issues_disabled"

    GitHubIssueStateOpen   = "open"
    GitHubIssueStateClosed = "closed"
    GitHubIssueStateAll    = "all" // a filter value only

    DefaultGitHubIssuePageLimit = 50
    MaxGitHubIssuePageLimit     = 100
)

type GitHubLabel struct {
    Name  string `json:"name"`
    Color string `json:"color"`
}
// GitHubIssueUser is an issue author, comment author or assignee. (model.GitHubUser
// is the OAuth login profile, a different type.)
type GitHubIssueUser struct {
    Login     string `json:"login"`
    AvatarURL string `json:"avatar_url"`
}

// GitHubIssue is one copied issue. The client fills everything but ID and
// SourceRepositoryID.
type GitHubIssue struct {
    ID                 uuid.UUID
    SourceRepositoryID uuid.UUID
    GitHubID           int64
    Number             int
    Title, Body        string
    State              string
    StateReason        *string
    Author             GitHubIssueUser
    Labels             []GitHubLabel
    Assignees          []GitHubIssueUser
    MilestoneTitle     *string
    CommentCount       int
    HTMLURL            string
    GitHubCreatedAt    time.Time
    GitHubUpdatedAt    time.Time
    ClosedAt           *time.Time
}

// GitHubIssueComment is one copied comment. IssueNumber comes from GitHub's
// issue_url; IssueID is set when the comment is read from the database.
type GitHubIssueComment struct {
    ID              uuid.UUID
    IssueID         uuid.UUID
    IssueNumber     int
    GitHubID        int64
    Author          GitHubIssueUser
    Body, HTMLURL   string
    GitHubCreatedAt time.Time
    GitHubUpdatedAt time.Time
}

type IssueSyncProgress struct {
    IssuesCursor, CommentsCursor *time.Time
    IssuesETag, CommentsETag     string
    CaughtUp                     bool
    Anonymous                    bool
}
type IssueSyncClaim struct {
    Repo     SourceRepo
    Token    uuid.UUID
    Progress IssueSyncProgress
}
type IssueSyncResult struct {
    Status   string  // IssueSyncOK or IssueSyncError
    ErrorKey *string // set when Status is IssueSyncError
}

// IssueSyncState is a repository's issue sync as clients see it.
type IssueSyncState struct {
    Status       string // one of IssueSync*
    ErrorKey     *string
    LastSyncedAt *time.Time
    CaughtUp     bool
}
// IssueSyncRow is the stored state DeriveIssueSyncStatus reads.
type IssueSyncRow struct {
    HasRow, LeaseActive bool
    RowStatus           string
    SyncRequestedAt     *time.Time
    LastAttemptAt       *time.Time
}
func DeriveIssueSyncStatus(r IssueSyncRow) string

type GitHubIssueFilter struct {
    State        string     // "" means open
    RepositoryID *uuid.UUID
    Label        string
    Assignee     string
    Query        string
    Cursor       *uuid.UUID
    Limit        int // 0 means DefaultGitHubIssuePageLimit
}
type GitHubIssueCounts struct{ Open, Closed int }
```

- Produces, in `vcs`: `ErrIssuesForbidden = errors.New("credential cannot read issues")` and `ErrIssuesDisabled = errors.New("issues are disabled for the repository")`.
- Produces, in `config`:

```go
type IssueSync struct {
    Interval     time.Duration // ISSUE_SYNC_INTERVAL; 0 turns issue sync off
    AnonInterval time.Duration // ISSUE_SYNC_ANON_INTERVAL
    Timeout      time.Duration // ISSUE_SYNC_TIMEOUT
    PollInterval time.Duration // ISSUE_SYNC_POLL_INTERVAL
    Concurrency  int           // ISSUE_SYNC_CONCURRENCY
}
func (c IssueSync) Enabled() bool // Interval > 0
func LoadIssueSync(getenv func(string) string) IssueSync
```

- [ ] **Step 1: Write the failing tests**

`model/github_issue_test.go`, `TestDeriveIssueSyncStatus`, a table over `IssueSyncRow` with these expectations: no row gives `pending`; an active lease gives `syncing`; a row never attempted gives `pending`; `SyncRequestedAt` after `LastAttemptAt` gives `pending`; an empty `RowStatus` gives `pending`; otherwise the row's status (`ok`, `error`). The order of the checks is the order of this list, as in `DeriveMirrorStatus` (`api/internal/model/repo_mirror.go`).

`config/issue_sync_test.go`, using the existing `envMap` helper from `mirror_test.go`:

```go
func TestLoadIssueSync_Defaults(t *testing.T) {
    c := LoadIssueSync(envMap(nil))
    want := IssueSync{Interval: 5 * time.Minute, AnonInterval: 30 * time.Minute,
        Timeout: 2 * time.Minute, PollInterval: time.Minute, Concurrency: 2}
    if c != want || !c.Enabled() { t.Fatalf("got %+v", c) }
}
func TestLoadIssueSync_ZeroIntervalDisables(t *testing.T) {
    if LoadIssueSync(envMap(map[string]string{"ISSUE_SYNC_INTERVAL": "0"})).Enabled() { t.Fatal("0 must disable") }
}
func TestLoadIssueSync_InvalidKeepsDefaults(t *testing.T) // "abc", "-5m" and "0" for the other four keep their defaults; a negative ISSUE_SYNC_INTERVAL keeps 5m
func TestLoadIssueSync_Overrides(t *testing.T)            // every variable set to a valid value is read
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/model/... ./internal/config/... -run 'IssueSync' -race`. Expected: build failure, undefined names.

- [ ] **Step 3: Implement** the types, `DeriveIssueSyncStatus`, the two sentinels and `LoadIssueSync` (the shape of `LoadMirror`; only `ISSUE_SYNC_INTERVAL` accepts zero).

- [ ] **Step 4: Run the tests.** Expected: PASS.

- [ ] **Step 5: Commit** `[ADEVT-12] Model and config for GitHub issue sync`.

---

### Task 3: The GitHub issue client

**Files:**
- Create: `api/internal/vcs/github/issues.go`, `api/internal/vcs/github/issues_test.go`

**Interfaces:**
- Consumes: `model.GitHubIssue`, `model.GitHubIssueComment`, `vcs.ErrIssuesForbidden`, `vcs.ErrIssuesDisabled` (Task 2); `ownerRepo`, `isRateLimited`, `apiVersion` from `github.go`.
- Produces:

```go
const IssuesPerPage = 100

type PageQuery struct {
    Since time.Time // zero: no since parameter
    Page  int       // below 2: the first page
    ETag  string    // sent as If-None-Match when set
}
// RateInfo is the quota GitHub reported on a response.
type RateInfo struct {
    Known     bool // both headers were present and parsed
    Remaining int
    Reset     time.Time
}
type IssuePage struct {
    Issues      []model.GitHubIssue // pull requests removed
    Rows        int                 // rows GitHub returned, pull requests included
    MaxUpdated  time.Time           // newest updated_at among all rows; zero when Rows is 0
    ETag        string
    NotModified bool
    Rate        RateInfo
}
type CommentPage struct {
    Comments    []model.GitHubIssueComment
    Rows        int
    MaxUpdated  time.Time
    ETag        string
    NotModified bool
    Rate        RateInfo
}

type IssueClient struct{ /* baseURL, client */ }
func NewIssueClient(baseURL string, client *http.Client) *IssueClient
func (c *IssueClient) ListIssues(ctx context.Context, repoURL, token string, q PageQuery) (IssuePage, error)
func (c *IssueClient) ListRepoComments(ctx context.Context, repoURL, token string, q PageQuery) (CommentPage, error)
func (c *IssueClient) ListIssueComments(ctx context.Context, repoURL, token string, number, page int) (CommentPage, error)
```

Requests (all `GET`, the headers `Provider.Fetch` sends, a 10 s timeout per call, a 32 MiB body limit):
- `ListIssues`: `/repos/{owner}/{repo}/issues?state=all&sort=updated&direction=asc&per_page=100`, plus `since=<UTC, 2006-01-02T15:04:05Z>` and `page=<n>` when set.
- `ListRepoComments`: `/repos/{owner}/{repo}/issues/comments?sort=updated&direction=asc&per_page=100`, plus `since` and `page`.
- `ListIssueComments`: `/repos/{owner}/{repo}/issues/{number}/comments?per_page=100&page=<n>`. Every returned comment gets `IssueNumber = number`.

Status mapping, the same for all three: 200 decodes; 304 returns `NotModified: true` with no rows; 404 is `vcs.ErrNotFound`; 410 is `vcs.ErrIssuesDisabled`; 429, or 403 with `isRateLimited`, is `vcs.ErrRateLimited`; 401 is `vcs.ErrAuth`; any other 403 is `vcs.ErrIssuesForbidden`; anything else is an unclassified error. `Rate` is read from `X-RateLimit-Remaining` and `X-RateLimit-Reset` (Unix seconds) on every response, 304 included.

Mapping: a row with a `pull_request` key is counted in `Rows` and `MaxUpdated` and left out of `Issues`. `user`, `body`, `milestone`, `state_reason` and `closed_at` may be null. A comment's `IssueNumber` is the last path segment of `issue_url`; a comment whose `issue_url` does not end in a positive integer is counted and left out. Every string field has NUL characters removed.

- [ ] **Step 1: Write the failing tests** in `issues_test.go`, with `newTestIssueClient(t, handler)` modelled on `newTestProvider`:

```go
func TestListIssues_SendsQueryAndHeaders(t *testing.T)
// since 2026-12-01T10:00:00Z, Page 2, ETag `"abc"`, token "t": the request path is
// /repos/acme/api/issues, the query holds state=all, sort=updated, direction=asc,
// per_page=100, since=2026-12-01T10:00:00Z, page=2; headers If-None-Match: "abc",
// Authorization: Bearer t, X-GitHub-Api-Version. A zero Since sends no since parameter.

func TestListIssues_FiltersPullRequestsButCountsThem(t *testing.T)
// two rows, the newer one with "pull_request": {}: len(Issues) == 1, Rows == 2,
// MaxUpdated equals the pull request's updated_at.

func TestListIssues_NullFieldsAndNUL(t *testing.T)
// {"user": null, "body": null, "milestone": null, "title": "a\u0000b", ...}:
// Author.Login == "", Body == "", MilestoneTitle == nil, Title == "ab".

func TestListIssues_NotModified(t *testing.T)
// a 304 with X-RateLimit-Remaining: 41 and X-RateLimit-Reset: 1765000000:
// NotModified, Rows == 0, Rate == {Known: true, Remaining: 41, Reset: time.Unix(1765000000, 0)}.

func TestIssueClient_StatusMapping(t *testing.T)
// table, run against all three methods: 404 ErrNotFound; 410 ErrIssuesDisabled; 429 ErrRateLimited;
// 403 + X-RateLimit-Remaining: 0 ErrRateLimited; 403 ErrIssuesForbidden; 401 ErrAuth;
// 500 matches no sentinel.

func TestListRepoComments_ParsesIssueNumber(t *testing.T)
// issue_url ".../repos/acme/api/issues/214" gives IssueNumber 214; issue_url ".../issues/x"
// is counted in Rows and left out of Comments.

func TestListIssueComments_SetsIssueNumberAndPage(t *testing.T)
// number 7, page 2: path /repos/acme/api/issues/7/comments, query page=2, per_page=100;
// every comment has IssueNumber 7.

func TestIssueClient_OnlySendsGET(t *testing.T)
// call all three methods against a handler that records r.Method: every method is GET.

func TestIssueClient_InvalidURLMakesNoRequest(t *testing.T)
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/vcs/github/... -run 'Issue|ListRepoComments' -race`. Expected: build failure.

- [ ] **Step 3: Implement `issues.go`.** One unexported `get` builds the request and maps the status, shared by the three methods.

- [ ] **Step 4: Run the package's tests.** `cd api && go test ./internal/vcs/github/... -race -cover`. Expected: PASS, coverage at or above 80%.

- [ ] **Step 5: Commit** `[ADEVT-12] GitHub client: read issues and comments`.

---

### Task 4: Repository: sync state and writes

**Files:**
- Create: `api/internal/repository/github_issue_sync.go`, `api/internal/repository/github_issue_sync_test.go`

**Interfaces:**
- Consumes: the tables of Task 1; the model types of Task 2; `mirrorWantedSQL`, `sourceRepoColumns`, `scanSourceRepo`, `nullTimeUTC` from this package.
- Produces:

```go
type GitHubIssueSyncRepository struct{ /* db *sql.DB */ }
func NewGitHubIssueSyncRepository(db *sql.DB) *GitHubIssueSyncRepository

// ClaimDue leases the most overdue wanted GitHub repository, or returns (nil, nil).
func (r *GitHubIssueSyncRepository) ClaimDue(ctx context.Context, staleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.IssueSyncClaim, error)
// SaveProgress and RecordResult write only while token holds the lease; else model.ErrNotFound.
func (r *GitHubIssueSyncRepository) SaveProgress(ctx context.Context, repoID, token uuid.UUID, p model.IssueSyncProgress) error
func (r *GitHubIssueSyncRepository) RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.IssueSyncResult) error
func (r *GitHubIssueSyncRepository) UpsertIssues(ctx context.Context, repoID uuid.UUID, issues []model.GitHubIssue) error
// UpsertComments skips a comment whose IssueNumber has no issue row, and returns how many it stored.
func (r *GitHubIssueSyncRepository) UpsertComments(ctx context.Context, repoID uuid.UUID, comments []model.GitHubIssueComment) (int, error)
// ListDriftedIssues returns up to limit issue numbers whose stored thread differs in size from comment_count.
func (r *GitHubIssueSyncRepository) ListDriftedIssues(ctx context.Context, repoID uuid.UUID, limit int) ([]int, error)
// ReplaceThread swaps an issue's stored comments for comments, in one transaction.
func (r *GitHubIssueSyncRepository) ReplaceThread(ctx context.Context, repoID uuid.UUID, number int, comments []model.GitHubIssueComment) error
// PruneDeleted removes the copy of every soft-deleted repository with a free lease.
func (r *GitHubIssueSyncRepository) PruneDeleted(ctx context.Context) (int64, error)
func (r *GitHubIssueSyncRepository) States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error)
// RequestSync marks the wanted GitHub repositories in repoIDs whose last attempt is older than minAge.
func (r *GitHubIssueSyncRepository) RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
```

Query rules (each is pinned by a test below):
- **`issueClaimDueQuery`** follows `claimDueQuery` in `repo_mirror.go`, with these differences. Candidates also need `sr.provider = 'github'`. A candidate is due when it has no row, `last_attempt_at IS NULL`, `sync_requested_at > last_attempt_at`, `NOT s.caught_up AND s.status <> 'error'` (an unfinished first pass continues on the next run, but a failing repository waits out its interval instead of being retried every poll), or `last_attempt_at < CASE WHEN s.anonymous THEN $2 ELSE $1 END`. A row with `s.anonymous` is a candidate only when `$3` (allowAnonymous) is true. The `RETURNING` and final `SELECT` also return `issues_cursor`, `comments_cursor`, `issues_etag`, `comments_etag`, `caught_up`, `anonymous`. The order is requested syncs first, then `last_attempt_at NULLS FIRST`. The `ON CONFLICT … DO UPDATE … WHERE` re-checks the lease.
- **`issueSaveProgressQuery`** updates the four cursor and ETag columns, `caught_up` and `anonymous`, `WHERE source_repository_id = $1 AND lease_token = $2`. An empty ETag is stored as NULL.
- **`issueRecordOKQuery`** sets `status = 'ok'`, clears `error_key` and the lease, sets `last_synced_at = now()`; **`issueRecordErrorQuery`** sets `status = 'error'` and `error_key`, clears the lease, and leaves the cursors and `last_synced_at`. Both check `lease_token = $2`.
- **`upsertIssueQuery`**: `INSERT … ON CONFLICT (source_repository_id, number) DO UPDATE` of every GitHub column and `updated_at = now()`; it never touches `id` or `thread_synced_at`. Labels and assignees are written as JSON (`[]` when nil).
- **`upsertCommentQuery`**: `INSERT … SELECT gi.id, … FROM github_issues gi WHERE gi.source_repository_id = $1 AND gi.number = $2 ON CONFLICT (source_repository_id, github_id) DO UPDATE …`, so a comment with no issue row inserts nothing.
- **`listDriftedIssuesQuery`**: `comment_count <> (SELECT count(*) FROM github_issue_comments c WHERE c.issue_id = gi.id) AND (gi.thread_synced_at IS NULL OR gi.thread_synced_at < gi.github_updated_at)`, ordered by `github_updated_at DESC`, `LIMIT $2`.
- **`ReplaceThread`** deletes the issue's comments, inserts the given ones and sets `thread_synced_at = github_updated_at`, in one transaction.
- **`issuePruneQuery`**: `DELETE FROM github_issues` and `DELETE FROM github_issue_syncs` for repositories with `sr.deleted_at IS NOT NULL` whose sync row has no live lease (comments cascade from issues). It never deletes for a repository that is merely unassigned.
- **`issueSyncStatesQuery`** left-joins the sync row for `sr.id = ANY($1)` and feeds `model.DeriveIssueSyncStatus`.
- **`issueRequestSyncQuery`** upserts `sync_requested_at = now()` for repositories in `$1` that are wanted and `provider = 'github'`, and on conflict updates only `WHERE github_issue_syncs.last_attempt_at IS NULL OR github_issue_syncs.last_attempt_at < now() - make_interval(secs => $2)`.

- [ ] **Step 1: Write the failing tests** in `github_issue_sync_test.go`, by substring as `repo_mirror_test.go` does:

```go
func TestIssueQueries_UseWantedPredicate(t *testing.T)
// issueClaimDueQuery and issueRequestSyncQuery contain wantedJoin, "sr.deleted_at IS NULL" and "sr.provider = 'github'".

func TestIssueClaimDueQuery_Shape(t *testing.T)
// contains: "github_issue_syncs.lease_until IS NULL OR github_issue_syncs.lease_until < now()",
// "s.sync_requested_at > s.last_attempt_at", "NOT s.caught_up AND s.status <> 'error'",
// "CASE WHEN s.anonymous THEN $2 ELSE $1 END", "NULLS FIRST", "LIMIT 1", "last_attempt_at = now()".

func TestIssueClaimDueQuery_AnonymousGate(t *testing.T)
// contains "($3 OR NOT COALESCE(s.anonymous, false))".

func TestIssueWriteQueries_CheckToken(t *testing.T)
// issueSaveProgressQuery, issueRecordOKQuery and issueRecordErrorQuery contain "lease_token = $2".

func TestIssueRecordErrorQuery_KeepsProgress(t *testing.T)
// does not contain "issues_cursor", "comments_cursor" or "last_synced_at".

func TestUpsertIssueQuery_KeepsIdentity(t *testing.T)
// contains "ON CONFLICT (source_repository_id, number)"; its DO UPDATE part contains neither
// "id = EXCLUDED.id" nor "thread_synced_at".

func TestUpsertCommentQuery_NeedsIssueRow(t *testing.T)
// contains "FROM github_issues gi" and "ON CONFLICT (source_repository_id, github_id)".

func TestListDriftedIssuesQuery_ChecksOncePerVersion(t *testing.T)
// contains "gi.thread_synced_at IS NULL OR gi.thread_synced_at < gi.github_updated_at".

func TestIssuePruneQuery_OnlyDeletedRepositories(t *testing.T)
// contains "sr.deleted_at IS NOT NULL" and a lease check; does not contain "project_source_repositories".

func TestIssueRequestSyncQuery_RespectsMinAge(t *testing.T)
// contains "make_interval(secs => $2)".
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/repository/... -run 'Issue|Upsert|ListDrifted' -race`. Expected: build failure.

- [ ] **Step 3: Implement the repository.** `UpsertIssues` and `UpsertComments` run one statement per row inside one transaction per call. Put the reason the method bodies are untested in the test file, as `repo_mirror_test.go` does.

- [ ] **Step 4: Run the tests.** Expected: PASS.

- [ ] **Step 5: Commit** `[ADEVT-12] Repository: issue sync state and writes`.

---

### Task 5: The `repository.issues` worker task

**Files:**
- Create: `api/internal/workers/issue_sync.go`, `api/internal/workers/issue_sync_test.go`
- Modify: `api/cmd/worker/main.go` (after the mirror block near line 334, and beside `mirrorTask.Shutdown()` near line 528)

**Interfaces:**
- Consumes: `github.IssueClient` and its page types (Task 3); `GitHubIssueSyncRepository` (Task 4); `credentialResolver`, `CredentialError`, `fakeCreds` from this package; `config.IssueSync` (Task 2).
- Produces:

```go
type issueSyncStore interface {
    ClaimDue(ctx context.Context, staleBefore, anonStaleBefore time.Time, allowAnonymous bool, lease time.Duration) (*model.IssueSyncClaim, error)
    SaveProgress(ctx context.Context, repoID, token uuid.UUID, p model.IssueSyncProgress) error
    RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.IssueSyncResult) error
    UpsertIssues(ctx context.Context, repoID uuid.UUID, issues []model.GitHubIssue) error
    UpsertComments(ctx context.Context, repoID uuid.UUID, comments []model.GitHubIssueComment) (int, error)
    ListDriftedIssues(ctx context.Context, repoID uuid.UUID, limit int) ([]int, error)
    ReplaceThread(ctx context.Context, repoID uuid.UUID, number int, comments []model.GitHubIssueComment) error
    PruneDeleted(ctx context.Context) (int64, error)
}
type issueClient interface {
    ListIssues(ctx context.Context, repoURL, token string, q github.PageQuery) (github.IssuePage, error)
    ListRepoComments(ctx context.Context, repoURL, token string, q github.PageQuery) (github.CommentPage, error)
    ListIssueComments(ctx context.Context, repoURL, token string, number, page int) (github.CommentPage, error)
}
type IssueSyncConfig struct {
    Interval, AnonInterval, Timeout time.Duration
    Concurrency                     int
}
type IssueSyncTask struct{ /* store, client, creds, cfg, logger, now, pool fields as MirrorTask, anonBlockedUntil */ }
func NewIssueSyncTask(store issueSyncStore, client issueClient, creds credentialResolver, cfg IssueSyncConfig, logger zerolog.Logger) *IssueSyncTask
func (t *IssueSyncTask) Run(ctx context.Context) error
func (t *IssueSyncTask) Shutdown()

const (
    issueSyncRequestBudget     = 30
    issueSyncAnonRequestBudget = 10
    issueSyncAnonReserve       = 20
    issueSyncReconcileLimit    = 20
    issueSyncAnonBlock         = time.Hour // after an anonymous rate limit with no reset time
)
```

**Pool and lease:** the same as `MirrorTask` (`Run` prunes, claims one repository per free slot, never waits; each pool goroutine claims the next due repository itself; `Shutdown` cancels and waits). The claim passes `now - Interval`, `now - AnonInterval`, `allowAnonymous = now is not before anonBlockedUntil`, and a lease of `Timeout + time.Minute`. `Run` calls `PruneDeleted` first and logs how many it removed.

**One sync** (`syncOne`), under a `Timeout` context:

```
token := creds.Resolve(repo)                       // error: result error with issueSyncErrorKey
anonymous := token == ""
if anonymous && gate closed: save Progress{…, Anonymous: true}; result error repo_rate_limited
budget := 30, or 10 when anonymous
p := claim.Progress; p.Anonymous = anonymous

issuesDone := page loop over client.ListIssues, cursor p.IssuesCursor, etag p.IssuesETag
if issuesDone:
    commentsDone := page loop over client.ListRepoComments, cursor p.CommentsCursor, etag p.CommentsETag
    if commentsDone:
        for each number in store.ListDriftedIssues(repo.ID, 20), while budget remains:
            fetch every page of client.ListIssueComments(number) (a page with Rows == 100 has a next one)
            store.ReplaceThread(repo.ID, number, all of them)
        p.CaughtUp = true
save progress                                      // also when nothing moved, so Anonymous and CaughtUp are current
result ok
```

**The page loop** (the same for issues and comments; `cursor` nil means the beginning):

```
page := 1
loop while budget > 0:
    if anonymous and gate closed: return not done
    q := PageQuery{Since: cursor - 1s (zero when cursor is nil), Page: page}
    if page == 1: q.ETag = etag
    res := list(q); budget--
    note res.Rate (below)
    if res.NotModified: return done
    if page == 1: etag = ""                        // a 200 means the saved ETag is spent
    upsert res rows
    advanced := res.MaxUpdated.After(cursor)       // true when cursor is nil and Rows > 0
    full := res.Rows == github.IssuesPerPage
    switch:
      !full:             if advanced: cursor = MaxUpdated; else if page == 1: etag = res.ETag
                         save progress; return done
      full && advanced:  cursor = MaxUpdated; page = 1
      full && !advanced: page++                    // a hundred rows share the cursor's second
    save progress                                  // model.ErrNotFound: the lease is lost, stop the sync, record nothing
return not done                                    // budget spent
```

The saved ETag always belongs to a first-page request made at the saved cursor, which is the request the next poll repeats.

**The anonymous gate:** after every response to a request sent without a token, if `Rate.Known && Rate.Remaining < 20`, set `anonBlockedUntil = Rate.Reset`. When such a request fails with `vcs.ErrRateLimited`, set it to `now + time.Hour`. The field is guarded by the task's mutex. Requests sent with a token never touch it.

**Results:** a sync that ends by budget, by the gate or by catching up records `IssueSyncOK`. A failed call records `IssueSyncError` with `issueSyncErrorKey(err)`: a `*CredentialError` gives its key; `vcs.ErrNotFound` `repo_not_found`; `vcs.ErrIssuesForbidden` `repo_issues_forbidden`; `vcs.ErrIssuesDisabled` `repo_issues_disabled`; `vcs.ErrAuth` `repo_auth_failed`; `vcs.ErrRateLimited` `repo_rate_limited`; anything else, a timeout included, `repo_fetch_failed`. Progress saved before the failure stays. A sync cancelled by shutdown records nothing.

- [ ] **Step 1: Write the failing tests** in `issue_sync_test.go`, with a `fakeIssueStore` (records every call under a mutex, like `fakeMirrorStore`) and a `fakeIssueClient` whose three methods pop scripted pages and record each `PageQuery` and token. Build tasks with a `newTestIssueTask` helper that pins `now`, and wait for syncs with the task's `wait()`.

```go
func TestIssueSync_FirstSyncCopiesIssuesThenComments(t *testing.T)
// issues: one short page (2 issues, MaxUpdated T2); comments: one short page (1 comment, T1).
// Store saw UpsertIssues then UpsertComments; the last saved progress is
// {IssuesCursor: T2, CommentsCursor: T1, CaughtUp: true}; result ok; the first issue query has a zero Since.

func TestIssueSync_FullPagesAdvanceTheCursorByTimestamp(t *testing.T)
// issue pages: Rows 100 MaxUpdated T1; Rows 100 MaxUpdated T2; Rows 3 MaxUpdated T3.
// Queries were Since zero/page 1, Since T1-1s/page 1, Since T2-1s/page 1.

func TestIssueSync_SameSecondBlockPagesByNumber(t *testing.T)          // Review Focus 3
// cursor T0. Pages: Rows 100 MaxUpdated T0; Rows 100 MaxUpdated T0; Rows 40 MaxUpdated T1.
// Queries were Since T0-1s with Page 1, 2, 3; the final cursor is T1.

func TestIssueSync_NotModifiedCostsNothingMore(t *testing.T)
// progress has cursors and ETags; both polls answer NotModified. Each query carried its ETag;
// no upsert ran; result ok; CaughtUp stays true.

func TestIssueSync_ETagSavedOnlyWhenCursorDidNotMove(t *testing.T)
// a short page that advances the cursor saves IssuesETag ""; a short page that does not, saves res.ETag.

func TestIssueSync_CommentsWaitForIssues(t *testing.T)
// budget is spent inside the issue loop (script 30 full advancing pages): ListRepoComments is never
// called, CaughtUp is false, result ok, the cursor is the last MaxUpdated.

func TestIssueSync_ReconcilesDriftedThreads(t *testing.T)
// ListDriftedIssues returns [7]; ListIssueComments(7) answers Rows 100 then Rows 2:
// ReplaceThread(7) got 102 comments; pages 1 and 2 were requested.

func TestIssueSync_LostLeaseStopsTheSync(t *testing.T)                  // Review Focus 4
// SaveProgress returns model.ErrNotFound after the first page: no further client call,
// RecordResult is never called.

func TestIssueSync_ErrorKeys(t *testing.T)
// table over the mapping above, CredentialError{Key: "repo_app_unavailable"} included; each records
// IssueSyncError with the key, after any progress already saved.

func TestIssueSync_AnonymousBudgetAndReserve(t *testing.T)
// fakeCreds{} (no token), pages are full and advancing: exactly 10 requests are made.
// A response with Rate{Known: true, Remaining: 19, Reset: R} stops the sync after that response,
// and the next Run's ClaimDue has allowAnonymous == false until now passes R.

func TestIssueSync_AnonymousRateLimitBlocksForAnHour(t *testing.T)
// ErrRateLimited without a token: result error repo_rate_limited; ClaimDue's allowAnonymous is false
// for the next hour.

func TestIssueSync_TokenRequestsIgnoreTheGate(t *testing.T)
// fakeCreds{token: "t"} with Rate{Known: true, Remaining: 1}: the sync continues, and
// allowAnonymous stays true.

func TestIssueSync_ClaimArguments(t *testing.T)
// ClaimDue got now-Interval, now-AnonInterval and a lease of Timeout + time.Minute.

func TestIssueSync_RunDoesNotWaitAndShutdownCancels(t *testing.T)
// a client that blocks until its context ends: Run returns at once; Shutdown returns; nothing is recorded.

func TestIssueSync_RunPrunesFirst(t *testing.T)
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/workers/... -run IssueSync -race`. Expected: build failure.

- [ ] **Step 3: Implement `issue_sync.go`.** Write the page loop once, over a small function value that calls the list method and upserts its rows, so issues and comments share it.

- [ ] **Step 4: Run the package's tests.** `cd api && go test ./internal/workers/... -race`. Expected: PASS.

- [ ] **Step 5: Wire the task into `api/cmd/worker/main.go`** after the mirror block:

```go
var issueTask *workers.IssueSyncTask
if issueCfg := config.LoadIssueSync(os.Getenv); issueCfg.Enabled() {
    issueTask = workers.NewIssueSyncTask(
        repository.NewGitHubIssueSyncRepository(db),
        vcsgithub.NewIssueClient(cfg.GitHubAPIURL, &http.Client{Timeout: 15 * time.Second}),
        repoSyncer.Credentials(),
        workers.IssueSyncConfig{Interval: issueCfg.Interval, AnonInterval: issueCfg.AnonInterval,
            Timeout: issueCfg.Timeout, Concurrency: issueCfg.Concurrency}, log.Logger)
    scheduler.Add(workers.PeriodicTask{Name: "repository.issues", Interval: issueCfg.PollInterval, Fn: issueTask.Run})
    log.Info().Msg("GitHub issue sync enabled")
} else {
    log.Info().Msg("GitHub issue sync disabled: ISSUE_SYNC_INTERVAL is 0")
}
```

and call `issueTask.Shutdown()` when non-nil, beside `mirrorTask.Shutdown()`.

- [ ] **Step 6: Build the worker.** `cd api && go build ./cmd/worker`. Expected: exit 0.

- [ ] **Step 7: Commit** `[ADEVT-12] Worker: repository.issues syncs GitHub issues`.

---

### Task 6: Repository reads and the service

**Files:**
- Create: `api/internal/repository/github_issue.go`, `api/internal/repository/github_issue_test.go`
- Create: `api/internal/service/github_issue.go`, `api/internal/service/github_issue_test.go`

**Interfaces:**
- Consumes: the tables (Task 1), model types (Task 2), `GitHubIssueSyncRepository.States` and `.RequestSync` (Task 4); `SourceRepoProjectLookup`, `SourceRepoProjectMembers`, `hasRole` from `service/source_repo.go`; `ProjectSourceRepoRepository.ListByProject`.
- Produces, in `repository`:

```go
type GitHubIssueRepository struct{ /* db *sql.DB */ }
func NewGitHubIssueRepository(db *sql.DB) *GitHubIssueRepository
// List returns a page ordered by (github_updated_at DESC, id DESC) and whether more rows follow.
func (r *GitHubIssueRepository) List(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error)
// Counts ignores f.State, f.Cursor and f.Limit.
func (r *GitHubIssueRepository) Counts(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error)
func (r *GitHubIssueRepository) GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) // model.ErrNotFound
func (r *GitHubIssueRepository) ListComments(ctx context.Context, issueID uuid.UUID) ([]model.GitHubIssueComment, error)          // oldest first
// issueNumberQuery reports the issue number q asks for ("214" or "#214"), if it is one.
func issueNumberQuery(q string) (int, bool)
```

- Produces, in `service`:

```go
type GitHubIssueStore interface {
    List(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error)
    Counts(ctx context.Context, repoIDs []uuid.UUID, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error)
    GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error)
    ListComments(ctx context.Context, issueID uuid.UUID) ([]model.GitHubIssueComment, error)
}
type GitHubIssueSyncStates interface {
    States(ctx context.Context, repoIDs []uuid.UUID) (map[uuid.UUID]model.IssueSyncState, error)
    RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
}
type GitHubIssueProjectRepos interface {
    ListByProject(ctx context.Context, projectID uuid.UUID) ([]model.SourceRepo, error)
}
type GitHubIssueDeps struct {
    Issues   GitHubIssueStore
    Syncs    GitHubIssueSyncStates
    Repos    GitHubIssueProjectRepos
    Projects SourceRepoProjectLookup
    Members  SourceRepoProjectMembers
}
type GitHubIssueService struct{ /* the deps */ }
func NewGitHubIssueService(d GitHubIssueDeps) *GitHubIssueService

type GitHubIssueList struct {
    Issues  []model.GitHubIssue
    Repos   map[uuid.UUID]model.SourceRepo // the project's GitHub repositories, by ID
    HasMore bool
}
type GitHubIssueRepoSync struct {
    Repo model.SourceRepo
    Sync model.IssueSyncState
}
type GitHubIssueSummary struct {
    Counts       model.GitHubIssueCounts
    Repositories []GitHubIssueRepoSync // in ListByProject's order
}
type GitHubIssueDetail struct {
    Issue    model.GitHubIssue
    Repo     model.SourceRepo
    Comments []model.GitHubIssueComment
}
func (s *GitHubIssueService) List(ctx context.Context, info *model.AuthInfo, projectKey string, f model.GitHubIssueFilter) (*GitHubIssueList, error)
func (s *GitHubIssueService) Summary(ctx context.Context, info *model.AuthInfo, projectKey string, f model.GitHubIssueFilter) (*GitHubIssueSummary, error)
func (s *GitHubIssueService) Get(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*GitHubIssueDetail, error)
func (s *GitHubIssueService) RequestSync(ctx context.Context, info *model.AuthInfo, projectKey string) (int64, error)

const issueSyncRequestMinAge = time.Minute
```

Repository rules:
- `List` filters `source_repository_id = ANY($1)`; state (`open` when empty, no state clause for `all`); `labels @> jsonb_build_array(jsonb_build_object('name', $n))`; `assignees @> jsonb_build_array(jsonb_build_object('login', $n))`; the cursor as `(gi.github_updated_at, gi.id) < (SELECT c.github_updated_at, c.id FROM github_issues c WHERE c.id = $n)`; and fetches `limit + 1` rows to report `hasMore`. The limit is `DefaultGitHubIssuePageLimit` when zero and at most `MaxGitHubIssuePageLimit`.
- `Query`: when `issueNumberQuery` matches, `(gi.number = $n OR <fts>)`; otherwise `<fts>`, where `<fts>` is the two-dictionary `plainto_tsquery` clause milestones use (`api/internal/repository/milestone.go:44`). User text reaches SQL only as a bind parameter.
- `issueNumberQuery` accepts an optional `#` and then digits only, and returns false for anything `strconv.Atoi` rejects or that is not positive.
- An empty `repoIDs` returns no rows without querying.

Service rules:
- **Access** (one private `project` method, used by all four): resolve the project by key; a system admin (`info.GlobalRole == model.RoleAdmin`) passes; otherwise the caller must be a member with role `owner`, `admin`, `member` or `viewer`. A non-member and a `customer` both get `model.ErrNotFound`.
- **Scope:** the project's repositories from `Repos.ListByProject` with `Provider == model.SourceRepoProviderGitHub`. `f.RepositoryID` outside that set is `model.ErrNotFound`. `Get` with a `repoID` outside that set is `model.ErrNotFound`, before any issue lookup.
- **Validation:** `f.State` other than `""`, `open`, `closed`, `all` is `model.NewKeyedError(model.ErrValidation, "issue_state_invalid", "state must be open, closed or all", nil)`.
- `Summary` returns `Counts` for the filters and one `GitHubIssueRepoSync` per GitHub repository; a repository with no entry in `States` reports `Status: model.IssueSyncPending`.
- `RequestSync` calls `Syncs.RequestSync(ctx, <scope IDs>, issueSyncRequestMinAge)`.

- [ ] **Step 1: Write the failing tests**

`repository/github_issue_test.go`:

```go
func TestIssueNumberQuery(t *testing.T)                                  // Review Focus 5
// "214" and "#214" give (214, true); "#99999999999999999999", "0", "-3", "#", "12a", "" give (_, false).

func TestListIssuesQuery_Shape(t *testing.T)
// build the query for a filter with every field set (expose the builder as an unexported
// function returning the SQL and its args): the SQL contains "gi.source_repository_id = ANY(",
// "ORDER BY gi.github_updated_at DESC, gi.id DESC", "jsonb_build_object('name'",
// "jsonb_build_object('login'", "plainto_tsquery('simple'", and the cursor subselect;
// the label, assignee and query values appear only in args, never in the SQL text.

func TestListIssuesQuery_DefaultsToOpenAndClampsLimit(t *testing.T)
// State "" binds "open"; State "all" adds no state clause; Limit 0 fetches 51 rows; Limit 500 fetches 101.
```

`service/github_issue_test.go`, with in-package fakes for the five dependencies:

```go
func TestGitHubIssueService_Access(t *testing.T)
// table over List, Summary, Get and RequestSync: admin passes; owner, admin, member, viewer pass;
// a customer and a non-member get model.ErrNotFound and no store method was called.

func TestGitHubIssueService_ScopeIsTheProjectsGitHubRepos(t *testing.T)
// the project has one github and one generic repository: Issues.List received only the github ID.

func TestGitHubIssueService_RepositoryFilterOutsideProject(t *testing.T) // model.ErrNotFound
func TestGitHubIssueService_Get_RepoOutsideProject(t *testing.T)         // model.ErrNotFound, GetByRepoAndNumber not called
func TestGitHubIssueService_Get_ReturnsThread(t *testing.T)              // comments in the store's order
func TestGitHubIssueService_InvalidState(t *testing.T)                   // errors.Is(err, model.ErrValidation), model.ErrorKey(err) == "issue_state_invalid"
func TestGitHubIssueService_Summary_PendingWithoutRow(t *testing.T)
func TestGitHubIssueService_ListServesTheCopyWhileSyncFails(t *testing.T)
// States reports error for the repository: List still returns the stored issues.
func TestGitHubIssueService_RequestSync_PassesMinAge(t *testing.T)       // time.Minute
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/repository/... ./internal/service/... -run 'GitHubIssue|IssueNumberQuery|ListIssuesQuery' -race`. Expected: build failure.

- [ ] **Step 3: Implement the repository and the service.**

- [ ] **Step 4: Run both packages.** `cd api && go test ./internal/repository/... ./internal/service/... -race`. Expected: PASS.

- [ ] **Step 5: Commit** `[ADEVT-12] Service: read a project's GitHub issues`.

---

### Task 7: Handler, routes and error strings

**Files:**
- Create: `api/internal/handler/github_issue.go`, `api/internal/handler/github_issue_test.go`
- Modify: `api/internal/handler/paths.go` (add `PathIssues = "issues"`)
- Modify: `api/cmd/server/main.go` (construct beside `sourceRepoService` near line 294 and `sourceRepos` near line 615; routes inside the `ExcludeCustomer` group after the repositories block near line 958)
- Modify: all nine files in `web/src/i18n/` (three keys)

**Interfaces:**
- Consumes: `service.GitHubIssueService` and its result types (Task 6); `repository.NewGitHubIssueRepository`, `repository.NewGitHubIssueSyncRepository`; `writeData`, `writeJSON`, `writeError`, `writeErrorFromService`, `parseUUIDParam`, `parseCursorLimit` from this package.
- Produces: `type GitHubIssueHandler`, `func NewGitHubIssueHandler(issues *service.GitHubIssueService) *GitHubIssueHandler`, with methods `List`, `Summary`, `Get`, `Sync`.

Routes, under `/api/v1/{namespace}/projects/{projectKey}`:

```go
r.Route("/"+handler.PathIssues, func(r chi.Router) {
    r.Get("/", githubIssues.List)
    r.Get("/summary", githubIssues.Summary)
    r.Post("/sync", githubIssues.Sync)
    r.Get("/{repoId}/{number}", githubIssues.Get)
})
```

Query parameters of `List` and `Summary`: `state`, `repository` (a UUID, else 400 "invalid repository parameter"), `label`, `assignee`, `q`; `List` also takes `cursor` and `limit` through `parseCursorLimit(q, model.MaxGitHubIssuePageLimit)`.

Responses:

```jsonc
// GET /issues          {"data": [issue…], "meta": {"cursor": "<id of the last row, or empty>", "has_more": true}}
// issue
{"id": "…", "repository": {"id": "…", "name": "api", "full_name": "acme/api"},
 "number": 214, "title": "…", "state": "open", "state_reason": null,
 "author": {"login": "…", "avatar_url": "…"},
 "labels": [{"name": "bug", "color": "d73a4a"}], "assignees": [{"login": "…", "avatar_url": "…"}],
 "milestone": null, "comment_count": 2, "html_url": "…",
 "created_at": "…", "updated_at": "…", "closed_at": null}

// GET /issues/{repoId}/{number}   {"data": issue + {"body": "…", "comments": [comment…]}}
// comment
{"id": "…", "author": {"login": "…", "avatar_url": "…"}, "body": "…", "html_url": "…",
 "created_at": "…", "updated_at": "…"}

// GET /issues/summary
{"data": {"counts": {"open": 7, "closed": 31},
          "repositories": [{"id": "…", "name": "api", "full_name": "acme/api",
                            "sync": {"status": "ok", "error": null, "last_synced_at": "…", "caught_up": true}}]}}

// POST /issues/sync    202 {"data": {"requested": 1}}
```

`labels`, `assignees` and `comments` are `[]`, never `null`. `created_at` and `updated_at` are GitHub's times. `full_name` is `null` when the repository has none. Only the fields above are serialized from `model.SourceRepo`.

Errors (`handleGitHubIssueError`): `model.ErrNotFound` is 404 `CodeNotFound` "not found"; `model.ErrValidation` is 400 through `writeErrorFromService`; anything else is logged with `log.Ctx` and answered 500. A `number` that is not a positive integer is 400 "invalid issue number".

i18n keys, translated in each locale (the `i18n completeness` suite rejects an untranslated value):
- `errors.repo_issues_forbidden`: "The credential for this repository can't read issues. A GitHub App needs the \"Issues: read\" permission; an access token needs read access to issues."
- `errors.repo_issues_disabled`: "Issues are turned off for this repository on GitHub."
- `errors.issue_state_invalid`: "State must be open, closed or all."

- [ ] **Step 1: Write the failing tests** in `github_issue_test.go`. Build the real service over handler-package fakes of its five dependencies (reuse `newMockProjectRepo` and `newMockProjectMemberRepo`), and send requests through a chi router with the four routes mounted, putting auth in the context with `model.ContextWithAuthInfo`:

```go
func TestGitHubIssueHandler_List_ShapeAndCursor(t *testing.T)
// two issues, has more: 200; data[0].repository.name, data[0].labels == [] for an issue without
// labels; meta.cursor is the last row's id; meta.has_more is true. With no more rows, meta.cursor == "".

func TestGitHubIssueHandler_List_PassesFilters(t *testing.T)
// ?state=closed&repository=<id>&label=bug&assignee=amy&q=login&limit=500: the store's filter has
// those values and Limit 100.

func TestGitHubIssueHandler_List_BadParams(t *testing.T)
// repository=x, cursor=x, limit=0 each give 400; state=weird gives 400 with error key issue_state_invalid.

func TestGitHubIssueHandler_List_OverflowingNumberQueryIsNotAnError(t *testing.T) // Review Focus 5
// ?q=%2399999999999999999999 gives 200.

func TestGitHubIssueHandler_Get(t *testing.T)
// 200 with body and comments oldest first; comments == [] for none.

func TestGitHubIssueHandler_Get_BadNumber(t *testing.T)        // /issues/<id>/abc and /issues/<id>/0 give 400
func TestGitHubIssueHandler_Get_NotFound(t *testing.T)          // an unknown issue, and a repoId outside the project, give 404
func TestGitHubIssueHandler_CustomerAndOutsiderGet404(t *testing.T) // all four routes
func TestGitHubIssueHandler_Unauthenticated(t *testing.T)       // no auth info: 401
func TestGitHubIssueHandler_Summary(t *testing.T)               // counts, and sync.status "pending" for a repository without a row
func TestGitHubIssueHandler_Sync(t *testing.T)                  // 202, data.requested == 1
func TestGitHubIssueHandler_NeverSerializesTheToken(t *testing.T)
// a repository with TokenEnc set: no response body of the four routes contains it.
```

- [ ] **Step 2: Run them and see them fail.** `cd api && go test ./internal/handler/... -run GitHubIssueHandler -race`. Expected: build failure.

- [ ] **Step 3: Implement the handler, add `PathIssues`, and wire `api/cmd/server/main.go`:**

```go
githubIssueService := service.NewGitHubIssueService(service.GitHubIssueDeps{
    Issues: repository.NewGitHubIssueRepository(db), Syncs: repository.NewGitHubIssueSyncRepository(db),
    Repos: projectSourceRepoRepo, Projects: projectRepo, Members: projectMemberRepo,
})
githubIssues := handler.NewGitHubIssueHandler(githubIssueService)
```

`issues` is a segment under `/{projectKey}`, not a top-level `/api/v1` route, so `reservedSlugs` is unchanged.

- [ ] **Step 4: Run the handler tests and build the server.** `cd api && go test ./internal/handler/... -race && go build ./cmd/server`. Expected: PASS, exit 0.

- [ ] **Step 5: Add the three i18n keys to all nine locale files**, each beside `errors.repo_rate_limited`, then run `cd web && npm ci && npx vitest run src/i18n/i18n.test.ts`. Expected: PASS.

- [ ] **Step 6: Commit** `[ADEVT-12] API: a project's GitHub issues`.

---

### Task 8: E2E proof and docs

**Files:**
- Modify: `test/e2e/stubs/github/server.mjs` (three routes and fixtures)
- Modify: `docker-compose.e2e.yml` (worker environment: `ISSUE_SYNC_POLL_INTERVAL: "2s"`)
- Create: `test/e2e/tests/projects/github-issues.spec.ts`
- Modify: `docs/ARCHITECTURE.md` (a `#### GitHub issues` subsection after "Read-only mirrors"; the periodic task list near line 43; the E2E stack's stub description)
- Modify: `.env.template`, `MANUAL_INSTALL.md`, `RELEASE_NOTES.md`
- Modify: `api/CLAUDE.md` or `api/internal/workers/CLAUDE.md` (one rule)

**Interfaces:**
- Consumes: the four endpoints (Task 7); `api.createNamespaceRepository`, `api.assignProjectRepository`, `api.deleteNamespaceRepository`, `getAdminToken`, the `testUser` and `testProject` fixtures.

Stub fixtures, served for any repository of owner `weaver-e2e` whose name starts with `issues-`, with or without a token:
- `GET /repos/weaver-e2e/<name>/issues`: three rows. #1 "Login returns 500 on expired token", open, label `bug`, `comments: 2`, updated `2026-12-01T10:00:00Z`. #2 "Dark mode toggle", closed, `comments: 0`, updated `2026-12-02T10:00:00Z`. #3 "Fix login", open, with a `pull_request` key, `comments: 1`, updated `2026-12-03T10:00:00Z`. Rows are returned in ascending `updated_at`, filtered to `updated_at >= since` when `since` is given. The response carries `ETag: "issues-v1"`, and a request with `If-None-Match: "issues-v1"` gets 304.
- `GET /repos/weaver-e2e/<name>/issues/comments`: two comments on #1 ("First", then "Second") and one on #3, each with its `issue_url`; the same `since` rule; `ETag: "comments-v1"` and the same 304 rule.
- `GET /repos/weaver-e2e/<name>/issues/<n>/comments`: that issue's comments.

Match the comments routes before the issues route, and both before the existing `GET /repos/{owner}/{repo}` route.

- [ ] **Step 1: Extend the stub and the compose file** as above.

- [ ] **Step 2: Write the spec** `github-issues.spec.ts`, API-only like `tests/projects/repo-code.spec.ts`:

```ts
test.describe('GitHub issues', () => {
  test('a project member reads the synced issues through the API', async ({ request, testUser, testProject }) => {
    const name = `issues-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', { url: `weaver-e2e/${name}`, name });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      const get = (route: string) => request.get(
        `${BASE_URL}/api/v1/default/projects/${testProject.key}/issues${route}`,
        { headers: { Authorization: `Bearer ${testUser.token}` } });

      await expect.poll(async () => {
        const body = await (await get('/summary')).json();
        const r = body.data.repositories.find((x: { id: string }) => x.id === repo.id);
        return r && r.sync.caught_up ? r.sync.status : 'waiting';
      }, { timeout: 30000 }).toBe('ok');

      const open = await (await get('')).json();
      expect(open.data.map((i: { number: number }) => i.number)).toEqual([1]);
      expect(open.data[0].repository.name).toBe(name);
      expect(open.data[0].labels[0].name).toBe('bug');

      const all = await (await get('?state=all')).json();
      expect(all.data.map((i: { number: number }) => i.number)).toEqual([2, 1]); // newest first, no pull request

      const summary = await (await get('/summary')).json();
      expect(summary.data.counts).toEqual({ open: 1, closed: 1 });

      const one = await (await get(`/${repo.id}/1`)).json();
      expect(one.data.comments.map((c: { body: string }) => c.body)).toEqual(['First', 'Second']);

      expect((await get(`/${repo.id}/3`)).status()).toBe(404);      // the pull request was not copied
      expect((await get('?q=%23' + '9'.repeat(20))).status()).toBe(200);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
```

- [ ] **Step 3: Run the spec in the Docker stack**, following `docs/claude/e2e-one-spec-docker.md`, as a loom job with `--lock weaver-e2e --mem 4`. Expected: 1 passed. A failure here is the first time the SQL of Tasks 4 and 6 has run: read the worker and API logs before changing the spec.

- [ ] **Step 4: Write the docs.**
  - `docs/ARCHITECTURE.md`: the three tables; that the copy is per catalog repository and kept when a repository is unassigned; the `repository.issues` task (leased, paged by `updated` timestamp, request budgets, the anonymous reserve, thread reconcile, pruning of deleted repositories); the four endpoints and the access rule; `test/e2e/stubs/github/server.mjs` now serves issues.
  - `.env.template`: a `# --- GitHub issues ---` block after the mirrors block, the five variables commented out with their defaults, saying that `ISSUE_SYNC_INTERVAL=0` turns it off.
  - `MANUAL_INSTALL.md`: the five variables in a table like the mirror one, and, in the GitHub App steps, that reading issues of private repositories needs the repository permission "Issues: read", which each installation must accept after it is added.
  - `RELEASE_NOTES.md`, under Unreleased: `- **GitHub issue copy** — …`, saying that upgrading starts copying the issues of every project-linked GitHub repository, the App permission private repositories need, and the opt-out.
  - One rule, in the shape the root `CLAUDE.md` prescribes: **Send only `GET` from `api/internal/vcs/github`.** Weaver promises never to write to GitHub. **Enforced** by `TestIssueClient_OnlySendsGET` for the issue client. Check headroom first with `cd tools && go run ./claudemd -root .. -v`; put it in `api/CLAUDE.md` under "Layering and wiring" if that file has room, else in `api/internal/workers/CLAUDE.md`.

- [ ] **Step 5: Run the gates.** `make lint-docs`, then `make test-api`. Expected: both pass, and `make test-api` prints 80% or more for `vcs/github`, `workers`, `service`, `handler` and `config`.

- [ ] **Step 6: Commit** `[ADEVT-12] E2E and docs: GitHub issue sync`.
