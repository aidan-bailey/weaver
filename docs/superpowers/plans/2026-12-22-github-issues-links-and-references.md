# GitHub Issues: Links, the Board, Search and `@` References Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Work items link to copied GitHub issues from either side, the Issues page shows and groups issues by that work, and issues can be found with Cmd/Ctrl+K and referenced with `@`.

**Architecture:** A link table written through `WorkItemService` and read by both sides. An issue's `work` is one SQL join over the link table and the `work_item_categories` view, used by the row, the filter and the totals. The board is four paged list queries. Search gains a `github_issue` type that is returned only when a request names it, which the web app does and nothing else.

**Tech Stack:** Go (chi, database/sql, zerolog), Postgres, React, TanStack Query, i18next, Vitest, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-22-github-issues-links-and-references-design.md`. It holds over the December design. This plan replaces `docs/superpowers/plans/2026-12-10-github-issues-3-links-and-board.md`.

## Global Constraints

**Behaviour**

- `work` is `none`, `todo`, `in_progress` or `done`, from **this project's** linked items that are not deleted and not in category `cancelled`: none counts as `none`; any `todo` gives `todo`; else any `in_progress` gives `in_progress`; else `done`. Category `''` (a status missing from its workflow) counts as `todo`. No second copy of this rule in Go or TypeScript.
- Access to links: system admin, or project role `owner`, `admin`, `member`, `viewer` reads; all but `viewer` change (a viewer gets 403). Customer, non-member and **system API key** get 404.
- **Refuse a system API key by its kind (`info.IsSystemKey()`), before any membership check.** It carries the user ID of the admin who made it, so a membership check lets it through; `requireRole` and `requireMembership` let it through on purpose. The auth middleware already keeps such keys off `/issues` and `/search`, but not off `/items/…`.
- Linking needs the repository assigned to the item's project in the same namespace (`assignedRepo`): else 400 `issue_repo_not_in_project`. A link outlives the assignment and can still be removed. While unassigned, no issue text leaves the repository layer.
- Search returns a `github_issue` only when `entity_type` names it.
- No issue title, body, label or login goes into a work item event, a log line, an error message or the text an `@` inserts.
- Weaver sends GitHub no new request.
- API changes are additive. `model.SourceRepo` is never encoded; use `githubIssueRepoResponse`.

**Code**

- The rules in the `CLAUDE.md` of every package touched. `deleted_at IS NULL` on `work_items`, `projects` and `source_repositories` (in the `ON` clause on the right of a `LEFT JOIN`). Validation errors through `model.NewKeyedError`, with `errors.<key>` in all nine files of `web/src/i18n/`.
- Every new or changed statement goes through `scripts/pg-scratch.sh` with `PREPARE` (`docs/claude/checking-sql-against-postgres.md`).
- GitHub's text is drawn as a plain text child (`docs/claude/text-from-github.md`). The new surfaces draw no avatar.
- Every UI string is a key in `en.json` and the eight other locales, translated. A value rightly equal to English goes in `SAME_VALUE_ALLOWED` (`web/src/i18n/i18n.test.ts`) with its reason. English values below are exact.
- Pure modules stay free of `@/api/client` (type-only imports are fine) and get Vitest tests. Pages and components are tested by E2E.
- `web/CLAUDE.md` and `api/CLAUDE.md` have about 200 bytes left: add no rule there.

**Working here**

- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-12-github-issues_18f38a2d2e040e72`. Never touch `/tb/Source/Personal/weaver` itself.
- Go, npm and make run through `nix develop -c` (mise is not installed), from the worktree root.
- Builds and tests go through loom's queue, in a foreground Bash call with the longest timeout: `loom job run --mem 3 -d "<what>" -- nix develop -c sh -c '<command>'`. When the call times out the job lives on: follow it with `loom job wait <N>`, again and again. `make test` takes `--mem 4` and `GOFLAGS=-p=2`. Run `make test-db` after `make test`, never beside it.
- E2E: one stack for this batch, compose project `weaver-e2e-adevt12`, auth directory `/tmp/e2e-auth-adevt12`, by `docs/claude/e2e-one-spec-docker.md`, with `--workers=2`, through `loom job run --lock weaver-e2e-adevt12 --mem 4`. Task 3 brings it up and leaves it up. Rebuild the images whose code changed.
- Scripts start with `#!/usr/bin/env bash`. Scratch files stay outside the worktree.
- Commit by path. Start the message with the task's item ID. **Never add a `Co-Authored-By` trailer.**

## Review Focus

1. **A system API key whose maker belongs to the project calls the link endpoints.** Expected: 404, nothing written; on create with `github_issues`, 403 and no item. Task 1.
2. **Another project uses the same repository and links its own items.** Expected: its items never show, count or move a card here. Task 2.
3. **The repository leaves the project after an issue was linked.** Expected: the item shows the number and nothing else of the issue, and can unlink it. Tasks 1 and 3.
4. **The board refetches while a reader has loaded more cards.** Expected: the loaded cards and the scroll position stay. Task 5.
5. **An issue is picked with `@` before the project's repositories have loaded, or its repository's name holds `]`.** Expected: the link still goes to the current project, and is one valid link. Task 7.

---

### Task 1 (ADEVT-581): API: links, activity events, create with `github_issues`

