# Blocking Dependencies Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `blocks` / `blocked_by` links visible and part of the workflow. That covers a blocked badge, blocked and ready filters, a warning when starting a blocked item, a notification when an item is unblocked, cycle prevention, and a blocked count on parents.

**Architecture:**
- Blocked state is computed on read, never stored.
- One migration adds two views:
  - `blocking_edges(relation_id, blocker_id, blocked_id)` maps both spellings to one shape.
  - `work_item_categories(work_item_id, project_id, category)` resolves each live item's status category.
- Every new query reads those views. The service adds link rules, a batched blocker summary, a start warning on PATCH and a new notification event. The web app and MCP server display them.

**Tech Stack:** Go (chi, `database/sql` + `lib/pq`, NATS workers), Postgres, React + TypeScript (TanStack Query, Vitest), Go MCP server, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-02-blocking-dependencies-design.md`. Read it before any task; its "Definitions" section is binding.

## Global Constraints

- **Definitions** (from the spec):
  - **Open item:** status category not in (`done`, `cancelled`); a category of `''` counts as open. The item and its project are not soft-deleted.
  - **Open blocker** of X: an open item B with an edge B blocks X.
  - **Blocked:** an open item with ≥1 open blocker.
  - **Ready:** category exactly `todo` and no open blocker.
- **Edges:**
  - A `blocks` row (source → target) means *source blocks target*.
  - A `blocked_by` row (source → target) means *target blocks source*.
  - Stored rows and the create/list relation responses never change shape.
- **No change** to `sub_item_summary.total` / `.completed`, nor to the done-gate on open sub-items.
- **Never name an item the caller can't read** (in warnings, dialogs, link errors). Counts (badge, filters, rollup) include unreadable blockers.
- **Error keys:**
  - New keys are stable snake_case: `relation_cycle`, `relation_chain_too_deep`, `relation_already_exists`.
  - Each key also gets an `errors.<key>` entry in `web/src/i18n/en.json` and every other locale file in `web/src/i18n/`.
  - Return them via `model.NewKeyedError`.
- **Event name:** `notification.blockers_resolved`. It must match a worker's `Name()` and be registered in `api/cmd/worker/main.go`.
- **Notification pref key:** `blockers_resolved`, default `true`.
- **Filter:**
  - Query param `dependency` with values `blocked` or `ready`; any other value returns 400.
  - Saved-search key `dependency`.
  - Search qualifiers `is:blocked` and `is:ready`.
- **Work item response fields:**
  - `blocker_summary: {"open": <int>}`, always present.
  - `sub_item_summary.blocked`.
  - PATCH response only: `warnings` (`omitempty`).
- **Commits:**
  - Never add a `Co-Authored-By` trailer; `.githooks/commit-msg` rejects it.
  - Stage by path only, never `git add -A`, `git add .` or `commit -a`.
- **Running tools:**
  - mise is absent on this machine, so Go and Node run through `nix develop -c`.
  - Builds and tests go through loom's queue: `loom job run -d "<what>" -- nix develop -c sh -c '<cmd>'`.
  - Commands below show only `<cmd>`.

## Review Focus

These are the conditions no task's happy-path tests exercise and that would bite a user. Each one's test lives in the task named.

1. **Mixed spellings in one graph.** A cycle closed by mixing them (A `blocks` B, then on B "blocked_by"… → A) must be rejected. Badge and filters must count a `blocked_by` row exactly like a `blocks` row. *(Task 9 E2E)*
2. **Reopening a blocker.** When a done blocker is reopened, the item is blocked again, with no notification and no stale badge. *(Task 9 E2E)*
3. **Soft-deleted blocker or project.** An item whose only blocker is deleted, or whose blocker's project is deleted, is not blocked and shows in "ready". *(Task 9 E2E)*
4. **Hidden blockers.** An item blocked only by an item in an unreadable project shows Blocked. The PATCH warning names no blocker and reports `hidden_blockers: 1`. *(Task 4 handler test)*
5. **Two blockers closing.** When the item is blocked by B1 and B2, closing B1 sends nothing and closing B2 sends one notification. *(Task 5 service test, Task 9 E2E)*

---

## File Map

| File | Responsibility |
|---|---|
| `api/internal/database/migrations/000068_blocking_views.{up,down}.sql` | the two views |
| `api/internal/model/relation.go` | `BlockerSummary`, `BlockerRef`, `UnblockedItem`, `MaxBlockingPathDepth` |
| `api/internal/model/workitem.go` | `WorkItem.BlockerSummary`, `SubItemSummary.Blocked`, `WorkItemFilter.Dependency`, `WorkItemWarning` |
| `api/internal/model/notification.go` | `BlockersResolved` pref, `BlockersResolvedEvent` |
| `api/internal/model/saved_search.go` | `SavedSearchFilters.Dependency` |
| `api/internal/repository/relation.go` | graph queries over the views |
| `api/internal/repository/sub_item.go` | `GetBlockerSummaries`, `Blocked` in `GetSubItemSummaries` |
| `api/internal/repository/workitem.go` | `dependency` in `buildWorkItemListFilter` |
| `api/internal/service/workitem.go` | interfaces, `CreateRelation` rules, `UpdateWithWarnings`, `publishBlockersResolved` |
| `api/internal/service/sub_item.go` | blocker summaries in `enrichWorkItemsWithHierarchy` |
| `api/internal/service/search_qualifiers.go` | `is:blocked` / `is:ready` |
| `api/internal/handler/workitem.go` | `dependency` param, response fields, `ListBlockers` |
| `api/internal/workers/notification_blockers_resolved.go` | the email task |
| `mcp/tools.go`, `mcp/client.go` | filter param, blocked marker, warning output |
| `web/src/utils/dependencies.ts` (new) | pure helpers |
| `web/src/components/workitems/BlockedBadge.tsx` (new) | the pill |
| `web/src/components/workitems/StartBlockedConfirm.tsx` (new) | confirm modal + hook |
| `test/e2e/tests/workitems/dependencies-api.spec.ts` (new) | SQL behaviour through the real API |
| `test/e2e/tests/workitems/dependencies-ui.spec.ts` (new) | UI flows |

The Go tests run against in-memory mocks, never Postgres. **Every SQL query this plan adds is proven only by the Task 9 E2E spec**, so Task 9 must not be skipped or thinned.

---

### Task 1: Views, model types and graph repository methods

**Files:**
- Create: `api/internal/database/migrations/000068_blocking_views.up.sql`, `.down.sql` (with `make migrate-new name=blocking_views`; if the number isn't 000068 because another migration landed, use what it creates)
- Modify: `api/internal/model/relation.go`, `api/internal/model/workitem.go`
- Modify: `api/internal/repository/relation.go`, `api/internal/repository/sub_item.go`
- Modify: `api/internal/service/workitem.go` (interfaces at lines 18-41 and 68-75)
- Modify: the mocks in `api/internal/handler/workitem_test.go` (`mockWorkItemRepo` ~242, `mockRelationRepo` ~876) and `api/internal/service/workitem_test.go` (`mockWorkItemRepo` ~244, `mockRelationRepo` ~1007)
- Test: `api/internal/repository/relation_test.go` (new; SQL-text tests only)

**Interfaces:**
- Produces, in `api/internal/model/relation.go`:
  ```go
  const MaxBlockingPathDepth = 50
  type BlockerSummary struct { Open int `json:"open"` }
  type BlockerRef struct { ID, ProjectID uuid.UUID; DisplayID, Title string }
  type UnblockedItem struct {
      ID, ProjectID uuid.UUID
      ProjectKey    string
      ItemNumber    int
      Title         string
      AssigneeID    *uuid.UUID
  }
  ```
- Produces, in `api/internal/model/workitem.go`:
  - `SubItemSummary.Blocked int \`json:"blocked"\``
  - `WorkItem.BlockerSummary BlockerSummary \`json:"blocker_summary"\``
