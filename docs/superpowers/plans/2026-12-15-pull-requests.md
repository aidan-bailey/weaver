# Pull requests: schema, API and pages Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Weaver pull requests (ADEVT-1139): a record per agent session branch, numbered per repository (`weaver!12`), with comments, item links, a timeline, a worker task that follows the branch tip in the mirror, and pages that show the diff and commits from the mirror.

**Architecture:** Four new tables (`pull_requests`, `pull_request_work_items`, `pull_request_comments`, `pull_request_events`) behind `PullRequestRepository` and `PullRequestCommentRepository`; one `PullRequestService` (RBAC, open, state, links, comments, the compare's revision choice) behind `PullRequestHandler` under the project routes; a worker `PeriodicTask` `pull_requests.heads` (`PullRequestHeadsService`). The diff comes from `RepoCodeService.Compare` (ADEVT-1167). The web gets an API client, a shared diff renderer split out of the Agents workspace, three list surfaces and the pull request page.

**Tech Stack:** Go (chi, `database/sql` + `lib/pq`, zerolog), Postgres, React + TanStack Query + i18next, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-15-pull-requests-design.md` (approved). Read it before any task; its Decisions, "Which revisions the page reads", Data model, API and Worker task sections are normative. Where this plan and the spec differ, this plan's decisions below win (they come from reading the code):

- A system API key is refused with `model.ErrForbidden` (copy `AgentSessionService.projectFor`'s `info == nil || info.IsSystemKey()` check, `api/internal/service/agent_session.go:612`), never `WorkItemService.requireRole`, which lets system keys through.
- `pull_request_work_items` gains `session_item BOOLEAN NOT NULL DEFAULT false`, so the session's item stays unremovable after the session row is gone.
- `pull_requests.heads` registers beside `repository.mirror` in `api/cmd/worker/main.go` (inside `if mirrorCfg.Enabled()`, around line 412), not beside `loom.merges`, which needs loom configured. Interval: `mirrorCfg.PollInterval`.
- The Open dialog lists sessions from a new route, `GET …/items/{itemNumber}/pull-requests/sessions`.
- Authors are joined from `users` in the repository queries (no batch user lookup exists).
- Title and description limits are items' (`model.MaxWorkItemTitleLen` = 500, `model.MaxWorkItemDescriptionLen` = 100_000), with new keys; a comment body uses the description limit.
- The E2E fixture gets its own bare repository `pulls.git` (served for `weaver-e2e/pulls-*`), so no existing spec sees a new branch.

## Global Constraints

- Layering `handler → service → repository`; interfaces declared in the consuming package (`service` declares what it needs). RBAC lives in the service.
- New IDs: `uuid.Must(uuid.NewV7())`, generated in the service, for pull requests, comments and events. Repositories never generate IDs.
- Numbers: `UPDATE source_repositories SET pull_request_counter = pull_request_counter + 1 WHERE id = $1 RETURNING pull_request_counter` inside the insert's transaction, as `WorkItemRepository.Create` (`api/internal/repository/workitem.go:29-62`) does.
- Every returned error is wrapped (`fmt.Errorf("opening pull request: %w", err)`); user-facing errors are `model.NewKeyedError(sentinel, key, msg, params)`.
- Every new error key is added as `errors.<key>` to `web/src/i18n/en.json` and to `ar de es fr ja ko pt zh` (`web/src/i18n/*.json`, flat dotted keys). Every new UI string likewise. `web/src/i18n/i18n.test.ts` enforces it.
- Never encode `model.SourceRepo`; build `{id, name, full_name}` field by field (`api/CLAUDE.md`).
- Times stored and sent in UTC.
- Cursor paging by ID (`pr.id < $cursor`, `ORDER BY pr.id DESC`, `LIMIT limit+1`). List limit default 25, max 100 (`model.DefaultPullRequestPageLimit`, `model.MaxPullRequestPageLimit`). Response shape `{data, meta: {cursor, has_more}}` as `handler/github_issue.go:149-153`.
- No change to the session API's `pr` field (loom's GitHub pull request).
- git only through `api/internal/vcs/gitmirror`; no subcommand added to either allowlist.
- The typed-nil trap: when `MIRROR_DIR` is unset, the service's mirror reader stays a nil interface (`api/cmd/server/main.go:337-339`).
- Every new repository query is checked with `scripts/pg-scratch.sh` and `PREPARE` (guide `docs/claude/checking-sql-against-postgres.md`), with explicit casts on bare parameters (`$2::text IS NOT DISTINCT FROM …`).
- Web: unit tests only for pure modules (`*.test.ts` beside the source, no `@/api/client` import); modals per `web/CLAUDE.md` (never a Modal over a Modal, `mutateAsync` in callers, errors through `getLocalizedError`).
- Commits: message prefixed `[ADEVT-1139]`; **never** a `Co-Authored-By` trailer (the commit-msg hook is not installed in this worktree, so nothing stops it); stage by path only.
- Run everything heavy through loom's queue, in the foreground: Go `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/ -run <Pattern> -race'`; DB tests `loom job run -d "<what>" --mem 3 -- nix develop -c make test-db`; web `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd web && npm ci && npx vitest run <file>'` (then `npm run lint`, `npm run typecheck`); E2E per `docs/claude/e2e-one-spec-docker.md` with `--lock weaver-e2e --mem 4` and `--workers=2`. This machine has no mise: `nix develop -c` supplies the pinned toolchain.
- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-1139-weaver-pull-reque_18f158d8c1c43b4a`.

## Review Focus

1. **A merged-before-marked pull request** (its branch lands on main while still `open`): the worker sees `merge-base(base, head) == head`, must keep the stored merge base, and the page must show the old diff with `already_in_base: true`. Tested in Task 6 (`TestPullRequestHeads_MergedTipKeepsMergeBase`) and Task 4 (`TestPullRequestCompare_OpenAlreadyInBaseUsesStoredMergeBase`).
2. **Two opens racing for one session**: the partial unique index must turn the loser into 409 `pull_request_already_open`, never a 500. Tested in Task 1 (`TestDB_PullRequest_OneOpenPerSession`) and Task 2 (`TestPullRequestService_Open_RaceIsAlreadyOpen`).
3. **A viewer, a customer, a non-member and a system key** on every write route: 403, 404, 404, 403. Tested in Task 2 and Task 3's role tables.
4. **A typechange** (two files, one path) in the Files tab: both rows render and toggle independently. Tested in Task 8 (`patchFileKeys gives two files with one path distinct keys`).
5. **A base branch renamed upstream** while a pull request is open: 409 `pull_request_base_missing`, not "commits gone". Tested in Task 4 (`TestPullRequestCompare_BaseBranchGone`).

---

### Task 1: Schema, model and the pull request repository

**Files:**
- Create: `api/internal/database/migrations/000105_pull_requests.up.sql`, `000105_pull_requests.down.sql` (via `make migrate-new name=pull_requests`)
- Create: `api/internal/model/pull_request.go`
- Create: `api/internal/repository/pull_request.go`
- Create: `api/internal/repository/pull_request_test.go` (query text), `api/internal/repository/pull_request_db_test.go` (`TestDB_*`)

**Interfaces:**
- Produces (model, `api/internal/model/pull_request.go`):
  - consts `PullRequestOpen = "open"`, `PullRequestClosed = "closed"`, `PullRequestMerged = "merged"`; event types `PullRequestEventOpened = "opened"`, `PullRequestEventEdited = "edited"`, `PullRequestEventClosed = "closed"`, `PullRequestEventReopened = "reopened"`, `PullRequestEventItemLinked = "item_linked"`, `PullRequestEventItemUnlinked = "item_unlinked"`, `PullRequestEventPushed = "pushed"`, `PullRequestEventBranchDeleted = "branch_deleted"`; `WorkItemEventPullRequestLinked = "pull_request_linked"`, `WorkItemEventPullRequestUnlinked = "pull_request_unlinked"`; `DefaultPullRequestPageLimit = 25`, `MaxPullRequestPageLimit = 100`.
  - `type PullRequest struct { ID, RepositoryID uuid.UUID; RepositoryName string; RepositoryFullName *string; Number int; ProjectID uuid.UUID; SessionID *uuid.UUID; HeadBranch, BaseBranch, Title, Description string; AuthorID *uuid.UUID; AuthorName, AuthorAvatarURL *string; State string; OpenedCommit, HeadCommit, MergeBase, LandedCommit *string; BranchDeletedAt, ClosedAt, MergedAt *time.Time; ClosedBy *uuid.UUID; CommentCount int; CreatedAt, UpdatedAt time.Time }` (`RepositoryName`, `RepositoryFullName`, `AuthorName`, `AuthorAvatarURL` and `CommentCount` are read-only joins).
  - `type PullRequestItem struct { WorkItemID uuid.UUID; ItemNumber int; DisplayID, Title, Status string; SessionItem bool; LinkedAt time.Time }`
  - `type PullRequestEvent struct { ID, PullRequestID uuid.UUID; ActorID *uuid.UUID; ActorName, ActorAvatarURL *string; EventType string; Metadata map[string]any; CreatedAt time.Time }`
  - `type PullRequestFilter struct { ProjectID uuid.UUID; State string /* "" = every state */; RepositoryID, WorkItemID, Cursor *uuid.UUID; Limit int }`
- Produces (repository, `PullRequestRepository`, `NewPullRequestRepository(db *sql.DB) *PullRequestRepository`):
  - `Create(ctx context.Context, pr *model.PullRequest, sessionItemID uuid.UUID, opened *model.PullRequestEvent) error` — one transaction: counter → `pr.Number`, insert the row, insert the `session_item = true` link (created_by = author), insert `opened`. A unique violation on `pull_requests_one_open_per_session` returns `model.ErrAlreadyExists`.
  - `GetByNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.PullRequest, error)` — `model.ErrNotFound` when absent.
  - `OpenForSession(ctx context.Context, sessionID uuid.UUID) (*model.PullRequest, error)` — the open one, `model.ErrNotFound` when none.
  - `List(ctx context.Context, f model.PullRequestFilter) ([]model.PullRequest, bool, error)`, built by the pure `listPullRequestsQuery(f model.PullRequestFilter) (string, []any)`.
  - `Update(ctx context.Context, id uuid.UUID, title, description *string, ev *model.PullRequestEvent) error` — nil leaves a field; the event is inserted in the same transaction.
  - `SetState(ctx context.Context, id uuid.UUID, from, to string, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error)` — `WHERE id = $1 AND state = $2`; closing sets `closed_at = now(), closed_by = $by`, reopening clears both; false when no row moved (no event then); unique violation → `model.ErrAlreadyExists`.
  - `Items(ctx context.Context, prID uuid.UUID) ([]model.PullRequestItem, error)` — joins `work_items` with `deleted_at IS NULL` in the `ON`, ordered by `item_number`.
  - `LinkItem(ctx context.Context, prID, workItemID uuid.UUID, by *uuid.UUID, ev *model.PullRequestEvent) (bool, error)` — `ON CONFLICT DO NOTHING`; true and the event only when inserted.
  - `UnlinkItem(ctx context.Context, prID, workItemID uuid.UUID, ev *model.PullRequestEvent) (bool, error)` — deletes only `NOT session_item`; true and the event only when deleted.
  - `Events(ctx context.Context, prID uuid.UUID) ([]model.PullRequestEvent, error)` — `LEFT JOIN users`, `ORDER BY e.id`.

- [ ] **Step 1: Write the migration.** `000105_pull_requests.up.sql` is the spec's Data model block verbatim, plus `session_item BOOLEAN NOT NULL DEFAULT false` on `pull_request_work_items`. The down file drops the four tables (events, comments, work items, pull requests) and the counter column.

- [ ] **Step 2: Write the failing query tests** in `pull_request_test.go`:
  - `TestListPullRequestsQuery_Shape`: with every filter set, the SQL contains `pr.project_id = $1`, `pr.state = `, `pr.source_repository_id = `, `FROM pull_request_work_items l WHERE l.pull_request_id = pr.id AND l.work_item_id = `, `pr.id < `, `ORDER BY pr.id DESC`, `deleted_at IS NULL` (comment count); args contain the project ID, state, repository ID, item ID, cursor and `Limit+1`; no filter value appears in the SQL text.
  - `TestListPullRequestsQuery_NoFilters`: state "" and nil filters add no `pr.state`, `source_repository_id = `, `l.work_item_id` or `pr.id <` clause.
  - `TestPullRequestQueries_JoinAuthorAndRepo`: the get and list queries contain `LEFT JOIN users` and `JOIN source_repositories`.

- [ ] **Step 3: Run them and see them fail.** `loom job run -d "pr repo query tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -run PullRequest -race'` → FAIL (undefined).