**Files:**
- Create: `api/internal/database/migrations/<next>_work_item_github_issues.{up,down}.sql` (`make migrate-new name=work_item_github_issues`; `000128` today)
- Create: `api/internal/{repository,service,handler}/workitem_github_issue.go`, a `_test.go` beside each, and `api/internal/repository/workitem_github_issue_db_test.go`
- Modify: `api/internal/model/github_issue.go`, `api/internal/repository/github_issue.go` (`scanGitHubIssue`), `api/internal/service/workitem.go` (`CreateWorkItemInput`, `Create`, fields), `api/internal/handler/workitem.go` (create request), `api/internal/handler/github_issue.go` (`handleGitHubIssueError`: `model.ErrForbidden` is 403 `CodeForbidden`), `api/cmd/server/main.go`
- Modify: `web/src/i18n/*.json`, `docs/ARCHITECTURE.md` ("GitHub issues")

**Interfaces:**
- Consumes: `GitHubIssueRepository.GetByRepoAndNumber`; `WorkItemService`'s `assignedRepo`, `recordEventWithMetadata`; models to follow: `workitem_source_repo.go` in each layer.
- Produces:

```go
// model
const (
	WorkItemEventGitHubIssueLinked   = "github_issue_linked"
	WorkItemEventGitHubIssueUnlinked = "github_issue_unlinked"
	MaxGitHubIssuesOnCreate          = 20
)
type GitHubIssueRef struct { RepositoryID uuid.UUID; Number int }
type WorkItemGitHubIssue struct {
	Issue        GitHubIssue // no Body; only ID, SourceRepositoryID and Number when !Assigned
	RepoName     string
	RepoFullName *string
	Assigned     bool // the repository is assigned to the item's project, in its namespace
	LinkedBy     *uuid.UUID // nil once that user is deleted
	LinkedAt     time.Time
}

// repository.WorkItemGitHubIssueRepository, and the service's interface WorkItemGitHubIssueLinks
Link(ctx, workItemID, issueID, userID uuid.UUID) (bool, error) // false when it existed
LinkMany(ctx, workItemID uuid.UUID, issueIDs []uuid.UUID, userID uuid.UUID) error
Unlink(ctx, workItemID, issueID uuid.UUID) error // model.ErrNotFound when there is no row
ListByWorkItem(ctx, workItemID, projectID uuid.UUID) ([]model.WorkItemGitHubIssue, error) // by lower(name), number

// service
type WorkItemGitHubIssueLookup interface { GetByRepoAndNumber(ctx context.Context, repoID uuid.UUID, number int) (*model.GitHubIssue, error) }
func WithGitHubIssues(links WorkItemGitHubIssueLinks, issues WorkItemGitHubIssueLookup) WorkItemServiceOption
func (s *WorkItemService) ListItemIssues(ctx, info, projectKey string, itemNumber int) ([]model.WorkItemGitHubIssue, error)
func (s *WorkItemService) LinkItemIssue(ctx, info, projectKey string, itemNumber int, ref model.GitHubIssueRef) (*model.WorkItemGitHubIssue, bool, error)
func (s *WorkItemService) UnlinkItemIssue(ctx, info, projectKey string, itemNumber int, ref model.GitHubIssueRef) error
// CreateWorkItemInput gains GitHubIssues []model.GitHubIssueRef
```

  HTTP, under `/projects/{projectKey}/items/{itemNumber}/issues`: `GET` → `{"data": [link…]}`; `POST {"repository_id", "number"}` → 201 new, 200 existing, `{"data": link}`; `DELETE /{repoId}/{number}` → 204. A link is `{"id", "repository": {"id","name","full_name"}, "number", "title", "state", "state_reason", "labels", "html_url", "updated_at", "assigned", "linked_by", "linked_at"}`; when `assigned` is false, `title`, `state`, `state_reason`, `html_url` and `updated_at` are `null` and `labels` is `[]`. `POST …/items` takes `"github_issues": [{"repository_id", "number"}]`.

- [ ] **Step 1: The migration.**

```sql
-- Links between work items and copied GitHub issues. A link outlives its
-- repository's assignment to the item's project; it goes with the item or the issue.
CREATE TABLE work_item_github_issues (
    work_item_id    UUID NOT NULL REFERENCES work_items(id) ON DELETE CASCADE,
    github_issue_id UUID NOT NULL REFERENCES github_issues(id) ON DELETE CASCADE,
    created_by      UUID REFERENCES users(id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (work_item_id, github_issue_id)
);
CREATE INDEX idx_work_item_github_issues_issue ON work_item_github_issues (github_issue_id);
```

Down: `DROP TABLE IF EXISTS work_item_github_issues;`

- [ ] **Step 2: Failing database tests** (seed as `label_db_test.go` does)

```go
func TestDB_WorkItemGitHubIssueLinks(t *testing.T)
// Repositories "beta" (issues #1, #2) and "Alpha" (#5) assigned to P1; item I1.
// Link twice → true, false, one row. LinkMany of all three → three rows, listed Alpha#5, beta#1, beta#2; Assigned true; Body empty; LinkedBy the user.
// Unassign beta → its two links still listed with Assigned false, and Title, State, HTMLURL, Labels empty, Number and RepoName set.
// Move the namespace of beta's row so it differs from P1's, assignment row kept → Assigned false.
// Soft-delete Alpha → its link is not listed.
// Unlink twice → nil, model.ErrNotFound.
func TestDB_WorkItemGitHubIssueLinks_Deletes(t *testing.T)
// Delete the user → link stays, LinkedBy nil. Delete the issue row → link gone. Delete the item row → link gone.
// Delete the namespace that holds a link → no error (model: the pull request test named in api/internal/database/CLAUDE.md).
```

- [ ] **Step 3: Run `make test-db`; see them fail to compile.**
- [ ] **Step 4: Implement the model and the repository.** `ListByWorkItem` selects `githubIssueListColumns` plus the repository's name and full name, `assigned`, `created_by` and `created_at`; give `scanGitHubIssue` a variadic `extra ...any` for the last ones. Blank the issue's text after the scan when it is not assigned. `PREPARE` each statement; `make test-db` passes.
- [ ] **Step 5: Failing service tests** (in-package fakes)