- Produces, added to service `WorkItemRelationRepository` and implemented on `*repository.WorkItemRelationRepository`:
  ```go
  BlockingEdgeExists(ctx context.Context, blockerID, blockedID uuid.UUID) (bool, error)
  BlockingPathExists(ctx context.Context, fromID, toID uuid.UUID, maxDepth int) (found, depthExceeded bool, err error)
  ListOpenBlockers(ctx context.Context, blockedID uuid.UUID) ([]model.BlockerRef, error)
  ListUnblockedBy(ctx context.Context, blockerID uuid.UUID) ([]model.UnblockedItem, error)
  ```
- Produces, added to service `WorkItemRepository` and implemented on `*repository.WorkItemRepository`:
  ```go
  GetBlockerSummaries(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]model.BlockerSummary, error)
  ```
- Changes: `GetSubItemSummaries` also fills `Blocked`.
- Changes: `WorkItemRelationRepository.Create` returns an error wrapping `model.ErrConflict` on a Postgres `23505` (same `errors.As(err, &pqErr)` shape as `repository/source_repo.go:106`).

- [ ] **Step 1: Write the migration**

The up migration creates the views below. The down migration drops both views (`DROP VIEW IF EXISTS`), dependents first.

```sql
CREATE VIEW blocking_edges AS
    SELECT id AS relation_id, source_id AS blocker_id, target_id AS blocked_id
      FROM work_item_relations WHERE relation_type = 'blocks'
    UNION ALL
    SELECT id, target_id, source_id
      FROM work_item_relations WHERE relation_type = 'blocked_by';

CREATE VIEW work_item_categories AS
    SELECT wi.id AS work_item_id, wi.project_id, COALESCE(ws.category, '') AS category
      FROM work_items wi
      JOIN projects p ON p.id = wi.project_id AND p.deleted_at IS NULL
      LEFT JOIN project_type_workflows ptw ON ptw.project_id = p.id AND ptw.work_item_type = wi.type
      LEFT JOIN workflow_statuses ws ON ws.workflow_id = COALESCE(ptw.workflow_id, p.default_workflow_id)
                                     AND ws.name = wi.status
     WHERE wi.deleted_at IS NULL;
```

- [ ] **Step 2: Add the model types and interface methods, and stub every mock**

Add the model types and interface methods above. In each of the four mocks, add the five new methods, backed by caller-settable fields, for example `blockerSummaries map[uuid.UUID]model.BlockerSummary`, `openBlockers map[uuid.UUID][]model.BlockerRef`, `unblockedBy map[uuid.UUID][]model.UnblockedItem`, `pathExists bool`, `pathDepthExceeded bool`.

`BlockingEdgeExists` in the mocks scans the mock's stored relations, treating both spellings as the same edge.

Run: `cd api && go build ./... && go vet ./internal/handler/ ./internal/service/`
Expected: builds clean.

- [ ] **Step 3: Implement the repository methods**

Each query reads the two views.
- `BlockingEdgeExists`: `SELECT EXISTS (SELECT 1 FROM blocking_edges WHERE blocker_id=$1 AND blocked_id=$2)`.
- `BlockingPathExists`:
  - A recursive CTE from `fromID`, following `blocking_edges` blocker → blocked, carrying a depth column and stopping at `maxDepth`.
  - Use `UNION` (not `UNION ALL`) so existing cycles in data terminate.
  - `found` is whether `toID` is reached. `depthExceeded` is whether any row reached `maxDepth` and still has outgoing edges.
  - Walk every edge, regardless of status.
- `ListOpenBlockers`:
  - Blockers B of `blockedID` whose `work_item_categories.category NOT IN ('done','cancelled')`.
  - Join `work_items` and `projects` for `DisplayID` (`work_items.display_id`), `Title` and `ProjectID`.
  - Order by display ID.
- `ListUnblockedBy`:
  - Items X with an edge `blockerID` → X, where X's category is open, and `NOT EXISTS` any other edge B' → X with B' open.
  - Return project key, item number, title and assignee.