- [ ] **Step 4: Implement the model file and `PullRequestRepository`** following `api/internal/repository/github_issue.go` (column-list consts, a `scanPullRequest(row interface{ Scan(dest ...any) error }) (*model.PullRequest, error)` helper, `sql.ErrNoRows` → `model.ErrNotFound`). Detect the index violation with `*pq.Error` code `23505` and `Constraint == "pull_requests_one_open_per_session"`.

- [ ] **Step 5: Write the DB tests** in `pull_request_db_test.go` (`dbtest.Migrated(t)`, seeding a namespace, project, repository, work item and loom session with plain inserts):
  - `TestDB_PullRequest_NumbersPerRepository`: two creates on repository A get 1 and 2; one on repository B gets 1.
  - `TestDB_PullRequest_ConcurrentCreatesGetDistinctNumbers`: 8 goroutines, 8 sessions, numbers are exactly 1..8.
  - `TestDB_PullRequest_OneOpenPerSession`: a second open create for the session returns `model.ErrAlreadyExists`; after `SetState(open→closed)` a new create succeeds; `SetState(closed→open)` on the first then returns `model.ErrAlreadyExists`.
  - `TestDB_PullRequest_SessionItemCannotBeUnlinked`: `UnlinkItem` of the session item returns false; of a hand-linked item returns true and writes `item_unlinked`.
  - `TestDB_PullRequest_ListFiltersAndCursor`: state, repository, item and cursor filters return the expected IDs newest first, `has_more` true on a full page.

- [ ] **Step 6: Check every query with Postgres.** Copy each query into `/tmp/pr-queries.sql` as `PREPARE`/`EXECUTE`; `loom job run -d "pr queries pg-scratch" -- scripts/pg-scratch.sh /tmp/pr-queries.sql` → exits 0.

- [ ] **Step 7: Run unit and DB tests.** The step 3 command → PASS; `loom job run -d "pr db tests" --mem 3 -- nix develop -c make test-db` → PASS.

- [ ] **Step 8: Commit** `[ADEVT-1139] Pull requests: schema, model and repository`.

---

### Task 2: Service and routes: open and read

