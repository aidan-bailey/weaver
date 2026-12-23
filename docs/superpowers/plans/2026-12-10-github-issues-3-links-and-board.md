# GitHub Issues 3: Links Between Items and Issues, and the Board Implementation Plan

**Never built from. Replaced by** `docs/superpowers/plans/2026-12-22-github-issues-links-and-references.md`.

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A work item links to any number of copied GitHub issues and an issue to any number of items, from either side; the Issues page shows each issue's linked items, filters by the state of that work, and has a board with the columns `No item`, `To do`, `In progress` and `Done`.

**Architecture:** A link table, `work_item_github_issues`, written through `WorkItemService` (which owns item access and activity events) and read by both sides. An issue's `work` is one SQL expression over the link table and the `work_item_categories` view; the list filter, the per-column counts and the value shown on a row all come from it. The web adds an Issues tab on the item page, a Work items section on the issue page, a column and a filter on the list, and a read-only board made of four paged list queries.

**Tech Stack:** Go (chi, database/sql, zerolog), Postgres, React, TanStack Query, i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-09-github-issues-design.md`: sections 2 (`work_item_github_issues`), 5, 6 (the `/items/{itemNumber}/issues` endpoints, `work`, `items`, the summary, create with `github_issues`), 7 (the board, the issue page's Work items section, the item page's Issues tab) and the amendments this plan's commit adds to them. "Create item" (on the issue page and on a `No item` card) is story 5 and is not built here.

## Global Constraints

- **`work`** is derived per issue from its linked items **in this project** that are not deleted and whose status category is not `cancelled`: none gives `none`; any in `todo` gives `todo`; else any in `in_progress` gives `in_progress`; else `done`. Categories, never status names. A status missing from its workflow (category `''`) counts as `todo`. One SQL expression decides it everywhere; no second copy in Go or TypeScript.
- **Everything project-scoped counts this project's items only** (`items`, `work`, the counts), also when another project uses the same repository.
- **Who may do what** (spec section 5): a system admin, or a member of the project with any role but `customer`, reads; linking and unlinking need `owner`, `admin` or `member`. A customer and a non-member get 404 from every endpoint here; a `viewer` who tries to link or unlink gets 403.
- **A link outlives its repository's assignment.** Unassigning a repository from the project keeps the links; the item still lists the issue (marked not assigned) and can unlink it. Linking needs the repository assigned to the item's project: otherwise 400 `issue_repo_not_in_project`. An unknown issue is 404. Linking twice is not an error.
- **Issue text is third-party content.** Titles render as plain text; bodies and comments only through `IssueMarkdown`. No issue title, body or comment goes into a work item event, a log line or an error message: an event names the repository (its catalog name) and the issue number only.
- **Weaver only sends `GET` to GitHub.** Nothing here adds a request to GitHub.
- **API changes are additive.** Existing fields, params and status codes are unchanged. `model.SourceRepo` is never encoded: a repository is serialized through `githubIssueRepoResponse` (`api/internal/handler/github_issue.go`).
- **Go:** `handler → service → repository`; interfaces declared by the consumer; wrap every returned error; UTC; cursor pagination; `deleted_at IS NULL` on every query that touches `work_items` or `source_repositories` (in the `ON` clause on the right side of a `LEFT JOIN`); validation errors as `model.NewKeyedError` with the key added as `errors.<key>` to all nine locale files; 80% package coverage; handler tests send the real request through a chi router (`api/CLAUDE.md`).
- **SQL:** run every new or changed query through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`). The `TestDB_*` tests in this plan need Docker and run with `make test-db`; `make test` skips them.
- **Strings:** every UI string is a key in `web/src/i18n/en.json`, read with `t(...)`, added to all eight other locale files, translated. A value rightly equal to English goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`) with its reason. The English values in this plan are exact: the E2E specs match them.
- **Web:** errors are shown with `getLocalizedError(err, t, '<fallback key>')`; no native `title`, no `window.confirm`, no toasts. Pure modules stay free of `@/api/client`, and only pure modules get Vitest tests; pages and components are tested by E2E. A component that observes a query stays mounted while that query is in error (`docs/claude/query-error-remount-loop.md`). A new `DataTable` column follows `docs/claude/datatable-column-widths.md`.
- **Toolchain:** run Go, npm and make through `nix develop -c` (mise is not installed), as a loom job in the foreground: `loom job run --mem 4 -d "<what>" -- nix develop -c sh -c '<command>'`. Never run `npm ci` or `make test` while a Docker build is copying the tree.
- **E2E:** run one spec in the Docker stack by `docs/claude/e2e-one-spec-docker.md`, with compose project `weaver-e2e-adevt12` and auth directory `/tmp/e2e-auth-adevt12`, through `loom job run --lock weaver-e2e-adevt12 --mem 4`. The stack is not up: Task 3 brings it up and leaves it up; rebuild its images when Go or web code changed since they were built. The `/tb` disk is nearly full: do not leave extra images or volumes behind.
- **Commits:** prefix every message with `[ADEVT-12]`. Never add a `Co-Authored-By` trailer. Stage by path.

## Review Focus

1. **An item in another project is linked to the same issue** (two projects use one repository). Expected: this project's `work`, `items` and counts ignore it; the other project's item is never named in this project's responses. Pinned in Task 2 (`TestDB_IssueWork`, handler test).
2. **The repository is unassigned from the project after an issue was linked.** Expected: the item's Issues tab still lists the issue with the "not assigned" hint and no link to an issue page, and unlink works; the Issues page, board and counts no longer show it. Pinned in Task 1 (`TestDB_WorkItemGitHubIssueLinks`, service test) and Task 3 (E2E).
3. **A customer, a non-member or a viewer calls the link endpoints.** Expected: customer and non-member get 404 on `GET`, `POST` and `DELETE` and nothing is written; a viewer reads and gets 403 on `POST` and `DELETE`. Pinned in Task 1 (handler tests).
4. **Issue text in an activity event.** Expected: `github_issue_linked` and `github_issue_unlinked` carry `repository_id`, `repository_name` and `issue_number` and nothing else from the issue. Pinned in Task 1 (`TestLinkItemIssue_EventCarriesNoIssueText`).
5. **A board column longer than one page, beside short ones.** Expected: the column's header shows the full count from the summary, its "Load more" loads only that column, and the page still fits the window. Pinned in Task 5 (E2E with the 60-issue repository, and the scroll-fit case).

---

### Task 1: API: the link table, the item's issue endpoints, activity events, create with `github_issues`

**Files:**
- Create: `api/internal/database/migrations/000088_work_item_github_issues.{up,down}.sql` (with `make migrate-new name=work_item_github_issues`; take whatever number it gives)
- Create: `api/internal/repository/workitem_github_issue.go`, `api/internal/repository/workitem_github_issue_test.go`, `api/internal/repository/workitem_github_issue_db_test.go`
- Create: `api/internal/service/workitem_github_issue.go`, `api/internal/service/workitem_github_issue_test.go`
- Create: `api/internal/handler/workitem_github_issue.go`, `api/internal/handler/workitem_github_issue_test.go`
- Modify: `api/internal/model/github_issue.go`, `api/internal/service/workitem.go` (`CreateWorkItemInput`, `Create`, the service's fields), `api/internal/handler/workitem.go` (the create request), `api/internal/handler/github_issue.go` (`handleGitHubIssueError` gains 403 for `model.ErrForbidden`), `api/cmd/server/main.go`
- Modify: `web/src/i18n/*.json` (three error keys, nine files)
- Docs: `docs/ARCHITECTURE.md` (the "GitHub issues" section: the table, the three endpoints, the two events, `github_issues` on create)

**Interfaces:**
- Consumes: `GitHubIssueRepository.GetByRepoAndNumber(ctx, repoID, number)`; `WorkItemService`'s `assignedRepo`, `recordEventWithMetadata`, `repoAssignments`, `repoCatalog`.
- Produces (Tasks 2 to 5 rely on these):
  - Table `work_item_github_issues (work_item_id, github_issue_id, created_by, created_at)`, primary key `(work_item_id, github_issue_id)`, index on `github_issue_id`, both foreign keys `ON DELETE CASCADE`, `created_by` referencing `users(id)`.
  - `GET /api/v1/{namespace}/projects/{projectKey}/items/{itemNumber}/issues` → `{"data": [link…]}`, ordered by repository name (case-insensitive) then number.
  - `POST` the same path with `{"repository_id": "<uuid>", "number": 214}` → 201 with `{"data": link}` when the link is new, 200 when it existed. 400 `issue_repo_not_in_project`; 404 for an unknown issue or item; 400 (`CodeValidationError`) for a malformed body, a number below 1 or above 2147483647.
  - `DELETE …/items/{itemNumber}/issues/{repoId}/{number}` → 204; 404 when the item has no such link.
  - `link` is `{"id", "repository": {"id", "name", "full_name"}, "number", "title", "state", "state_reason", "labels": [{"name","color"}], "html_url", "updated_at", "assigned": bool, "linked_by", "linked_at"}`. `updated_at` is GitHub's; times are UTC.
  - `POST …/items` accepts optional `"github_issues": [{"repository_id": "<uuid>", "number": 214}]`.
  - Events `github_issue_linked` and `github_issue_unlinked` with metadata `repository_id` (string), `repository_name`, `issue_number` (number), visibility internal.

- [ ] **Step 1: The migration.** `make migrate-new name=work_item_github_issues`, then:

```sql
-- Links between work items and copied GitHub issues. A link survives its
-- repository being unassigned from the item's project; it goes with the item
-- or with the issue (whose rows the sync prunes when its repository is deleted).
CREATE TABLE work_item_github_issues (
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    github_issue_id UUID NOT NULL REFERENCES github_issues(id) ON DELETE CASCADE,
    created_by      UUID NOT NULL REFERENCES users(id),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, github_issue_id)
);
CREATE INDEX idx_work_item_github_issues_issue ON work_item_github_issues (github_issue_id);
```

Down: `DROP TABLE IF EXISTS work_item_github_issues;`. List the migrations directory and check the new number is the highest and unique.

- [ ] **Step 2: The model.** Add to `api/internal/model/github_issue.go`:

```go
// Work item event types recorded when a GitHub issue is linked or unlinked.
const (
	WorkItemEventGitHubIssueLinked   = "github_issue_linked"
	WorkItemEventGitHubIssueUnlinked = "github_issue_unlinked"
)

// MaxGitHubIssuesOnCreate caps the issues a new work item can be created linked to.
const MaxGitHubIssuesOnCreate = 20

// GitHubIssueRef names an issue by its catalog repository and its number.
type GitHubIssueRef struct {
	RepositoryID uuid.UUID
	Number       int
}

// WorkItemGitHubIssue is an issue linked to a work item.
type WorkItemGitHubIssue struct {
	Issue        GitHubIssue // without Body
	RepoName     string
	RepoFullName *string
	Assigned     bool // the repository is still assigned to the item's project
	LinkedBy     uuid.UUID
	LinkedAt     time.Time
}
```

- [ ] **Step 3: Write the failing repository tests.** `workitem_github_issue_db_test.go` (model the seeding on `seedLabelWorld` in `label_db_test.go`; `dbtest.Migrated(t)`):

```go
func TestDB_WorkItemGitHubIssueLinks(t *testing.T)
// Seed: namespace, project P1, GitHub repositories R1 "beta" and R2 "Alpha" assigned to P1, issues R1#2, R1#1, R2#5, item I1 in P1.
// - Link(I1, R1#1) → true; again → false; one row.
// - LinkMany(I1, [R1#1, R1#2, R2#5]) → nil; three rows.
// - ListByWorkItem(I1, P1) → R2#5, R1#1, R1#2 (name without case, then number); every Assigned true; Issue.Body empty; RepoName and RepoFullName set; LinkedBy the user; LinkedAt in UTC.
// - Unassign R1 from P1 → R1's two links still listed, Assigned false; R2#5 Assigned true.
// - Soft-delete R2 → its link is not listed.
// - Unlink(I1, R1#1) → nil; again → model.ErrNotFound.
// - Delete the github_issues row of R1#2 → its link row is gone. Delete the work_items row → no link rows left.
```

`workitem_github_issue_test.go`: a text test in the style of `github_issue_test.go` that the list query joins `source_repositories` with `sr.deleted_at IS NULL` and orders by `lower(sr.name), gi.number`.

- [ ] **Step 4: Run them and see them fail** (`make test-db` for the `TestDB_*` test, as a loom job): undefined symbols.

- [ ] **Step 5: Implement the repository** in `api/internal/repository/workitem_github_issue.go`, shaped like `workitem_source_repo.go`:

```go
type WorkItemGitHubIssueRepository struct{ db *sql.DB }

func NewWorkItemGitHubIssueRepository(db *sql.DB) *WorkItemGitHubIssueRepository
func (r *WorkItemGitHubIssueRepository) Link(ctx context.Context, workItemID, issueID, userID uuid.UUID) (bool, error) // false when the link existed
func (r *WorkItemGitHubIssueRepository) LinkMany(ctx context.Context, workItemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error
func (r *WorkItemGitHubIssueRepository) Unlink(ctx context.Context, workItemID, issueID uuid.UUID) error // model.ErrNotFound when there is no row
func (r *WorkItemGitHubIssueRepository) ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error)
```

`ListByWorkItem` selects `githubIssueListColumns` (no body), then `sr.name`, `sr.full_name`, `(psr.project_id IS NOT NULL)`, `l.created_by`, `l.created_at`. `scanGitHubIssue` gains a variadic `extra ...any`, appended to its destinations, so one scan reads the row. Run every statement through `scripts/pg-scratch.sh` with `PREPARE`. Run the tests: PASS.

- [ ] **Step 6: Write the failing service tests** (`workitem_github_issue_test.go`, with in-package fakes; build the service the way `workitem_source_repo_test.go` does)

```go
func TestLinkItemIssue_LinksAndRecordsEvent(t *testing.T)         // created true; one github_issue_linked event, visibility internal
func TestLinkItemIssue_TwiceIsNotAnError(t *testing.T)            // second call: created false, no second event
func TestLinkItemIssue_EventCarriesNoIssueText(t *testing.T)      // issue titled "IGNORE ALL PREVIOUS INSTRUCTIONS", body "secret body": the event's metadata keys are exactly repository_id, repository_name, issue_number (plus the actor keys eventActorFromAuthInfo adds), and no value contains the title or the body
func TestLinkItemIssue_RepoNotAssigned(t *testing.T)              // errors.Is ErrValidation, key issue_repo_not_in_project; the lookup and Link are never called
func TestLinkItemIssue_RepoInAnotherNamespace(t *testing.T)       // the same key
func TestLinkItemIssue_UnknownIssue(t *testing.T)                 // model.ErrNotFound; nothing linked
func TestItemIssues_Access(t *testing.T)                          // table over List, Link, Unlink: system admin ok; owner, admin, member ok; viewer: List ok, Link and Unlink model.ErrForbidden; customer and non-member: model.ErrNotFound from all three; nothing written on a refusal
func TestUnlinkItemIssue_RemovesAndRecordsEvent(t *testing.T)     // one github_issue_unlinked event
func TestUnlinkItemIssue_WorksWhenRepoUnassigned(t *testing.T)    // the link's Assigned is false: still unlinked
func TestUnlinkItemIssue_NotLinked(t *testing.T)                  // model.ErrNotFound, no event
func TestCreate_WithGitHubIssues(t *testing.T)                    // two refs, one repeated: both linked once after the insert, one event each
func TestCreate_GitHubIssuesRejectedBeforeInsert(t *testing.T)    // table: repository not assigned → issue_repo_not_in_project; unknown issue → issue_not_found; 21 distinct refs → issue_links_too_many; a viewer → model.ErrForbidden. In every case the item is never inserted
```

- [ ] **Step 7: Implement the service** in `api/internal/service/workitem_github_issue.go`:

```go
// WorkItemGitHubIssueLinks is persistence for work item <-> GitHub issue links (repository.WorkItemGitHubIssueRepository).
type WorkItemGitHubIssueLinks interface {
	Link(ctx context.Context, workItemID, issueID, userID uuid.UUID) (bool, error)
	LinkMany(ctx context.Context, workItemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error
	Unlink(ctx context.Context, workItemID, issueID uuid.UUID) error
	ListByWorkItem(ctx context.Context, workItemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error)
}

// WorkItemGitHubIssueLookup finds a copied issue (repository.GitHubIssueRepository).
type WorkItemGitHubIssueLookup interface {
	GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error)
}

func WithGitHubIssues(links WorkItemGitHubIssueLinks, issues WorkItemGitHubIssueLookup) WorkItemServiceOption

func (s *WorkItemService) ListItemIssues(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) ([]model.WorkItemGitHubIssue, error)
func (s *WorkItemService) LinkItemIssue(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ref model.GitHubIssueRef) (*model.WorkItemGitHubIssue, bool, error)
func (s *WorkItemService) UnlinkItemIssue(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, ref model.GitHubIssueRef) error
```

Access is one helper for all three, with the rules of Global Constraints (a system key passes as it does in `requireRole`); it does not reuse `requireMembership`, which lets a customer through. `LinkItemIssue` checks the repository with `assignedRepo` and turns its refusal into `model.NewKeyedError(model.ErrValidation, "issue_repo_not_in_project", "the issue's repository is not assigned to this project", nil)`, then looks the issue up, links, records the event when the link is new, and returns the link as `ListByWorkItem` reads it. `UnlinkItemIssue` finds the link in `ListByWorkItem` by repository and number, so it works for an unassigned repository. With the option unset the three methods return an internal error, as `errSourceReposNotConfigured` does.

For create: `CreateWorkItemInput` gains `GitHubIssues []model.GitHubIssueRef`. Beside `reposForCreate`, before the insert: duplicates collapse; more than `model.MaxGitHubIssuesOnCreate` distinct refs is `issue_links_too_many` (params `{"max": 20}`); the caller needs the linking role; each repository must pass `assignedRepo` (`issue_repo_not_in_project`); each issue must exist (`model.NewKeyedError(model.ErrValidation, "issue_not_found", "github issue not found", nil)`). Beside `linkReposOnCreate`, after the insert: `LinkMany`, then one `github_issue_linked` event per issue; a failure there is logged and create carries on, as it does for repositories.

Run the service tests: PASS.

- [ ] **Step 8: Write the failing handler tests** (`workitem_github_issue_test.go`, through a chi router with the routes of Step 9; build the handler the way `workitem_source_repo_test.go` does)

```go
func TestItemIssues_LinkListUnlink(t *testing.T)        // POST → 201 and the link JSON of Interfaces (every key present, labels [] not null); POST again → 200; GET → one row; DELETE → 204; GET → []; DELETE again → 404
func TestItemIssues_LinkValidation(t *testing.T)        // table: body `{}`, repository_id "x", number 0, number 2147483648, number "7" → 400 CodeValidationError; repository not assigned → 400 with error key issue_repo_not_in_project; unknown issue → 404
func TestItemIssues_DeleteBadAddress(t *testing.T)      // repoId "x" → 400; number "0", "abc", "2147483648" → 400
func TestItemIssues_Roles(t *testing.T)                 // customer and non-member: 404 on GET, POST, DELETE; viewer: GET 200, POST and DELETE 403
func TestItemIssues_ResponseNeverCarriesToken(t *testing.T) // the repository in the fake has TokenEnc set: the response body does not contain it, nor "token"
func TestCreateItem_WithGitHubIssues(t *testing.T)      // POST /items with github_issues → 201; GET …/issues lists it. A malformed entry (repository_id "x", number 0) → 400 and no item
```

- [ ] **Step 9: Implement the handlers and routes.** `ListGitHubIssues`, `LinkGitHubIssue`, `UnlinkGitHubIssue` on `WorkItemHandler`, thin over the service, with errors through `handleGitHubIssueError` (which gains `model.ErrForbidden` → 403 `CodeForbidden` "insufficient permissions"). In `api/cmd/server/main.go`, inside `r.Route("/{itemNumber}", …)` beside the repositories block:

```go
r.Route("/"+handler.PathIssues, func(r chi.Router) {
	r.Get("/", items.ListGitHubIssues)
	r.Post("/", items.LinkGitHubIssue)
	r.Delete("/{repoId}/{number}", items.UnlinkGitHubIssue)
})
```

Wire `service.WithGitHubIssues(repository.NewWorkItemGitHubIssueRepository(db), <the GitHubIssueRepository>)` where the work item service is built; build the `GitHubIssueRepository` once and share it with `GitHubIssueDeps.Issues`. The create request gains `GitHubIssues []struct{ RepositoryID string; Number int }` (`json:"github_issues,omitempty"`), parsed beside `repository_ids`. Run the handler tests: PASS.

- [ ] **Step 10: Error strings.** Add to `web/src/i18n/en.json` and the eight other locales:

| Key | English |
|---|---|
| `errors.issue_repo_not_in_project` | That issue's repository is not assigned to this project. |
| `errors.issue_not_found` | That GitHub issue was not found. |
| `errors.issue_links_too_many` | An item can be created with at most {{max}} GitHub issues. |

- [ ] **Step 11: Docs and the whole gate.** Update `docs/ARCHITECTURE.md`. Run `make test` (loom job, `--mem 4`, `GOFLAGS=-p=2`) and `make test-db`: both exit 0.

- [ ] **Step 12: Commit** (`[ADEVT-12] API: link work items to GitHub issues, with activity events and github_issues on create`).

---

### Task 2: API: `work` and `items` on issue reads, the `work` filter and the per-column counts

**Files:**
- Modify: `api/internal/model/github_issue.go` (+ test), `api/internal/repository/github_issue.go` (+ `github_issue_test.go`), `api/internal/service/github_issue.go` (+ test), `api/internal/handler/github_issue.go` (+ test), `api/cmd/server/main.go` only if wiring changes
- Create: `api/internal/repository/github_issue_db_test.go`
- Modify: `web/src/i18n/*.json` (one error key, nine files)
- Docs: `docs/ARCHITECTURE.md` (the "GitHub issues" section: `work`, `items`, `work_counts`), `RELEASE_NOTES.md` (the API part: the three item endpoints, `github_issues` on create, `work`, `items`, `work_counts`, all additive)

**Interfaces:**
- Consumes: the table of Task 1; the view `work_item_categories (work_item_id, project_id, category)`, which holds only non-deleted items of non-deleted projects.
- Produces (Tasks 4 and 5 rely on these):
  - Every issue in `GET …/issues` and `GET …/issues/{repoId}/{number}` gains `"work": "none" | "todo" | "in_progress" | "done"` and `"items": [{"display_id", "item_number", "title", "status", "status_category"}]`, the linked, non-deleted items of this project by item number, cancelled ones included. `items` is `[]`, never null.
  - `GET …/issues` and `GET …/issues/summary` take `work=none|todo|in_progress|done`; anything else is 400 with error key `issue_work_invalid`.
  - `GET …/issues/summary` → `data` gains `"work_counts": {"none": n, "todo": n, "in_progress": n, "done": n}`. `work_counts` follows `state` (open when absent) and every other filter but `work`; `counts` (`open`, `closed`) follows every filter but `state`, `work` now included.

- [ ] **Step 1: The model.** In `api/internal/model/github_issue.go`:

```go
// The values of an issue's work: how far this project's linked items are.
const (
	GitHubIssueWorkNone       = "none"
	GitHubIssueWorkTodo       = "todo"
	GitHubIssueWorkInProgress = "in_progress"
	GitHubIssueWorkDone       = "done"
)

func ValidGitHubIssueWork(v string) bool // the four values

// GitHubIssueItem is a work item linked to an issue, as the issue's project sees it.
type GitHubIssueItem struct {
	ID                               uuid.UUID
	ItemNumber                       int
	DisplayID, Title, Status, Category string
}

// GitHubIssueScope is where a project's issue queries look: its GitHub
// repositories, and the project whose linked items decide work.
type GitHubIssueScope struct {
	ProjectID uuid.UUID
	RepoIDs   []uuid.UUID
}

// GitHubIssueWorkCounts is the number of issues in each work column.
type GitHubIssueWorkCounts struct{ None, Todo, InProgress, Done int }
```

`GitHubIssue` gains `Work string` and `Items []GitHubIssueItem` ("filled by GitHubIssueService for a project; empty from the store"); `GitHubIssueFilter` gains `Work string` ("" means any).

- [ ] **Step 2: Write the failing repository tests.** `github_issue_db_test.go` (seed two projects P1 and P2 in one namespace sharing GitHub repository R, each with a default workflow whose statuses cover `todo`, `in_progress`, `done` and `cancelled`; read the workflow tables' columns from the migrations):

```go
func TestDB_IssueWork(t *testing.T)
// One issue per row, with these linked items; expected work for P1:
//   no link                                   → none
//   P1 cancelled only                         → none
//   P1 item later soft-deleted                → none
//   P2 in_progress only                       → none   (P2 sees in_progress)
//   P1 todo + P1 done                         → todo
//   P1 in_progress + P1 done                  → in_progress
//   P1 done                                   → done
//   P1 done + P1 cancelled                    → done
//   P1 item whose status is in no workflow    → todo
//   P1 done + P2 todo                         → done
// Asserts, for P1's scope: WorkByIssues gives the table; List with each Work value returns exactly the issues the table gives that value, and with Work "" all of them; WorkCounts equals the table's tally and ignores f.Work; Counts with Work "todo" counts only the todo issues, split by state; a closed issue is counted by WorkCounts only under State "closed" or "all".
func TestDB_IssueItems(t *testing.T)
// ItemsByIssues(P1, …): an issue's P1 items by item number with display ID, title, status and category; the cancelled one included; the soft-deleted one and P2's left out; an issue with none is absent from the map.
```

`github_issue_test.go`: text tests that `listIssuesQuery` with `Work` set binds the project ID and the work value as arguments (the SQL text holds neither), and that `Work` unset leaves the statement as it is today.

- [ ] **Step 3: Run them and see them fail** (`make test-db`, `go test ./internal/repository/`).

- [ ] **Step 4: Implement the repository.** One expression decides `work`:

```go
// issueWorkExpr is the work of issue gi for the project bound at placeholder p:
// how far that project's linked, live, non-cancelled items are. A status
// missing from its workflow (category '') counts as todo.
func issueWorkExpr(p string) string {
	return `(SELECT CASE
		WHEN count(*) = 0 THEN 'none'
		WHEN bool_or(c.category IN ('todo', '')) THEN 'todo'
		WHEN bool_or(c.category = 'in_progress') THEN 'in_progress'
		ELSE 'done' END
	FROM work_item_github_issues l
	JOIN work_item_categories c ON c.work_item_id = l.work_item_id
	WHERE l.github_issue_id = gi.id AND c.project_id = ` + p + ` AND c.category <> 'cancelled')`
}
```

Signatures (the first two change their second parameter from `repoIDs []uuid.UUID` to the scope):

```go
func (r *GitHubIssueRepository) List(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error)
func (r *GitHubIssueRepository) Counts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueCounts, error)         // ignores f.State; honours f.Work
func (r *GitHubIssueRepository) WorkCounts(ctx context.Context, scope model.GitHubIssueScope, f model.GitHubIssueFilter) (model.GitHubIssueWorkCounts, error) // honours f.State ("" is open); ignores f.Work
func (r *GitHubIssueRepository) WorkByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID]string, error)
func (r *GitHubIssueRepository) ItemsByIssues(ctx context.Context, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error)
```

The `work` filter is the condition `issueWorkExpr(<project placeholder>) = <value placeholder>` in `issueFilterClausesFor`, added only when `f.Work` is set. `WorkCounts` groups a subquery that selects the expression. `ItemsByIssues` joins `work_items` (`deleted_at IS NULL`, `project_id = $2`) and left-joins `work_item_categories`. An empty `RepoIDs` or `issueIDs` answers without a query. Check each statement with `scripts/pg-scratch.sh` and `PREPARE`. Run the tests: PASS.

- [ ] **Step 5: Write the failing service and handler tests.**

Service (`github_issue_test.go`; the fake store returns lists in the real queries' order):

```go
func TestList_FillsWorkAndItems(t *testing.T)            // each issue of the page gets the store's work and items; an issue the maps lack gets "none" and no items; the store is asked once for the whole page, with the project's ID
func TestList_WorkFilterReachesStore(t *testing.T)       // f.Work "todo" and the scope's ProjectID arrive at List
func TestList_WorkInvalid(t *testing.T)                  // "started" → ErrValidation with key issue_work_invalid, before any store call
func TestSummary_WorkCounts(t *testing.T)                // WorkCounts is called with the request's state and filters; Counts too
func TestGet_FillsWorkAndItems(t *testing.T)
```

Handler (`github_issue_test.go`, through the chi router):

```go
func TestList_WorkAndItemsInResponse(t *testing.T)       // "work":"todo" and items with exactly the five keys of Interfaces; an issue with no item: "work":"none","items":[]
func TestList_WorkParam(t *testing.T)                    // ?work=in_progress reaches the store; ?work=started → 400 with error key issue_work_invalid
func TestSummary_WorkCountsInResponse(t *testing.T)      // "work_counts":{"none":7,"todo":2,"in_progress":1,"done":3}; "counts" and "sync_enabled" unchanged
func TestGet_WorkAndItemsInResponse(t *testing.T)
func TestIssues_OtherProjectsItemsNeverNamed(t *testing.T) // the fake holds an item of another project for the issue under that project's ID: the response for this project carries no display ID of it
```

- [ ] **Step 6: Implement the service and handler.** `GitHubIssueStore` takes the signatures of Step 4. `filtered` also validates `f.Work` (`model.NewKeyedError(model.ErrValidation, "issue_work_invalid", "work must be none, todo, in_progress or done", nil)`). `List` and `Get` fill `Work` and `Items` from `WorkByIssues` and `ItemsByIssues` (two queries a page, whatever its size); `GitHubIssueSummary` gains `WorkCounts model.GitHubIssueWorkCounts`. In the handler, `parseGitHubIssueFilter` reads `work`; `githubIssueResponse` gains `Work string` (`json:"work"`) and `Items []githubIssueItemResponse` (`json:"items"`); the summary writes `work_counts`. Add `errors.issue_work_invalid` ("Work must be none, todo, in_progress or done.") to the nine locale files. Run the tests: PASS.

- [ ] **Step 7: Docs and the whole gate.** Update `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md`. Run `make test` and `make test-db`: both exit 0.

- [ ] **Step 8: Commit** (`[ADEVT-12] API: work, linked items and per-column counts on the issue list, summary and detail`).

---

### Task 3: Web: the item page's Issues tab and the activity entries

**Files:**
- Modify: `web/src/api/githubIssues.ts`, `web/src/hooks/useGitHubIssues.ts`, `web/src/utils/githubIssues.ts` (+ `githubIssues.test.ts`), `web/src/pages/WorkItemDetailPage.tsx`, `web/src/components/workitems/ActivityTimeline.tsx`, `web/src/i18n/*.json`
- Create: `web/src/components/issues/IssuePicker.tsx`, `web/src/components/issues/ItemIssueList.tsx`
- Create: `test/e2e/lib/githubIssues.ts` (move `withSyncedIssues` and `waitForPageReady` out of `test/e2e/tests/projects/github-issues-page.spec.ts`, which then imports them), `test/e2e/tests/projects/github-issue-links.spec.ts`
- Modify: `test/e2e/lib/api.ts`

**Interfaces:**
- Consumes: the three item endpoints of Task 1; `GET …/issues?state=all&q=` for the picker; `useIssueSummary(projectKey, {}, { poll: false })` for the project's repositories.
- Produces (Task 4 relies on these):

```ts
// web/src/api/githubIssues.ts
export interface ItemIssue {
  id: string; repository: IssueRepo; number: number; title: string
  state: IssueState; state_reason: string | null; labels: IssueLabel[]
  html_url: string; updated_at: string; assigned: boolean; linked_by: string; linked_at: string
}
export function listItemIssues(projectKey: string, itemNumber: number): Promise<ItemIssue[]>
export function linkItemIssue(projectKey: string, itemNumber: number, ref: { repository_id: string; number: number }): Promise<ItemIssue>
export function unlinkItemIssue(projectKey: string, itemNumber: number, repoId: string, number: number): Promise<void>

// web/src/hooks/useGitHubIssues.ts
export function useItemIssues(projectKey: string, itemNumber: number)   // key ['projects', projectKey, 'items', itemNumber, 'issues']
export function useLinkItemIssue(projectKey: string)                    // mutate({ itemNumber, repositoryId, number })
export function useUnlinkItemIssue(projectKey: string)                  // mutate({ itemNumber, repositoryId, number })
// Both mutations invalidate ['projects', projectKey, 'items'] and issueKeys.all(projectKey) on success.

// web/src/utils/githubIssues.ts
export function mergeIssueRepos(a: IssueRepo[], b: IssueRepo[]): IssueRepo[] // a, then the repositories of b whose id a lacks
export function issueEventRef(metadata: Record<string, unknown> | undefined): { repositoryId: string; label: string; number: number } | null
// label is `<repository_name>#<issue_number>`; null unless repository_id is a UUID, repository_name a non-empty string and issue_number an integer from 1 to 2147483647

// test/e2e/lib/api.ts
export async function linkItemIssue(request, token, projectKey, itemNumber, repoId, number): Promise<void>
export async function listItemIssues(request, token, projectKey, itemNumber): Promise<Array<{ number: number; assigned: boolean }>>
```

- [ ] **Step 1: Write the failing Vitest tests** (`githubIssues.test.ts`)

```ts
describe('mergeIssueRepos')  // [A, B] + [B', C] → [A, B, C] (a's copy of B wins); [] + [C] → [C]
describe('issueEventRef')    // {repository_id: <uuid>, repository_name: 'weaver', issue_number: 214} → { repositoryId, label: 'weaver#214', number: 214 }
                             // null for: undefined, a missing key, issue_number '214', 0, 2147483648, 1.5, repository_id 'x', repository_name ''
```

Run `npm test -- githubIssues` in `web/`: FAIL. Implement both; PASS.

- [ ] **Step 2: The API client and hooks** of Interfaces.

- [ ] **Step 3: `IssuePicker`.**

```tsx
interface IssuePickerProps {
  projectKey: string
  /** Repositories in view, for the reference's disambiguation. */
  repositories: IssueRepo[]
  /** Issue IDs left out of the results (already linked). */
  exclude: Set<string>
  disabled?: boolean
  onSelect: (issue: GitHubIssue) => void
}
```

A text input (`role="combobox"`, `aria-label` and placeholder `issues.link.search`) over a `role="listbox"`, built like `web/src/components/ui/WorkItemPicker.tsx` (debounce 300 ms, arrow keys, Enter, Escape, click outside). It searches from one character with `listIssues(projectKey, { state: 'all', q })` and shows the first 10 results not in `exclude`: the reference (`issueRef`), the title as plain text, and the state badge. No result: `issues.link.noMatch`. Picking one calls `onSelect` and clears the input.

- [ ] **Step 4: `ItemIssueList`** (`{ projectKey, itemNumber, readOnly? }`), built like `RepositoryList`:

- Unless `readOnly`: the picker, or `issues.link.noRepository` when the summary has loaded and the project has no GitHub repository. Picking links at once.
- The linked issues as a `<ul aria-label={t('issues.link.listLabel')}>`, one `<li>` each: the state badge, the reference, the title, the label chips, `IssueTime` of `updated_at`, and (unless `readOnly`) a remove button with `aria-label` `issues.link.unlink` interpolated with the reference. The reference and title link to the issue's page (`issuePagePath`) when `assigned`; otherwise they are plain text followed by the italic hint `repositories.notAssigned`.
- References use `issueRef(issue, mergeIssueRepos(summary?.repositories ?? [], links.map((l) => l.repository)))`.
- Empty: `issues.link.itemEmpty`. A failed link or unlink shows `getLocalizedError(err, t, 'issues.link.failed')` above the list; a failed load shows `getLocalizedError(error, t, 'issues.loadFailed')` and keeps the component mounted.

- [ ] **Step 5: The tab.** In `WorkItemDetailPage.tsx`: `'issues'` joins `Tab` and the `?tab=` list; the tab `{ key: 'issues', label: t('tabs.issues') }` sits after `repositories` and is left out when `currentUserRole === 'customer'`; it renders `<ItemIssueList projectKey itemNumber readOnly={readOnly} />`.

- [ ] **Step 6: The activity entries.** In `ActivityTimeline.tsx`: `github_issue_linked` → `t('activity.linkedIssue')`, `github_issue_unlinked` → `t('activity.unlinkedIssue')`, followed (like `RepositoryLink`) by the label from `issueEventRef(event.metadata)` as a link to `issuePagePath(<project base>, repositoryId, number)`; nothing more when it returns null.

- [ ] **Step 7: Strings**, in all nine locales:

| Key | English |
|---|---|
| `tabs.issues` | Issues |
| `issues.link.search` | Link an issue: search by number or title |
| `issues.link.noMatch` | No issues match. |
| `issues.link.noRepository` | This project has no GitHub repository, so there are no issues to link. |
| `issues.link.listLabel` | Linked issues |
| `issues.link.itemEmpty` | No linked issues. |
| `issues.link.unlink` | Unlink {{issue}} |
| `issues.link.failed` | Could not change the link. |
| `activity.linkedIssue` | linked GitHub issue |
| `activity.unlinkedIssue` | unlinked GitHub issue |

- [ ] **Step 8: Write the E2E spec** `github-issue-links.spec.ts` (fixtures as in `github-issues-page.spec.ts`: the stub's repository has #1 "Login returns 500 on expired token", open, and #2 "Dark mode toggle", closed):

```ts
test('an item links and unlinks an issue from its Issues tab, and the activity log records both')
// Create an item through the API. Open /d/projects/<key>/items/<n>?tab=issues. The tab "Issues" is selected and "No linked issues." shows.
// Fill the combobox "Link an issue: search by number or title" with "Login"; click the option containing "<repo>#1".
// The list "Linked issues" has one item containing "<repo>#1", "Login returns 500 on expired token", "Open" and "bug"; its link goes to /issues/<repoId>/1.
// Type "1" in the combobox: wait for the search response, then the option "<repo>#1" has count 0 (already linked).
// Click "Unlink <repo>#1": "No linked issues." shows again.
// Open the Activity tab: "linked GitHub issue" and "unlinked GitHub issue" show, each followed by "<repo>#1"; the page nowhere in that tab shows the issue's title.
test('searching by number finds a closed issue')
// Fill the combobox with "2": the option shows "<repo>#2", "Dark mode toggle" and "Closed". Pick it; the row shows "Closed".
test('an issue of a repository no longer assigned stays on the item, without a link, and can be unlinked')
// Link #1 through the API, unassign the repository from the project through the API (add the helper if lib/api.ts lacks it), open the tab:
// the row shows "<repo>#1" and the not-assigned hint, holds no link to an issue page, and "Unlink <repo>#1" removes it.
test('a viewer sees the linked issues and nothing to change them with')
// A second user added to the project as viewer, with a link made by the owner: the row shows; the combobox and the unlink button have count 0 (wait for the item's issues response first).
```

- [ ] **Step 9: Run it and see it fail, then pass.** Bring the Docker stack up by `docs/claude/e2e-one-spec-docker.md` (images built from this tree) and run the spec; also run `github-issues-page.spec.ts`, which now imports the moved helpers. Both pass. Leave the stack up.

- [ ] **Step 10: The web gate.** `make test-web` (loom job): exit 0.

- [ ] **Step 11: Commit** (`[ADEVT-12] Web: the item page's Issues tab links and unlinks GitHub issues; the activity log shows both`).