- `GetBlockerSummaries`:
  - For each ID in `$1` whose own category is open, count distinct open blockers.
  - IDs with no row are absent from the map.
- `GetSubItemSummaries`:
  - Add a third column, `COUNT(*) FILTER (WHERE <child open> AND EXISTS (<open blocker of wi>))::int`, scanned into `Blocked`.
  - Leave the `Total` and `Completed` expressions byte-for-byte unchanged.

- [ ] **Step 4: Write SQL-text tests**

In `api/internal/repository/relation_test.go`, expose each query as a package-level `const` so a test can assert on it. Test `TestBlockingQueries_ReadTheViews` asserts:
- every new query contains `blocking_edges`;
- the open checks contain `NOT IN ('done', 'cancelled')`;
- the path query contains `UNION` and not `UNION ALL`;
- `GetSubItemSummaries`' query still contains the exact original `COUNT(*) FILTER (WHERE ws.category IN ('done', 'cancelled'))::int`.

Run: `cd api && go test ./internal/repository/ -run TestBlockingQueries -race -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000068_blocking_views.up.sql api/internal/database/migrations/000068_blocking_views.down.sql api/internal/model/relation.go api/internal/model/workitem.go api/internal/repository/relation.go api/internal/repository/relation_test.go api/internal/repository/sub_item.go api/internal/service/workitem.go api/internal/handler/workitem_test.go api/internal/service/workitem_test.go
git commit -m "Add blocking-edge views and the repository queries over them"
```

---

### Task 2: Link creation rules

**Files:**
- Modify: `api/internal/service/workitem.go` (`CreateRelation`, ~1652-1746)
- Modify: `web/src/i18n/*.json` (three error keys)
- Test: `api/internal/handler/workitem_test.go`

**Interfaces:**
- Consumes: `BlockingEdgeExists`, `BlockingPathExists`, `model.MaxBlockingPathDepth` (Task 1); `projectsInSameNamespace`, `hasReadAccess` (`api/internal/service/sub_item.go`).
- Produces: keyed errors `relation_cycle` (`ErrValidation`), `relation_chain_too_deep` (`ErrValidation`), `relation_already_exists` (`ErrConflict`).

- [ ] **Step 1: Write the failing handler tests**

Add these tests, using the existing `TestCreateRelation_Handler_Success` setup and its `createTestWorkItem` helper:
- `TestCreateRelation_Handler_RejectsReverseSpelling`: create TEST-1 `blocks` TEST-2, then on TEST-2 POST `{"target_display_id":"TEST-1","relation_type":"blocked_by"}`. Expect 409, with the error key `relation_already_exists` in the body.
- `TestCreateRelation_Handler_RejectsExactDuplicate`: POST the same `blocks` link twice. The second returns 409 `relation_already_exists`. Make the mock's `Create` return a `model.ErrConflict`-wrapped error on a duplicate (source, target, type).
- `TestCreateRelation_Handler_RejectsCycle`: set the relation mock's `pathExists = true`, then POST `blocks`. Expect 400 `relation_cycle`.
- `TestCreateRelation_Handler_RejectsTooDeep`: set `pathDepthExceeded = true`. Expect 400 `relation_chain_too_deep`.
- `TestCreateRelation_Handler_CycleCheckSkipsRelatesTo`: with `pathExists = true`, POST `relates_to`. Expect 201.
- `TestCreateRelation_Handler_RejectsUnreadableTarget`: a second project `OTHER` in the same namespace, where the user is not a member, holding item OTHER-1. POST `blocks` to `OTHER-1`. Expect 400, and the body's message equals the one for a nonexistent `NOPE-1`.
- `TestCreateRelation_Handler_RejectsOtherNamespace`: project `FAR`, with the user as owner but a different `NamespaceID`. POST to `FAR-1`. Expect 400, the same message as missing.
- `TestCreateRelation_Handler_AllowsReadableCrossProject`: project `SIB` in the same namespace, with the user as viewer. Expect 201.
- `TestCreateRelation_Handler_RelatesToNeedsReadAccess`: unreadable target with `relates_to`. Expect 400. This covers the rule applying to every type.

Run: `cd api && go test ./internal/handler/ -run 'TestCreateRelation_Handler' -race -v`
Expected: the new tests FAIL.

- [ ] **Step 2: Implement the rules in `CreateRelation`**

Order of checks after resolving the target project:
1. Same namespace and readable, else `fmt.Errorf("target project not found: %w", model.ErrValidation)`. Use the identical message for a missing project and a missing item, so they can't be told apart.
2. Self-link (existing).
3. If the type is `blocks` or `blocked_by`:
   - Compute `(blocker, blocked)` from the spelling.
   - If `BlockingEdgeExists(blocker, blocked)`, return `relation_already_exists`.
   - If `BlockingPathExists(blocked, blocker, model.MaxBlockingPathDepth)` is found, return `relation_cycle`. If the depth is exceeded, return `relation_chain_too_deep`.
4. `Create`. Map an `ErrConflict` from it to `relation_already_exists`.

Add the three keys to `web/src/i18n/en.json` under `errors` and to every other locale file in `web/src/i18n/`. For example, `relation_cycle`: "This link would create a dependency loop."

- [ ] **Step 3: Run the tests**