```go
func TestLinkItemIssue_LinksAndRecordsEvent(t *testing.T)      // created; one github_issue_linked event, visibility internal
func TestLinkItemIssue_TwiceIsNotAnError(t *testing.T)         // created false, no second event
func TestLinkItemIssue_EventCarriesNoIssueText(t *testing.T)   // metadata keys are repository_id, repository_name, issue_number, plus only what eventActorFromAuthInfo adds; no value holds the issue's title, body or label
func TestLinkItemIssue_RepoNotAssigned(t *testing.T)           // and in another namespace: ErrValidation, key issue_repo_not_in_project; no lookup, no link
func TestLinkItemIssue_UnknownIssue(t *testing.T)              // ErrNotFound, nothing linked
func TestItemIssues_Access(t *testing.T)                       // List, Link, Unlink × the Global Constraints table; includes a system key whose UserID is a project owner → ErrNotFound from all three; nothing written on a refusal
func TestUnlinkItemIssue(t *testing.T)                         // assigned and unassigned: removed, one event; not linked: ErrNotFound, no event
func TestCreate_WithGitHubIssues(t *testing.T)                 // a repeated ref links once; one event each, after the insert
func TestCreate_GitHubIssuesRejectedBeforeInsert(t *testing.T) // not assigned → issue_repo_not_in_project; unknown → ErrValidation issue_not_found; 21 distinct → issue_links_too_many {"max": 20}; system key → ErrForbidden. The item is never inserted
func TestCreate_LinkFailureKeepsTheItem(t *testing.T)          // LinkMany fails: Create succeeds, no event
```

- [ ] **Step 6: Implement the service.** One access helper serves the three methods. `UnlinkItemIssue` finds the link through `ListByWorkItem`. Without the option the methods return an internal error, as `errSourceReposNotConfigured` does; `Create` without `github_issues` needs no option. Tests pass.
- [ ] **Step 7: Failing handler tests** (chi router with the real route shapes)

```go
func TestItemIssues_LinkListUnlink(t *testing.T)     // 201 with every key, then 200; GET one row; DELETE 204; GET []; DELETE 404
func TestItemIssues_UnassignedIsBlank(t *testing.T)  // the nulls and [] above, "assigned": false; the title is nowhere in the body
func TestItemIssues_LinkValidation(t *testing.T)     // {}, repository_id "x", number 0, 2147483648, "7" → 400; not assigned → 400 with the key; unknown issue → 404
func TestItemIssues_DeleteBadAddress(t *testing.T)   // repoId "x"; number "0", "abc", "2147483648" → 400
func TestItemIssues_Roles(t *testing.T)              // customer, non-member and system key: 404 on all three; viewer: GET 200, POST and DELETE 403
func TestItemIssues_NeverCarriesToken(t *testing.T)  // the fake repository's TokenEnc is not in the body
func TestCreateItem_WithGitHubIssues(t *testing.T)   // 201, then listed; repository_id "x" or number 0 → 400, no item; system key → 403, no item
```

- [ ] **Step 8: Implement the handlers and wiring.** `ListGitHubIssues`, `LinkGitHubIssue`, `UnlinkGitHubIssue` on `WorkItemHandler`; routes under `"/"+handler.PathIssues` beside the item's repositories block; one `GitHubIssueRepository` shared with `GitHubIssueDeps.Issues`. Tests pass.
- [ ] **Step 9: Error strings,** nine locales: `errors.issue_repo_not_in_project` "That issue's repository is not assigned to this project."; `errors.issue_not_found` "That GitHub issue was not found."; `errors.issue_links_too_many` "An item can be created with at most {{max}} GitHub issues."
- [ ] **Step 10: Docs and gates.** `docs/ARCHITECTURE.md`: the table, endpoints, events, `github_issues` on create, and the system-key refusal with its reason. `make test`, then `make test-db`: exit 0.
- [ ] **Step 11: Commit** `[ADEVT-581] API: link work items to GitHub issues`.

---

### Task 2 (ADEVT-581): API: `work`, linked items, the filter and the totals

**Files:**
- Modify: `api/internal/model/github_issue.go`, `api/internal/{repository,service,handler}/github_issue.go` and their tests
- Create: `api/internal/repository/github_issue_db_test.go`
- Modify: `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md` (the API part)

**Interfaces:**
- Consumes: Task 1's table; the view `work_item_categories (work_item_id, project_id, category)`, which already leaves out deleted items and projects.
- Produces:

```go
// model
const ( GitHubIssueWorkNone = "none"; GitHubIssueWorkTodo = "todo"; GitHubIssueWorkInProgress = "in_progress"; GitHubIssueWorkDone = "done" )
func ValidGitHubIssueWork(v string) bool
type GitHubIssueItem struct { ItemNumber int; DisplayID, Title, Status, Category string }
type GitHubIssueScope struct { ProjectID uuid.UUID; RepoIDs []uuid.UUID }
type GitHubIssueWorkCounts struct{ None, Todo, InProgress, Done int }
// GitHubIssue gains Work string and Items []GitHubIssueItem (filled by GitHubIssueService); GitHubIssueFilter gains Work string ("" is any)

// repository.GitHubIssueRepository and GitHubIssueStore; List and Counts change from repoIDs to the scope
List(ctx, scope model.GitHubIssueScope, f model.GitHubIssueFilter) ([]model.GitHubIssue, bool, error)
Counts(ctx, scope, f) (model.GitHubIssueCounts, error)         // ignores State, honours Work
WorkCounts(ctx, scope, f) (model.GitHubIssueWorkCounts, error) // ignores Work, honours State ("" is open)
WorkByIssues(ctx, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID]string, error)
ItemsByIssues(ctx, projectID uuid.UUID, issueIDs []uuid.UUID) (map[uuid.UUID][]model.GitHubIssueItem, error) // by item number
```

  HTTP: every issue gains `"work"` and `"items": [{"display_id","item_number","title","status","status_category"}]` (never null; cancelled items included, deleted ones not). List and summary take `work`; another value is 400 `issue_work_invalid`. The summary gains `"work_counts": {"none","todo","in_progress","done"}`.