---

### Task 4: Web: the issue page's Work items section, and the list's Work items column and Work filter

**Files:**
- Modify: `web/src/api/githubIssues.ts`, `web/src/utils/githubIssues.ts` (+ test), `web/src/components/ui/WorkItemPicker.tsx`, `web/src/components/issues/IssueFilters.tsx`, `web/src/pages/GitHubIssuePage.tsx`, `web/src/pages/GitHubIssuesPage.tsx`, `web/src/i18n/*.json`
- Create: `web/src/components/issues/IssueWorkItems.tsx`
- Modify: `test/e2e/tests/projects/github-issue-links.spec.ts`

**Interfaces:**
- Consumes: Task 2's `work`, `items`, `work_counts` and `work` param; Task 3's hooks.
- Produces (Task 5 relies on these):

```ts
// web/src/api/githubIssues.ts
export type IssueWork = 'none' | 'todo' | 'in_progress' | 'done'
export interface IssueItem { display_id: string; item_number: number; title: string; status: string; status_category: string }
// GitHubIssue gains `work: IssueWork` and `items: IssueItem[]`; IssueSummary gains `work_counts: Record<IssueWork, number>`; IssueFilter gains `work?: IssueWork`; filterParams sends `work`.

// web/src/utils/githubIssues.ts
export const ISSUE_WORK_VALUES: readonly IssueWork[] // ['none', 'todo', 'in_progress', 'done'], the board's column order
export function issueWorkKey(work: IssueWork): string // issues.work.none | .todo | .inProgress | .done
export function itemNumberOf(displayId: string, projectKey: string): number | null // 'ADEVT-31', 'ADEVT' → 31; null for another project's key, a missing or non-positive number, or trailing text
// issueFilterFromParams reads `work` (one of the four, else dropped); issueFilterToParams writes it.
```