Run: `cd api && go test ./internal/handler/ ./internal/service/ -race`, then `cd web && npx vitest run src/i18n`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/service/workitem.go api/internal/handler/workitem_test.go web/src/i18n
git commit -m "Reject blocking links that loop, duplicate, or point at items the caller can't read"
```

---

### Task 3: Blocked state on read

**Files:**
- Modify: `api/internal/service/sub_item.go` (`enrichWorkItemsWithHierarchy`, ~524)
- Modify: `api/internal/handler/workitem.go` (response struct ~66-100, and its builder ~111)
- Test: `api/internal/handler/workitem_test.go`

**Interfaces:**
- Consumes: `GetBlockerSummaries` and `SubItemSummary.Blocked` (Task 1).
- Produces:
  - Every work item response from list, get, create and update carries `blocker_summary: {"open": N}`, with 0 when absent from the map.
  - `sub_item_summary.blocked` is passed through.

- [ ] **Step 1: Write the failing tests**

- `TestListWorkItems_Handler_BlockerSummary`: set the item mock's `blockerSummaries[item1.ID] = {Open: 2}`. GET the list. Item 1 has `blocker_summary.open == 2`, and item 2 has `blocker_summary.open == 0`, with the key present.
- `TestGetWorkItem_Handler_SubItemSummaryBlocked`: mock `GetSubItemSummaries` returns `{Total: 3, Completed: 1, Blocked: 2}`. The response has `sub_item_summary` equal to `{"total":3,"completed":1,"blocked":2}`.

Run: `cd api && go test ./internal/handler/ -run 'BlockerSummary|SubItemSummaryBlocked' -race -v`
Expected: FAIL.

- [ ] **Step 2: Implement**

In `enrichWorkItemsWithHierarchy`, call `GetBlockerSummaries` with the same `itemIDs`. On error, log a warning and leave zeroes, like the sub-item summary branch. Add `BlockerSummary model.BlockerSummary \`json:"blocker_summary"\`` to the handler's response struct and copy it across. Because `enrichWorkItemsWithHierarchy` is shared, the watchlist and cross-project lists get it too.

- [ ] **Step 3: Run the tests**

Run: `cd api && go test ./internal/handler/ ./internal/service/ -race`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/service/sub_item.go api/internal/handler/workitem.go api/internal/handler/workitem_test.go
git commit -m "Report open blockers and blocked sub-items on every work item response"
```

---

### Task 4: Start warning on PATCH, and the readable-blockers endpoint

**Files:**
- Modify: `api/internal/model/workitem.go`, `api/internal/service/workitem.go` (`Update`, 712), `api/internal/handler/workitem.go` (`Update`, 481)
- Modify: `api/cmd/server/main.go` (next to the `/relations` route, ~760)
- Test: `api/internal/handler/workitem_test.go`

**Interfaces:**
- Consumes: `ListOpenBlockers` (Task 1), `hasReadAccess`.
- Produces:
  ```go
  // model
  const WarningBlockedItemStarted = "blocked_item_started"
  type WorkItemWarning struct {
      Code           string   `json:"code"`
      Blockers       []string `json:"blockers"`        // readable display IDs
      HiddenBlockers int      `json:"hidden_blockers"` // open blockers the caller can't read
  }
  // service
  func (s *WorkItemService) UpdateWithWarnings(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int, input UpdateWorkItemInput) (*model.WorkItem, []model.WorkItemWarning, error)
  // ListReadableOpenBlockers requires membership of the item's project (as Get does)
  func (s *WorkItemService) ListReadableOpenBlockers(ctx context.Context, info *model.AuthInfo, projectKey string, itemNumber int) (readable []model.BlockerRef, hidden int, err error)
  ```
- Produces the route `GET /{namespace}/projects/{projectKey}/items/{itemNumber}/blockers`, handler `WorkItemHandler.ListBlockers`. It responds `{"data": {"blockers": [{"display_id": "...", "title": "..."}], "hidden_blockers": N}}`. The Task 11 confirm dialog reads this, never `/relations`, because `/relations` still returns items the caller can't read.
- `UpdateWithWarnings` builds its warning from `ListReadableOpenBlockers`'s split, so the two can't disagree.
- `Update` becomes a wrapper that discards the warnings, so its other callers don't change. The handler calls `UpdateWithWarnings` and adds `Warnings []model.WorkItemWarning \`json:"warnings,omitempty"\`` to the PATCH response only.

- [ ] **Step 1: Write the failing tests**

Use `workItemTestSetupWithWorkflow` (statuses `open`/todo, `in_progress`/in_progress, `done`/done), plus a second in-progress status `review` added to that workflow in the test.
- `TestUpdateWorkItem_Handler_WarnsWhenStartingBlocked`:
  - Set `openBlockers[item.ID] = [{DisplayID:"TEST-9", ProjectID: <test project>}]`.
  - PATCH `{"status":"in_progress"}`. Expect 200 and status changed.
  - `data.warnings` equals `[{"code":"blocked_item_started","blockers":["TEST-9"],"hidden_blockers":0}]`.
- `TestUpdateWorkItem_Handler_WarningHidesUnreadableBlocker`: the blocker's `ProjectID` is a project the user isn't in. Expect `blockers: []` and `hidden_blockers: 1`. *(Review Focus 4)*
- `TestUpdateWorkItem_Handler_NoWarningBetweenInProgressStatuses`: the item is already `in_progress` with blockers. PATCH to `review`. There's no `warnings` key.
- `TestUpdateWorkItem_Handler_NoWarningWhenUnblocked`: PATCH to `in_progress` with no blockers. There's no `warnings` key.
- `TestUpdateWorkItem_Handler_WarnsWithOtherFields`: PATCH `{"status":"in_progress","title":"x"}` with blockers. The warning is present.
- `TestListBlockers_Handler_SplitsReadable`: one readable and one unreadable open blocker. The response has `blockers` holding only the readable one's display ID and title, and `hidden_blockers: 1`. A non-member caller gets 404 (as `Get` does).

Run: `cd api && go test ./internal/handler/ -run 'TestUpdateWorkItem_Handler' -race -v`
Expected: the new tests FAIL.

- [ ] **Step 2: Implement**

- In the status block of `Update` (~797-900), capture the old category before the change. `statusCategory` already holds the new one.
- After a successful save, if `old != in_progress && new == in_progress`, call `ListOpenBlockers`.
- Split the blockers by `hasReadAccess(info, b.ProjectID)`, caching per project.
- Append one warning when there is at least one blocker.
- A failure in this lookup logs a warning and returns no warnings. It never fails the update.

- [ ] **Step 3: Run the tests**