- [ ] **Step 1: Failing database tests**

```go
func TestDB_IssueWork(t *testing.T)
// P1 and P2 share repository R. One issue per row; expected work for P1:
//   no link → none            P1 cancelled only → none       P1 item soft-deleted → none
//   P2 in_progress only → none (and in_progress for P2)       P1 todo + done → todo
//   P1 in_progress + done → in_progress   P1 done → done     P1 done + cancelled → done
//   P1 status in no workflow → todo       P1 done + P2 todo → done
// WorkByIssues gives the table; List with each Work value returns exactly its issues, with "" all; WorkCounts is the tally and ignores Work;
// Counts with Work "todo" splits only those by state; WorkCounts counts a closed issue only under State closed or all.
func TestDB_IssueItems(t *testing.T) // P1's items by number, the cancelled one included; the deleted one and P2's left out
```

  In `github_issue_test.go`: with `Work` unset, the statements of `List` and `Counts` are as today; with it set, the project ID and the value are bound arguments.

- [ ] **Step 2: Run them; see them fail.**
- [ ] **Step 3: Implement the repository.** One helper builds the join, and its value is `COALESCE(w.work, 'none')`:

```go
// issueWorkJoin joins, as w, how far the linked items of the project bound at
// placeholder p are. An issue with no counting item has no row: its work is 'none'.
func issueWorkJoin(p string) string {
	return ` LEFT JOIN (
		SELECT l.github_issue_id, CASE
			WHEN bool_or(c.category IN ('todo', '')) THEN 'todo'
			WHEN bool_or(c.category = 'in_progress') THEN 'in_progress'
			ELSE 'done' END AS work
		FROM work_item_github_issues l
		JOIN work_item_categories c ON c.work_item_id = l.work_item_id
		WHERE c.project_id = ` + p + ` AND c.category <> 'cancelled'
		GROUP BY l.github_issue_id) w ON w.github_issue_id = gi.id`
}
```

  An empty scope or ID list answers without a query. `PREPARE` each statement; the tests pass.

- [ ] **Step 4: Time the queries.** With `scripts/pg-scratch.sh`, insert one project, 2,000 items, 10,000 issues in one repository and 500 links, `ANALYZE`, then `EXPLAIN ANALYZE` the statements of `List` (each `Work`), `Counts` and `WorkCounts`. Each must run in under 100 ms. Put the times in the report.
- [ ] **Step 5: Failing service and handler tests**

```go
// service
func TestList_FillsWorkAndItems(t *testing.T)       // one WorkByIssues and one ItemsByIssues call for the page, with the project's ID; an issue missing from the maps is "none" with no items
func TestList_WorkInvalid(t *testing.T)             // "started" → issue_work_invalid, before any store call; the same for Summary
func TestSummary_WorkCounts(t *testing.T)
func TestGet_FillsWorkAndItems(t *testing.T)
// handler
func TestIssues_WorkAndItemsInResponse(t *testing.T) // list and detail; an issue with no item: "work":"none","items":[]
func TestIssues_WorkParam(t *testing.T)              // in_progress reaches the store; started → 400 with the key
func TestSummary_WorkCountsInResponse(t *testing.T)  // counts and sync_enabled unchanged
```

- [ ] **Step 6: Implement the service and handler;** tests pass. Add `errors.issue_work_invalid` "Work must be none, todo, in_progress or done." in nine locales.
- [ ] **Step 7: Docs and gates.** `make test`, then `make test-db`: exit 0.
- [ ] **Step 8: Commit** `[ADEVT-581] API: how far an issue's linked work is, as a field, a filter and totals`.

---

### Task 3 (ADEVT-581): Web: the item page's Issues tab and activity entries

**Files:**
- Modify: `web/src/api/githubIssues.ts`, `web/src/hooks/useGitHubIssues.ts`, `web/src/utils/githubIssues.ts` (+ test), `web/src/pages/WorkItemDetailPage.tsx`, `web/src/components/workitems/ActivityTimeline.tsx`, `web/src/i18n/*.json`, `docs/claude/text-from-github.md`
- Create: `web/src/components/issues/IssuePicker.tsx`, `web/src/components/issues/ItemIssueList.tsx`
- Create: `test/e2e/lib/githubIssues.ts` (move `withSyncedIssues` and `waitForPageReady` out of `github-issues-page.spec.ts`), `test/e2e/tests/projects/github-issue-links.spec.ts`
- Modify: `test/e2e/lib/api.ts`, `test/e2e/stubs/github/server.mjs`

**Interfaces:**
- Consumes: Task 1's endpoints.
- Produces:

```ts
// api/githubIssues.ts
export interface ItemIssue {
  id: string; repository: IssueRepo; number: number; title: string | null; state: IssueState | null
  state_reason: string | null; labels: IssueLabel[]; html_url: string | null; updated_at: string | null
  assigned: boolean; linked_by: string | null; linked_at: string
}
export function listItemIssues(projectKey: string, itemNumber: number): Promise<ItemIssue[]>
export function linkItemIssue(projectKey: string, itemNumber: number, ref: { repository_id: string; number: number }): Promise<ItemIssue>
export function unlinkItemIssue(projectKey: string, itemNumber: number, repoId: string, number: number): Promise<void>

// hooks/useGitHubIssues.ts
export function useItemIssues(projectKey: string, itemNumber: number) // key ['projects', projectKey, 'items', itemNumber, 'issues']
export function useLinkItemIssue(projectKey: string)   // variables { itemNumber, repositoryId, number }
export function useUnlinkItemIssue(projectKey: string) // the same; both invalidate ['projects', projectKey, 'items'] and issueKeys.all(projectKey)

// utils/githubIssues.ts
export function mergeIssueRepos(a: IssueRepo[], b: IssueRepo[]): IssueRepo[] // a, then b's repositories whose id a lacks
export function issueEventRef(metadata: Record<string, unknown> | undefined): { repositoryId: string; label: string; number: number } | null
// label `<repository_name>#<issue_number>`; null unless repository_id is a UUID, the name a non-empty string, the number an integer 1 to 2147483647

// test/e2e/lib
linkItemIssue(request, token, projectKey, itemNumber, repoId, number); listItemIssues(request, token, projectKey, itemNumber); unassignProjectRepository(request, token, projectKey, repoId)
withSyncedIssues(…, opts: { many?: boolean; hostile?: boolean })
```

- [ ] **Step 1: Failing Vitest tests** for `mergeIssueRepos` (`[A,B]+[B',C]` → `[A,B,C]`, a's B wins) and `issueEventRef` (the valid case; null for undefined, each key missing, number `'214'`, `0`, `1.5`, `2147483648`, repository_id `'x'`, name `''`). Implement; pass.
- [ ] **Step 2: The API client and hooks.**
- [ ] **Step 3: `IssuePicker`** `{ projectKey, repositories: IssueRepo[], exclude: Set<string>, disabled?, onSelect(issue: GitHubIssue) }`: a `role="combobox"` input with `aria-label` and placeholder `issues.link.search` over a `role="listbox"`, with the behaviour of `WorkItemPicker` (300 ms debounce, arrows, Enter, Escape, click outside). It searches from one character with `listIssues(projectKey, { state: 'all', q })` and shows the first 10 not in `exclude`: reference, title, state. Nothing found: `issues.link.noMatch`. Picking clears the input.
- [ ] **Step 4: `ItemIssueList`** `{ projectKey, itemNumber, readOnly? }`, on the lines of `RepositoryList`:
  - Unless `readOnly`: the picker, or `issues.link.noRepository` once the summary shows no GitHub repository. Picking links at once.
  - A `<ul aria-label={t('issues.link.listLabel')}>`; per row the state badge, the reference, the title, label chips and `IssueTime` of `updated_at`. The reference and title link to the issue's page. A row with `assigned: false` is the reference as plain text and the italic `repositories.notAssigned`, nothing more.
  - Unless `readOnly`: a remove button per row, `aria-label` `issues.link.unlink`, always visible.
  - References use `issueRef(issue, mergeIssueRepos(summary repositories, links' repositories))`.
  - Empty: `issues.link.itemEmpty`. A failed change: `getLocalizedError(err, t, 'issues.link.failed')` in a `role="alert"`; a failed load: `issues.loadFailed`, with the component still mounted.
- [ ] **Step 5: The tab.** `'issues'` in `Tab` and the `?tab=` list, after `repositories`, label `tabs.issues`. The tab row's gap becomes `gap-4`. Measure `nav.scrollWidth` at 1280×800 with the sidebar open before and after; after must not be larger. Put both numbers in the report.
- [ ] **Step 6: Activity.** `github_issue_linked` → `activity.linkedIssue`, `github_issue_unlinked` → `activity.unlinkedIssue`, followed by `issueEventRef`'s label as a link to the issue's page (model: `PullRequestLink`); no link when it returns null.
- [ ] **Step 7: Strings,** nine locales:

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

- [ ] **Step 8: The stub's hostile repository.** `issues-hostile-*` serves one open issue, #1, no comments, label named `<b>label</b>`, titled `Hostile <img src="/api/v1/issue-title-probe" onerror="alert(1)"> [click](javascript:alert(1))`.
- [ ] **Step 9: Write the E2E spec, see it fail, make it pass**

```ts
test('an item links and unlinks an issue from its Issues tab, and the activity log records both')
// ?tab=issues: "No linked issues." Fill the combobox with "Login", pick "<repo>#1". The list "Linked issues" has one row with the reference, title, "Open", "bug", linking to /issues/<repoId>/1.
// Fill "1", wait for the search response: no option "<repo>#1". "Unlink <repo>#1" → empty again.
// Activity: "linked GitHub issue" and "unlinked GitHub issue", each with "<repo>#1"; the title is nowhere in the tab.
test('searching by number finds a closed issue') // "2" → "Dark mode toggle", "Closed"
test('an issue of a repository that left the project shows only its number, and can be unlinked')
// The row has "<repo>#1" and "Not assigned to this project", no link and not the title; the item's issues response doesn't hold the title either. Unlink removes it.
test('a viewer sees the linked issues and nothing to change them with') // wait for the issues response, then combobox and unlink button count 0
test('a hostile issue title is only text on the item page')
// Picker option and linked row show the title as written; no img[src*="issue-title-probe"], no request for it, no dialog.
```

  Run `github-issues-page.spec.ts` too, since its helpers moved.
- [ ] **Step 10: Gates and commit.** Name the tab and picker in `docs/claude/text-from-github.md`. `make test-web` and `make lint-docs`: exit 0. `[ADEVT-581] Web: link GitHub issues from an item's Issues tab`.

---

### Task 4 (ADEVT-581): Web: the issue page's Work items section, the list's column and filter

