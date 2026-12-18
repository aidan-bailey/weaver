# Pull requests on GitHub, mirrored in Weaver: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Weaver pull request gets a GitHub pull request behind it: Weaver pushes the branch, creates and mirrors the GitHub pull request, and Merge merges it on GitHub instead of through loom's `land`.

**Architecture:** A new write-capable `github.PullsClient` is the only code that writes to GitHub's REST API. The API process merges, closes, reopens and retitles in the request (it gains repository credentials); a new worker task `repository.pulls`, built as `repository.ci` is, pushes a pull request's branch through the existing send path, creates the GitHub pull request and reads GitHub's state back. The sync's rules live in a service (`PullRequestGitHubService`), the claim, lease and request budget in the worker task.

**Tech Stack:** Go (chi, `database/sql`, zerolog), PostgreSQL migrations, React with TanStack Query and i18next, the Go MCP server, Playwright with the Node GitHub stub.

**Spec:** `docs/superpowers/specs/2026-12-18-github-pull-requests-design.md`. Section numbers below ("spec 5") are its Design sections. Read it before any task.

## Global Constraints

- **Commits:** prefix every message with `[ADEVT-1785]`; never add a `Co-Authored-By` trailer; stage by path.
- **Toolchain:** run Go, Node and npm through a `make` target or the pinned toolchain (`mise exec -- <cmd>`; on a machine without mise, `nix develop -c <cmd>`). Builds and tests go through `loom job` where loom runs the session.
- **Only `github.PullsClient` writes to GitHub, and only these requests:** `GET /repos/{o}/{r}/pulls`, `GET …/pulls/{n}`, `POST …/pulls`, `PATCH …/pulls/{n}`, `PUT …/pulls/{n}/merge`. `getter` stays `GET`-only.
- **An upstream push starts only from a Send press or from an open pull request's own head branch**, through `Mirror.Send`'s push-only runner, unchanged. The base branch is never pushed by the pull request path.
- **No API key merges.** `AuthInfo.KeyType != ""` is refused with 403 `pull_request_merge_requires_sign_in`.
- **`RunTransitionActions` is set only in `PullRequestService.Merge`** (the request of the person who pressed). The worker never sets it.
- **Merge method and title:** `merge_method: "merge"`, `commit_title: "[KEY-N] Merge branch '<head_branch>'"`.
- **Text from GitHub is plain text**: a React text child or a `t()` interpolation, never Markdown, HTML, `<Trans>` or a link built from it. A GitHub URL goes through `safeLinkHref`. GitHub's messages are cut to 500 characters and scrubbed of the token before they are stored or returned.
- **Errors:** wrap with context (`fmt.Errorf("…: %w", err)`); user-facing ones are `model.NewKeyedError(sentinel, key, msg, params)`; every new key gets `errors.<key>` in `web/src/i18n/en.json` and the eight other locale files (Task 11 adds them all).
- **SQL:** every new or changed query is run through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`); a bare parameter in a `CASE` is cast. Times are written in UTC.
- **Automated actions are recorded** through `recordActivity`, once per outcome, with ids and keys and no text.
- **Numbers the spec fixes:** GitHub messages 500 characters; closed pull requests keep a repository due for 30 days; the back-off ends at one hour; `PULL_SYNC_INTERVAL` defaults to 1 m and 0 turns the task off; the change feed reads page 1 only, 100 rows.
- **Docs travel with the code:** a task that changes a rule a `CLAUDE.md` states edits that rule in the same commit. `make lint-docs` must pass at the end of every task that touches a doc, a test name a doc cites, or a path a doc cites.

## Review Focus

1. **Two Merge presses at once.** One records the merge; the other must answer the merged pull request and move no item a second time. Test in Task 4.
2. **A branch name with `/`, `#`, `'` or a space.** It must reach GitHub's `head=` filter and the commit title intact, and never break the query string. Test in Task 2.
3. **A pull request with no linked item left** (the session item was deleted). Merge still works and the title has no `[KEY-N]` prefix. Test in Task 4.
4. **A long or HTML-carrying refusal from GitHub.** It is cut to 500 characters, never holds the token, and the page draws it as text. Tests in Tasks 2 and 14.
5. **The credential disappears after the GitHub pull request exists.** Merge answers `send_no_credential`; the sync stores the same key and keeps the GitHub number. Tests in Tasks 4 and 8.

---

### Task 1: Storage

**Files:**
- Create: `api/internal/database/migrations/000127_pull_request_github.up.sql`, `…/000127_pull_request_github.down.sql`
- Modify: `api/internal/model/pull_request.go`, `api/internal/model/repo_send.go`, `api/internal/repository/pull_request.go`, `api/internal/repository/repo_send.go`
- Test: `api/internal/repository/pull_request_test.go`, `api/internal/repository/pull_request_db_test.go`, `api/internal/repository/repo_send_test.go`, `api/internal/repository/repo_send_db_test.go`; the fakes `prStore` (`api/internal/service/pull_request_test.go`) and `prhStore` (`api/internal/handler/pull_request_test.go`)

**Interfaces:**
- Produces, on `model.PullRequest`: `RepositoryProvider string`, `GitHubNumber *int`, `GitHubURL *string`, `GitHubHead *string`, `GitHubMergeable *bool`, `GitHubMergeableState *string`, `GitHubCheckedBase *string`, `GitHubUpdatedAt *time.Time`, `GitHubSyncedAt *time.Time`, `GitHubErrorKey *string`, `GitHubErrorDetail string`, `GitHubErrorHead *string`, `GitHubAttempts int`, `GitHubNextAttemptAt *time.Time`.
- Produces: `model.PullRequestEventGitHubOpened = "github_opened"`; `model.RepoSend.PullRequestID *uuid.UUID`.
- Produces:
  ```go
  // model/pull_request.go
  type PullRequestGitHubUpdate struct {
      Head          *string    // nil keeps the stored one
      UpdatedAt     *time.Time // nil keeps the stored one
      MergeableRead bool       // true: write the three below as given, nil as NULL
      Mergeable      *bool
      MergeableState *string
      CheckedBase    *string
  }
  ```