Run: `cd api && go test ./internal/handler/ ./internal/service/ -race`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/model/workitem.go api/internal/service/workitem.go api/internal/handler/workitem.go api/internal/handler/workitem_test.go api/cmd/server/main.go
git commit -m "Warn in the PATCH response when a blocked item is started"
```

---

### Task 5: Unblocked notification

**Files:**
- Modify: `api/internal/model/notification.go`, `api/internal/service/workitem.go`
- Create: `api/internal/workers/notification_blockers_resolved.go`, `api/internal/workers/notification_blockers_resolved_test.go`
- Modify: `api/cmd/worker/main.go` (registrations ~149-217)
- Modify: `api/internal/i18n/translations/*.json` (every locale)
- Modify: `web/src/pages/NotificationsPage.tsx` (`defaultPreferences` and the options list), `web/src/i18n/*.json`
- Test: `api/internal/service/workitem_test.go`
- Follow: `docs/claude/adding-an-event.md` step by step

**Interfaces:**
- Consumes: `ListUnblockedBy` (Task 1), `WatcherRepository.ListByWorkItem`, `members.GetByProjectAndUser`.
- Produces:
  ```go
  // model/notification.go
  BlockersResolved bool `json:"blockers_resolved"` // in NotificationPreferences; true in DefaultNotificationPreferences()
  type BlockersResolvedEvent struct {
      WorkItemID       uuid.UUID   `json:"work_item_id"`
      ProjectKey       string      `json:"project_key"`
      ProjectID        uuid.UUID   `json:"project_id"`
      ItemNumber       int         `json:"item_number"`
      Title            string      `json:"title"`
      BlockerDisplayID string      `json:"blocker_display_id"`
      BlockerTitle     string      `json:"blocker_title"`
      BlockerCategory  string      `json:"blocker_category"` // "done" | "cancelled"
      ActorID          uuid.UUID   `json:"actor_id"`
      RecipientIDs     []uuid.UUID `json:"recipient_ids"`
  }
  // service
  func (s *WorkItemService) publishBlockersResolved(ctx context.Context, actorID uuid.UUID, blocker *model.WorkItem, blockerDisplayID, newCategory string)
  // worker
  type NotificationBlockersResolvedTask struct{ /* users, settings, sender, urls, logger as in NotificationStatusChangeTask */ }
  func (t *NotificationBlockersResolvedTask) Name() string // returns "notification.blockers_resolved"
  ```

- [ ] **Step 1: Write the failing service tests**

Use a mock publisher that records `(subject, payload)`.
- `TestUpdate_PublishesBlockersResolvedOnLastBlocker`:
  - Blocker B moves from open to `done`. `unblockedBy[B.ID] = [X]`. X has assignee U1 and watchers U1 and U2, all members of X's project. The actor is U3.
  - One event `notification.blockers_resolved` is published, with `RecipientIDs` equal to {U1, U2} (deduplicated) and `BlockerCategory == "done"`.
- `TestUpdate_BlockersResolvedSkipsActorAndNonMembers`: the actor is X's assignee, and watcher U4 isn't a member. U4 and the actor are both absent from the recipients. When none remain, nothing is published.
- `TestUpdate_NoBlockersResolvedWhenStillBlocked`: `unblockedBy[B.ID]` is empty. Nothing is published. *(Review Focus 5; the "other open blocker" logic lives in the SQL and is proven in Task 9.)*
- `TestUpdate_NoBlockersResolvedBetweenClosedCategories`: B moves from `done` to `cancelled`. Nothing is published.

Run: `cd api && go test ./internal/service/ -run BlockersResolved -race -v`
Expected: FAIL.

- [ ] **Step 2: Implement the publish**

Call it next to `publishStatusChange` (~1173), only when the old category was open and the new one is `done` or `cancelled`. It is best-effort: errors are logged and never returned.

- [ ] **Step 3: Write the failing worker tests**

Follow `notification_status_change_test.go`'s mocks.
- `TestBlockersResolved_Name` pins `"notification.blockers_resolved"`.
- `TestBlockersResolved_SendsToEnabledRecipients`: U1 has no saved row (counts as enabled). U2's saved JSON is `{"assigned_to_me":true}` with no key (enabled by default). U3 has `{"blockers_resolved":false}`. Emails go to U1 and U2 only.
- `TestBlockersResolved_InvalidPayloadIsDropped`: invalid JSON returns nil and sends nothing.

- [ ] **Step 4: Implement the worker**

- Load prefs as `prefs := model.DefaultNotificationPreferences()`, then `json.Unmarshal(setting.Value, &prefs)`. A `settings.Get` error means **enabled**.
- Add the subject and body i18n keys `email.blockers_resolved.subject` and `email.blockers_resolved.intro` to every file in `api/internal/i18n/translations/`. For example, the English subject is `[{{projectKey}}] #{{itemNumber}} is no longer blocked: {{title}}`, and the intro is `Its last open blocker, <strong>{{blockerDisplayID}}</strong> {{blockerTitle}}, was closed.`
- Register the task in `api/cmd/worker/main.go`.

- [ ] **Step 5: Add the web setting**

- In `NotificationsPage.tsx`, add `blockers_resolved: boolean` to the interface, `blockers_resolved: true` in `defaultPreferences`, and an option row with label and description keys `preferences.notifications.blockersResolved` / `blockersResolvedDesc`, in every web locale file.
- Confirm that the page spreads the loaded value over `defaultPreferences`. If it doesn't, make it do so, so a saved object without the key shows the toggle on.

- [ ] **Step 6: Run the tests**

Run: `cd api && go test ./internal/service/ ./internal/workers/ ./internal/i18n/ -race` and `cd web && npx vitest run src/i18n`
Expected: PASS.

- [ ] **Step 7: Commit**

```bash
git add api/internal/model/notification.go api/internal/service/workitem.go api/internal/service/workitem_test.go api/internal/workers/notification_blockers_resolved.go api/internal/workers/notification_blockers_resolved_test.go api/cmd/worker/main.go api/internal/i18n/translations web/src/pages/NotificationsPage.tsx web/src/i18n
git commit -m "Email the assignee and watchers when an item's last blocker closes"
```