**Files:**
- Modify: `web/src/api/githubIssues.ts`, `web/src/utils/githubIssues.ts` (+ test), `web/src/utils/searchRequest.ts` (+ test), `web/src/api/search.ts`, `web/src/components/ui/WorkItemPicker.tsx`, `web/src/components/pullRequests/PullRequestSidebar.tsx`, `web/src/components/issues/IssueFilters.tsx`, `web/src/pages/GitHubIssuePage.tsx`, `web/src/pages/GitHubIssuesPage.tsx`, `web/src/i18n/*.json`
- Create: `web/src/components/issues/IssueWorkItems.tsx`, `web/src/utils/displayId.ts` (+ test)
- Modify: `test/e2e/tests/projects/github-issue-links.spec.ts`

**Interfaces:**
- Consumes: Task 2's fields; Task 3's hooks and E2E helpers.
- Produces:

```ts
// api/githubIssues.ts
export type IssueWork = 'none' | 'todo' | 'in_progress' | 'done'
export interface IssueItem { display_id: string; item_number: number; title: string; status: string; status_category: string }
// GitHubIssue + work: IssueWork, items: IssueItem[]; IssueSummary + work_counts: Record<IssueWork, number>; IssueFilter + work?: IssueWork
// utils/githubIssues.ts
export const ISSUE_WORK_VALUES: readonly IssueWork[] // none, todo, in_progress, done: the board's order
export function issueWorkKey(work: IssueWork): string // issues.work.none | .todo | .inProgress | .done
// issueFilterFromParams reads work and drops an unknown value; issueFilterToParams writes it
// utils/displayId.ts: parseDisplayId, moved from PullRequestSidebar with its signature
// searchRequest.ts, api/search.ts: an optional `namespace` (slug), sent as the API's `namespace` param
// WorkItemPicker: optional projectKey (searches with project and the active namespace; in the query key) and label (the input's aria-label)
```

- [ ] **Step 1: Failing Vitest tests:** `work` round-trips beside the other filters and `work=started` is dropped; `issueWorkKey`'s four keys; `parseDisplayId` (`ADEVT-31`; null for `ADEVT-0`, `ADEVT-3x`, `ADEVT`, `''`); `buildSearchParams` with and without `namespace`. Implement; pass.
- [ ] **Step 2: `IssueWorkItems`** `{ projectKey, issue, canLink }`, between the body and the comments: a section headed `issues.items.title`; a `<ul>` with that label, per item its display ID (a link), title and `StatusBadge` with `category`; with `canLink` a remove button (`issues.items.unlink`) and a `WorkItemPicker` with `projectKey` and `label` and placeholder `issues.items.link`, linking at once. A display ID of another project is ignored. Empty: `issues.items.empty`. Errors as in Task 3. `canLink`: system admin, or role owner, admin or member.
- [ ] **Step 3: The list.** After Assignees, a column `items` (`w-28`, `hiddenOnMobile`): up to three display IDs, each a link that stops the row click, wrapping one per line where needed, then `+N`. Comments gets `hiddenBelow: '2xl'`. In `IssueFilters`, a `Select` (`issues.filter.work`; `issues.filter.anyWork`, then the four) after Assignee, left out when the new prop `showWork` is false.
- [ ] **Step 4: Strings,** nine locales:

| Key | English |
|---|---|
| `issues.items.title`, `issues.column.items` | Work items |
| `issues.items.empty` | No work items are linked to this issue. |
| `issues.items.link` | Link an item: search this project's items |
| `issues.items.unlink` | Unlink {{item}} |
| `issues.filter.work` | Work |
| `issues.filter.anyWork` | Any work |
| `issues.work.none` / `.todo` / `.inProgress` / `.done` | No item / To do / In progress / Done |

- [ ] **Step 5: Extend the E2E spec; see it fail, make it pass**

```ts
test('an issue page links and unlinks a work item, and the item shows the issue')
test('the list shows linked items and filters by work')
// A linked to #1, B linked to #2 and moved to a done status (as Graph.moveTo in dependencies-api.spec.ts). All: each row links to its item.
// Work "To do": work=todo in the address, #1 only. "Done": #2 only. "No item": neither. Reload keeps the filter.
test('at 1280px a linked issue shows its item and a whole title') // the checks of "at 1280px the title is not cut"; at 1600px Comments shows too
test('a viewer reads the Work items section and cannot change it')
```

  `github-issues-page.spec.ts` and the specs that use `PullRequestSidebar`'s picker still pass.
- [ ] **Step 6: Gates and commit.** `make test-web`: exit 0. `[ADEVT-581] Web: an issue's linked items, on its page and in the list`.

---

### Task 5 (ADEVT-581): Web: the board

**Files:**
- Create: `web/src/components/issues/IssueBoard.tsx`
- Modify: `web/src/pages/GitHubIssuesPage.tsx`, `web/src/hooks/useGitHubIssues.ts`, `web/src/utils/githubIssues.ts` (+ test), `web/src/components/workitems/WorkItemBoard.tsx` (export `BOARD_ROOT_CLASS` only), `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`, `docs/claude/text-from-github.md`
- Modify: `test/e2e/tests/projects/github-issue-links.spec.ts`, `test/e2e/tests/navigation/scroll-fit.spec.ts`

**Interfaces:**
- Consumes: Task 4's types and helpers.
- Produces: `issuesViewFromParams(params): 'list' | 'board'` (`board` only for `view=board`); `issueFilterToParams(filter, view?)`; `useIssueList(projectKey, filter, { enabled?, refetchInterval? })`; `IssueBoard` with props `{ projectKey, filter, counts: Record<IssueWork, number> | undefined, repositories, issueHref, itemHref, linkState }`.