- Produces, on `*repository.PullRequestRepository`:
  ```go
  SetMerged(ctx context.Context, id uuid.UUID, landedCommit string, mergedAt time.Time, ev *model.PullRequestEvent) (bool, error)
  SetGitHubOpened(ctx context.Context, id uuid.UUID, number int, url, head string, ev *model.PullRequestEvent) (bool, error)
  SetGitHubError(ctx context.Context, id uuid.UUID, key, detail string, head *string, nextAttempt *time.Time) error
  ClearGitHubError(ctx context.Context, id uuid.UUID) error
  RecordGitHubState(ctx context.Context, id uuid.UUID, u model.PullRequestGitHubUpdate) error
  ListForGitHubSync(ctx context.Context, repoID uuid.UUID, closedSince time.Time) ([]model.PullRequest, error)
  ```
  `SetMerged` changes signature for every caller: the service interface `PullRequestStore` and both fakes change in this task (pass `time.Time{}` at today's call site).

- [ ] **Step 1: Write the migration.** Up: on `pull_requests` add the thirteen columns of spec 1 (`github_number INTEGER`, `github_url TEXT`, `github_head TEXT`, `github_mergeable BOOLEAN`, `github_mergeable_state TEXT`, `github_checked_base TEXT`, `github_updated_at TIMESTAMPTZ`, `github_synced_at TIMESTAMPTZ`, `github_error_key TEXT`, `github_error_detail TEXT NOT NULL DEFAULT ''`, `github_error_head TEXT`, `github_attempts INTEGER NOT NULL DEFAULT 0`, `github_next_attempt_at TIMESTAMPTZ`); `CREATE UNIQUE INDEX pull_requests_github_number ON pull_requests (source_repository_id, github_number) WHERE github_number IS NOT NULL`; `CREATE TABLE github_pull_syncs` with `source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE`, `status TEXT NOT NULL DEFAULT 'pending'`, `error_key TEXT`, `list_etag TEXT`, `last_synced_at`, `last_attempt_at`, `sync_requested_at`, `lease_until TIMESTAMPTZ`, `lease_token UUID`, `created_at`/`updated_at TIMESTAMPTZ NOT NULL DEFAULT now()`; `ALTER TABLE repository_sends ADD COLUMN pull_request_id UUID REFERENCES pull_requests(id) ON DELETE SET NULL`. Down reverses all four.

- [ ] **Step 2: Write the failing tests.**
  - `TestPullRequestQueries_SelectGitHubColumns` (text): `pullRequestColumns` contains `sr.provider` and each `pr.github_*` column.
  - `TestRepoSendQueries_Shape`: extend to require `pull_request_id` in `createRepoSendQuery` and `repoSendColumns`.
  - `TestDB_PullRequest_SetMerged` (rewrite its closed-row case): an open row merges; **a closed row merges too**, with `closed_at` and `closed_by` cleared; a merged row answers false; a zero `mergedAt` stores now, a given one is stored as given (UTC); one `merged` event per recorded merge.
  - `TestDB_PullRequest_GitHubOpenedOnce`: the first `SetGitHubOpened` answers true, stores number, URL and `github_head`, clears the error columns and records `github_opened`; a second answers false and records nothing; a second pull request of the same repository given the same number fails on the unique index.
  - `TestDB_PullRequest_GitHubError`: `SetGitHubError` stores key, detail, head and next attempt and adds one to `github_attempts`; `ClearGitHubError` nulls the three error columns and the next attempt and zeroes the attempts.
  - `TestDB_PullRequest_RecordGitHubState`: without `MergeableRead` the three mergeability columns keep their values; with it and nil pointers they become NULL; `github_synced_at` is always set.
  - `TestDB_PullRequest_ListForGitHubSync`: returns the repository's open rows, and closed rows that have a `github_number` and `closed_at >= closedSince`; not a merged row, a closed row without a number, an older closed row, or another repository's.
  - `TestDB_RepoSend_CarriesThePullRequest`: a send created with `PullRequestID` reads it back from `Claim` and `Latest`; deleting the pull request nulls it.

- [ ] **Step 3: Run them to see them fail.** `cd api && go test ./internal/repository -run 'PullRequest|RepoSend' -race` fails to compile (no fields); `make test-db` after the build is fixed fails on the new `TestDB_*`.

- [ ] **Step 4: Implement.** Add the fields; extend `pullRequestColumns` and `scanPullRequest` together (positional). `setPullRequestMergedQuery` becomes `… SET state = 'merged', landed_commit = $2, merged_at = COALESCE($3::timestamptz, now()), closed_at = NULL, closed_by = NULL, updated_at = now() WHERE id = $1 AND state IN ('open','closed')`; a zero `mergedAt` is passed as NULL. `SetGitHubOpened` writes `WHERE id = $1 AND github_number IS NULL` in one transaction with its event, as `SetMerged` does. `createRepoSendQuery` takes `$6` for `pull_request_id`; `repoSendColumns` and `scanRepoSend` gain it. Update `PullRequestStore.SetMerged` and the two fakes.

- [ ] **Step 5: Check the SQL against Postgres.** `PREPARE` each new or changed statement in `scripts/pg-scratch.sh`. Expected: every `PREPARE` succeeds.

- [ ] **Step 6: Run the tests.** `cd api && go test ./internal/repository ./internal/service ./internal/handler -race` passes; `make test-db` passes.

- [ ] **Step 7: Commit.** `[ADEVT-1785] Store a pull request's GitHub number, state and errors, and let a closed one merge`

---

### Task 2: The GitHub pulls client

**Files:**
- Create: `api/internal/vcs/github/pulls.go`, `api/internal/vcs/github/repo_pulls.go`, `api/internal/model/github_pull.go`
- Modify: `api/internal/vcs/vcs.go`, `api/CLAUDE.md`
- Test: `api/internal/vcs/github/pulls_test.go`, `api/internal/vcs/github/repo_pulls_test.go`

**Interfaces:**
- Produces, in `model`:
  ```go
  type GitHubPull struct {
      Number         int
      URL            string // html_url
      Title          string
      State          string // "open" or "closed", as GitHub says
      Merged         bool   // GitHub's merged, or merged_at set on a list row
      MergedAt       *time.Time
      MergeCommitSHA string
      HeadSHA, HeadRef, BaseRef string
      Mergeable      *bool
      MergeableState string
      UpdatedAt      time.Time
  }
  type GitHubPullPatch struct{ State, Title, Body *string }
  ```
- Produces, in `vcs`: `ErrPullsForbidden`, `ErrPullHeadMoved`, `ErrPullNotMergeable`, `ErrPullRefused`, `ErrNoToken`.
- Produces, in `github`:
  ```go
  type PullError struct{ Kind error; Message string } // Unwrap() error returns Kind
  func PullMessage(err error) string                  // the Message of a *PullError in err's chain, else ""
  func PullRefusal(err error) string                  // "exists", "no_commits" or "", from a refused create's message
  type PullListQuery struct{ Head, Base, State string; UpdatedDesc bool; PerPage int; ETag string }
  type PullPage struct{ Pulls []model.GitHubPull; Rate RateInfo; ETag string; NotModified bool }
  type PullCreate struct{ Title, Head, Base, Body string }
  type PullMerge struct{ SHA, CommitTitle string }
  func NewPullsClient(baseURL string, client *http.Client) *PullsClient
  func (c *PullsClient) List(ctx context.Context, repoURL, token string, q PullListQuery) (PullPage, error)
  func (c *PullsClient) Get(ctx context.Context, repoURL, token string, number int) (model.GitHubPull, RateInfo, error)
  func (c *PullsClient) Create(ctx context.Context, repoURL, token string, in PullCreate) (model.GitHubPull, RateInfo, error)
  func (c *PullsClient) Patch(ctx context.Context, repoURL, token string, number int, in model.GitHubPullPatch) (model.GitHubPull, RateInfo, error)
  func (c *PullsClient) Merge(ctx context.Context, repoURL, token string, number int, in PullMerge) (sha string, rate RateInfo, err error)

  type TokenResolver interface{ Resolve(ctx context.Context, repo *model.SourceRepo) (string, error) }
  func NewRepoPulls(client *PullsClient, tokens TokenResolver) *RepoPulls
  func (p *RepoPulls) Get(ctx context.Context, repo *model.SourceRepo, number int) (model.GitHubPull, error)
  func (p *RepoPulls) Merge(ctx context.Context, repo *model.SourceRepo, number int, sha, commitTitle string) (string, error)
  func (p *RepoPulls) Patch(ctx context.Context, repo *model.SourceRepo, number int, patch model.GitHubPullPatch) (model.GitHubPull, error)
  ```

- [ ] **Step 1: Write the failing tests** (`httptest`, as `newTestIssueClient` does):
  - `TestPullsClient_SendsOnlyListedRequests`: call all five methods; the recorded `METHOD path` list equals exactly `GET /repos/acme/api/pulls`, `GET /repos/acme/api/pulls/7`, `POST /repos/acme/api/pulls`, `PATCH /repos/acme/api/pulls/7`, `PUT /repos/acme/api/pulls/7/merge`.
  - `TestPullsClient_EmptyTokenSendsNothing`: each method with `""` answers `vcs.ErrNoToken` and the server sees no request.
  - `TestPullsClient_MergeBody`: the body is exactly `{"sha":"<sha>","merge_method":"merge","commit_title":"[P-1] Merge branch 'b'"}`; a 200 `{"sha":"m","merged":true}` answers `"m"`.
  - `TestPullsClient_ListQuery` (Review Focus 2): `Head: "acme:feat/x #1'y"` arrives as that exact string in `r.URL.Query().Get("head")`; `UpdatedDesc` sends `sort=updated&direction=desc`; `State: "all"`, `PerPage: 100`; an ETag is sent as `If-None-Match` and a 304 answers `NotModified`.
  - `TestPullsClient_StatusMapping` (table): 401 `ErrAuth`; 404 `ErrNotFound`; 429 and 403 with `X-RateLimit-Remaining: 0` `ErrRateLimited`; 403 otherwise `ErrPullsForbidden` whose message is the `X-Accepted-GitHub-Permissions` value; merge 405 and merge 422 `ErrPullNotMergeable`; merge 409 `ErrPullHeadMoved`; create 422 and patch 422 `ErrPullRefused`; 500 an error that matches none of the sentinels.
  - `TestPullsClient_MessageIsBoundedAndScrubbed` (Review Focus 4): a 405 body whose `message` is 2,000 characters holding the token and `<script>` gives a `PullMessage` of at most 500 characters, without the token, with the `<script>` text left as text.
  - `TestPullsClient_DecodesAPull`: `html_url`, `head.sha`, `head.ref`, `base.ref`, `mergeable: null`, `mergeable_state`, `merge_commit_sha`, `updated_at` (UTC); a list row with `merged_at` set and no `merged` field has `Merged` true.
  - `TestPullRefusal`: "A pull request already exists for acme:b." is `exists`; "No commits between main and b" is `no_commits`.
  - `TestRepoPulls_ResolvesTheCredential`: a resolver answering `""` gives `vcs.ErrNoToken`; a resolver error is returned wrapped; a token reaches the client.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/vcs/... -run 'Pull' -race` fails to compile.

- [ ] **Step 3: Implement.** `PullsClient` has its own request function (method, path, JSON body), the same headers as `getter.newRequest`, `fetchTimeout` for reads and 30 s for writes, `jsonBodyLimit` on the answer. An error body's `message` (and the first `errors[].message`) is read for 403, 405, 409 and 422. Do not embed or change `getter`.

- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/vcs/... -race` passes, with `TestIssueClient_OnlySendsGET` and `TestActionsClient_OnlySendsGET` unchanged.

- [ ] **Step 5: Change the rule.** In `api/CLAUDE.md`, the "Send only `GET` from `api/internal/vcs/github`" rule becomes: only `PullsClient` writes, and only the requests its test lists; **Enforced** by `TestPullsClient_SendsOnlyListedRequests`, `TestIssueClient_OnlySendsGET` and `TestActionsClient_OnlySendsGET`; **Convention** for a new client. Run `make lint-docs`; it passes.

- [ ] **Step 6: Commit.** `[ADEVT-1785] Add the GitHub pulls client, the one client that writes`

---

### Task 3: Send entry points for a pull request

**Files:**
- Modify: `api/internal/service/repo_send.go`
- Test: `api/internal/service/repo_send_test.go`

**Interfaces:**
- Consumes: `model.RepoSend.PullRequestID` (Task 1); `RepoSendService.compute`.
- Produces:
  ```go
  // Relation is the branch's relation to GitHub's (model.SendRelation*), "" when Weaver has no such branch,
  // and the first block that stops a send (a model.SendErr* key), "" when none. It checks no caller.
  func (s *RepoSendService) Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error)
  // RequestForPullRequest requests a send of pr's head branch at pr's stored head. It checks no caller and
  // keeps every other refusal of Request. A send already pending or sending for the branch is not an error:
  // it answers (nil, nil).
  func (s *RepoSendService) RequestForPullRequest(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error)
  // LatestSend is the branch's latest send, nil when it has none.
  func (s *RepoSendService) LatestSend(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
  ```

- [ ] **Step 1: Write the failing tests** (with `newRSFixture`):
  - `TestRepoSend_RequestForPullRequest_Creates`: relation `ahead` creates one row with `PullRequestID == pr.ID`, `RequestedBy == pr.AuthorID`, `Commit == *pr.HeadCommit`, `ExpectedUpstream` the upstream tip; relation `new` creates one with a nil `ExpectedUpstream`.
  - `TestRepoSend_RequestForPullRequest_KeepsEveryOtherRefusal` (table): not GitHub `send_provider_unsupported`; not synced `send_not_synced`; no credential `send_no_credential`; `diverged` `send_diverged`; `same` and `behind` `send_nothing_to_send`; Weaver's tip is not `pr.HeadCommit` `send_branch_moved`; each creates nothing.
  - `TestRepoSend_RequestForPullRequest_ActiveSendIsNotAnError`: a pending send of the branch answers `(nil, nil)`; a create that loses the unique-index race answers the same.
  - `TestRepoSend_RequestForPullRequest_NeedsNoCaller`: it takes no `AuthInfo`; and `TestRepoSend_Request_StillRefusesAKeyAndANonAdmin` (the existing refusals stay green).
  - `TestRepoSend_Relation`: answers each of the five relations and `""` for a missing branch, with `blocked` as `compute` sets it.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/service -run 'RepoSend' -race`: undefined methods.

- [ ] **Step 3: Implement** the three methods over `compute(ctx, repo, branch, false)`; no handler calls them.

- [ ] **Step 4: Run the tests.** Same command passes.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Let a pull request request the send of its own head branch`

---

### Task 4: Merge through GitHub

**Files:**
- Modify: `api/internal/service/pull_request.go`, `api/internal/service/pull_request_merge.go`, `api/internal/service/pull_request_compare.go`, `api/internal/handler/pull_request.go`, `api/cmd/server/main.go`
- Create: `api/internal/service/pull_request_github_errors.go`
- Test: `api/internal/service/pull_request_merge_test.go`, `api/internal/service/pull_request_compare_test.go`, `api/internal/handler/pull_request_merge_test.go`, `api/internal/handler/pull_request_test.go`

**Interfaces:**
- Consumes: Task 1's `SetMerged`; Task 2's `RepoPulls`; Task 3's `Relation`.
- Produces, in `service`:
  ```go
  type PullRequestGitHub interface {
      Get(ctx context.Context, repo *model.SourceRepo, number int) (model.GitHubPull, error)
      Merge(ctx context.Context, repo *model.SourceRepo, number int, sha, commitTitle string) (string, error)
      Patch(ctx context.Context, repo *model.SourceRepo, number int, patch model.GitHubPullPatch) (model.GitHubPull, error)
  }
  type PullRequestBranches interface {
      Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error)
  }
  type PullRequestPullSync interface {
      RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
  }
  // PullRequestDeps gains: GitHub PullRequestGitHub; Branches PullRequestBranches; PullSync PullRequestPullSync.
  // PullRequestDeps loses: Lander. PullRequestLander and pullRequestSessionEnded are deleted.
  func mergeCommitTitle(items []model.PullRequestItem, branch string) string
  // githubCallError maps an error from PullRequestGitHub to the keyed error a handler returns.
  // unconfirmedKey names the 503 for an outcome nobody knows.
  func githubCallError(err error, unconfirmedKey string) error
  func (s *PullRequestService) GitHubEnabled() bool // the mirror and the GitHub client are both configured
  ```
  `PullRequestMerge.Land` stays in the struct and is always nil.
- `PullRequestPullSync` is satisfied by Task 7's repository; until Task 10 wires it, the server leaves it nil and the service skips a nil one.

- [ ] **Step 1: Write the failing service tests** (rewrite `mergeFixture` to return a fake `prGitHub` and a fake `prBranches` in place of `prLander`; give the fixture's repository `Provider: github` and `URL: "https://github.com/acme/api"`, and the seeded pull request `GitHubNumber: 348`, `GitHubHead: cmpHead`):
  - `TestPullRequestService_Merge_MergesOnGitHubAndRecords`: one `Get(348)` then one `Merge(348, cmpHead, "[PROJ-7] Merge branch '<branch>'")`; the row is merged with `LandedCommit` GitHub's sha; one `merged` event with metadata `commit` (GitHub's sha), `head`, `base`, `via: "weaver"`; `res.Land == nil`; a mirror sync was requested.
  - `TestPullRequestService_Merge_RefusesAnyKey`: `KeyType` `user` and `system` each get `model.ErrForbidden` with key `pull_request_merge_requires_sign_in` before the pull request is loaded (the store sees no read); a member's session (`KeyType ""`) passes.
  - `TestPullRequestService_Merge_Refusals` (table, in this order; each makes no `Merge` call): already merged answers the row unchanged with no GitHub call; closed `pull_request_closed`; no stored head `pull_request_not_in_mirror`; another `head` `pull_request_head_moved`; no `GitHubNumber` `pull_request_not_on_github` with param `reason` = the stored `GitHubErrorKey`, else `send_provider_unsupported` for a non-GitHub repository, else `pending`; base relation `ahead`, `diverged` or `new` `pull_request_base_ahead`; GitHub says closed `pull_request_closed`; GitHub's head differs `pull_request_head_moved`.
  - `TestPullRequestService_Merge_GitHubAnswers` (table over `Merge`'s error): `ErrPullNotMergeable` → `ErrConflict` `pull_request_not_mergeable` with param `detail` GitHub's message; `ErrPullHeadMoved` → `pull_request_head_moved`; `ErrPullsForbidden` → `pull_request_github_forbidden` with `detail`; `ErrAuth` → `repo_auth_failed`; `ErrNotFound` → `repo_not_found`; `ErrNoToken` → `send_no_credential` (Review Focus 5); `ErrRateLimited` → `ErrUnavailable` `repo_rate_limited`; any other error → `ErrUnavailable` `pull_request_merge_unconfirmed`. Each records nothing and requests a pull sync.
  - `TestPullRequestService_Merge_AlreadyMergedOnGitHubIsRecorded`: `Get` answers merged with a merge commit and time; no `Merge` call; the row is merged with that commit and time; the items move with `RunTransitionActions: true` as the presser.
  - `TestPullRequestService_Merge_ConcurrentPressMovesItemsOnce` (Review Focus 1): with `fx.store.mergeRace`, the call answers the merged row, `ItemMoves` is empty and the mover saw no call.
  - `TestMergeCommitTitle` (Review Focus 3): the session item's display ID wins; else the first linked item's; no items gives `Merge branch 'b'`; a branch `feat/x'y` is kept verbatim.
  - `TestPullRequestService_Compare_LandedInBaseOnlyForOldMerges`: a merged row with a `GitHubNumber` has `LandedInBase == nil`; one without keeps today's answer.
  - The existing item-move tests stay, on the new fixture.

- [ ] **Step 2: Write the failing handler tests** (`newPRHEnv` gains `prhGitHub` and `prhBranches`; the env's repository gets `Provider` and `URL`):
  - `TestPullRequestHandler_Merge_MergesOnGitHub`: 200, `state: merged`, `landed_commit` GitHub's sha, `land: null`, `item_moves` an array.
  - `TestPullRequestHandler_Merge_Roles` (rewrite): viewer 403; customer and non-member 404; **a member's user key 403 with error key `pull_request_merge_requires_sign_in`**; a system key 403 with the same key; a member's session and a global admin's session 200.
  - `TestPullRequestHandler_Merge_GitHubRefusals`: 405 from GitHub → 409 `pull_request_not_mergeable` whose body carries GitHub's message; unknown outcome → 503 `pull_request_merge_unconfirmed`; rate limit → 503 `repo_rate_limited`.
  - `TestPullRequestHandler_Merge_RetryAfterUnconfirmed` (rewrite): first press 503; GitHub now reports merged; second press 200 merged, one `merged` event.
  - Delete the merge handler tests that drive loom's land (`_LoomErrors`, `_Loom404LeavesTheSessionLive`) and the `prLander` fake. `AgentSessionService.LandSession` and its own tests stay untouched: the Agents workspace's Land route calls it.

- [ ] **Step 3: Run them to see them fail.** `cd api && go test ./internal/service ./internal/handler -run 'PullRequest' -race`.

- [ ] **Step 4: Implement `Merge`** in the order of spec 6: the key refusal first, then `load(write)`, checks 1 to 6, `GitHub.Get`, `GitHub.Merge`, then `context.WithoutCancel`, `SetMerged`, the moves by the call that recorded, a mirror sync request, the re-read. `landedInBase` answers nil when `pr.GitHubNumber != nil`. `handlePullRequestError` writes a keyed 403 through `writeErrorFromService` when the forbidden error carries a key.

- [ ] **Step 5: Wire the server.** In `api/cmd/server/main.go`: hold the App client in a variable (`appClient := ghapp.New(…)` inside `if ghAppCfg != nil`); build `repoCreds := workers.NewRepoCredentials(encryptor, log.Logger)` and call `repoCreds.SetGitHubApp(repository.NewGitHubInstallationRepository(db), appClient)` only when the App is configured; hold `repoSendService := service.NewRepoSendService(repoSendDeps)` in a variable (the handler takes it); set `pullRequestDeps.GitHub = vcsgithub.NewRepoPulls(vcsgithub.NewPullsClient(cfg.GitHubAPIURL, &http.Client{Timeout: 35 * time.Second}), repoCreds)` and `pullRequestDeps.Branches = repoSendService`; delete `pullRequestDeps.Lander`.

- [ ] **Step 6: Run the tests.** `cd api && go test ./internal/service ./internal/handler ./cmd/... -race` passes. `make lint-docs`: if it names a deleted test, fix that reference in `docs/ARCHITECTURE.md` now (the full rewrite is Task 15).

- [ ] **Step 7: Commit.** `[ADEVT-1785] Merge a pull request on GitHub at the reviewed head, signed in only`

---

### Task 5: Close, reopen and edit write to GitHub first

**Files:**
- Modify: `api/internal/service/pull_request.go`
- Test: `api/internal/service/pull_request_test.go`, `api/internal/handler/pull_request_test.go`

**Interfaces:**
- Consumes: `PullRequestGitHub.Patch`, `githubCallError` (Task 4).
- Produces: no new exported names. `closed` and `reopened` events gain metadata `via: "weaver"`.

- [ ] **Step 1: Write the failing tests.**
  - `TestPullRequestService_Close_PatchesGitHubFirst`: with a `GitHubNumber`, one `Patch(state: "closed")` precedes `SetState`; the event has `via: "weaver"`.
  - `TestPullRequestService_Close_GitHubRefusalChangesNothing`: `ErrPullRefused` → `ErrConflict` `pull_request_github_refused` with `detail`; the row stays open, no event.
  - `TestPullRequestService_Close_UnknownOutcomeChangesNothing`: a plain error → `ErrUnavailable` `pull_request_github_unconfirmed`; the row stays open; a pull sync is requested.
  - `TestPullRequestService_Close_GoneOnGitHubClosesWeaverAlone`: `vcs.ErrNotFound` from `Patch` closes the row.
  - `TestPullRequestService_Reopen_PatchesGitHubFirst`: `Patch(state: "open")`; the "another open pull request on the branch" refusal still comes before any GitHub call.
  - `TestPullRequestService_Update_PatchesTitleAndBody`: only changed fields are sent (`Title` for the title, `Body` for the description); an unchanged edit sends nothing; a refusal saves nothing.
  - `TestPullRequestService_StateAndEdit_WithoutAGitHubNumberStayLocal`: no `Patch` call for Close, Reopen and Update.
  - Handler: `TestPullRequestHandler_Close_GitHubRefused` 409 with the key and GitHub's message; `TestPullRequestHandler_Close_Unconfirmed` 503.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/service ./internal/handler -run 'PullRequest.*(Close|Reopen|Update|StateAndEdit)' -race`.

- [ ] **Step 3: Implement** in `setState` and `Update`: load the repository, `Patch` when `pr.GitHubNumber != nil` and `s.github != nil`, then today's write.

- [ ] **Step 4: Run the tests.** Same command passes, and the whole package: `cd api && go test ./internal/service ./internal/handler -race`.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Close, reopen and retitle a pull request on GitHub before Weaver records it`

---

### Task 6: The API's shape

**Files:**
- Modify: `api/internal/service/pull_request.go`, `api/internal/handler/pull_request.go`, `api/cmd/server/main.go`
- Test: `api/internal/handler/pull_request_test.go`, `api/internal/service/pull_request_test.go`

**Interfaces:**
- Consumes: Task 1's fields and `ClearGitHubError`; `PullRequestPullSync` (Task 4).
- Produces:
  ```go
  // service: PullRequestDetail gains MayWrite bool (the caller may write this pull request).
  func (s *PullRequestService) RetryGitHub(ctx context.Context, info *model.AuthInfo, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error)
  ```
  ```go
  // handler: on pullRequestBase
  GitHub *pullRequestGitHubResponse `json:"github"`
  type pullRequestGitHubResponse struct {
      Number         *int       `json:"number"`
      URL            *string    `json:"url"`
      Head           *string    `json:"head"`
      Mergeable      *bool      `json:"mergeable"`
      MergeableState *string    `json:"mergeable_state"`
      Error          *string    `json:"error"`
      Detail         *string    `json:"detail"`
      SyncedAt       *time.Time `json:"synced_at"`
  }
  // agentPullRequestResponse gains: GitHubURL *string `json:"github_url"`
  ```
  Route: `POST /api/v1/{namespace}/projects/{projectKey}/pull-requests/{repoId}/{number}/github/retry`, 202 with the pull request.

- [ ] **Step 1: Write the failing handler tests.**
  - `TestPullRequestHandler_Get_GitHubBlock`: `github` is `null` for a non-GitHub repository and when the service has no mirror; for a GitHub repository it is an object with `number` and `url` null before the create; after `SetGitHubOpened` they are set.
  - `TestPullRequestHandler_Get_DetailOnlyForWriters`: with a stored error and detail, a member reads `detail`; a viewer reads `error` and `detail: null`. A list row's `detail` is always null.
  - `TestPullRequestHandler_RetryGitHub`: a member gets 202, the error columns are cleared and a pull sync is requested; a viewer gets 403; an unknown pull request 404. Add the route to the test router's copy of the route block.
  - `TestPullRequestHandler_OpenForAgentSession_GitHubURL`: `github_url` is null on a new one and the URL on an already-open one that has it.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/handler -run 'PullRequest' -race`.

- [ ] **Step 3: Implement.** `MayWrite` is set wherever a detail is built for a caller (`Get` from `loadAs`'s role, true on the write paths). The handler builds `github` only when `h.svc.GitHubEnabled()` and `p.RepositoryProvider == model.SourceRepoProviderGitHub`. Register the route in `api/cmd/server/main.go` beside `/merge`.

- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/handler ./internal/service -race` passes.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Show a pull request's GitHub state in the API, and add Try again`

---

### Task 7: The sync's store and config

**Files:**
- Create: `api/internal/repository/github_pull_sync.go`, `api/internal/config/pull_sync.go`, `api/internal/model/pull_sync.go`
- Test: `api/internal/repository/github_pull_sync_test.go`, `api/internal/repository/github_pull_sync_db_test.go`, `api/internal/config/pull_sync_test.go`

**Interfaces:**
- Produces:
  ```go
  // model
  const ( PullSyncOK = "ok"; PullSyncError = "error" )
  const ( MinPullSyncInterval = 15 * time.Second; MaxPullSyncInterval = 24 * time.Hour )
  type PullSyncClaim struct{ Repo SourceRepo; Token uuid.UUID; ETag string }
  type PullSyncResult struct{ Status string; ErrorKey *string; ETag string }
  // repository
  func NewGitHubPullSyncRepository(db *sql.DB) *GitHubPullSyncRepository
  func (r *GitHubPullSyncRepository) ClaimDue(ctx context.Context, staleBefore, closedSince time.Time, lease time.Duration) (*model.PullSyncClaim, error)
  func (r *GitHubPullSyncRepository) RecordResult(ctx context.Context, repoID, token uuid.UUID, res model.PullSyncResult) error
  func (r *GitHubPullSyncRepository) RequestSync(ctx context.Context, repoIDs []uuid.UUID, minAge time.Duration) (int64, error)
  // config
  type PullSync struct{ Interval, PollInterval, Timeout time.Duration; Concurrency int }
  func LoadPullSync(getenv func(string) string) PullSync
  ```

- [ ] **Step 1: Write the failing tests.**
  - `TestPullSyncClaimQuery_Shape` (text, `requireAll`): `mirrorWantedSQL`, `sr.provider = 'github'`, `FOR NO KEY UPDATE OF sr SKIP LOCKED`, the lease guard, and the `EXISTS` on `pull_requests` for an open row or a closed row with a `github_number` and `closed_at >=` the parameter.
  - `TestDB_PullSync_Claim`: a repository with an open pull request is claimed once (a second claim before the lease ends answers nil); one with no pull request, with only a merged one, or with only a closed one older than `closedSince` is never claimed; a claimed-then-recorded repository is not due again until `staleBefore` passes; `RequestSync` makes it due at once and claimed first.
  - `TestDB_PullSync_RecordResultNeedsTheLease`: the right token stores status, error key and ETag and clears the lease; another token answers `model.ErrNotFound` and changes nothing.
  - `TestLoadPullSync_Defaults`: `{Interval: time.Minute, PollInterval: 5 * time.Second, Timeout: 2 * time.Minute, Concurrency: 2}`; `_Overrides`; `_ZeroIntervalTurnsItOff` (`PULL_SYNC_INTERVAL=0` gives 0); `_InvalidKeepsDefaults` (`abc`, `-5m`, `7s` below the minimum).

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/repository ./internal/config -run 'PullSync' -race`.

- [ ] **Step 3: Implement**, modelled on `ciClaimDueQuery`, `ciRecordResultQuery` and `ciRequestSyncQuery` without the anonymous and backlog terms: due when never attempted, or a sync was requested since the last attempt, or `last_attempt_at < staleBefore`. `LoadPullSync` uses `envSyncInterval(getenv, "PULL_SYNC_INTERVAL", &c.Interval, model.MinPullSyncInterval, model.MaxPullSyncInterval, true)` and the env names `PULL_SYNC_POLL_INTERVAL`, `PULL_SYNC_TIMEOUT`, `PULL_SYNC_CONCURRENCY`.

- [ ] **Step 4: Check the SQL** with `scripts/pg-scratch.sh` and `PREPARE`, then run `cd api && go test ./internal/repository ./internal/config -race` and `make test-db`. All pass.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Add the pull request sync's claim, its result and its config`

---

### Task 8: The sync's open and update steps

**Files:**
- Create: `api/internal/service/pull_request_github.go`
- Test: `api/internal/service/pull_request_github_test.go`

**Interfaces:**
- Consumes: Task 1's repository methods; Task 3's `RequestForPullRequest`, `Relation`, `LatestSend`; `github.PullRefusal`, `github.PullMessage`.
- Produces:
  ```go
  // PullRequestGitHubSession is GitHub for one repository's sync: one resolved credential, one request budget.
  type PullRequestGitHubSession interface {
      ListOpenByHead(ctx context.Context, branch, base string) ([]model.GitHubPull, error)
      ListUpdated(ctx context.Context, etag string) (pulls []model.GitHubPull, newETag string, notModified bool, err error)
      Get(ctx context.Context, number int) (model.GitHubPull, error)
      Create(ctx context.Context, title, head, base, body string) (model.GitHubPull, error)
      Spent() bool // the budget is used up or the credential's reserve is reached: send nothing more
  }
  type PullRequestGitHubStore interface { /* SetMerged, SetState, SetGitHubOpened, SetGitHubError, ClearGitHubError, RecordGitHubState, ListForGitHubSync, Items */ }
  type PullRequestSends interface {
      Relation(ctx context.Context, repo *model.SourceRepo, branch string) (relation, blocked string, err error)
      RequestForPullRequest(ctx context.Context, repo *model.SourceRepo, pr *model.PullRequest) (*model.RepoSend, error)
      LatestSend(ctx context.Context, repoID uuid.UUID, branch string) (*model.RepoSend, error)
  }
  type PullRequestSyncMirror interface {
      Exists(repoID uuid.UUID) bool
      BranchTips(ctx context.Context, repoID uuid.UUID, branch string) (local, upstream string, err error)
      MergeBase(ctx context.Context, repoID uuid.UUID, a, b string) (string, error)
  }
  type PullRequestGitHubDeps struct {
      PullRequests PullRequestGitHubStore
      Sends        PullRequestSends
      Mirror       PullRequestSyncMirror
      MirrorSync   PullRequestMirrorSync
      Items        PullRequestItems
      Projects     PullRequestProjects
      ItemMover    PullRequestItemMover
      ItemWorkflows PullRequestItemWorkflows
      Log          ActivityRecorder
      Now          func() time.Time // nil: time.Now
  }
  func NewPullRequestGitHubService(d PullRequestGitHubDeps) *PullRequestGitHubService
  // SyncRepository runs the open, update and mirror steps for repo and answers the change feed's new ETag.
  func (s *PullRequestGitHubService) SyncRepository(ctx context.Context, repo *model.SourceRepo, gh PullRequestGitHubSession, etag string) (string, error)
  // NoCredential stores send_no_credential on repo's open pull requests that have no GitHub number.
  func (s *PullRequestGitHubService) NoCredential(ctx context.Context, repo *model.SourceRepo) error
  ```
  Constants: `pullSyncCreateLimit = 3` (creates per sync), `pullSyncClosedWindow = 30 * 24 * time.Hour`, `pullSyncBackoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, time.Hour}`. This task leaves the mirror step as a stub that returns `etag`.
- Error keys a person must cure (no retry until the head moves or Try again): `send_no_write_access`, `send_branch_protected`, `send_refused`, `send_no_credential`, `send_provider_unsupported`, `send_diverged`, `repo_auth_failed`, `repo_not_found`, `repo_app_unavailable`, `pull_request_github_forbidden`, `pull_request_github_refused`, `pull_request_base_not_on_github`, `pull_request_nothing_to_merge`. Every other key backs off.

- [ ] **Step 1: Write the failing tests** (fakes for the store, the sends, the mirror and the session; a fixed `Now`):
  - `TestPullSync_Open_RequestsASendWhenGitHubLacksTheHead`: relation `new` and `ahead` each make one `RequestForPullRequest` and no GitHub request.
  - `TestPullSync_Open_WaitsWhileASendIsActiveOrBehind`: a pending send, and relation `behind`, each do nothing and store no error.
  - `TestPullSync_Open_CreatesWhenGitHubHasTheHead`: relation `same`; `ListOpenByHead(branch, base)` empty; `Create(title, branch, base, description)` with the pull request's own title and description and nothing added; `SetGitHubOpened(number, url, head)` with a `github_opened` event of metadata `number` and `adopted: false`; one server log entry `pull_request.github_open`.
  - `TestPullSync_Open_AdoptsAnOpenGitHubPullRequest`: the list has one; no `Create`; `adopted: true`.
  - `TestPullSync_Open_CreateRepeatedAfterACrash`: `Create` succeeded but `SetGitHubOpened` failed; the next run finds it in the list and adopts it; `Create` was called once in all.
  - `TestPullSync_Open_ExistsRefusalListsAgain`: `Create` answers a refusal `exists`; the step lists again and adopts.
  - `TestPullSync_Open_HeadAlreadyOnGitHubsBaseIsMerged`: `MergeBase(head, upstreamBase) == head`; the row is merged with `LandedCommit == head`, event `via: "github"`, no actor, no GitHub request (the moves are Task 9's).
  - `TestPullSync_Open_NothingToMerge`: `Create` answers `no_commits`; `pull_request_nothing_to_merge` is stored.
  - `TestPullSync_Open_BaseNotOnGitHub`: no upstream tip for the base stores `pull_request_base_not_on_github`.
  - `TestPullSync_Open_Diverged`: stores `send_diverged`.
  - `TestPullSync_Open_FailedSendIsReadNotRepeated`: the branch's latest send failed at the stored head with `send_no_write_access`; that key and the send's detail are stored and no new send is requested.
  - `TestPullSync_Open_PersonCureWaitsForANewHeadOrTryAgain`: with a stored person-cure key and `GitHubErrorHead == HeadCommit` the step does nothing; after the head moves it tries again; after `ClearGitHubError` it tries again.
  - `TestPullSync_Open_BackoffEndsAtAnHour`: a create that fails with an error matching no sentinel stores `repo_fetch_failed` (a rate limit stores `repo_rate_limited`, a failed send's `send_timeout` or `send_failed` is stored as it is) with `GitHubNextAttemptAt` one minute on; attempts 2, 3, 4 and 9 give 5 m, 30 m, 1 h and 1 h; nothing is tried before that time.
  - `TestPullSync_Open_CreatesAreCapped`: five ready pull requests give three `Create` calls.
  - `TestPullSync_Open_StopsWhenSpent`: `Spent()` true before a create sends none and stores no error.
  - `TestPullSync_Update_SendsANewHead`: a pull request with a number whose branch is `ahead` requests a send; `same` requests none.
  - `TestPullSync_NoCredential` (Review Focus 5): open rows without a number get `send_no_credential`; a row with a number keeps it and its number.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/service -run 'PullSync' -race`.

- [ ] **Step 3: Implement** the open step (spec 5, steps 0 to 3), the update step and the failure rule. Every stored error passes `pr.HeadCommit` as `github_error_head`.

- [ ] **Step 4: Run the tests.** Same command passes.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Sync: send a pull request's branch and create or adopt its GitHub pull request`

---

### Task 9: The sync's mirror step, and a merge read from GitHub

**Files:**
- Modify: `api/internal/service/pull_request_github.go`, `api/internal/service/pull_request_merge.go`
- Create: `api/internal/service/pull_request_item_moves.go`
- Test: `api/internal/service/pull_request_github_test.go`, `api/internal/service/pull_request_merge_test.go`, `api/internal/service/workitem_test.go` (or the file that holds `WorkItemService.Update`'s tests)

**Interfaces:**
- Consumes: Task 8's service and session.
- Produces:
  ```go
  // mergedItemMover moves a merged pull request's linked items; PullRequestService and PullRequestGitHubService each hold one.
  type mergedItemMover struct { /* links, items, projects, workflows, mover, log */ }
  func (m *mergedItemMover) move(ctx context.Context, info *model.AuthInfo, pr *model.PullRequest, runActions bool, trigger string) []PullRequestItemMove
  // systemMergeActor is who a merge read from GitHub moves items as.
  func systemMergeActor() *model.AuthInfo // &model.AuthInfo{KeyType: model.KeyTypeSystem, KeyName: "github-pull-requests"}
  ```
  Constant: `pullSyncMergeableLimit = 10` (single reads per sync). The worker's moves are logged with `model.ServerLogTriggerSchedule`.

- [ ] **Step 1: Write the failing tests.**
  - `TestPullSync_Mirror_MergedOnGitHub`: a feed row for a tracked number with `Merged` and a newer `UpdatedAt` merges the open row with GitHub's `MergeCommitSHA` and `MergedAt`, event `via: "github"` and no actor, requests a mirror sync, and moves the linked item with `RunTransitionActions: false` as `systemMergeActor()`; one `pull_request.item_move` entry with trigger `schedule`.
  - `TestPullSync_Mirror_LostRaceMovesNothing`: `SetMerged` answers false; no move.
  - `TestPullSync_Mirror_MergedWhileClosedInWeaver`: a closed row becomes merged.
  - `TestPullSync_Mirror_ClosedOnGitHub`: the open row closes with `via: "github"`, no actor.
  - `TestPullSync_Mirror_ReopenedOnGitHub`: the closed row reopens; when `SetState` answers `model.ErrAlreadyExists` it stays closed and `pull_request_reopen_blocked` is stored.
  - `TestPullSync_Mirror_OlderRowsAreSkipped`: a row whose `UpdatedAt` is not after `GitHubUpdatedAt` changes nothing.
  - `TestPullSync_Mirror_ETag`: the stored ETag is sent; `notModified` applies nothing and keeps it; a fresh read answers the new one.
  - `TestPullSync_Mirror_StaleMergeabilityIsReadAgain`: a single `Get` for an open row whose `GitHubHead` changed, whose base upstream tip differs from `GitHubCheckedBase`, or whose `GitHubMergeable` is nil; none for a fresh one; the read stores `mergeable`, `mergeable_state` and the base tip with `MergeableRead`.
  - `TestPullSync_Mirror_MergeabilityReadsAreCapped`: fifteen stale rows give ten `Get` calls, least recently synced first.
  - `TestPullRequestService_Merge_MovesThroughTheSharedMover`: the Task 4 move tests pass unchanged on the extracted mover.
  - `TestWorkItemService_Update_AsTheSystemMergeActor`: through the real `WorkItemService` and its existing test fixture, `UpdateWithWarnings` with `systemMergeActor()` moves an item's status and records the event with the system-key actor. **If this cannot pass without changing `WorkItemService`'s role rules, stop and report: do not widen them.**

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/service -run 'PullSync|Merge|SystemMergeActor' -race`.

- [ ] **Step 3: Implement.** Move `moveMergedItems`, `moveMergedItem`, `itemMoveFailed`, `recordItemMove` and `statusDisplayName` onto `mergedItemMover` (the `RunTransitionActions` value and the log trigger become parameters). The mirror step is spec 5's: one `ListUpdated`, apply, then the capped single reads. Task 8's "head already on GitHub's base" merge now calls the mover too.

- [ ] **Step 4: Run the tests.** `cd api && go test ./internal/service -race` passes.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Sync: read GitHub's state back, and move items for a merge made there`

---

### Task 10: The worker task and its wiring

**Files:**
- Create: `api/internal/workers/pull_sync.go`
- Modify: `api/internal/workers/repo_send.go`, `api/internal/service/pull_request.go` (Open), `api/internal/service/pull_request_heads.go`, `api/cmd/worker/main.go`, `api/cmd/server/main.go`, `docker-compose.e2e.yml`, `api/internal/workers/CLAUDE.md`, and the env docs that list `CI_SYNC_*` (find with `grep -rn CI_SYNC_INTERVAL --include='*.md' --include='*.template' --include='*.yml' .`)
- Test: `api/internal/workers/pull_sync_test.go`, `api/internal/workers/repo_send_test.go`, `api/internal/service/pull_request_heads_test.go`, `api/internal/service/pull_request_test.go`

**Interfaces:**
- Consumes: Task 7's repository and config; Task 8 and 9's `SyncRepository` and `NoCredential`; `*github.PullsClient`; `credentialResolver`.
- Produces:
  ```go
  type PullSyncConfig struct{ Interval, Timeout time.Duration; Concurrency int }
  func NewPullSyncTask(store pullSyncStore, client pullsClient, creds credentialResolver, syncer pullSyncer, cfg PullSyncConfig, logger zerolog.Logger) *PullSyncTask
  func (t *PullSyncTask) Run(ctx context.Context) error
  func (t *PullSyncTask) Shutdown()
  // set after construction; nil = request nothing
  func (t *SendTask) SetPullSync(p sendPullSync)                       // RequestSync(ctx, repoIDs, minAge)
  func (s *PullRequestHeadsService) SetPullSync(p PullRequestPullSync)
  ```
  Constants: `pullSyncRequestBudget = 30`, `pullSyncTokenReserve = 500`. Task name: `repository.pulls`.

- [ ] **Step 1: Write the failing tests.**
  - `TestPullSyncTask_SyncsAClaimedRepository`: one claim; the syncer gets the repository and the claim's ETag; the result is `ok` with the ETag the syncer answered, recorded with the claim's token.
  - `TestPullSyncTask_NoCredentialSendsNothing`: a resolver answering `""` calls `NoCredential`, makes no client call and records `ok`.
  - `TestPullSyncTask_ErrorKeys` (table): a `*CredentialError` its key; `ErrPullsForbidden` `pull_request_github_forbidden`; `ErrNotFound` `repo_not_found`; `ErrAuth` `repo_auth_failed`; `ErrRateLimited` `repo_rate_limited`; else `repo_fetch_failed`; the stored ETag is kept on an error.
  - `TestPullSyncTask_SessionBudget`: after 30 client calls `Spent()` is true and a further call sends nothing; a response with `Remaining` below 500 that is not a 304 sets `Spent()`; a 304 does not.
  - `TestPullSyncTask_SessionListByHeadNamesTheOwner`: `ListOpenByHead("feat/x", "main")` for `https://github.com/acme/api` queries `Head: "acme:feat/x"`, `Base: "main"`, `State: "open"`; `ListUpdated` queries `State: "all"`, `UpdatedDesc`, `PerPage: 100` and keeps the ETag only from that single page.
  - `TestPullSyncTask_LostLeaseDropsTheResult` and `TestPullSyncTask_ShutdownRecordsNothing`, as the CI task's.
  - `TestSendTask_FinishedPullRequestSendRequestsAPullSync`: a send with a `PullRequestID` requests one after `Finish`, sent or failed; a pressed send (nil) requests none.
  - `TestPullRequestHeads_NewHeadRequestsAPullSync`: a recorded head move requests one; an unchanged head none.
  - `TestPullRequestService_Open_RequestsAPullSync`.

- [ ] **Step 2: Run them to see them fail.** `cd api && go test ./internal/workers ./internal/service -run 'PullSync|SendTask_Finished|PullRequestHeads_NewHead|Open_RequestsAPullSync' -race`.

- [ ] **Step 3: Implement the task** on `CISyncTask`'s `Run`, `claim`, `start`, `claimNext`, `sync` shape, without settings, prune or the anonymous gate. The per-claim session wraps the client with the token, the budget and the reserve. The claim passes `now - cfg.Interval` and `now - 30 days`.

- [ ] **Step 4: Wire the worker** (`api/cmd/worker/main.go`), inside the `mirrorCfg.Enabled()` block and only when `pullCfg.Interval > 0`: move `embedCache` and `itemCheckCache` above the loom block and build one `WorkItemService` there (the loom block's `commentPoster` becomes that same value); build `service.NewRepoSendService` with the worker's repositories and reader; build `service.NewPullRequestGitHubService`; build the task with `repoSyncer.Credentials()` and `vcsgithub.NewPullsClient(cfg.GitHubAPIURL, &http.Client{Timeout: 35 * time.Second})`; `scheduler.Add(workers.PeriodicTask{Name: "repository.pulls", Interval: pullCfg.PollInterval, Fn: pullTask.Run})`; give `sendTask` and `prHeads` the pull sync repository; call `pullTask.Shutdown()` at shutdown behind a nil check. Wire the server: `pullRequestDeps.PullSync = repository.NewGitHubPullSyncRepository(db)`.

- [ ] **Step 5: Add the env.** `docker-compose.e2e.yml`, worker: `PULL_SYNC_POLL_INTERVAL=2s`, `PULL_SYNC_INTERVAL=15s`. Document the four variables wherever `CI_SYNC_*` are documented.

- [ ] **Step 6: Change the rule.** `api/internal/workers/CLAUDE.md`: the upstream-write rules say a send starts from a Send press or from an open pull request's own head branch (`RepoSendService.RequestForPullRequest`); `repository.pulls` joins the tasks that keep an ETag only for a single-page read. Check the file's budget first with `cd tools && go run ./claudemd -root .. -v`; shorten rather than exceed it.

- [ ] **Step 7: Run the tests.** `cd api && go test ./... -race` passes; `go vet ./...` passes; `make lint-docs` passes.

- [ ] **Step 8: Commit.** `[ADEVT-1785] Run repository.pulls in the worker, and ask for a sync on open, a new head and a finished send`

---

### Task 11: The page, the lists and the texts

**Files:**
- Modify: `web/src/api/pullRequests.ts`, `web/src/hooks/usePullRequests.ts`, `web/src/utils/pullRequests.ts`, `web/src/utils/repoSend.ts`, `web/src/pages/PullRequestPage.tsx`, `web/src/components/pullRequests/PullRequestHeader.tsx`, `PullRequestNotices.tsx`, `PullRequestSendNotice.tsx`, `MergePullRequestModal.tsx`, `PullRequestList.tsx`, `web/src/i18n/*.json` (nine files)
- Create: `web/src/components/pullRequests/PullRequestGitHubNotice.tsx`
- Test: `web/src/utils/pullRequests.test.ts`, `web/src/utils/repoSend.test.ts`

**Interfaces:**
- Consumes: Task 6's `github` block and retry route.
- Produces:
  ```ts
  export interface PullRequestGitHub {
    number: number | null; url: string | null; head: string | null
    mergeable: boolean | null; mergeable_state: string | null
    error: string | null; detail: string | null; synced_at: string | null
  }
  // PullRequestBase gains: github: PullRequestGitHub | null
  // MergedPullRequest.land becomes: land: null
  export async function retryPullRequestGitHub(projectKey: string, repoId: string, number: number): Promise<PullRequestDetail>
  export function useRetryPullRequestGitHub(projectKey: string, repoId: string, number: number)
  export type MergeBlock = 'not_in_mirror' | 'unsupported' | 'not_on_github' | 'sending'
  export type GitHubNotice = 'failed' | 'sending' | 'head_pending' | 'conflicts' | 'blocked'
  export function githubNotice(pr: PullRequestDetail): GitHubNotice | null
  export function pullRequestPollMs(pr: PullRequestDetail | undefined): number | false
  export function showPullRequestSendNotice(prState: string, landedInBase: boolean | null | undefined, state: RepoSendState | undefined, githubNumber: number | null): boolean
  ```

- [ ] **Step 1: Write the failing unit tests** (extend the `detail()` fixture with `github`):
  - `mergeBlock`: no head `not_in_mirror`; `github: null` `unsupported`; `github.number === null` `not_on_github`; `github.head !== head_commit` `sending`; otherwise null, **with or without a session** and when `mergeable_state` is `dirty` or `blocked`.
  - `githubNotice`: null for a closed or merged pull request and for `github: null`; `failed` when `error` is set (it wins over the rest); `sending` when the number is null; `head_pending` when the heads differ; `conflicts` for `dirty`; `blocked` for `blocked`; null for `clean`, `unstable` and `null`.
  - `pullRequestPollMs`: `5000` for an open pull request whose notice is `sending` or `head_pending`, or whose `github.mergeable` is null with a number; `false` otherwise and for `undefined`.
  - `eventLine`: `github_opened` gives its own text with `{number}`; `merged` with `via: 'github'` gives the "on GitHub" text.
  - `showPullRequestSendNotice`: false whenever `githubNumber` is not null.

- [ ] **Step 2: Run them to see them fail.** `cd web && npx vitest run src/utils/pullRequests.test.ts src/utils/repoSend.test.ts`.

- [ ] **Step 3: Implement the modules and hooks.** `usePullRequest` gets `refetchInterval: (q) => pullRequestPollMs(q.state.data)`. `useRetryPullRequestGitHub` invalidates the detail, events and lists scopes on success; its caller reads the result with `await mutateAsync()`. Keep `web/src/utils/pullRequests.ts` free of `@/api/client` (type imports only).

- [ ] **Step 4: Change the components.**
  - `PullRequestHeader`: beside the state badge, when `safeLinkHref(pr.github?.url ?? undefined)` is not null, an anchor `data-testid="pull-request-github-link"` (`target="_blank" rel="noopener noreferrer"`, an `ExternalLink` icon) with the text of `pullRequests.github.link`. The merge tooltip reads `pullRequests.merge.blocked.<MergeBlock>`.
  - `PullRequestGitHubNotice` (rendered by the page above `PullRequestNotices`): one `<p role="status" data-testid="pull-request-github-notice-<kind>">`; for `failed` the text is `getLocalizedError`-style: `t('errors.' + pr.github.error)` followed by `pr.github.detail` as a plain text child, and, unless `readOnly`, a `Button data-testid="pull-request-github-retry"`. No Modal.
  - `MergePullRequestModal`: the body uses the new `pullRequests.merge.body`.
  - `PullRequestPage`: drop `landNotices` and `merged.land`; pass `pr.github?.number ?? null` to the send notice.
  - `PullRequestList`: in the title cell, after the title, muted text `pullRequests.github.number` when `pr.github?.number` is set. No new column.

- [ ] **Step 5: Add the texts** to `en.json`, then to the other eight files with the same placeholders:

  | Key | English |
  |---|---|
  | `pullRequests.github.link` | `GitHub #{{number}}` |
  | `pullRequests.github.number` | `GitHub #{{number}}` |
  | `pullRequests.github.retry` | `Try again` |
  | `pullRequests.github.notice.sending` | `Sending this branch to GitHub and opening the pull request there.` |
  | `pullRequests.github.notice.head_pending` | `GitHub has not received the latest commit yet.` |
  | `pullRequests.github.notice.conflicts` | `GitHub reports conflicts with {{base}}. A session must merge {{base}} into this branch.` |
  | `pullRequests.github.notice.blocked` | `GitHub will not merge this yet: required checks or reviews are missing.` |
  | `pullRequests.merge.body` (changed) | `Merges {{commit}}, the commit this page shows, into {{base}} on GitHub as a merge commit.` |
  | `pullRequests.merge.blocked.unsupported` | `Merge works only for GitHub repositories.` |
  | `pullRequests.merge.blocked.not_on_github` | `This pull request is not on GitHub yet.` |
  | `pullRequests.merge.blocked.sending` | `GitHub has not received the latest commit yet.` |
  | `pullRequests.event.github_opened` | `opened GitHub pull request #{{number}}` |
  | `pullRequests.event.mergedOnGitHub` | `merged on GitHub as {{commit}}` |
  | `errors.pull_request_merge_requires_sign_in` | `Sign in to merge a pull request. An API key cannot merge.` |
  | `errors.pull_request_not_on_github` | `This pull request is not on GitHub yet.` |
  | `errors.pull_request_base_ahead` | `Weaver's base branch has commits GitHub lacks. Send it to GitHub first.` |
  | `errors.pull_request_not_mergeable` | `GitHub cannot merge this pull request: {{detail}}` |
  | `errors.pull_request_github_forbidden` | `The GitHub credential lacks a permission this needs: {{detail}}` |
  | `errors.pull_request_github_refused` | `GitHub refused the change: {{detail}}` |
  | `errors.pull_request_github_unconfirmed` | `GitHub did not answer. Nothing was changed; try again.` |
  | `errors.pull_request_merge_unconfirmed` | `GitHub did not answer. If the merge went through, this page shows it within a minute.` |
  | `errors.pull_request_base_not_on_github` | `The base branch is not on GitHub.` |
  | `errors.pull_request_nothing_to_merge` | `GitHub finds no commits between the base and this branch.` |
  | `errors.pull_request_reopen_blocked` | `Reopened on GitHub, but the branch already has another open pull request here.` |
  | `githubApp.syncPermissions` (changed) | the current text, plus: `To open and merge pull requests, it needs "Pull requests: Read and write" and "Contents: Read and write".` |

  Keep `pullRequests.merge.blocked.session_ended` and `errors.pull_request_session_ended` in every file. A translation identical to English needs its entry in `SAME_VALUE_ALLOWED` with a reason.

- [ ] **Step 6: Run the gates.** `cd web && npx vitest run` passes (the `i18n completeness` suite included); `make test-web` passes (lint, Vitest, `tsc -b && vite build`).

- [ ] **Step 7: Commit.** `[ADEVT-1785] Show a pull request's GitHub link and state, and merge without a session`

---

### Task 12: The MCP tool and the agent prompt

**Files:**
- Modify: `mcp/client.go`, `mcp/tool_open_pull_request.go`, `api/internal/service/agent_prompt.tmpl`, `api/internal/service/testdata/agent_prompt.golden`, `api/internal/service/testdata/agent_prompt_status.golden`
- Test: `mcp/tool_open_pull_request_test.go`, `api/internal/service/agent_prompt_test.go`

**Interfaces:**
- Consumes: `github_url` in the agent open's answer (Task 6).
- Produces: `AgentPullRequest.GitHubURL *string` (`json:"github_url"`).

- [ ] **Step 1: Write the failing tests.**
  - `TestOpenPullRequest_NamesTheGitHubPullRequest`: with `"github_url": "https://github.com/acme/api/pull/348"` in the reply, the text holds the line `On GitHub: https://github.com/acme/api/pull/348`.
  - `TestOpenPullRequest_SaysWeaverOpensTheGitHubOne`: with `github_url` null, the text holds `Weaver sends the branch to GitHub and opens the pull request there; don't use gh.`
  - `TestRenderAgentPrompt_SaysNotToUseGh`: the pull request line (the one `pullRequestLineIndex` finds) contains `never run gh pr create`.

- [ ] **Step 2: Run them to see them fail.** `cd mcp && go test -run 'OpenPullRequest' ./...`; `cd api && go test ./internal/service -run 'RenderAgentPrompt' -race`.

- [ ] **Step 3: Implement.** The tool's description gains one sentence: `Weaver sends the branch to GitHub and opens the pull request there, so never use gh.` In `agent_prompt.tmpl` line 66, on the same line and after "…an answered question.", add: ` Weaver sends your branch to GitHub and opens the GitHub pull request itself: never run gh pr create.` Regenerate both goldens with `cd api && go test ./internal/service -run 'TestRenderAgentPrompt_(Status)?Golden' -update` and read the diff: one line changed in each.

- [ ] **Step 4: Run the tests.** `make test-mcp` passes, `TestToolDefinitions_FitTheSizeTarget` included (if it fails, shorten the new sentence, not another tool's); `cd api && go test ./internal/service -race` passes.

- [ ] **Step 5: Commit.** `[ADEVT-1785] Tell agents Weaver opens the GitHub pull request, in the tool and the prompt`

---

### Task 13: The GitHub stub's pull requests

**Files:**
- Modify: `test/e2e/stubs/github/server.mjs`
- Create: `test/e2e/lib/githubStub.ts`
- Modify: `docs/claude/loom-stub-fidelity.md` only if it lists the GitHub stub's routes (grep first)

**Interfaces:**
- Produces, on the stub, for repositories named `send-pulls-*` (owner `weaver-e2e`), each requiring an `Authorization: Bearer <non-empty>` header (else 401) and answering the rate headers the issue routes answer:
  - `GET /repos/weaver-e2e/<name>/pulls` with `head`, `base`, `state`; rows newest `updated_at` first; an `ETag` over the body and 304 on a matching `If-None-Match`.
  - `GET /repos/weaver-e2e/<name>/pulls/<n>`.
  - `POST …/pulls` `{title, head, base, body}`: 201; 422 `A pull request already exists for weaver-e2e:<head>.` when an open one has that head; 422 `No commits between <base> and <head>` when the head commit is an ancestor of the base.
  - `PATCH …/pulls/<n>` `{state?, title?, body?}`.
  - `PUT …/pulls/<n>/merge` `{sha, merge_method, commit_title}`: 409 when `sha` is not the head ref's commit; 405 with the hook's message when a refusal is set, or `Pull Request is not mergeable` on a real conflict; else builds a merge commit in the repository's copy (`git merge-tree --write-tree`, `git commit-tree -p <base> -p <head> -m <commit_title>`, `git update-ref refs/heads/<base>`), marks the pull request merged and answers 200 `{sha, merged: true, message}`.
  - A pull request's `head.sha` is read from the copy's `refs/heads/<head>` on every answer, and `updated_at` moves when it changes. `mergeable` is true and `mergeable_state` `clean` unless the hook set a state. Numbers start at 101.
  - Hooks, no auth: `PUT /__stub/pulls/<name>/<n>` with `{state?: 'open' | 'closed', merge?: true, mergeable_state?: 'dirty' | 'blocked' | null, refuse_merge?: string | null}` (each changes `updated_at`; `merge: true` merges as the route does, with GitHub's default title); `GET /__stub/pulls/<name>` answers `{pulls: [...], calls: [{method, path, body}]}`.
- Produces, in `test/e2e/lib/githubStub.ts`:
  ```ts
  export interface StubPull { number: number; state: string; merged: boolean; title: string; body: string; head: { ref: string; sha: string }; base: { ref: string }; merge_commit_sha: string | null }
  export async function stubPulls(request: APIRequestContext, name: string): Promise<{ pulls: StubPull[]; calls: { method: string; path: string; body: unknown }[] }>
  export async function setStubPull(request: APIRequestContext, name: string, number: number, body: { state?: 'open' | 'closed'; merge?: true; mergeable_state?: 'dirty' | 'blocked' | null; refuse_merge?: string | null }): Promise<void>
  ```

- [ ] **Step 1: Add the routes and hooks** to `server.mjs`, each testing its own method, before the generic `/repos/<owner>/<repo>` route. Keep the file dependency-free.

- [ ] **Step 2: Check it by hand in the E2E stack** (`docs/claude/e2e-one-spec-docker.md`; `server.mjs` is bind-mounted, so restart `github-stub`). From the Playwright container or with `curl` against the stub: create a pull request for `e2e/pull-work` on a fresh `send-pulls-<x>`; expected 201 with `number: 101`; create again, expected 422 "already exists"; `PUT …/merge` with the wrong `sha`, expected 409; with the right one, expected 200 and `GET /__stub/git/weaver-e2e/send-pulls-<x>/refs` shows `refs/heads/main` at the returned `sha`.

- [ ] **Step 3: Write `githubStub.ts`.**

- [ ] **Step 4: Commit.** `[ADEVT-1785] E2E: the GitHub stub serves, merges and closes pull requests`

---

### Task 14: The E2E specs

**Files:**
- Modify: `test/e2e/tests/workitems/pull-requests.spec.ts`, `test/e2e/tests/projects/repo-send.spec.ts`, `test/e2e/lib/pullRequests.ts`
- Create: `test/e2e/tests/workitems/pull-requests-github.spec.ts`

**Interfaces:**
- Consumes: Task 13's stub and helpers; `setUpSendPullRequestItem` (`test/e2e/lib/loom.ts`), which gives a `send-pulls-*` repository with a token.
- Produces, in `test/e2e/lib/pullRequests.ts`:
  ```ts
  /** Waits until the pull request has a GitHub number and GitHub's head is its stored head. */
  export async function waitForGitHub(request: APIRequestContext, user: TestUser, projectKey: string, repoId: string, number: number): Promise<{ number: number; url: string }>
  ```

Every test that may wait out a poll sets its own `test.setTimeout` (the send task runs every 15 s; allow 180 s). Before asserting an element absent, wait for the deciding response, armed before the click or `goto`.

- [ ] **Step 1: Rewrite the merge tests of `pull-requests.spec.ts`** onto `setUpSendPullRequestItem` and `waitForGitHub`; `mergeThroughPage` no longer sets the loom stub's diff for the merge and waits for the Merge button to be enabled:
  - `:393` (outlasts the session): Merge is **enabled** after the session ended.
  - `:422`: becomes "merge: GitHub's refusal in its words, then the page's head merges": `setStubPull(..., { refuse_merge: 'Required status check "ci" is expected.' })`, the page shows that text; clear it; merge; the page shows Merged; `stubPulls` shows `merged: true`; `getGitHubStubRefs` shows `refs/heads/main` at the pull request's `landed_commit`; Weaver's `main` (`/api/v1/repositories/<id>/branches`) reaches the same commit.
  - `:466` (cancel): `stubPulls(...).calls` holds no `PUT …/merge`.
  - `:497`, `:533`, `:593`, `:609`, `:636`, `:683`, `:708`: same assertions about items and the session, with the merge on GitHub; `:708`'s failure is a `refuse_merge`.
  - `:661` (no tick once the session ended): Merge is enabled and the dialog offers no tick.
  - `:730` (viewer): unchanged except the owner's Merge is asserted enabled only after `waitForGitHub`.
  - `:206` (close, reopen, edit): stays on a `pulls-*` repository (no credential, Weaver alone).
- [ ] **Step 2: Rewrite `repo-send.spec.ts:285`** ("a merged pull request offers to send its base"): it no longer applies to a GitHub merge. Replace it with "a pull request's branch reaches GitHub without a press": open on a `send-pulls-*` repository as a project member who is not a namespace admin, and expect `refs/heads/e2e/pull-work` on the stub.

- [ ] **Step 3: Write `pull-requests-github.spec.ts`:**
  - `opening a pull request creates the GitHub one and shows its link`: the header link `GitHub #101` has the stub's `html_url`; `stubPulls` has one pull request with Weaver's title and description as `title` and `body`.
  - `an agent's open_pull_request route does the same` (`POST /api/v1/user/agent-pull-request` with the session's key).
  - `a new commit reaches the GitHub pull request`: push a commit to Weaver's copy of the branch (as `repo-send.spec.ts`'s `Checkout` does); the stub's `head.sha` becomes it with no press.
  - `a head GitHub lacks cannot be merged`: while the new commit is unsent, Merge is disabled with the "has not received" text.
  - `a conflict shows GitHub's state`: `setStubPull({ mergeable_state: 'dirty' })`; the notice `pull-request-github-notice-conflicts` appears; Merge stays enabled.
  - `a merge made on GitHub shows in Weaver and moves the item`: `setStubPull({ merge: true })`; the page shows Merged within the timeout; the item is in the workflow's merged status; the session is not ended by an action (none ran).
  - `a close made on GitHub shows in Weaver`.
  - `closing in Weaver closes it on GitHub`: `stubPulls` shows `state: 'closed'`.
  - `an API key cannot merge`: the owner's own `wvk_` key gets 403 `pull_request_merge_requires_sign_in`; the stub saw no `PUT …/merge`.
  - `GitHub's words cannot run script` (Review Focus 4): `refuse_merge: '<img src=x onerror="window.__ghpwned=1"><b>bold</b>'`; after the press the alert's text contains the literal `<b>bold</b>`, no `img` or `b` element exists inside it, and `window.__ghpwned` is undefined.

- [ ] **Step 4: Run the specs** in a private Docker stack, with the commands of `docs/claude/e2e-one-spec-docker.md` (build, `up -d --wait`, the `setup` and `chromium-setup` projects, then): `$R --project=chromium --no-deps --workers=2 tests/workitems/pull-requests.spec.ts tests/workitems/pull-requests-github.spec.ts tests/projects/repo-send.spec.ts`. Expected: every test in the three files passes. Take the stack down after.

- [ ] **Step 5: Commit.** `[ADEVT-1785] E2E: pull requests open, update, merge and close on GitHub`

---

### Task 15: Docs and rules

**Files:**
- Modify: `docs/ARCHITECTURE.md`, `docs/claude/changing-the-hosted-copy.md`, `docs/claude/text-from-github.md`, `docs/claude/INDEX.md` (only if a guide is added), `MANUAL_INSTALL.md`, `RELEASE_NOTES.md`, `CLAUDE.md` (root) only if its "Where to look" or rules name something this change made false

- [ ] **Step 1: `docs/ARCHITECTURE.md`.**
  - *Pull requests*: the new columns, events and `via`; Open's GitHub steps; `repository.pulls` (the claim, the three steps, the failure rule, the config); Merge's rule, order, GitHub answers and error keys (replace the `land` text); close, reopen and edit; a merge read from GitHub and its item moves; the `github` response block and the retry route; point at this design.
  - *Send to GitHub*: who may cause a send now (a press, or an open pull request's own head branch through `RequestForPullRequest`), and `repository_sends.pull_request_id`.
  - *Hosted copies*: the sentence "Weaver writes to an upstream only when…" gains the pull request case; the worker task list gains `repository.pulls`.
- [ ] **Step 2: Guides.** `changing-the-hosted-copy.md`: the second writer of sends and why an API key still cannot send or merge. `text-from-github.md`: the pull request page as a place GitHub's words are shown (the refusal detail and the link), with the E2E test that covers it.
- [ ] **Step 3: `MANUAL_INSTALL.md`.** In the Send to GitHub paragraph and section 8's permissions: a token or App needs **Pull requests: Read and write** to open, close and retitle, and **Contents: Read and write** to push and merge; each installation must accept the new permission, else pull requests show `pull_request_github_forbidden`.
- [ ] **Step 4: `RELEASE_NOTES.md`.** What changed for users; the breaking change (an API key can no longer merge); on upgrade every open pull request of a GitHub repository with a credential gets its branch sent and a GitHub pull request; the new permission; the four `PULL_SYNC_*` variables.
- [ ] **Step 5: Run `make lint-docs`.** It passes. Then re-read each edited section against the code with `docs/claude/auditing-claude-md-currency.md`'s checks: the lint does not check the prose.
- [ ] **Step 6: Commit.** `[ADEVT-1785] Docs: pull requests on GitHub, who may cause a send, and the new permissions`

---

### Task 16: Merge main and run every gate

- [ ] **Step 1: Merge `main` into the branch** (`docs/claude/merging-main-before-a-pull-request.md`). If `main` took migration `000127`, renumber this branch's pair to the next free number and re-run Task 1's tests.
- [ ] **Step 2: `make test`.** Expected: `test-api`, `test-mcp`, `test-web`, `lint-docs` and `lint-ci` pass.
- [ ] **Step 3: `make test-db`**, alone, after `make test`. Expected: pass.
- [ ] **Step 4: `make test-e2e`**, the full suite. Expected: pass.
- [ ] **Step 5: Check coverage** of `api/internal/vcs/github`, `api/internal/service`, `api/internal/workers`, `api/internal/repository` and `api/internal/config` in `make test-api`'s output: each at 80% or above; a path left out has its reason in the test file.
- [ ] **Step 6: Commit** anything the merge or the gates changed: `[ADEVT-1785] Merge main and fix what the gates found`