---

### Task 6: Blocked and ready filter (API)

**Files:**
- Modify: `api/internal/model/workitem.go` (`WorkItemFilter`), `api/internal/model/saved_search.go`
- Modify: `api/internal/repository/workitem.go` (`buildWorkItemListFilter`, after the `HasSubItems` block ~220)
- Modify: `api/internal/handler/workitem.go` (`List`, after `has_sub_items` ~398)
- Modify: `api/internal/service/search_qualifiers.go`
- Test: `api/internal/repository/sub_item_test.go` (next to `TestBuildWorkItemListFilter_HasParentAndHasSubItems`), `api/internal/handler/workitem_test.go`, `api/internal/service/search_qualifiers_test.go`
- Follow: `docs/claude/adding-a-work-item-filter.md` (its API steps here, its web steps in Task 8)

**Interfaces:**
- Produces:
  - `WorkItemFilter.Dependency string`, with consts `model.DependencyBlocked = "blocked"` and `model.DependencyReady = "ready"`.
  - `SavedSearchFilters.Dependency string \`json:"dependency,omitempty"\``.
  - `ParsedSearchQuery.Dependency string`.

- [ ] **Step 1: Write the failing tests**

- `TestBuildWorkItemListFilter_DependencyBlocked`: the built WHERE contains `blocking_edges` and `NOT IN ('done', 'cancelled')`, with no `NOT EXISTS` for the blocker clause.
- `TestBuildWorkItemListFilter_DependencyReady`: it contains `category = 'todo'` and `NOT EXISTS`.
- `TestListWorkItems_Handler_DependencyParam`: `?dependency=blocked` reaches the item mock's `List` with `filter.Dependency == "blocked"`, and `?dependency=bogus` returns 400.
- `TestParseSearchQualifiers_Dependency`: `"is:blocked fix"` gives `Dependency "blocked"` and `Remainder "fix"`, and `"IS:READY"` gives `"ready"`.
- `TestApplyHierarchyFilter_DependencyExplicitWins`: an explicit `Dependency: "ready"` with the search `is:blocked` stays `"ready"`.

Run: `cd api && go test ./internal/repository/ ./internal/handler/ ./internal/service/ -run 'Dependency' -race -v`
Expected: FAIL.

- [ ] **Step 2: Implement**

SQL fragments over the views, with `wi` as the outer alias:
- blocked: `EXISTS (SELECT 1 FROM work_item_categories sc WHERE sc.work_item_id = wi.id AND sc.category NOT IN ('done', 'cancelled')) AND EXISTS (SELECT 1 FROM blocking_edges be JOIN work_item_categories bc ON bc.work_item_id = be.blocker_id WHERE be.blocked_id = wi.id AND bc.category NOT IN ('done', 'cancelled'))`
- ready: `EXISTS (... sc.category = 'todo') AND NOT EXISTS (<the same open-blocker subquery>)`

Copy `Dependency` from the parsed qualifiers in `applyHierarchyFilter` only when the explicit field is empty.

- [ ] **Step 3: Run the tests**