- [ ] **Step 1: Failing Vitest tests** for the two helpers, a round trip beside filters, and `issuesBackSearch('?view=board&state=all')` passing through. Implement; pass.
- [ ] **Step 2: `IssueBoard`:** `WorkItemBoard`'s layout without its drag and move code. Four `<section aria-labelledby>` in `ISSUE_WORK_VALUES` order, each heading the column's name with the count beside it, each its own `useIssueList(projectKey, { ...filter, work }, { refetchInterval: 60000 })`. A card (`<li>`): reference, title (a link carrying `linkState`), label chips, a state badge when not open, and `→ <display ID>` per linked item. "Load more" while a next page exists. A failed column shows `issues.loadFailed` in place of its cards and stays mounted; with cards already loaded, above them.
- [ ] **Step 3: The page.** A toggle in the title row (`role="group"`, `issues.view.label`; `aria-pressed` buttons `workitems.view.list` and `workitems.view.board`). Every `setParams` keeps the view, the two functional updaters from `prev`. On the board: the summary is asked with `state` and without `work`; the list query is off; `showWork` is false; the page root is `BOARD_PAGE_CLASS` with `IssueBoard` its direct child.
- [ ] **Step 4: String:** `issues.view.label` "View", nine locales.
- [ ] **Step 5: E2E; see it fail, make it pass**

```ts
test('the board puts an issue in the column of its linked item, and follows the item')
// A linked to #1: in "To do" with count 1 and "→ <A>", not in "No item". A moved in progress, reload: "In progress". Done: "Done". Unlinked: "No item".
// Closed: #2 in "No item" with "Closed". A card's title opens the issue; "Back to issues" returns to view=board.
test('a long column pages on its own, and a refetch keeps its cards')
// 60 issues: count 60, 50 cards; "Load more" → 60, button gone; the other columns empty.
// Install page.clock before the goto, scroll to the last card, advance 61 s, wait for that column's list responses: still 60 cards, the last still in view.
test('one column failing leaves the others') // page.route 500 for work=todo: its alert shows, "No item" keeps its cards
test('the Work filter is not on the board, and List brings it back')
test('a hostile issue title is only text on a card')
// scroll-fit.spec.ts, on the lines of 'A long board':
test('the issues board scrolls its cards under the column names, and the page stays put')
```

- [ ] **Step 6: Docs, gates, commit.** What the columns mean, in `docs/ARCHITECTURE.md` and `RELEASE_NOTES.md`: linking from both sides, the column, the filter, the board, and that Weaver writes nothing to GitHub. `make test-web` and `make lint-docs`: exit 0. `[ADEVT-581] Web: a board of issues by how far their work is`.

---

### Task 6 (ADEVT-582): API: issues in search, only when asked for

**Files:**
- Modify: `api/internal/model/embedding.go`, `api/internal/repository/github_issue.go` (+ tests, `github_issue_db_test.go`), `api/internal/service/search.go` (+ test), `api/internal/handler/search.go` (+ test), `api/cmd/server/main.go`, `mcp/tool_find_items_test.go`, `docs/ARCHITECTURE.md` (the search paragraph), `RELEASE_NOTES.md`

**Interfaces:**
- Produces:

```go
const EntityTypeGitHubIssue = "github_issue" // full-text search only, never embedded
// SearchResult gains RepositoryID *uuid.UUID `json:"repository_id,omitempty"`, RepositoryName string `json:"repository_name,omitempty"`,
// RepositoryFullName string `json:"repository_full_name,omitempty"`, IssueNumber *int `json:"issue_number,omitempty"`
func (r *GitHubIssueRepository) SearchFTS(ctx context.Context, query string, fullProjectIDs []uuid.UUID, limit int) ([]model.SearchResult, error)
func (s *SearchService) WithGitHubIssues(issues SearchEntityFTSRepository) *SearchService // unset: the type finds nothing
// issueSearchNumber splits "214", "#214", "weaver#214", "acme/weaver#214" at the last '#': the repository part ("" is any) and the number
func issueSearchNumber(q string) (repo string, number int, ok bool)
```

  An issue result: `entity_id` the issue's ID, `snippet` its title, `status` its state, `project_key` and `namespace_slug` of the one project, `url` `<project page>/issues/<repoId>/<number>`, `resource_path` `/api/v1/<ns>/projects/<KEY>/issues/<repoId>/<number>`.

- [ ] **Step 1: Failing tests**

```go
func TestIssueSearchNumber(t *testing.T) // the four forms; not ok: "", "#", "weaver#", "weaver#0", "weaver#2147483648", "weaver#x", "login 500"
func TestDB_SearchFTS_GitHubIssues(t *testing.T)
// By a title word and a body word. "214" and "#214": that number in both repositories of one name; "API#214": both; "acme/api#214": one. A number match comes before a text match for the same digits.
// A repository used by projects B and A in reach: one row, project A; with only B in reach: project B.
// None from: a project not in the list, a deleted project, a deleted repository, an unassigned one, one in another namespace than the project, a provider other than GitHub.
// limit 1 returns the best row.
// service
func TestSearchFTS_GitHubIssuesOnlyWhenNamed(t *testing.T) // no EntityTypes: the issue repository is not called; [work_item]: not called; [work_item, github_issue]: called with the full projects only
func TestSearchFTS_GitHubIssues_CustomerAndScope(t *testing.T) // customer projects never passed; ScopeProjectID leaves one ID
// handler
func TestSearch_NoEntityTypeReturnsNoGitHubIssue(t *testing.T)
// comment: an installed weaver-mcp's find_items sends no entity_type, and would show an agent strangers' titles
func TestSearch_GitHubIssueResult(t *testing.T) // every field above; the new fields are absent from a work item's JSON
```

  In `mcp/tool_find_items_test.go`, a row for `kinds: ["github_issue"]` → "unknown kind" in the table that asserts no request is made.