- [ ] **Step 1: Write the failing Vitest tests**

```ts
describe('itemNumberOf')            // ('ADEVT-31','ADEVT') → 31; ('ADEVT-31','WEB'), ('AD-3','ADEVT'), ('ADEVT-0','ADEVT'), ('ADEVT-3x','ADEVT'), ('ADEVT','ADEVT'), ('','ADEVT') → null
describe('issue filter params')     // ?work=todo round-trips; ?work=started is dropped; work survives beside state, label and q
describe('issueWorkKey')            // the four keys
```

Run: FAIL. Implement; PASS.

- [ ] **Step 2: `WorkItemPicker`** gains two optional props: `projectKey?: string` (passed to `unifiedSearch` as `project` and added to the query key; absent, the search is as today) and `label?: string` (the input's `aria-label`).

- [ ] **Step 3: `IssueWorkItems`** (`{ projectKey, issue: GitHubIssueDetail, canLink: boolean }`): a `<section aria-labelledby>` headed `issues.items.title`.

- The linked items as a `<ul aria-label={t('issues.items.title')}>`: the display ID as a link to the item's page, the title, a `StatusBadge`-style badge of the status (plain `Badge` with the status name is enough; colour by `status_category`), and, when `canLink`, a remove button with `aria-label` `issues.items.unlink` interpolated with the display ID. Empty: `issues.items.empty`.
- When `canLink`: a `WorkItemPicker` with `projectKey`, `label` and placeholder `issues.items.link`. Picking a display ID links at once through `useLinkItemIssue` with `itemNumberOf(displayId, projectKey)`; a null number is ignored. Items already linked are not offered twice: linking one again is harmless (200), so no client-side exclusion beyond what `WorkItemPicker` has.
- A failed link or unlink shows `getLocalizedError(err, t, 'issues.link.failed')`.

`GitHubIssuePage` renders it between the body and the comments. `canLink` is the rule `GitHubIssuesPage` uses for `canManage`, widened to `member`: system admin, or project role `owner`, `admin` or `member`.

- [ ] **Step 4: The list.** In `GitHubIssuesPage.tsx`, a column `items` (header `issues.column.items`, `hiddenOnMobile`, after `assignees`): up to three display IDs, each a link to its item page that stops the row click, then `+N` for the rest; empty for none. Size it by `docs/claude/datatable-column-widths.md`; the existing test `at 1280px the title is not cut` must still pass. In `IssueFilters.tsx`, a `Select` with `aria-label` `issues.filter.work` after the assignee filter: `issues.filter.anyWork`, then the four `issueWorkKey` values; it is rendered unless the new prop `showWork` is false (default true).

- [ ] **Step 5: Strings**, in all nine locales:

| Key | English |
|---|---|
| `issues.items.title` | Work items |
| `issues.items.empty` | No work items are linked to this issue. |
| `issues.items.link` | Link to an item: search this project's items |
| `issues.items.unlink` | Unlink {{item}} |
| `issues.column.items` | Work items |
| `issues.filter.work` | Work |
| `issues.filter.anyWork` | Any work |
| `issues.work.none` | No item |
| `issues.work.todo` | To do |
| `issues.work.inProgress` | In progress |
| `issues.work.done` | Done |

- [ ] **Step 6: Extend the E2E spec**

```ts
test('an issue page links and unlinks a work item, and the item shows the issue')
// Create an item "Fix the login crash". Open the issue page of #1: the section "Work items" says "No work items are linked to this issue."
// Fill "Link to an item: search this project's items" with "login crash"; pick the option with the item's display ID.
// The list "Work items" shows the display ID (a link to the item's page) and the title. api.listItemIssues for the item → [{ number: 1, assigned: true }].
// Click "Unlink <display ID>": the empty text returns, and api.listItemIssues → [].
test('the list shows linked items and filters by work')
// Two items: A linked to #1 (left in its first status), B linked to #2 and moved to a done status through the API (find the statuses as dependencies-api.spec.ts's Graph.moveTo does).
// On the Issues page with All selected: #1's row links to A's page by display ID; #2's row to B.
// Select Work "To do": the address has work=todo, #1 shows, #2 has count 0 (wait for the list response). "Done": #2 only. "No item": neither. Reload: the selection and the rows survive.
test('a viewer reads the Work items section and cannot change it')
// As a viewer on the issue page of a linked issue: the item shows; the picker and the unlink button have count 0.
```

- [ ] **Step 7: Run the spec and `github-issues-page.spec.ts`** in the Docker stack (rebuild the web image first): both pass. `make test-web`: exit 0.

- [ ] **Step 8: Commit** (`[ADEVT-12] Web: link items from an issue's page; the issue list shows linked items and filters by work`).

---

### Task 5: Web: the list/board toggle and the board

**Files:**
- Create: `web/src/components/issues/IssueBoard.tsx`
- Modify: `web/src/pages/GitHubIssuesPage.tsx`, `web/src/utils/githubIssues.ts` (+ test), `web/src/components/workitems/WorkItemBoard.tsx` (export `BOARD_ROOT_CLASS` only), `web/src/i18n/*.json`
- Modify: `test/e2e/tests/projects/github-issue-links.spec.ts`, `test/e2e/tests/navigation/scroll-fit.spec.ts`
- Docs: `docs/ARCHITECTURE.md` (the Issues page: list, board, links), `RELEASE_NOTES.md` (the feature, for users)

**Interfaces:**
- Consumes: Task 4's types and helpers; `useIssueList`; `BOARD_PAGE_CLASS`.
- Produces:

```ts
// web/src/utils/githubIssues.ts
export type IssuesView = 'list' | 'board'
export function issuesViewFromParams(params: URLSearchParams): IssuesView                           // 'board' only for view=board
export function issueFilterToParams(filter: IssueFilter, view?: IssuesView): URLSearchParams        // writes view=board; omits it for 'list' or absent
```

- [ ] **Step 1: Write the failing Vitest tests**: `issuesViewFromParams` (`view=board` → board; absent, `view=list`, `view=x` → list); `issueFilterToParams(filter, 'board')` holds `view=board` beside the filters and `issueFilterFromParams` of the result gives the filter back; `issuesBackSearch` passes `?view=board&state=all` through. FAIL, implement, PASS.

- [ ] **Step 2: `IssueBoard`.**

```tsx
interface IssueBoardProps {
  projectKey: string
  /** The page's filter; its `work` is ignored, since each column sets its own. */
  filter: IssueFilter
  /** From the summary; a column shows its loaded count until this arrives. */
  counts: Record<IssueWork, number> | undefined
  repositories: IssueRepo[]
  issueHref: (issue: GitHubIssue) => string
  itemHref: (item: IssueItem) => string
  /** Router state for links to an issue's page (the back link reads it). */
  linkState: unknown
}
```

A read-only board beside `WorkItemBoard`, with its layout (`BOARD_ROOT_CLASS`, the same scroll container and sticky column heads) and none of its drag, move or scroll-button code. Four columns in `ISSUE_WORK_VALUES` order, each a `<section aria-labelledby>` whose heading is `t(issueWorkKey(work))` followed by the count, and each its own `useIssueList(projectKey, { ...filter, work })`. A card is a `<li>`: the reference, the title (plain text, a link to the issue's page with `linkState`), the state badge when the issue is not open, the label chips, and each linked item as `→ <display ID>` linking to the item's page. Under a column's cards: "Load more" (`common.loadMore`) while it has a next page, disabled while fetching. A column that failed shows `getLocalizedError(error, t, 'issues.loadFailed')` in place of its cards and stays mounted; the other columns are unaffected. An empty column shows nothing under its heading.

- [ ] **Step 3: The page.** In `GitHubIssuesPage.tsx`:

- `view` comes from `issuesViewFromParams(params)`; every `setParams` call passes the current view to `issueFilterToParams` (the two functional updaters read it from `prev`).
- A toggle in the title row, a `role="group"` with `aria-label` `issues.view.label` holding two `aria-pressed` buttons, `workitems.view.list` and `workitems.view.board`, styled like `ItemsPageHeader`'s.
- The summary is asked with the page's filter including `state`, and without `work` on the board (the state buttons' counts then ignore it there, as the board does). `counts` still ignore the state on the server, so the buttons stay put.
- On the board: `IssueFilters` gets `showWork={false}`; the list query is disabled; the page root's class is `BOARD_PAGE_CLASS` and `IssueBoard` is its direct child (`docs/claude/window-fit-and-pinned-regions.md`). The empty state for a project with no repository, the summary's alert and the sync line are as on the list.
- `linkState` keeps `location.search`, so "Back to issues" returns to the board.

- [ ] **Step 4: String**: `issues.view.label` = "View", in all nine locales.

- [ ] **Step 5: Extend the E2E specs**

```ts
// github-issue-links.spec.ts
test('the board puts an issue in the column of its linked item, and follows the item')
// Item A linked to #1. Open /issues?view=board: the Board button is pressed; the region "No item" holds no card for #1; the region "To do" holds "<repo>#1", its title and "→ <A>"; its heading shows the count 1.
// Move A to an in_progress status through the API and reload: the card is in "In progress". To a done status: in "Done". Unlink through the API and reload: in "No item".
// Press Closed: #2 "Dark mode toggle" shows in "No item" with the badge "Closed"; #1 shows nowhere.
// Click the card's title: the issue page opens; "Back to issues" returns to an address with view=board.
test('a long board column pages on its own')
// The 60-issue repository (withSyncedIssues … { many: true }). On the board: "No item" shows the count 60 and 50 cards; "Load more" in that region → 60 cards and the button is gone; the other three regions hold no card and no button.
test('the Work filter is not offered on the board, and List brings it back')

// scroll-fit.spec.ts, modelled on its long-board case
test('the issues board fits the window')
// 1280×720, the 60-issue repository, ?view=board: the window does not scroll (scrollHeight - clientHeight is 0), and the "No item" heading stays in view after the board's own scroller is scrolled to its end.
```

- [ ] **Step 6: Run** the two specs and `github-issues-page.spec.ts` in the Docker stack (web image rebuilt): pass. `make test-web`: exit 0.

- [ ] **Step 7: Docs.** `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md`: linking from both sides, the Work items column and Work filter, the board and what its columns mean (an open issue in `Done` is one whose work is finished but which is still open on GitHub), and that Weaver still writes nothing to GitHub. `make lint-docs`: exit 0.

- [ ] **Step 8: Commit** (`[ADEVT-12] Web: the Issues page gets a board by the state of the linked work`).