**Files:**
- Create: `api/internal/service/pull_request.go`, `api/internal/service/pull_request_tip.go`, `api/internal/service/pull_request_test.go`, `api/internal/service/pull_request_tip_test.go`
- Create: `api/internal/handler/pull_request.go`, `api/internal/handler/pull_request_test.go`
- Modify: `api/internal/repository/loom_session.go` (two lookups), `api/internal/handler/paths.go`, `api/cmd/server/main.go`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 1's repository and model.
- Produces (repository): `LoomSessionRepository.GetByID(ctx context.Context, id uuid.UUID) (*model.LoomSession, error)`; `LoomSessionRepository.ListBranchedForItem(ctx context.Context, workItemID uuid.UUID) ([]model.LoomSession, error)` (`branch IS NOT NULL AND source_repository_id IS NOT NULL`, `ORDER BY created_at DESC`), both on `loomSessionColumns`/`scanLoomSession`.
- Produces (service, `api/internal/service/pull_request.go`):
  - Interfaces `PullRequestStore` (Task 1's methods), `PullRequestSessions { GetByID; ListBranchedForItem }`, `PullRequestItems { GetByProjectAndNumber(ctx, projectID uuid.UUID, n int) (*model.WorkItem, error); GetByID(ctx, id uuid.UUID) (*model.WorkItem, error) }`, `PullRequestRepos { GetByID(ctx, id uuid.UUID) (*model.SourceRepo, error) }`, `PullRequestProjectRepos { IsAssigned(ctx, projectID, repoID uuid.UUID) (bool, error) }`, `PullRequestItemEvents { Create(ctx, *model.WorkItemEvent) error }`, `PullRequestMirrorSync { RequestSync(ctx, id uuid.UUID) (bool, error) }`, `PullRequestMirror { Exists(repoID uuid.UUID) bool; Resolve(ctx, repoID uuid.UUID, ref string) (model.CodeRef, error); MergeBase(ctx, repoID uuid.UUID, a, b string) (string, error) }`; the project and member lookups reuse `SourceRepoProjectLookup` and `SourceRepoProjectMembers`.
  - `type PullRequestDeps struct { PullRequests PullRequestStore; Sessions PullRequestSessions; Projects SourceRepoProjectLookup; Members SourceRepoProjectMembers; Items PullRequestItems; Repos PullRequestRepos; ProjectRepos PullRequestProjectRepos; ItemEvents PullRequestItemEvents; MirrorSync PullRequestMirrorSync; Mirror PullRequestMirror }` (Tasks 4 and 5 add `Code` and `Comments`); `NewPullRequestService(d PullRequestDeps) *PullRequestService`.
  - `type PullRequestDetail struct { model.PullRequest; Items []model.PullRequestItem; Session *model.LoomSession }`; `type PullRequestPage struct { PullRequests []model.PullRequest; HasMore bool }`; `type OpenPullRequestInput struct { SessionID uuid.UUID; Title, Description string }`; `type PullRequestListInput struct { State string; RepositoryID, Cursor *uuid.UUID; Limit int }`; `type OpenableSession struct { Session model.LoomSession; RepositoryName string; OpenPullRequest *model.PullRequest }`.
  - `Open(ctx, info *model.AuthInfo, projectKey string, in OpenPullRequestInput) (*PullRequestDetail, error)`, `Get(ctx, info, projectKey string, repoID uuid.UUID, number int) (*PullRequestDetail, error)`, `List(ctx, info, projectKey string, in PullRequestListInput) (*PullRequestPage, error)`, `ListForItem(ctx, info, projectKey string, itemNumber int) ([]model.PullRequest, error)`, `OpenableSessions(ctx, info, projectKey string, itemNumber int) ([]OpenableSession, error)`.
  - Unexported: `(s *PullRequestService) project(ctx, info *model.AuthInfo, projectKey string, write bool) (*model.Project, error)` and `(s *PullRequestService) load(ctx, info, projectKey string, repoID uuid.UUID, number int, write bool) (*model.Project, *model.PullRequest, error)` (404 when the pull request's project is not the route's); roles `pullRequestReadRoles` = owner, admin, member, viewer and `pullRequestWriteRoles` = owner, admin, member.
- Produces (`pull_request_tip.go`): `type pullRequestTip struct { Found bool; Head, MergeBase string; OnBase bool }`; `readPullRequestTip(ctx context.Context, m PullRequestMirror, repoID uuid.UUID, headBranch, baseBranch string) (pullRequestTip, error)`.
- Produces (handler): `PathPullRequests = "pull-requests"`; `NewPullRequestHandler(svc *service.PullRequestService) *PullRequestHandler` with `List`, `Open`, `Get`, `ListForItem`, `OpenableSessions`; `parsePullRequestRoute(w http.ResponseWriter, r *http.Request) (uuid.UUID, int, bool)`; `handlePullRequestError(w, r, err, logMsg string)` (unkeyed `ErrNotFound` → 404 "not found", keyed `ErrNotFound` → `writeErrorFromService` 404, `ErrForbidden` → 403, `ErrValidation` → 400, `ErrConflict` and `ErrAlreadyExists` → 409, `ErrUnavailable` → 503 with `repoCodeRetryAfter`, else log and 500); DTOs `pullRequestResponse`, `pullRequestRowResponse` (no `description`, `session`; adds `comment_count`), `pullRequestRepoResponse{ID, Name, FullName}`, `pullRequestAuthorResponse{ID, DisplayName, AvatarURL}` (avatar through `avatarURL`), `pullRequestItemResponse`, `pullRequestSessionResponse{ID, Title, Status, EndedAt, Head}`, `openableSessionResponse{ID, Title, Branch, Repository{ID, Name}, CreatedAt, EndedAt, OpenPullRequest *{RepositoryID, Number}}`. JSON field names are the spec's.

- [ ] **Step 1: Write the failing tip tests** (`pull_request_tip_test.go`, a fake `PullRequestMirror`):
  - `TestReadPullRequestTip_NilOrMissingMirror`: nil mirror, and `Exists` false → `Found: false`, nil error.
  - `TestReadPullRequestTip_BranchMissing`: `Resolve(head)` wraps `gitmirror.ErrRefNotFound` → `Found: false`, nil error.
  - `TestReadPullRequestTip_Ahead`: head `H`, base `B`, merge base `M` → `{Found: true, Head: H, MergeBase: M}`.
  - `TestReadPullRequestTip_OnBase`: merge base equals `H` → `{Found: true, Head: H, MergeBase: "", OnBase: true}`.
  - `TestReadPullRequestTip_BaseMissingOrUnrelated`: base `ErrRefNotFound`, and merge base "" → `{Found: true, Head: H, MergeBase: ""}`, `OnBase` false.

- [ ] **Step 2: Write the failing service tests** (`pull_request_test.go`, in-package mocks per interface as `service/github_issue_test.go` does, fixture `newPRFixture(t)` with role → user maps):
  - `TestPullRequestService_Open_Succeeds`: stores head branch from `session.Branch`, base from `Mirror.Resolve(ctx, repo, "").Name`, state open, author = caller, opened and head commit = tip, merge base = tip's; links the session item; writes work item event `pull_request_linked` with metadata `{pull_request_id, repository_id, repository_name, number}` and visibility internal; calls `RequestSync(repo.ID)` once.
  - `TestPullRequestService_Open_BeforePush`: tip not found → `HeadCommit` nil, `OpenedCommit` = `session.HeadCommit`, `MergeBase` nil.
  - `TestPullRequestService_Open_BaseFallsBackToCatalog`: nil mirror → base = `repo.DefaultBranch`; neither → 409 `pull_request_base_unknown`.
  - `TestPullRequestService_Open_Refusals` (table): no branch → `pull_request_no_branch`; no repository, deleted repository, or `IsAssigned` false → `pull_request_no_repository`; an open one exists → `pull_request_already_open`; tip on base → `pull_request_already_on_base`; blank title → 400 `pull_request_title_required`; 501-byte title → `pull_request_title_too_long`; 100_001-byte description → `pull_request_description_too_long`; a session of another project's item → `model.ErrNotFound`.
  - `TestPullRequestService_Open_RaceIsAlreadyOpen`: `Create` returns `model.ErrAlreadyExists` → 409 `pull_request_already_open`.
  - `TestPullRequestService_Roles` (table over Open, Get, List): owner, admin, member allowed; viewer reads, `model.ErrForbidden` on Open; customer and non-member `model.ErrNotFound`; global admin allowed; system key `model.ErrForbidden`.
  - `TestPullRequestService_Get_OtherProjectIsNotFound`, `TestPullRequestService_List_DefaultsToOpenAndCapsLimit` (state "" → `open`, `all` → "", `bogus` → 400 `invalid_pull_request_state`, limit 0 → 25, 500 → 100), `TestPullRequestService_OpenableSessions_MarksOpenOne`.

- [ ] **Step 3: Run them and see them fail.** `loom job run -d "pr service tests" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run "PullRequest" -race'` → FAIL.

- [ ] **Step 4: Implement** `pull_request_tip.go`, the two loom session lookups, and the service methods. Open follows the spec's Lifecycle step 1 and its validation table in that order: project (write), title and description, session and its item's project, branch, repository and assignment, open for session, base, tip (refuse `OnBase`), create, item event (log on failure, as `recordEventWithMetadata` does), `RequestSync` (log on failure), then `Get`.

- [ ] **Step 5: Write the failing handler tests** (`pull_request_test.go` in `handler`, chi router wired as `handler/github_issue_test.go:86-155`):
  - `TestPullRequestHandler_Open_201`: `POST /api/v1/acme/projects/TEST/pull-requests` `{session_id, title, description}` → 201, `data.number`, `data.repository.name`, `data.items[0].session_item == true`, `data.state == "open"`.
  - `TestPullRequestHandler_Open_ErrorKeys` (table): each refusal of step 2 answers its status and `error.error_key`.
  - `TestPullRequestHandler_Get_And_List`: `GET …/pull-requests/{repoId}/1` → 200 with `session.head`; `GET …/pull-requests?state=all&repository=<id>` → `data` and `meta.has_more`; a bad `repoId` → 400; number `0` → 400; unknown → 404.
  - `TestPullRequestHandler_Roles`: viewer `POST` → 403; non-member `GET` → 404.
  - `TestPullRequestHandler_ItemRoutes`: `GET …/items/7/pull-requests` and `GET …/items/7/pull-requests/sessions` → 200 with the shapes above.

- [ ] **Step 6: Implement the handler and wire it.** In `api/cmd/server/main.go`: build the service next to `githubIssueService` (`:295`), with `Mirror` set only when `mirrorCfg.Enabled()` (reuse the `gitmirror.Reader` built at `:340-353`), `MirrorSync: repository.NewRepoMirrorRepository(db)`, `ItemEvents: repository.NewWorkItemEventRepository(db)`. Mount `r.Route("/"+handler.PathPullRequests, …)` beside the issues mount (`:1171`) with `Get("/")`, `Post("/")` and `Route("/{repoId}/{number}", Get("/"))`; inside `/{itemNumber}` add `Get("/"+handler.PathPullRequests, …ListForItem)` and `Get("/"+handler.PathPullRequests+"/sessions", …OpenableSessions)`.

- [ ] **Step 7: Add the error keys** `pull_request_title_required`, `pull_request_title_too_long`, `pull_request_description_too_long`, `pull_request_no_branch`, `pull_request_no_repository`, `pull_request_already_open`, `pull_request_base_unknown`, `pull_request_already_on_base`, `invalid_pull_request_state` to all nine locale files. English text, for example: "This branch is already on {{base}}; there is nothing to review." (pass `base` as a param), "This session already has an open pull request."

- [ ] **Step 8: Run the Go tests and the i18n suite.** Step 3's command with `./internal/service/ ./internal/handler/ ./internal/repository/` → PASS; `loom job run -d "i18n" --mem 3 -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/i18n/i18n.test.ts'` → PASS. pg-scratch the two loom session queries.

- [ ] **Step 9: Commit** `[ADEVT-1139] Pull requests: open, get and list`.

---

### Task 3: Edit, close, reopen, item links and the timeline

**Files:**
- Modify: `api/internal/service/pull_request.go`, `api/internal/service/pull_request_test.go`, `api/internal/handler/pull_request.go`, `api/internal/handler/pull_request_test.go`, `api/cmd/server/main.go`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 2's service, `load`, handler and error mapping.
- Produces (service): `type UpdatePullRequestInput struct { Title, Description *string }`; `Update(ctx, info, projectKey string, repoID uuid.UUID, number int, in UpdatePullRequestInput) (*PullRequestDetail, error)`, `Close(...)`, `Reopen(...)` (same parameters minus `in`, returning `*PullRequestDetail`), `LinkItem(ctx, info, projectKey string, repoID uuid.UUID, number, itemNumber int) (bool, error)`, `UnlinkItem(ctx, info, projectKey string, repoID uuid.UUID, number, itemNumber int) error`, `ListEvents(ctx, info, projectKey string, repoID uuid.UUID, number int) ([]model.PullRequestEvent, error)`.
- Produces (handler): `Update`, `Close`, `Reopen`, `LinkItem`, `UnlinkItem`, `Events`; `pullRequestEventResponse{ID, EventType, Actor *pullRequestAuthorResponse, Metadata, CreatedAt}`.

- [ ] **Step 1: Write the failing service tests:**
  - `TestPullRequestService_Update`: a new title writes `edited` with metadata `{"fields": ["title"], "old_title": …, "new_title": …}`; description only → `{"fields": ["description"]}`; both nil → no write, detail returned; the step-2 validation keys of Task 2 apply.
  - `TestPullRequestService_CloseReopen`: open → close sets state closed and writes `closed`; closing a closed one returns it unchanged, no event; reopen writes `reopened`; reopening an open one is unchanged; a merged one → 409 `pull_request_merged` on both; `SetState` returning `model.ErrAlreadyExists` on reopen → 409 `pull_request_already_open`.
  - `TestPullRequestService_Links`: linking item 9 of the project returns true, writes `item_linked` `{work_item_id, item_number}` on the pull request and `pull_request_linked` on the item; again → false, no events; an item of another project (number unknown in this project) → `model.ErrNotFound`; unlinking the session item → 409 `pull_request_session_item`; unlinking an unlinked item → `model.ErrNotFound`; a viewer → `model.ErrForbidden`.
- [ ] **Step 2: Run them and see them fail** (Task 2's service command).
- [ ] **Step 3: Implement** the methods; every write goes through `load(..., write: true)`.
- [ ] **Step 4: Write the failing handler tests:** `PATCH …/{repoId}/{n}` → 200; `POST …/close` and `/reopen` → 200 with `data.state`; `POST …/items {item_number: 9}` → 201 then 200; `DELETE …/items/9` → 204; `DELETE …/items/<session item>` → 409 `pull_request_session_item`; `GET …/events` → oldest first; viewer on each write → 403.
- [ ] **Step 5: Implement the handlers and routes** (`Patch("/")`, `Post("/close")`, `Post("/reopen")`, `Get("/events")`, `Post("/items")`, `Delete("/items/{itemNumber}")` inside `/{repoId}/{number}`).
- [ ] **Step 6: Add the keys** `pull_request_merged` and `pull_request_session_item` to every locale.
- [ ] **Step 7: Run the Go tests and the i18n suite** (Task 2 step 8) → PASS.
- [ ] **Step 8: Commit** `[ADEVT-1139] Pull requests: edit, close, reopen, links and timeline`.

---

### Task 4: The pull request's compare

**Files:**
- Modify: `api/internal/service/repo_code.go`, `api/internal/service/repo_code_test.go` (or the file holding Compare's tests)
- Create: `api/internal/service/pull_request_compare.go`, `api/internal/service/pull_request_compare_test.go`
- Modify: `api/internal/handler/repo_code.go` (extract the DTO builder), `api/internal/handler/pull_request.go`, `api/internal/handler/pull_request_test.go`, `api/cmd/server/main.go`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 2's `load`, `RepoCodeService.Compare`.
- Produces: in `repo_code.go`, Compare's two `ResolveRev` failures that map to `ref_not_found` carry `Params: {"revision": "base"}` or `{"revision": "head"}` (helper `withRevision(err error, side string) error`); nothing else in the public compare changes.
- Produces: `PullRequestCode { Compare(ctx, info *model.AuthInfo, repoID uuid.UUID, base, head string) (*RepoCodeCompare, error) }`, field `Code PullRequestCode` on `PullRequestDeps`; `type PullRequestCompare struct { RepoCodeCompare; AlreadyInBase bool }`; `(s *PullRequestService) Compare(ctx, info, projectKey string, repoID uuid.UUID, number int) (*PullRequestCompare, error)`.
- Produces (handler): `newRepoCodeCompareResponse(res *service.RepoCodeCompare) repoCodeCompareResponse` extracted from `RepoCodeHandler.Compare` (`handler/repo_code.go:424-470`); `PullRequestHandler.Compare` answers `{data: <repoCodeCompareResponse fields> + already_in_base}`.

- [ ] **Step 1: Write the failing tests.**
  - In the repo code tests: `TestRepoCodeService_Compare_RefNotFoundNamesTheRevision`: a missing base answers key `ref_not_found` with `params["revision"] == "base"`; a missing head, `"head"`.
  - In `pull_request_compare_test.go` (a fake `PullRequestCode` recording `(base, head)`), following the spec's table:
    - `TestPullRequestCompare_OpenReadsBaseByName`: open → `(base_branch, head_commit)`, `AlreadyInBase` false.
    - `TestPullRequestCompare_OpenAlreadyInBaseUsesStoredMergeBase`: the first answer's merge base equals the head and a merge base is stored → a second call `(merge_base, head_commit)`, `AlreadyInBase` true.
    - `TestPullRequestCompare_OpenAlreadyInBaseWithoutMergeBase`: no stored merge base → the first (empty) answer, `AlreadyInBase` true, one call only.
    - `TestPullRequestCompare_ClosedAndMergedReadStoredCommits`: `(merge_base, head_commit)`; with no stored merge base → `(base_branch, head_commit)` and `AlreadyInBase` = (answer's merge base == head).
    - `TestPullRequestCompare_NotInMirror`: nil head commit → 409 `pull_request_not_in_mirror`, no call.
    - `TestPullRequestCompare_BaseBranchGone`: open, `ref_not_found` with revision base → 409 `pull_request_base_missing`.
    - `TestPullRequestCompare_CommitsGone`: `ref_not_found` with revision head, or with revision base when the base sent was a stored hash, or with no revision → 404 `pull_request_commits_gone`.
    - `TestPullRequestCompare_PassesMirrorErrors`: `mirror_not_ready`, `repo_not_mirrored`, `mirror_busy`, `mirror_unavailable`, `no_merge_base` and a bare `model.ErrNotFound` come back unchanged.
- [ ] **Step 2: Run them and see them fail** (Task 2's service command, pattern `Compare`).
- [ ] **Step 3: Implement** `withRevision` in `repo_code.go`, then `PullRequestService.Compare`.
- [ ] **Step 4: Write the failing handler test** `TestPullRequestHandler_Compare`: 200 carries `merge_base`, `commits`, `files` in the compare's shape and `already_in_base`; `pull_request_commits_gone` → 404 keyed; `pull_request_not_in_mirror` → 409; `mirror_busy` → 503 with `Retry-After`.
- [ ] **Step 5: Implement** the DTO extraction (the existing `TestRepoCodeHandler_Compare*` tests keep passing), the handler, `Code: repoCodeService` in main.go, and `Get("/compare")`.
- [ ] **Step 6: Add the keys** `pull_request_not_in_mirror`, `pull_request_base_missing`, `pull_request_commits_gone` to every locale.
- [ ] **Step 7: Run** the service and handler packages and the i18n suite → PASS.
- [ ] **Step 8: Commit** `[ADEVT-1139] Pull requests: the compare, by stored commits`.

---

### Task 5: Comments

**Files:**
- Create: `api/internal/repository/pull_request_comment.go`, `api/internal/repository/pull_request_comment_test.go`
- Create: `api/internal/service/pull_request_comment.go`, `api/internal/service/pull_request_comment_test.go`
- Modify: `api/internal/model/pull_request.go`, `api/internal/handler/pull_request.go`, `api/internal/handler/pull_request_test.go`, `api/cmd/server/main.go`, `web/src/i18n/*.json`

**Interfaces:**
- Produces (model): `type PullRequestComment struct { ID, PullRequestID uuid.UUID; AuthorID *uuid.UUID; AuthorName, AuthorAvatarURL *string; Body string; EditCount int; CreatedAt, UpdatedAt time.Time }`.
- Produces (repository, `NewPullRequestCommentRepository(db *sql.DB) *PullRequestCommentRepository`): `Create(ctx, c *model.PullRequestComment) error`; `List(ctx, prID uuid.UUID) ([]model.PullRequestComment, error)` (`deleted_at IS NULL`, `LEFT JOIN users`, `ORDER BY c.id`); `Get(ctx, prID, id uuid.UUID) (*model.PullRequestComment, error)`; `Update(ctx, id uuid.UUID, body string) error` (`edit_count = edit_count + 1, updated_at = now()`); `SoftDelete(ctx, id uuid.UUID) error`.
- Produces (service): interface `PullRequestCommentStore` (those methods), field `Comments PullRequestCommentStore` on `PullRequestDeps`; `ListComments(ctx, info, projectKey string, repoID uuid.UUID, number int) ([]model.PullRequestComment, error)`, `CreateComment(..., body string) (*model.PullRequestComment, error)`, `UpdateComment(..., commentID uuid.UUID, body string) (*model.PullRequestComment, error)`, `DeleteComment(..., commentID uuid.UUID) error`.
- Produces (handler): `ListComments`, `CreateComment` (201), `UpdateComment`, `DeleteComment` (204); `pullRequestCommentResponse{ID, Author *pullRequestAuthorResponse, Body, EditCount, CreatedAt, UpdatedAt}`.

- [ ] **Step 1: Write the failing tests.** Repository: `TestPullRequestCommentQueries_Shape` (list filters `deleted_at IS NULL` and joins `users`; get filters by both IDs). Service: `TestPullRequestComments_Rules` — blank body → 400 `pull_request_comment_required`; 100_001 bytes → 400 `pull_request_comment_too_long`; a viewer → `model.ErrForbidden` on create; the author edits (edit count via the store); another member editing → `model.ErrForbidden`; deleting: the author, a project owner or admin, and a global admin may; a member who isn't the author → `model.ErrForbidden`; a comment of another pull request → `model.ErrNotFound`; comments on closed and merged pull requests are allowed. Handler: `TestPullRequestHandler_Comments` — create 201, list oldest first, patch 200, delete 204, viewer create 403.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement** repository, service and handlers; routes `Get("/comments")`, `Post("/comments")`, `Patch("/comments/{commentId}")`, `Delete("/comments/{commentId}")` inside `/{repoId}/{number}`; `Comments: repository.NewPullRequestCommentRepository(db)` in main.go. pg-scratch the comment queries.
- [ ] **Step 4: Add the keys** `pull_request_comment_required`, `pull_request_comment_too_long` to every locale.
- [ ] **Step 5: Run** the three packages and the i18n suite → PASS.
- [ ] **Step 6: Commit** `[ADEVT-1139] Pull requests: comments`.

---

### Task 6: The worker task `pull_requests.heads`

**Files:**
- Modify: `api/internal/model/pull_request.go`, `api/internal/repository/pull_request.go`, `api/internal/repository/pull_request_test.go`, `api/internal/repository/pull_request_db_test.go`
- Create: `api/internal/service/pull_request_heads.go`, `api/internal/service/pull_request_heads_test.go`
- Modify: `api/cmd/worker/main.go`

**Interfaces:**
- Consumes: `readPullRequestTip` and `PullRequestMirror` (Task 2).
- Produces (model): `type PullRequestFollow struct { ID, RepositoryID uuid.UUID; HeadBranch, BaseBranch string; HeadCommit, MergeBase *string; BranchDeletedAt *time.Time }`; `type PullRequestHeadUpdate struct { ID uuid.UUID; From *string; To string; MergeBase *string }`.
- Produces (repository): `OpenForFollow(ctx) ([]model.PullRequestFollow, error)` — open pull requests whose repository is not deleted and still assigned to the pull request's project (`JOIN project_source_repositories psr ON psr.project_id = pr.project_id AND psr.source_repository_id = pr.source_repository_id`) and whose project is not deleted, `ORDER BY pr.source_repository_id, pr.id`; `RecordHead(ctx, u model.PullRequestHeadUpdate, ev *model.PullRequestEvent) (bool, error)` — `UPDATE pull_requests SET head_commit = $3, merge_base = COALESCE($4, merge_base), opened_commit = COALESCE(opened_commit, $3), branch_deleted_at = NULL, updated_at = now() WHERE id = $1 AND state = 'open' AND head_commit IS NOT DISTINCT FROM $2::text`, the event inserted in the same transaction only when a row moved; `RecordBranchDeleted(ctx, id uuid.UUID, ev *model.PullRequestEvent) (bool, error)` — `SET branch_deleted_at = now() WHERE id = $1 AND state = 'open' AND branch_deleted_at IS NULL`, event likewise.
- Produces (service): `PullRequestHeadsStore` (those three), `pullRequestHeadsBudget = time.Minute`, `NewPullRequestHeadsService(store PullRequestHeadsStore, mirror PullRequestMirror) *PullRequestHeadsService`, `(s *PullRequestHeadsService) Advance(ctx context.Context) error` (walks repository runs and stops at the budget, as `AgentMergeService.Advance` does, `api/internal/service/agent_merge.go:57`).

- [ ] **Step 1: Write the failing service tests** (fake store and mirror):
  - `TestPullRequestHeads_RecordsMovedTip`: stored `A`, tip `B`, merge base `M` → `RecordHead{From: A, To: B, MergeBase: M}` with event `pushed` metadata `{"from": A, "to": B}`, actor nil.
  - `TestPullRequestHeads_FirstSightFillsHead`: stored nil → `From: nil`, `To: B`.
  - `TestPullRequestHeads_UnchangedTipWritesNothing`.
  - `TestPullRequestHeads_MergedTipKeepsMergeBase`: tip on base → `RecordHead` with `MergeBase: nil` (the stored one is kept).
  - `TestPullRequestHeads_BranchDeletedOnce`: tip not found with a stored head and no `BranchDeletedAt` → `RecordBranchDeleted` with event `branch_deleted`; with `BranchDeletedAt` set → nothing; with no stored head (never pushed) → nothing.
  - `TestPullRequestHeads_SkipsMissingMirrorAndErrors`: `Exists` false skips the repository; a mirror error on one pull request logs and continues with the next.
  - `TestPullRequestHeads_StopsAtBudget`: with `now` past the deadline after the first repository, the second is not read.
- [ ] **Step 2: Write the failing repository tests:** query-text test that `OpenForFollow` contains `pr.state = 'open'`, `sr.deleted_at IS NULL`, `JOIN project_source_repositories` and `ORDER BY pr.source_repository_id, pr.id`; `TestDB_PullRequest_RecordHeadIsConditional`: a `RecordHead` whose `From` no longer matches returns false and writes no event; one on a closed pull request returns false; `RecordBranchDeleted` twice writes one event.
- [ ] **Step 3: Run them and see them fail.**
- [ ] **Step 4: Implement** the queries, the service, and the registration in `api/cmd/worker/main.go` inside `if mirrorCfg.Enabled()` beside `repository.mirror`: `scheduler.Add(workers.PeriodicTask{Name: "pull_requests.heads", Interval: mirrorCfg.PollInterval, Fn: prHeads.Advance})`, with `prHeads := service.NewPullRequestHeadsService(repository.NewPullRequestRepository(db), gitmirror.NewReader(gitmirror.ReaderOptions{Root: mirrorCfg.Dir}))`. pg-scratch the three queries.
- [ ] **Step 5: Run** the service and repository tests and `make test-db` → PASS.
- [ ] **Step 6: Commit** `[ADEVT-1139] Pull requests: follow each open branch's tip in the mirror`.

---

### Task 7: Web API client, hooks and pure helpers

**Files:**
- Create: `web/src/api/pullRequests.ts`, `web/src/hooks/usePullRequests.ts`, `web/src/utils/pullRequests.ts`, `web/src/utils/pullRequests.test.ts`

**Interfaces:**
- Consumes: the API of Tasks 2-5.
- Produces (`api/pullRequests.ts`, following `web/src/api/githubIssues.ts`): types `PullRequestState = 'open' | 'closed' | 'merged'`, `PullRequestAuthor {id, display_name, avatar_url}`, `PullRequest` (the spec's JSON, list fields), `PullRequestDetail extends PullRequest {description, closed_by, items: PullRequestItem[], session: PullRequestSession | null}`, `PullRequestItem`, `PullRequestSession`, `PullRequestEvent`, `PullRequestComment`, `CompareCommit {hash, author, authored_at, subject}`, `PullRequestCompare {base, head: {ref, commit}; merge_base; commits: CompareCommit[]; commits_truncated; files: PatchFile[]; files_truncated; synced_at; already_in_base}` (`PatchFile` from `@/api/loomTypes`), `OpenableSession`, `PullRequestPage {data; meta: {cursor; has_more}}`, `PullRequestFilter {state: 'open' | 'closed' | 'merged' | 'all'; repository?: string}`; functions `listPullRequests(projectKey, filter, cursor?)`, `getPullRequest(projectKey, repoId, number)`, `openPullRequest(projectKey, body)`, `updatePullRequest`, `closePullRequest`, `reopenPullRequest`, `getPullRequestCompare`, `listPullRequestEvents`, `listPullRequestComments`, `createPullRequestComment`, `updatePullRequestComment`, `deletePullRequestComment`, `linkPullRequestItem(projectKey, repoId, number, itemNumber)`, `unlinkPullRequestItem`, `listItemPullRequests(projectKey, itemNumber)`, `listOpenableSessions(projectKey, itemNumber)`.
- Produces (`hooks/usePullRequests.ts`): `pullRequestKeys` (`all(projectKey) = ['projects', projectKey, 'pull-requests']`, `list`, `detail(projectKey, repoId, number)`, `compare`, `events`, `comments`, `item(projectKey, itemNumber)`, `sessions`); `usePullRequestList` (infinite, as `useIssueList`), `usePullRequest`, `usePullRequestCompare` (`retry: false`), `usePullRequestEvents`, `usePullRequestComments`, `useItemPullRequests`, `useOpenableSessions`, and mutations `useOpenPullRequest`, `useUpdatePullRequest`, `useClosePullRequest`, `useReopenPullRequest`, `useCreatePullRequestComment`, `useUpdatePullRequestComment`, `useDeletePullRequestComment`, `useLinkPullRequestItem`, `useUnlinkPullRequestItem`, each invalidating `pullRequestKeys.all(projectKey)` (and the item's `['projects', projectKey, 'items', itemNumber]` events key on open, link and unlink).
- Produces (`utils/pullRequests.ts`, no runtime imports from `@/api`): `pullRef(pr: { repository: { name: string }; number: number }): string`; `pullRequestPath(projectBase: string, repoId: string, number: number): string`; `parsePullRoute(repoId?: string, number?: string): { repoId: string; number: number } | null`; `pullStateKey(state: PullRequestState): string`; `type TimelineEntry = { kind: 'event'; at: string; event: PullRequestEvent } | { kind: 'comment'; at: string; comment: PullRequestComment }`; `buildTimeline(events, comments): TimelineEntry[]`; `type PullRequestNotice = 'not_in_mirror' | 'mirror_behind' | 'base_missing' | 'commits_gone' | 'branch_deleted' | 'already_in_base'`; `pullRequestNotices(pr: PullRequestDetail, compare: { errorKey?: string; alreadyInBase?: boolean }): PullRequestNotice[]`; `shortHash(hash: string | null): string`; `pullFilterFromParams(params: URLSearchParams): PullRequestFilter`, `pullFilterToParams(f: PullRequestFilter): URLSearchParams`.

- [ ] **Step 1: Write the failing Vitest** `utils/pullRequests.test.ts`:
  - `pullRef` → `weaver!12`; `pullRequestPath('/p/ADEVT', 'r1', 12)` → `/p/ADEVT/pull-requests/r1/12`.
  - `parsePullRoute`: a UUID and `12` → parsed; `abc`, `0`, `2147483648` or a non-UUID repo → null.
  - `buildTimeline`: interleaves by `created_at`, ties broken by ID, events before comments at the same instant.
  - `pullRequestNotices`: `head_commit` null → `['not_in_mirror']`; live session with `head` ≠ `head_commit` → includes `mirror_behind`, an ended session never; `errorKey` `pull_request_commits_gone` → `commits_gone`; `pull_request_base_missing` → `base_missing`; `branch_deleted_at` set → `branch_deleted`; `alreadyInBase` → `already_in_base`.
  - `pullFilterFromParams` defaults to `{state: 'open'}`; an unknown state → `open`; the round trip keeps `repository`.
- [ ] **Step 2: Run it and see it fail.** `loom job run -d "pr utils vitest" --mem 3 -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/pullRequests.test.ts'` → FAIL.
- [ ] **Step 3: Implement** the three files.
- [ ] **Step 4: Run** the test, `npm run lint` and `npm run typecheck` → PASS.
- [ ] **Step 5: Commit** `[ADEVT-1139] Pull requests: web client, hooks and helpers`.

---

### Task 8: The shared diff renderer

**Files:**
- Create: `web/src/components/diff/PatchFileList.tsx`, `web/src/utils/patchKeys.ts`, `web/src/utils/patchKeys.test.ts`
- Modify: `web/src/components/agent/AgentChanges.tsx`, `web/src/utils/agentChanges.ts` (and its test, if `initialOpenFiles` moves)

**Interfaces:**
- Produces (`utils/patchKeys.ts`): `patchFileKeys(files: PatchFile[]): string[]` — `` `${path}\u0000${n}` `` where `n` counts earlier files with the same path; `initialOpenKeys(files: PatchFile[]): Set<string>` — the one key when there is exactly one file, else empty.
- Produces (`components/diff/PatchFileList.tsx`): `PatchFileList({ files, open, onToggle }: { files: PatchFile[]; open: Set<string>; onToggle: (key: string) => void })`, exporting `HunkView` and `FileBody` moved unchanged from `AgentChanges.tsx:37-101` with `LINE_STYLE` and `STATUS_COLOR`; rows keyed by `patchFileKeys`. It keeps the `agentChanges.*` i18n keys.
- `AgentChanges` renders `PatchFileList`; its open set now holds keys, seeded by `initialOpenKeys`.

- [ ] **Step 1: Write the failing Vitest** `patchKeys.test.ts`: `patchFileKeys gives two files with one path distinct keys` (a `D` and an `A` on `link` → two different keys); keys of distinct paths stay stable when a later file is added; `initialOpenKeys` opens a single file and nothing for two.
- [ ] **Step 2: Run it and see it fail.**
- [ ] **Step 3: Implement** `patchKeys.ts`, move the renderer into `PatchFileList.tsx`, and switch `AgentChanges` to it. Remove `initialOpenFiles` if nothing else uses it, along with its test case.
- [ ] **Step 4: Run** `patchKeys.test.ts`, `agentChanges.test.ts`, lint and typecheck → PASS.
- [ ] **Step 5: Commit** `[ADEVT-1139] Split the diff renderer out of the Agents workspace`.

---

### Task 9: The project's and the repository's Pull requests pages

**Files:**
- Create: `web/src/components/pullRequests/PullRequestList.tsx`, `web/src/components/pullRequests/PullRequestBits.tsx`, `web/src/pages/PullRequestsPage.tsx`, `web/src/pages/RepositoryPullRequestsPage.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx`, `web/src/utils/scope.ts`, `web/src/utils/sidebarNav.ts`, their tests (`scope*.test.ts`, `sidebarNav.test.ts`, `navigationCatalog.test.ts`) where they list pages, `web/src/components/repositories/code/RepoHeader.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 7.
- Produces: `PullRequestStateBadge({ state }: { state: PullRequestState })` in `PullRequestBits.tsx` (`Badge` colours: open green, merged indigo, closed gray); `PullRequestList({ projectKey, repositoryId }: { projectKey: string; repositoryId?: string })` — a `DataTable` (columns: ref + title link, state badge `w-28`, author, `head_branch → base_branch` (`hiddenOnMobile`), opened (relative time), comments), the state filter (Open, Closed, Merged, All) in the URL via `pullFilterFromParams`, a repository filter only when `repositoryId` is unset (the project's repositories), Load more, and the empty, loading and error states of `GitHubIssuesPage`; `ScopePage` `'pull-requests'`; `RepoHeader`'s `active` gains `'pull-requests'`.
- The sidebar entry: `{ page: 'pull-requests', labelKey: 'sidebar.pullRequests', icon: GitPullRequest, end: false }` after `issues` in `SCOPED_PAGES`, and `'pull-requests'` in `PROJECT_PAGES` (after `issues`) and `PROJECT_ONLY_PAGES`.
- Routes in `ProjectDetailPage.tsx`: `pull-requests` → `PullRequestsPage`, and `repositories/:repoId/pull-requests` → `RepositoryPullRequestsPage` before `repositories/:repoId/*`.

- [ ] **Step 1: Update the failing nav tests:** the sidebar and scope tests' expected page lists include `pull-requests` after `issues`; `pageFromPath('/…/projects/ADEVT/pull-requests/…')` → `'pull-requests'`.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement** the pages, components, nav entries, routes and `RepoHeader`'s third tab (`<Link to={`${base}/pull-requests`}>{t('pullRequests.title')}</Link>`). The page title row is the page root's first child with `sticky-page-header` (`docs/claude/adding-a-page.md`). Check the table's column widths at 1280px (`docs/claude/datatable-column-widths.md`). Strings under `pullRequests.*` and `sidebar.pullRequests` in all nine locales.
- [ ] **Step 4: Run** the nav tests, the i18n suite, lint and typecheck → PASS.
- [ ] **Step 5: Commit** `[ADEVT-1139] Pull requests: project and repository lists`.

---

### Task 10: The item's Pull requests tab, the Open dialog and the item's Activity

**Files:**
- Create: `web/src/components/pullRequests/ItemPullRequests.tsx`, `web/src/components/pullRequests/OpenPullRequestModal.tsx`
- Modify: `web/src/pages/WorkItemDetailPage.tsx`, `web/src/components/workitems/ActivityTimeline.tsx`, `web/src/i18n/*.json` (also `agent.pr`)

**Interfaces:**
- Consumes: Tasks 7 and 9 (`PullRequestStateBadge`, `pullRef`, `pullRequestPath`).
- Produces: `ItemPullRequests({ projectKey, itemNumber, itemTitle, readOnly }: { projectKey: string; itemNumber: number; itemTitle: string; readOnly: boolean })` — the linked pull requests (ref, title, state badge, branch line) and an **Open pull request** button (hidden when `readOnly`); `OpenPullRequestModal({ projectKey, itemNumber, defaultTitle, onClose }: {...})` — a session select from `useOpenableSessions` (newest preselected among those without `open_pull_request`; a session that has one is shown disabled with its ref), a title input (default `defaultTitle`), a description textarea; submit with `await openMutation.mutateAsync(...)`, then navigate to the new pull request's page; an error shown with `getLocalizedError(err, t, 'pullRequests.openFailed')`; no sessions → a line saying the item has no session with a branch.
- `WorkItemDetailPage`: `Tab` gains `'pull-requests'`, added to the `?tab=` whitelist and to `tabs` after `repositories` (label `t('tabs.pullRequests')`), body `{activeTab === 'pull-requests' && <ItemPullRequests … />}`.
- `ActivityTimeline`: `pull_request_linked` → `t('activity.linkedPullRequest')`, `pull_request_unlinked` → `t('activity.unlinkedPullRequest')`, plus a `PullRequestLink({ event })` beside `RepositoryLink` that links `${repository_name}!${number}` to `pullRequestPath(p(`/projects/${key}`), repository_id, number)`.
- `agent.pr` becomes "GitHub PR #{{number}}" (translated) in every locale.

- [ ] **Step 1: Implement** the components and the page and timeline changes (no unit test: they are DOM components; Task 12 covers them end to end).
- [ ] **Step 2: Run** the i18n suite, lint and typecheck → PASS.
- [ ] **Step 3: Commit** `[ADEVT-1139] Pull requests: the item's tab, opening one, and the item's activity`.

---

### Task 11: The pull request page

**Files:**
- Create: `web/src/pages/PullRequestPage.tsx`, and in `web/src/components/pullRequests/`: `PullRequestHeader.tsx`, `PullRequestNotices.tsx`, `PullRequestConversation.tsx`, `PullRequestCommits.tsx`, `PullRequestFiles.tsx`, `PullRequestSidebar.tsx`, `EditPullRequestModal.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (route `pull-requests/:repoId/:number`), `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Tasks 7, 8 and 9.
- Produces: the page per the spec's sketch.
  - Route parsed with `parsePullRoute`; not found → `t('pullRequests.notFound')` as `GitHubIssuePage` does; a back link to the project's list.
  - **Header** (`sticky-page-header`, first child of the page root): title, `pullRef`, `PullRequestStateBadge`, "{author} wants to land `head_branch` into `base_branch`"; **Edit** (opens `EditPullRequestModal`: title and description, `mutateAsync`), **Close** or **Reopen** (by state; merged shows neither); hidden for viewers (the project role from the members list the page already has, as other pages decide `readOnly`).
  - **Notices** from `pullRequestNotices`, each a line in `pullRequests.notice.<name>` with short hashes from `shortHash`.
  - **Tabs** in `?tab=conversation|commits|files` (default conversation), labels with counts from the compare.
  - **Conversation**: the description through `Markdown` + `remarkGfm` + `getMarkdownComponents()` (as `CommentList.tsx:15-17,375`); the timeline from `buildTimeline` (event lines in `pullRequests.event.<type>`, comment cards as `GitHubIssuePage.tsx:113-131`, with Edit and Delete for the author, and Delete for owners and admins, delete confirmed in a `Modal`); a comment textarea with a Comment button (Ctrl/Cmd+Enter submits).
  - **Commits**: the compare's commits (short hash, subject, author, relative time), `commits_truncated` noted.
  - **Files**: `PatchFileList` over `compare.files`, with its own open-key state seeded by `initialOpenKeys`; `files_truncated` noted.
  - **Sidebar**: Linked items (each `display_id` and title linking to the item; an unlink button unless `session_item`; **Link item** with `WorkItemPicker`, which takes a display ID: an ID of another project shows `pullRequests.linkOtherProject` without a request, otherwise `linkPullRequestItem` with its number); Session (title, status, a link to the Agents workspace when live); Commits (opened at, head, merge base, landed, short hashes).
  - The compare's error key feeds the notices; any other compare error shows inline in the Files and Commits tabs through `getLocalizedError`, never replacing the page.

- [ ] **Step 1: Implement** the page and components, with every string under `pullRequests.*` in all nine locales.
- [ ] **Step 2: Run** the i18n suite, lint and typecheck → PASS.
- [ ] **Step 3: Commit** `[ADEVT-1139] Pull requests: the pull request page`.

---

### Task 12: E2E, fixture and docs

**Files:**
- Modify: `test/e2e/fixtures/git/make-fixture.sh`, `test/e2e/stubs/github/server.mjs`, `test/e2e/lib/loom.ts`
- Create: `test/e2e/tests/workitems/pull-requests.spec.ts`
- Modify: `docs/ARCHITECTURE.md`

**Interfaces:**
- Produces: `pulls.git`, the fixture plus branch `e2e/pull-work`, one commit "pull work" on `second` adding `src/pull.go` (`package main\n\nfunc pull() {}\n`), served for every `weaver-e2e/pulls-*` repository (`serveGit` maps a `pulls-` prefix to `pulls.git` as it does `merged-`); `PULL_BRANCH = 'e2e/pull-work'` and `setUpPullRequestItem(request, testUser, testProject)` in `test/e2e/lib/loom.ts`, modelled on `setUpMergedAgentItem` (`loom.ts:423-452`) with url `weaver-e2e/pulls-<suffix>` and `setStubBranch(request, `[${displayId}]`, PULL_BRANCH)`.

- [ ] **Step 1: Extend the fixture and the stub.** Update the script's header comment; the script still ends with `chmod -R a+rX /fixtures` and echoes all three paths.
- [ ] **Step 2: Write the spec** `pull-requests.spec.ts` (viewport 1440x900, `test.setTimeout` for the mirror wait), using `startAgentAndWait`:
  - **open from the item**: the item's Pull requests tab → Open pull request → the dialog (`getByRole('dialog')`, heading checked inside it) preselects the session, title defaults to the item's title → submit → lands on the pull request page; the header shows `pulls-<suffix>!1` and Open.
  - **diff and commits from the mirror**: Commits lists "pull work"; Files lists `pull.go` and expands to `func pull() {}`.
  - **comment, close, reopen, edit**: a comment appears in the conversation; Close shows Closed and a "closed" timeline line; Reopen shows Open; Edit changes the title.
  - **lists**: the project's Pull requests page and the repository's Pull requests tab list it; the item's Activity says "linked pull request".
  - **after the session ends**: `killStubSession` (and wait for the row to end), reload the pull request page: Commits and Files still show "pull work" and `pull.go`.
  - **a viewer**: a viewer member sees the page without Open, Edit, Close or the comment box.
- [ ] **Step 3: Run the spec** in a private stack per `docs/claude/e2e-one-spec-docker.md` through `loom job run --lock weaver-e2e --mem 4`, with `--workers=2`, `$R --project=chromium --no-deps tests/workitems/pull-requests.spec.ts`, and the Agents workspace specs `tests/workitems/agents-workspace-changes.spec.ts`, `agents-workspace-land.spec.ts` and `agents-workspace-push.spec.ts` (the renderer moved) → all PASS.
- [ ] **Step 4: Document.** In `docs/ARCHITECTURE.md`: add `pull_requests.heads` (when `MIRROR_DIR` is set) to the Scheduler list, and a **Pull requests** section after "Comparing two revisions": the four tables and per-repository numbering, the routes, the worker task, and which revisions a page reads (the spec's table and the merge-base guard). Run `loom job run -d "lint docs" --mem 3 -- nix develop -c make lint-docs` → PASS.
- [ ] **Step 5: Run the whole suite once:** `loom job run -d "make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test` → PASS.
- [ ] **Step 6: Commit** `[ADEVT-1139] Pull requests: E2E spec, fixture branch and architecture notes`.