- [ ] **Step 2: Run them; see them fail** (the MCP row passes from the start: it pins today's refusal).
- [ ] **Step 3: Implement.** The query takes, per repository, one project with `DISTINCT ON (sr.id) … ORDER BY sr.id, p.key, n.slug` over the given projects, joins the issues, and orders by number match, then `ts_rank` as `MilestoneRepository.SearchFTS` sums it, then `github_updated_at DESC, id DESC`. Note the opt-in beside `searchAll`, with its reason. `PREPARE` it; on Task 2's 10,000-issue data `EXPLAIN ANALYZE` stays under 100 ms. Tests pass.
- [ ] **Step 4: Docs, gates, commit.** `make test`, then `make test-db`: exit 0. `[ADEVT-582] API: search finds GitHub issues when a request names the type`.

---

### Task 7 (ADEVT-582): Web: issues in Cmd/Ctrl+K and in `@`

**Files:**
- Modify: `web/src/utils/searchRequest.ts` (+ test), `web/src/api/search.ts`, `web/src/hooks/useSearch.ts`, `web/src/utils/paletteResults.ts` (+ test), `web/src/components/CommandPalette.tsx`, `web/src/components/ui/MentionSearchModal.tsx`, its users (`CommentList.tsx`, `WorkItemForm.tsx` with `CreateWorkItemModal.tsx`, `WorkItemDetailPage.tsx`, `ProjectSettingsPage.tsx`), `web/src/i18n/*.json`, `docs/ARCHITECTURE.md`, `RELEASE_NOTES.md`, `docs/claude/text-from-github.md`
- Create: `web/src/utils/issueSearch.ts` (+ test), `test/e2e/tests/projects/github-issue-references.spec.ts`

**Interfaces:**
- Consumes: Task 6's result; `repoLabel`, `issueRef`, `issuePagePath`, `mergeIssueRepos`; `toUrlSegment`.
- Produces:

```ts
// searchRequest.ts
export const SEARCH_ENTITY_TYPES: readonly string[] // project, work_item, team, milestone, queue, comment, attachment, github_issue
// issueSearch.ts
export interface IssueHit { repository: IssueRepo; number: number; title: string; state: IssueState }
export function issueHit(result: SearchResult): IssueHit | null            // null when a field is missing or the type is another
export function issueResultPath(result: SearchResult): string | null       // /<segment>/projects/<KEY>/issues/<repoId>/<number>, in the result's namespace
export function issueMentionLink(result: SearchResult, current: { base: string; repos: IssueRepo[] } | null, shown: IssueRepo[]): string
// [<reference>](<path>): under current.base when current.repos holds the repository, else issueResultPath. Names clash over current.repos and shown.
// The reference's \ [ ] ` * < ~ are escaped with a backslash.
// MentionSearchModal: optional project { key: string; namespaceSlug?: string }, the project being written in
```

- [ ] **Step 1: Failing Vitest tests**

```ts
describe('SEARCH_ENTITY_TYPES')  // the eight types; buildSearchParams sends them in entity_type
describe('issueHit')             // a full result; null without repository_id, repository_name or issue_number, and for a work_item
describe('issueMentionLink')     // current project uses the repository → its base; doesn't, or null → the result's project and namespace; 'default' → segment d
                                 // two repositories named api → [acme/api#214]; name 'a]b' → [a\]b#214]; the title is never in the link
describe('groupEntityResults')   // github_issue comes right after work_item
```

- [ ] **Step 2: Implement the pure parts,** then `useSearch`'s `entityTypes`, passed as `SEARCH_ENTITY_TYPES` by the palette and the dialog.
- [ ] **Step 3: The palette.** `github_issue` rows show the reference, the title and `IssueStateBadge`, and open `issueResultPath`. References clash over the results' repositories.
- [ ] **Step 4: The dialog.** A "GitHub issues" group after work items, with the same row. It loads the current project's repositories only once results hold an issue. Picking an issue waits for them (`ensureQueryData` on the same key) and falls back to the result's project if they can't load; if the dialog was closed meanwhile, nothing is inserted. Each user of the dialog passes the project; the create form passes the selected project with its namespace.
- [ ] **Step 5: String:** `search.entityType.github_issue` "GitHub issues", nine locales.
- [ ] **Step 6: E2E; see it fail, make it pass**

```ts
test('Cmd/Ctrl+K finds an issue by a word and by its number, and opens it') // "expired", then "<repo>#2", which shows "Closed"
test('@ in a comment inserts a reference that opens the issue')
// The text is exactly [<repo>#1](/d/projects/<key>/issues/<repoId>/1). Post, click the link: the issue page. The item's Issues tab still says "No linked issues."
test('@ in a description inserts the same reference')
test('@ keeps to the current project when two projects use the repository')
// Projects A and B, keys sorting A first; writing in B → B's path. page.route delays B's repositories response by 2 s: picking at once still gives B's path.
test('two repositories of one name are told apart by GitHub\'s full name')
test('a customer never gets an issue in search') // the API with entity_type=github_issue: no result, beside a member's request that has one
test('a hostile issue title is only text in both searches')
```

  `mention-search.spec.ts`, `mention-positioning.spec.ts`, `customer-search.spec.ts` and the palette's specs still pass.
- [ ] **Step 7: Docs, gates, commit.** `make test-web` and `make lint-docs`: exit 0. `[ADEVT-582] Web: find GitHub issues with Cmd/Ctrl+K and reference them with @`.