Run: `cd api && go test ./... -race`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add api/internal/model/workitem.go api/internal/model/saved_search.go api/internal/repository/workitem.go api/internal/repository/sub_item_test.go api/internal/handler/workitem.go api/internal/handler/workitem_test.go api/internal/service/search_qualifiers.go api/internal/service/search_qualifiers_test.go
git commit -m "Filter work items by blocked or ready"
```

---

### Task 7: MCP

**Files:**
- Modify: `mcp/client.go` (`WorkItem` ~126, `SubItemSummary` ~98, list params ~354/388)
- Modify: `mcp/tools.go` (list tool ~139/388, get-item output, update tool handler, `create_relation` description 224)
- Test: `mcp/tools_test.go` (follow its `httptest` API pattern)

**Interfaces:**
- Consumes: the API fields `blocker_summary`, `sub_item_summary.blocked`, `warnings`, and the param `dependency`.

- [ ] **Step 1: Write the failing tests**

- `TestListWorkItems_DependencyParam`: the tool arg `dependency: "ready"` sends `?dependency=ready`.
- `TestListWorkItems_MarksBlocked`: an API item with `blocker_summary.open: 2` renders a line containing `[blocked]`, and an item with 0 doesn't.
- `TestUpdateWorkItem_PrintsBlockedWarning`: the API's PATCH response has `warnings: [{code: blocked_item_started, blockers: ["P-3"], hidden_blockers: 1}]`. The output contains `Warning: this item has open blockers: P-3 (+1 you can't see)`.
- `TestGetWorkItem_ShowsBlockedCount`: `blocker_summary.open: 1` renders `Blocked by 1 open item`.

- [ ] **Step 2: Implement**

Add the struct fields and the tool's `dependency` string arg, described as "blocked or ready". Render the outputs above. Add to the `create_relation` description that links which would create a cycle are rejected.

- [ ] **Step 3: Run the tests**

Run: `make test-mcp`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add mcp/client.go mcp/tools.go mcp/tools_test.go
git commit -m "Show blocked state, the dependency filter and start warnings in MCP"
```

---

### Task 8: Web data layer and filter UI

**Files:**
- Create: `web/src/utils/dependencies.ts`, `web/src/utils/dependencies.test.ts`
- Modify: `web/src/api/workitems.ts` (`WorkItem` 82, `WorkItemFilter`, `listWorkItems` ~302), `web/src/utils/subItems.ts` (`SubItemSummary` type)
- Modify: `web/src/api/savedSearches.ts`
- Modify: `web/src/pages/WorkItemListPage.tsx` (`FILTER_PARAMS` line 62, `pickSavedFilter`, `handleSelectSearch`)
- Modify: `web/src/components/workitems/WorkItemFilters.tsx` (desktop bar, mobile modal, `activeFilterCount`)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Produces, in `web/src/utils/dependencies.ts`:
  ```ts
  export type Dependency = 'blocked' | 'ready'
  export interface BlockerSummary { open: number }
  export interface WorkItemWarning { code: string; blockers: string[]; hidden_blockers: number }
  export function isBlocked(item: { blocker_summary?: BlockerSummary | null }): boolean
  export function needsStartConfirm(item: { blocker_summary?: BlockerSummary | null }, fromCategory: string, toCategory: string): boolean
  export function parseDependency(v: string | null | undefined): Dependency | undefined
  ```
- `WorkItem.blocker_summary: BlockerSummary`. `SubItemSummary.blocked?: number`. `WorkItemFilter.dependency?: Dependency`, sent as `dependency`.

- [ ] **Step 1: Write the failing Vitest tests** (`dependencies.test.ts`)

- `isBlocked`: `{open:1}` gives true; `{open:0}`, `undefined` and `null` give false.
- `needsStartConfirm`: blocked with (`todo` → `in_progress`) gives true; blocked with (`in_progress` → `in_progress`) gives false; unblocked with (`todo` → `in_progress`) gives false; blocked with (`todo` → `done`) gives false.
- `parseDependency`: `'blocked'` and `'ready'` pass through; `'x'`, `''` and `null` give `undefined`.

Run: `cd web && npx vitest run src/utils/dependencies.test.ts`
Expected: FAIL.

- [ ] **Step 2: Implement the helpers and plumbing**

- Add the helpers and types.
- Add `'dependency'` to `FILTER_PARAMS`, `pickSavedFilter` and `handleSelectSearch`, so saved searches keep it.
- In `WorkItemFilters`, add a single-select "Dependencies" control (All / Blocked / Ready) using the existing `Select`, to both the desktop bar and the mobile modal. It counts toward `activeFilterCount` when set.
- Add the i18n keys `workitems.filters.dependency`, `.dependencyAll`, `.dependencyBlocked`, `.dependencyReady` to every locale file.

- [ ] **Step 3: Run the tests and typecheck**

Run: `cd web && npx vitest run && npm run typecheck && npm run lint`
Expected: PASS.

- [ ] **Step 4: Commit**

```bash
git add web/src/utils/dependencies.ts web/src/utils/dependencies.test.ts web/src/api/workitems.ts web/src/utils/subItems.ts web/src/api/savedSearches.ts web/src/pages/WorkItemListPage.tsx web/src/components/workitems/WorkItemFilters.tsx web/src/i18n
git commit -m "Add the blocked and ready filter to the web list and saved searches"
```

---

### Task 9: E2E against the real API (the SQL proof)

**Files:**
- Create: `test/e2e/tests/workitems/dependencies-api.spec.ts`
- Modify: `test/e2e/lib/api.ts` (add `listWorkItems(request, token, projectKey, params)` and `deleteWorkItem` if missing; `createRelation` exists at ~404)

Use the `testUser` / `testProject` fixtures, and set up all data through `lib/api.ts`. The project's default workflow supplies the todo, in-progress, done and cancelled statuses. Look them up with `listWorkflows`/`getWorkflow` rather than hard-coding names.

- [ ] **Step 1: Write the spec** (each a `test(...)`)

- `blocked_by counts the same as blocks`: A `blocks` B, and C `blocked_by` D. Both B and C have `blocker_summary.open == 1`. `?dependency=blocked` returns exactly {B, C}. *(Review Focus 1)*
- `ready means todo and unblocked`: `?dependency=ready` includes A and D. It excludes B and C, and excludes an unblocked in-progress item E.
- `closing a blocker unblocks; reopening re-blocks`: set A to done, and B's `open` is 0 and B is in ready. Set A back to todo, and B's `open` is 1 again. *(Review Focus 2)*
- `cancelled blocker unblocks`: as above, with cancelled.
- `deleted blocker unblocks`: delete A (soft delete), and B is in ready. *(Review Focus 3)*
- `cycle across spellings is rejected`: A `blocks` B, then on A POST `blocked_by` → B returns 409 `relation_already_exists`. Then B `blocks` F, and on F POST `blocks` → A returns 400 `relation_cycle`. *(Review Focus 1)*
- `cycle through a done item is still rejected`: mark F done and retry the F → A link. It's still 400.
- `epic rollup counts blocked children only`: epic P with children B (blocked) and G (unblocked). `sub_item_summary` equals `{total:2, completed:0, blocked:1}`. Closing B's blocker gives `blocked: 0` with `total` and `completed` unchanged.
- `start warning`: PATCH B to the in-progress status. The response is 200 with `warnings[0].code === 'blocked_item_started'` and `blockers` containing A's display ID.
- `last of two blockers`: X is blocked by Y1 and Y2. Close Y1, and X is still blocked. Close Y2, and X is unblocked. *(Review Focus 5)*
- `cross-project in the same namespace`: a second project made with `createProject`. Link across and see the badge count.

- [ ] **Step 2: Run it**

Run: `make test-e2e` (Docker; or, with a worktree dev stack up per `docs/claude/worktree-dev-stack.md`, `cd test/e2e && BASE_URL=http://localhost:5173 npx playwright test tests/workitems/dependencies-api.spec.ts`)
Expected: all pass. A failure here is a SQL bug in Task 1 or 6. Fix it there and add the missing case to that task's SQL-text test if the shape of the query was wrong.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/dependencies-api.spec.ts test/e2e/lib/api.ts
git commit -m "Prove blocked state, filters, cycles and rollups against the real API"
```

---

### Task 10: Web badges, rollup and relation list

**Files:**
- Create: `web/src/components/workitems/BlockedBadge.tsx`
- Modify: `web/src/pages/WorkItemListPage.tsx` (row, near `SubItemRollup` ~697), `web/src/components/workitems/WorkItemMobileCard.tsx` (~82), `web/src/components/workitems/BoardView.tsx` (card, ~360), `web/src/pages/WorkItemDetailPage.tsx` (header)
- Modify: `web/src/components/workitems/SubItemBadges.tsx` (`SubItemRollup`)
- Modify: `web/src/components/workitems/RelationList.tsx`
- Modify: `web/src/components/ui/WorkItemPicker.tsx` (switch to `unifiedSearch`, as `SubItemList.tsx` ~154-181 does)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `isBlocked`, `BlockerSummary` (Task 8).
- Produces: `export function BlockedBadge({ summary }: { summary?: BlockerSummary | null })`. It renders nothing when not blocked. Otherwise it renders a pill with the text "Blocked" and a `Tooltip` reading "Blocked by N open item(s)" (i18n plural keys `workitems.blocked.badge`, `workitems.blocked.tooltip`).

- [ ] **Step 1: Implement**

- Place `BlockedBadge` at the four sites.
- `SubItemRollup` appends "· N blocked" (i18n `subItems.blockedCount`) when `summary.blocked > 0`.
- `RelationList` groups open blockers of the current item first under the heading "Blocked by" (i18n `relations.blockedByHeading`), where open means the other side's category is not done or cancelled. Use `getLinkedInfo` to tell, for each row, whether the other item blocks this one, in either spelling.
- `WorkItemPicker` searches namespace-wide through `unifiedSearch`, excludes the current item, and keeps its existing `onSelect` contract (display ID). It has exactly one caller, `RelationList.tsx`.

- [ ] **Step 2: Run the checks**

Run: `cd web && npx vitest run && npm run typecheck && npm run lint`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/components/workitems/BlockedBadge.tsx web/src/pages/WorkItemListPage.tsx web/src/components/workitems/WorkItemMobileCard.tsx web/src/components/workitems/BoardView.tsx web/src/pages/WorkItemDetailPage.tsx web/src/components/workitems/SubItemBadges.tsx web/src/components/workitems/RelationList.tsx web/src/components/ui/WorkItemPicker.tsx web/src/i18n
git commit -m "Show blocked badges, blocked sub-item counts and cross-project link search"
```

---

### Task 11: Web start confirm

**Files:**
- Create: `web/src/components/workitems/StartBlockedConfirm.tsx`
- Modify: `web/src/components/workitems/BoardView.tsx` (`handleColumnDrop` ~100-106, card menu `onStatusChange` ~227-229)
- Modify: `web/src/components/workitems/DetailSidebar.tsx` (`handleStatusChange` ~111-121)
- Modify: `web/src/pages/WorkItemListPage.tsx` (bulk status change, before `useBulkUpdateWorkItems` ~495)
- Modify: `web/src/api/workitems.ts` (`listBlockers`)
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `needsStartConfirm` (Task 8); `GET .../items/{itemNumber}/blockers` (Task 4) for blocker names. Add `listBlockers(projectKey, itemNumber)` to `web/src/api/workitems.ts`.
- Produces:
  ```ts
  export function useStartBlockedConfirm(): {
    confirm: (opts: { projectKey: string; itemNumber: number; count?: number }) => Promise<boolean>
    dialog: JSX.Element | null
  }
  ```
  - It renders a `Modal` titled "Start a blocked item?", with Continue and Cancel buttons.
  - For one item, the dialog lists `blockers` (display ID and title) fetched on open from the blockers endpoint, plus "and N you can't see" when `hidden_blockers > 0`.
  - For bulk use (`count` given), it renders "N of the selected items are blocked." instead.

- [ ] **Step 1: Implement**

- At each site, compute the from and to categories from the workflow statuses the component already holds. Then `if (needsStartConfirm(item, from, to) && !(await confirm(...))) return` before mutating.
- On the board drop, Cancel leaves the card in its original column.
- In bulk, ask one confirm when any selected item needs it. Cancel aborts the whole bulk change.
- Add the i18n keys `workitems.startBlocked.title`, `.body`, `.bulkBody`, `.continue` to every locale file.

- [ ] **Step 2: Run the checks**

Run: `cd web && npx vitest run && npm run typecheck && npm run lint`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add web/src/api/workitems.ts web/src/components/workitems/StartBlockedConfirm.tsx web/src/components/workitems/BoardView.tsx web/src/components/workitems/DetailSidebar.tsx web/src/pages/WorkItemListPage.tsx web/src/i18n
git commit -m "Ask before starting a blocked item on the board, item page and bulk edit"
```

---

### Task 12: UI E2E and docs

**Files:**
- Create: `test/e2e/tests/workitems/dependencies-ui.spec.ts`
- Modify: `docs/ARCHITECTURE.md` (a short "Dependencies" paragraph: the two views, compute-on-read, the event)
- Modify: `docs/claude/adding-a-work-item-filter.md` only if the `dependency` filter exposed a missing step

- [ ] **Step 1: Write the spec**

Set up data via `lib/api.ts` and drive only the flow under test. Find dialogs with an unnamed `getByRole('dialog')` and check the title inside it with `getByRole('heading', { name, exact: true })`.
- `badge on list, board and item page`: A blocks B. B's row, board card and detail header each show "Blocked", and A's don't.
- `dependency filter`: choose Blocked in the filter bar. Only B is listed, and the URL has `dependency=blocked`. Save the search, reload, select it, and the filter is restored.
- `start confirm cancel`: on B's item page, choose the in-progress status. The dialog shows A's display ID. Cancel, and the status is unchanged.
- `start confirm continue`: same, but Continue changes the status.
- `closing last blocker clears badge`: set A to done via the API, reload B, and there's no "Blocked".
- `epic shows blocked count`: an epic with child B shows "1 blocked".
- `cross-project link from picker`: on A, search a second project's item in the relation picker and add `blocks`. The other item shows "Blocked".

- [ ] **Step 2: Run the full suite**

Run: `make test` then `make test-e2e`
Expected: PASS.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/dependencies-ui.spec.ts docs/ARCHITECTURE.md
git commit -m "Cover blocking dependencies end to end in the UI and document the design"
```
