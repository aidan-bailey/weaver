# Work Item Graph View Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a Graph view beside List and Board on the project and global items pages. It draws the filtered work items as a network, with their sub-item and relation lines and their can-start, blocked and ready-to-close states.

**Architecture:**
- Both list endpoints gain an opt-in `include=relations`. Each page of items comes back with the relations touching it and the readable ends that aren't on the page.
- The web pages through up to 1,000 items with it, then builds a pure graph model from them.
- A lazy Sigma canvas draws the model, using the memory graph's layout worker.

**Tech Stack:**
- API: Go, chi, lib/pq.
- Web: React 19, TanStack Query 5.90, i18next, Sigma 4.0.6, Graphology 0.26, `@sigma/node-border` 4.0.0 and `@sigma/utils` 4.0.0.
- Tests: Vitest 4 and Playwright.

**Spec:** `docs/superpowers/specs/2026-12-09-items-graph-view-design.md` (approved). Read it before any task: its Goals, Design and Testing sections are the requirements, and this plan argues from them.

## Global Constraints

- **The API change is additive.** Without `include=relations`, both list endpoints answer exactly as today:
  - no extra query;
  - no `relations` or `related_items` key;
  - the project list's `status_category` stays empty.
- **`include` takes only `relations`.** Any other value is a 400 `validation_error` with the message `invalid include parameter: use relations`.
- **Readable** means the caller is a global admin, uses a system key, or holds a membership other than `customer` in the item's project. Reuse `isPrivilegedAuth`, `GetRolesForUser` and `isReadRole` (`api/internal/service/sub_item.go`). A relation with an unreadable end is left out entirely.
- **The query:** one relations query per page, `= ANY($1)` over the page's item IDs. Both ends' items and projects must have `deleted_at IS NULL`.
- **`include` is not a filter.** It stays out of `model.SavedSearchFilters`, out of the page URL and out of the filter bar.
- **Saved searches** accept `view_mode` `list`, `board` or `graph`. The column is `VARCHAR(10)`, so no migration.
- **Web loading:** `limit=100` per page, at most 1,000 items. The capped line reads exactly: "Showing the first 1,000 of N items. Narrow the filters to see the rest."
- **Colours:**
  - fills: to do gray, in progress blue, done green, cancelled red (the status badges' colours);
  - done, cancelled and stand-in nodes are faded;
  - rings: can start green, blocked red;
  - ready to close: a solid amber outer halo, set off from the ring by a gap in the canvas colour.
- **Strings:** every string goes in `web/src/i18n/en.json` and the other eight locales (ar, de, es, fr, ja, ko, pt, zh). New keys sit under `workitems.view.graph` and `workitems.graph.*`.
- **Sigma:**
  - styles take no function values; item state goes through `whenState`;
  - Sigma, Graphology and the layout libraries load only in the canvas chunk and the layout worker.
- **Web rules** (`web/CLAUDE.md`):
  - the lazy canvas sits inside a local error boundary whose Retry calls `window.location.reload()`;
  - a component that observes an errored query stays mounted;
  - no native `title` tooltips;
  - unit tests cover only pure modules that never import `@/api/client` (`import type` from `@/api/*` is fine, as `web/src/utils/filePreview.ts` does).
- **Commits:**
  - prefix every message with `[ADEVT-478]`;
  - stage by path, never `git add -A`, `git add .` or `git commit -a`;
  - never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- **Commands:**
  - mise isn't installed on this machine, so run Go and npm through `nix develop -c`;
  - run every build and test through `loom job run -d "<what>" -- <cmd>` in the foreground, never in the background;
  - if `web/node_modules` is missing, run `loom job run -d "web npm ci" -- nix develop -c sh -c 'cd web && npm ci'` first;
  - never run `npm ci` while an E2E Docker build is copying `web/`.
- **Other tests:** a task may update another test's assertions when its own change makes them stale. Say so in your report.

## Review Focus

1. **An item whose status has no category** (`status_category` is `""`, for a status missing from its workflow). It's drawn in the to-do gray, gets no can-start ring and is never ready to close; nothing throws. Tests: Task 6 `itemStates` and Task 7 `nodePaint`.
2. **A sub-item that also blocks its parent.** Both lines are drawn as two edges with distinct keys on a multi graph, and the parallel one curves. The tooltip lists the pair under Parent and under Blocks. Test: Task 6 `keeps a sub-item edge and a blocks edge between one pair`.
3. **A parent that is also a relation end.** It makes one node, built from the related item, which carries a type. Test: Task 6 `makes one node for a parent that is also a related item`.
4. **One display ID in two namespaces on the global page.** That's two nodes, keyed by item ID, each linking to its own namespace, and Find lists both. Test: Task 6 `keeps two items with one display id apart`.
5. **Phone width (375 px).** The header's three-way toggle fits with no horizontal overflow: labels collapse to icons, and screen readers keep the names. Test: Task 9 E2E `the header fits at phone width with three views`.

---

### Task 1: API: the relations-touching-items query

**Files:**
- Modify: `api/internal/model/relation.go` (types after `WorkItemRelationWithDetails`)
- Modify: `api/internal/repository/relation.go` (query and method after `scanRelationsWithDetails`)
- Test: `api/internal/repository/relation_test.go`
- Modify: `api/internal/service/workitem.go` (the `WorkItemRelationRepository` interface, about lines 71–88)
- Modify: `api/internal/service/workitem_test.go:1034` (`mockRelationRepo`)
- Modify: `api/internal/handler/workitem_test.go:902` (`mockRelationRepo`)

**Interfaces:**
- Produces:
  - `model.RelationItem{ID, ProjectID uuid.UUID; ProjectKey, NamespaceSlug string; ItemNumber int; Type, Title, Status, StatusCategory string}`. No JSON tags: the handler shapes the response.
  - `model.RelationWithEnds{WorkItemRelation; Source, Target RelationItem}`
  - `model.ItemRelations{Relations []WorkItemRelation; RelatedItems []RelationItem}`, used by Task 2.
  - `func (r *WorkItemRelationRepository) ListTouchingItems(ctx context.Context, itemIDs []uuid.UUID) ([]model.RelationWithEnds, error)`
  - The same method on the `service.WorkItemRelationRepository` interface.
  - Service mock (`api/internal/service/workitem_test.go`):
    - `ListTouchingItems` returns `m.relations` touching the IDs, sorted by `(CreatedAt, ID)`;
    - it builds each end from `m.itemRepo.items` and `m.itemRepo.projectKeys`, with `NamespaceSlug: "default"`, and `StatusCategory` from `m.itemRepo.statusCategoryFn` when that is set;
    - it skips a relation whose end is missing, soft-deleted, or in a project `m.itemRepo.isProjectDeleted` reports;
    - a new field `listTouchingErr error` is returned when set.
  - Handler mock (`api/internal/handler/workitem_test.go`):
    - new fields `ends map[uuid.UUID]model.RelationItem` and `listTouchingErr error`;
    - `ListTouchingItems` returns `m.relations` touching the IDs whose two ends are both in `m.ends`, sorted by `(CreatedAt, ID)`.

- [ ] **Step 1: Write the failing test** in `api/internal/repository/relation_test.go` (`requireAll` lives in `transition_action_test.go`):

```go
// The query runs only against Postgres; test/e2e/tests/workitems/graph-view.spec.ts proves its results.
func TestRelationsTouchingItemsQuery_Shape(t *testing.T) {
	requireAll(t, "relationsTouchingItems", relationsTouchingItemsQuery,
		"r.source_id = ANY($1)", "r.target_id = ANY($1)",
		"sw.deleted_at IS NULL", "tw.deleted_at IS NULL",
		"sp.deleted_at IS NULL", "tp.deleted_at IS NULL",
		"COALESCE(sn.slug, 'default')", "COALESCE(tn.slug, 'default')",
		"work_item_categories",
		"ORDER BY r.created_at ASC, r.id ASC",
	)
}
```

- [ ] **Step 2: Run it and check it fails**

Run: `loom job run -d "relations query shape" -- nix develop -c sh -c 'cd api && go test ./internal/repository/... -run TestRelationsTouchingItemsQuery_Shape'`
Expected: a build failure, `undefined: relationsTouchingItemsQuery`.

- [ ] **Step 3: Implement the model types, `relationsTouchingItemsQuery` and `ListTouchingItems`.** Model the query on `relationsWithDetailsQuery`, with these changes:
  - Aliases: `sw`/`tw` for the items, `sp`/`tp` for the projects, `sn`/`tn` for `LEFT JOIN namespaces … ON …id = sp.namespace_id`, and `sc`/`tc` for `LEFT JOIN work_item_categories … ON …work_item_id = sw.id`.
  - Select each end's `project_id`, project key, `COALESCE(sn.slug, 'default')`, `item_number`, `type`, `title`, `status` and `COALESCE(sc.category, '')`.
  - Filter with `WHERE (r.source_id = ANY($1) OR r.target_id = ANY($1))` plus the four `deleted_at IS NULL` checks.
  - Pass the IDs as `pq.Array(itemIDs)`.
  - Empty input returns `[]model.RelationWithEnds{}` without querying.
  - Wrap errors as `querying relations touching items: %w` and `scanning relation with ends: %w`.

- [ ] **Step 4: Add the method to the interface and both mocks**, as the Interfaces block describes.

- [ ] **Step 5: Run the tests and check they pass.** Every package that implements the interface must also compile.

Run: `loom job run -d "relations query + mocks compile" -- nix develop -c sh -c 'cd api && go vet ./internal/... && go test ./internal/repository/... ./internal/service/... ./internal/handler/... -race -run "TestRelationsTouchingItemsQuery_Shape|TestBlockingQueries_ReadTheViews"'`
Expected: PASS, and `go vet` clean.

- [ ] **Step 6: Commit**

```bash
git add api/internal/model/relation.go api/internal/repository/relation.go api/internal/repository/relation_test.go api/internal/service/workitem.go api/internal/service/workitem_test.go api/internal/handler/workitem_test.go
git commit -m "[ADEVT-478] API: list the relations touching a page of items, with both ends"
```

### Task 2: API: readable relations for a page, and status categories

**Files:**
- Create: `api/internal/service/item_relations.go`
- Test: `api/internal/service/item_relations_test.go`
- Modify: `api/internal/service/workitem.go` (in `ListAcross`, replace the inline `CategoriesFor` loop at about lines 769–781)
- Modify: `api/internal/service/workitem_test.go:527`. `mockWorkItemRepo.CategoriesFor` returns `m.categories[id]` for each ID, from a new `categories map[uuid.UUID]string` field (nil-safe), and returns the new `categoriesErr error` when set.

**Interfaces:**
- Consumes: `ListTouchingItems`, `model.RelationWithEnds` and `model.ItemRelations` (Task 1).
- Produces:
  - `func (s *WorkItemService) RelationsForItems(ctx context.Context, info *model.AuthInfo, items []model.WorkItem) (*model.ItemRelations, error)`. Neither slice is ever nil.
  - `func (s *WorkItemService) FillStatusCategories(ctx context.Context, items []model.WorkItem) error`

- [ ] **Step 1: Write the failing tests** in `api/internal/service/item_relations_test.go`.
  - Start with a helper on `newTestWorkItemSetup()`:
    - `newRelationsEnv(t)` creates projects `HOME` and `OTHER` in `projectRepo` (the item mock treats an unknown project as deleted), records their keys in `itemRepo.projectKeys`, and makes `userAuthInfo()` the owner of `HOME`;
    - `e.item(p, n)` stores a task, status `open`, and returns a copy;
    - `e.relate(src, dst, typ)` stores a relation with a rising `CreatedAt`;
    - `e.join(p, role)` adds the caller to `p` with `role`.
  - Each test calls `svc.RelationsForItems(ctx, e.info, page)`, where `page` is the items "on the page".

```go
func TestRelationsForItems_BothEndsOnPage(t *testing.T)
// a blocks b, page [a b]: Relations == [{ID: rel.ID, SourceID: a.ID, TargetID: b.ID, RelationType: "blocks"}]
// (compare those four fields); RelatedItems != nil && len(RelatedItems) == 0

func TestRelationsForItems_OffPageEndBecomesRelatedItem(t *testing.T)
// a (HOME) relates_to c (HOME), page [a]: one relation; RelatedItems == [{ID: c.ID, ProjectID: home.ID,
// ProjectKey: "HOME", NamespaceSlug: "default", ItemNumber: c.ItemNumber, Type: "task", Title: c.Title, Status: "open"}]

func TestRelationsForItems_ReadableByRole(t *testing.T)
// table, c in OTHER: {"no membership", "", false}, {"customer", model.ProjectRoleCustomer, false},
// {"viewer", model.ProjectRoleViewer, true}, {"member", model.ProjectRoleMember, true}.
// page [a], a blocks c: readable → one relation and RelatedItems == [c]; else both slices empty

func TestRelationsForItems_PrivilegedReadsEveryEnd(t *testing.T)
// table: adminAuthInfo(), &model.AuthInfo{UserID: uuid.New(), KeyType: model.KeyTypeSystem}; no membership
// in OTHER; the relation to c and c itself come back

func TestRelationsForItems_RelatedItemListedOnce(t *testing.T)
// a and b (page) each relate_to c (off page): len(Relations) == 2, RelatedItems == [c]

func TestRelationsForItems_NoItemsSkipsQuery(t *testing.T)
// relationRepo.listTouchingErr = errors.New("must not be called"); RelationsForItems(ctx, info, nil):
// no error, empty non-nil slices

func TestRelationsForItems_RepositoryErrorWrapped(t *testing.T)
// listTouchingErr = boom → errors.Is(err, boom)

func TestFillStatusCategories(t *testing.T)
// itemRepo.categories = {a: "todo", b: "in_progress"} → items[0].StatusCategory == "todo", items[1] == "in_progress";
// categoriesErr = boom → errors.Is(err, boom); an empty slice with categoriesErr set → nil error (no lookup)
```

- [ ] **Step 2: Run them and check they fail**

Run: `loom job run -d "item relations service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/... -race -run "TestRelationsForItems|TestFillStatusCategories"'`
Expected: a build failure, `svc.RelationsForItems undefined`.

- [ ] **Step 3: Implement `RelationsForItems` and `FillStatusCategories`** in `api/internal/service/item_relations.go`.

  `RelationsForItems` works in five steps:
  1. With no items, return empty slices without calling the repository.
  2. Call `ListTouchingItems` with the page's IDs, wrapping an error as `listing relations for items: %w`.
  3. An end on the page is readable, because the list already authorized it.
  4. For off-page ends, a privileged caller reads all of them. Anyone else gets one `s.members.GetRolesForUser(ctx, info.UserID, <distinct off-page project IDs>)` call, skipped when there are none (wrap as `checking related item projects: %w`), and an end is readable when `isReadRole(roles[end.ProjectID])`.
  5. In repository order, keep the relations whose two ends are readable. Add each kept off-page end to `RelatedItems` once, by ID, in first-seen order.

  `FillStatusCategories` skips the lookup for zero items. Otherwise it sets each item's `StatusCategory` from `s.items.CategoriesFor`, wrapping an error as `loading status categories: %w`. `ListAcross` then calls it in place of its inline loop.

- [ ] **Step 4: Run the tests and check they pass**

Run: `loom job run -d "service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/... -race'`
Expected: PASS, including the existing `ListAcross` tests.

- [ ] **Step 5: Commit**

```bash
git add api/internal/service/item_relations.go api/internal/service/item_relations_test.go api/internal/service/workitem.go api/internal/service/workitem_test.go
git commit -m "[ADEVT-478] API: readable relations for a page of items, and status categories for any list"
```

### Task 3: API: `include=relations` on both list endpoints, and graph saved searches

**Files:**
- Modify: `api/internal/handler/workitem.go`. Add the helpers near `parseWorkItemListFilter` (line 268) and change `List` (about lines 427–465).
- Modify: `api/internal/handler/global.go` (`Items`, line 83)
- Create: `api/internal/handler/list_include_test.go`
- Modify: `api/internal/handler/global_test.go`. `globalTestEnv` keeps the `relationRepo *mockRelationRepo` and `memberRepo *mockProjectMemberRepo` it builds.
- Modify: `api/internal/service/saved_search.go:247` (`isValidViewMode`)
- Test: `api/internal/service/saved_search_test.go`
- Modify: `docs/ARCHITECTURE.md`. Add a `### Work item graph` section after `### Global view across namespaces`, holding the API paragraph; Task 9 adds the web one.

**Interfaces:**
- Consumes: `RelationsForItems` and `FillStatusCategories` (Task 2).
- Produces:
  - `func parseListInclude(q url.Values) (relations bool, msg string)`
  - `relationEdgeResponse{ID, SourceID, TargetID uuid.UUID; RelationType string}`, with JSON fields `id`, `source_id`, `target_id`, `relation_type`.
  - `relatedItemResponse{ID uuid.UUID; DisplayID, ProjectKey string; ItemNumber int; NamespaceSlug, Type, Title, Status, StatusCategory string}`. Its JSON fields are `id`, `display_id` (formatted `KEY-N`), `project_key`, `item_number`, `namespace_slug`, `type`, `title`, `status` and `status_category`, with no `omitempty`.
  - `func addRelations(body map[string]interface{}, rel *model.ItemRelations)`. It sets `body["relations"]` and `body["related_items"]`, each always a JSON array (`[]` when empty).
  - HTTP: both list endpoints accept `include=relations`. The project list then also fills `data[].status_category`. Task 5 reads all of this.

- [ ] **Step 1: Write the failing tests.**
  - Project tests go in `list_include_test.go`, built on `newWorkItemTestEnv(t, newMockWorkItemRepo())`. Send each request as `TestListWorkItems_Handler_Success` does: a chi route context with `projectKey`, and the auth info in the context.
  - Seed items in `env.itemRepo.items`, relations in `env.relationRepo.relations`, and each end in `env.relationRepo.ends`.
  - An off-page end needs only its `ends` entry. The mock's `ListTouchingItems` reads ends from there, and its `List` already scopes items by project.
  - Project `OTHER` is `env.projectRepo.Create` plus a key in `itemRepo.projectKeys`.

```go
func TestListWorkItems_WithoutInclude_NoRelationKeys(t *testing.T)
// a blocks b; GET …/items: no "relations" or "related_items" key; data rows have no "status_category" key

func TestListWorkItems_IncludeRelations_BothOnPage(t *testing.T)
// ?include=relations: relations == [{"id": rel, "source_id": a, "target_id": b, "relation_type": "blocks"}];
// related_items is present and an empty array

func TestListWorkItems_IncludeRelations_RelatedItemInReadableProject(t *testing.T)
// c is OTHER-1 (caller is a viewer of OTHER), a relates_to c: related_items == [{"id": c, "display_id": "OTHER-1",
// "project_key": "OTHER", "item_number": 1, "namespace_slug": "default", "type": "task", "title": …, "status": "open",
// "status_category": "todo"}]

func TestListWorkItems_IncludeRelations_UnreadableEndLeftOut(t *testing.T)
// as above with no membership in OTHER: relations == [] and related_items == []

func TestListWorkItems_IncludeRelations_FillsStatusCategory(t *testing.T)
// env.itemRepo.categories = {a: "in_progress"}: with include, data[0]["status_category"] == "in_progress"

func TestListWorkItems_InvalidInclude400(t *testing.T)
// ?include=children → 400, error.message == "invalid include parameter: use relations"
```

  In `global_test.go`, use the env's `get` helper:

```go
func TestGlobalItems_IncludeRelations(t *testing.T)
// a in ADEVT blocks b in TF, both listed: relations has the one edge, related_items == [];
// the same request without include has no "relations" key

func TestGlobalItems_IncludeRelations_EndOutsideNarrowedScope(t *testing.T)
// ?namespace=personal&include=relations; b in TF (namespace "team"), the caller a member of TF through
// e.memberRepo: related_items == [{… "display_id": "TF-1", "namespace_slug": "team" …}]

func TestGlobalItems_InvalidInclude400(t *testing.T)
```

  In `saved_search_test.go` (the existing invalid test, which uses `"kanban"`, must keep failing that value):

```go
func TestSavedSearchCreate_GraphViewMode(t *testing.T)
// validCreateSSInput() with ViewMode "graph": Create succeeds and the result's ViewMode == "graph"
```

- [ ] **Step 2: Run them and check they fail**

Run: `loom job run -d "include handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/... ./internal/service/... -race -run "Include|InvalidInclude|TestSavedSearchCreate_GraphViewMode"'`
Expected: FAIL. The include tests get no `relations` key, and the saved search is refused with a validation error.

- [ ] **Step 3: Implement.**
  - **Project `List`:**
    1. Parse `include` right after the filter, so a 400 returns before any service call.
    2. With include, call `FillStatusCategories` before building the responses, then `RelationsForItems`, and pass either error to `handleWorkItemError(w, r, err, "failed to list work items")`.
    3. Build the body map as today, then `addRelations` when included.
  - **Global `Items`:** the same, without `FillStatusCategories`, since `ListAcross` already fills categories.
  - **`isValidViewMode`:** accept `"graph"`.

- [ ] **Step 4: Write the ARCHITECTURE paragraph** under `### Work item graph`. It says:
  - both list endpoints take an opt-in `include=relations`, and any other value is a 400;
  - `relations` holds each relation with an end on the page and both ends readable;
  - `related_items` holds the readable ends that aren't on the page, with `namespace_slug` for links;
  - the project list also fills `status_category`;
  - *readable* is the parent-summary rule in `api/internal/service/sub_item.go`, and a relation with an unreadable end is left out entirely;
  - the lookup is one `ListTouchingItems` query per page, and without `include` nothing extra runs.

- [ ] **Step 5: Run the tests and check they pass**

Run: `loom job run -d "api handler+service tests and docs lint" -- nix develop -c sh -c 'cd api && go test ./internal/handler/... ./internal/service/... -race -cover && cd .. && make lint-docs'`
Expected: PASS. Coverage for `handler` and `service` stays at 80% or more, and the docs lint is clean.

- [ ] **Step 6: Commit**

```bash
git add api/internal/handler/workitem.go api/internal/handler/global.go api/internal/handler/list_include_test.go api/internal/handler/global_test.go api/internal/service/saved_search.go api/internal/service/saved_search_test.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-478] API: include=relations on both item lists; saved searches accept the graph view"
```

### Task 4: Web: generalize the layout's node weight

**Files:**
- Modify: `web/src/utils/memoryGraphLayout.ts` (`LayoutNode` at lines 21–26, `removeOverlaps` at 131–135, `computeLayout` at 148–176)
- Test: `web/src/utils/memoryGraphLayout.test.ts` (inputs at lines 13, 72 and 85)
- Modify: `web/src/components/repositories/memories/MemoryGraphCanvas.tsx` (the layout input, about line 660)

**Interfaces:**
- Produces: `LayoutNode { id: string; x: number; y: number; radius: number }`, where `radius` is the node's radius in screen pixels. The `computeLayout` and worker signatures don't change. Task 8 passes each node's drawn size.

- [ ] **Step 1: Change the test inputs.** Each `facts: n` becomes `radius: nodeRadius(n)`, importing `nodeRadius` from `./memoryGraphModel`.
- [ ] **Step 2: Run and check it fails.** Run: `loom job run -d "web typecheck" -- nix develop -c sh -c 'cd web && npm run typecheck'`. Expected: FAIL, `'radius' does not exist in type 'LayoutNode'`.
- [ ] **Step 3: Implement.**
  - Rename the field.
  - `removeOverlaps(ids, positions, radius: (id: string) => number, unit)` sizes each node `(radius(id) + 1.2) * unit`.
  - `computeLayout` reads `seeds.get(id)!.radius` and drops its `nodeRadius` import.
  - The memory canvas passes `radius: nodeRadius(<the node's facts>)`.
- [ ] **Step 4: Run and check it passes.** Run: `loom job run -d "layout tests + typecheck" -- nix develop -c sh -c 'cd web && npm test -- src/utils/memoryGraphLayout.test.ts && npm run typecheck'`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/utils/memoryGraphLayout.ts web/src/utils/memoryGraphLayout.test.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx
git commit -m "[ADEVT-478] Web: the graph layout reads a node radius, not a fact count"
```

### Task 5: Web: load the graph's data

**Files:**
- Modify: `web/src/api/workitems.ts`
- Modify: `web/src/api/global.ts`
- Create: `web/src/utils/workItemGraphData.ts`
- Test: `web/src/utils/workItemGraphData.test.ts`
- Create: `web/src/api/workItemGraph.ts`
- Create: `web/src/hooks/useWorkItemGraph.ts`
- Modify: `web/src/hooks/useWorkItems.ts:56`
- Modify: `web/src/hooks/useGlobal.ts:16`

**Interfaces:**
- Consumes: the HTTP shape from Task 3.
- Produces:
  - **`web/src/api/workitems.ts`:**
    - `export interface RelationEdge { id: string; source_id: string; target_id: string; relation_type: string }`
    - `export interface RelatedItem { id: string; display_id: string; project_key: string; item_number: number; namespace_slug: string; type: string; title: string; status: string; status_category: string }`
    - `WorkItem` gains `status_category?: string`.
    - `WorkItemListResponse` is exported and gains `relations?: RelationEdge[]` and `related_items?: RelatedItem[]`.
    - `listWorkItems(projectKey, filter = {}, opts: { include?: 'relations' } = {})` sets the `include` param when it is given.
  - **`web/src/api/global.ts`:** `GlobalItemsResponse` gains the same two optional fields, and `listGlobalItems(scope, filter = {}, opts: { include?: 'relations' } = {})` sets `include` the same way.
  - **`web/src/utils/workItemGraphData.ts`** (pure; `import type` only from `@/api/workitems`):
    - `GRAPH_PAGE_SIZE = 100` and `GRAPH_ITEM_CAP = 1000`.
    - `export type GraphItem = Pick<WorkItem, 'id' | 'display_id' | 'project_key' | 'item_number' | 'type' | 'title' | 'status' | 'status_category' | 'parent' | 'sub_item_summary' | 'blocker_summary'> & { namespace_slug?: string }`
    - `export interface GraphPage<T> { data: T[]; meta: { cursor: string; has_more: boolean; total: number }; relations?: RelationEdge[]; related_items?: RelatedItem[] }`
    - `export interface GraphData<T> { items: T[]; relations: RelationEdge[]; relatedItems: RelatedItem[]; total: number; truncated: boolean }`
    - `export async function collectGraphPages<T extends { id: string }>(fetchPage: (cursor: string | undefined) => Promise<GraphPage<T>>, cap = GRAPH_ITEM_CAP): Promise<GraphData<T>>`
  - **`web/src/api/workItemGraph.ts`:**
    - `loadProjectGraph(projectKey: string, filter: WorkItemFilter): Promise<GraphData<WorkItem>>`
    - `loadGlobalGraph(scope: GlobalScope, filter: GlobalItemFilter): Promise<GraphData<GlobalWorkItem>>`
    - Each calls `collectGraphPages` with `{ ...filter, limit: GRAPH_PAGE_SIZE, cursor }` and `{ include: 'relations' }`.
  - **`web/src/hooks/useWorkItemGraph.ts`:**
    - `export type GraphSource = { kind: 'project'; projectKey: string; filter: WorkItemFilter } | { kind: 'global'; scope: GlobalScope; filter: GlobalItemFilter }`
    - `export function graphQueryKey(source: GraphSource): unknown[]`. The project key is `['projects', projectKey, 'items', 'graph', keyFilter]`, which the item mutations' `['projects', projectKey, 'items']` invalidations also reach. The global key is `['global', 'items', 'graph', scope, keyFilter]`. In both, `keyFilter` is the filter with `cursor` and `limit` set to `undefined`.
    - `export function graphLayoutKey(source: GraphSource): string`, which is `JSON.stringify(graphQueryKey(source))`.
    - `export function useWorkItemGraph(source: GraphSource, opts: { enabled: boolean; refetchInterval?: number }): UseQueryResult<GraphData<GraphItem>>`. The project source also needs a project key. Use no `placeholderData`: a new key starts empty, so a new load always lays out afresh (Task 8).
  - **Hooks:** `useWorkItems(projectKey, filter = {}, refetchInterval?, enabled = true)` (`enabled: !!projectKey && enabled`), and `useGlobalItems(scope, filter = {}, opts: { refetchInterval?: number; enabled?: boolean } = {})`.

- [ ] **Step 1: Write the failing tests** in `web/src/utils/workItemGraphData.test.ts`, with a fake `fetchPage`:

```ts
const page = (ids: string[], cursor: string, hasMore: boolean, extra: Partial<GraphPage<{ id: string }>> = {}) =>
  ({ data: ids.map((id) => ({ id })), meta: { cursor, has_more: hasMore, total: 7 }, ...extra })

describe('collectGraphPages', () => {
  it('follows the cursor until has_more is false', async () => {
    // pages a,b → c → d: cursors seen == [undefined, 'c1', 'c2']; items a,b,c,d in order;
    // result toMatchObject({ total: 7, truncated: false, relations: [], relatedItems: [] })
  })
  it('stops at the cap and says the cap cut it short', async () => {
    // every page: 100 new ids, has_more true → exactly 10 calls, 1000 items, truncated true
  })
  it('is not truncated when the last page ends exactly at the cap', async () => {
    // 10 pages of 100, the 10th has_more false → truncated false
  })
  it('cuts a page that would pass the cap', async () => {
    // cap 3, pages of 2 with has_more true → 3 items, truncated true
  })
  it('keeps the first copy of an item, relation or related item seen on two pages', async () => {})
  it('drops a related item that is also an item, whether that item came on an earlier or a later page', async () => {})
  it('rejects when a page fails', async () => {})
})
```

- [ ] **Step 2: Run and check it fails.** Run: `loom job run -d "graph data tests" -- nix develop -c sh -c 'cd web && npm test -- src/utils/workItemGraphData.test.ts'`. Expected: FAIL, because the module can't be resolved.
- [ ] **Step 3: Implement** the types, `collectGraphPages`, the two loaders, the hook and the two `enabled` options.
  - `collectGraphPages` stops when `has_more` is false or the cap is reached.
  - `truncated` is true when the last page had `has_more` or a page had to be cut.
  - `total` is the last page's `meta.total`, which every page sends as the full count.
- [ ] **Step 4: Run and check it passes.** Run: `loom job run -d "graph data tests + typecheck + lint" -- nix develop -c sh -c 'cd web && npm test -- src/utils/workItemGraphData.test.ts && npm run typecheck && npm run lint'`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/api/workitems.ts web/src/api/global.ts web/src/utils/workItemGraphData.ts web/src/utils/workItemGraphData.test.ts web/src/api/workItemGraph.ts web/src/hooks/useWorkItemGraph.ts web/src/hooks/useWorkItems.ts web/src/hooks/useGlobal.ts
git commit -m "[ADEVT-478] Web: load up to 1,000 items with their relations for the graph"
```

### Task 6: Web: the graph model

**Files:**
- Create: `web/src/utils/workItemGraph.ts` (pure)
- Test: `web/src/utils/workItemGraph.test.ts`

**Interfaces:**
- Consumes: `GraphItem` and `GraphData` (Task 5), and `RelationEdge` and `RelatedItem` (type-only).
- Produces:
  - `export type EdgeKind = 'subItem' | 'blocks' | 'relatesTo' | 'duplicates' | 'causedBy'`
  - `export interface NodeStates { canStart: boolean; blocked: boolean; readyToClose: boolean }`
  - `export interface GraphNode extends NodeStates`, with these fields:
    - `id`, `displayId`, `title`, `status`: strings;
    - `category: string`, which is `''` when unknown;
    - `type: string | null`, `null` on a stand-in parent;
    - `subItems: { total: number; completed: number } | null`, `null` on stand-ins;
    - `namespaceSlug: string`, `projectKey: string`, `itemNumber: number`;
    - `standIn: boolean`.
  - `export interface GraphEdge { key: string; kind: EdgeKind; source: string; target: string }`
  - `export interface WorkItemGraph { nodes: Map<string, GraphNode>; edges: GraphEdge[]; linked: Set<string>; unlinked: Set<string> }`
  - `export interface NodeLinks { parent: GraphNode | null; subItems: GraphNode[]; blockedBy: GraphNode[]; blocks: GraphNode[]; relatesTo: GraphNode[]; duplicates: GraphNode[]; duplicatedBy: GraphNode[]; causedBy: GraphNode[]; causes: GraphNode[] }`
  - `export type GraphViewState = 'loading' | 'error' | 'empty' | 'nothingLinked' | 'graph'`
  - `export function itemStates(category: string, openBlockers: number, subItems: { total: number; completed: number } | null): NodeStates`
  - `export function buildWorkItemGraph(data: Pick<GraphData<GraphItem>, 'items' | 'relations' | 'relatedItems'>, home: { namespaceSlug: string }): WorkItemGraph`
  - `export function findGraphNodes(graph: WorkItemGraph, query: string, limit = 8): GraphNode[]`
  - `export function nodeLinks(graph: WorkItemGraph, id: string): NodeLinks`
  - `export function graphViewState(q: { graph: WorkItemGraph | null; isError: boolean; showUnlinked: boolean }): GraphViewState`

**Rules** (from the spec's Goals and its graph model section):

- **`itemStates`:**
  - `canStart` = `category === 'todo' && openBlockers === 0`;
  - `blocked` = `openBlockers > 0`;
  - `readyToClose` = `(category === 'todo' || category === 'in_progress') && total > 0 && completed === total`.
- **Nodes, in this order:** items, then related items, then parent summaries. An ID already present is never replaced.
  - **An item:** the namespace is `namespace_slug ?? home.namespaceSlug`, the category is `status_category ?? ''`, and a null `sub_item_summary` becomes `{ total: 0, completed: 0 }`. Its states come from `itemStates`.
  - **A related item:** a stand-in with the related item's own namespace, project, type and category.
  - **A parent summary:** a stand-in with the child's namespace, the summary's `project_key`, `type: null` and `subItems: null`.
  - **Stand-ins:** every state is false.
- **Edges:**
  - a sub-item edge `{ key: 'sub:' + child.id, kind: 'subItem', source: child.id, target: parent.id }` for each item with a `parent`;
  - from relations: `blocks` keeps its source → target; `blocked_by` becomes kind `blocks` with source and target swapped (blocker → blocked); `relates_to`, `duplicates` and `caused_by` keep their source → target;
  - each relation edge is keyed by the relation ID;
  - drop an unknown type or an end that is no node;
  - keep one edge per relation ID, and one blocks edge per blocker → blocked pair;
  - edges keep input order: sub-items in item order, then relations.
- **Partition:**
  - `linked` = every edge end, every item with `subItems.total > 0`, and every stand-in;
  - `unlinked` = the other nodes.
- **`findGraphNodes`:**
  - trim and lowercase the query; a blank query finds nothing;
  - list the nodes whose display ID starts with the query first, in node order, then the nodes whose title contains it;
  - search every node, including unlinked ones, and cut the list to `limit`.
- **`nodeLinks(id)`:** each list follows edge order, without repeats.
  - `parent` is the target of the node's own sub-item edge, and `subItems` the sources of sub-item edges into it.
  - `blockedBy` and `blocks`: the sources of blocks edges into it, and the targets of blocks edges out of it.
  - `relatesTo`: the other end of relates-to edges in either direction.
  - `duplicates` and `duplicatedBy`: the targets of duplicates edges out of it, and the sources of duplicates edges into it.
  - `causedBy` and `causes`: the targets of caused-by edges out of it, and the sources of caused-by edges into it.
- **`graphViewState`**, checked in order:
  1. No graph: `error` if `isError`, else `loading`.
  2. A graph with no nodes: `empty`.
  3. No linked nodes and `showUnlinked` off: `nothingLinked`.
  4. Otherwise `graph`, even when a refetch failed (`isError` with a graph).

- [ ] **Step 1: Write the failing tests.** Use small fixtures: `item(n, over)` returns a `GraphItem` with ID `i${n}`, display ID `P-${n}`, category `todo`, `blocker_summary { open: 0 }` and `parent: null`; `rel(id, source, target, type)` returns a `RelationEdge`.

```ts
describe('itemStates', () => {
  it('can start: to do with no open blocker')                 // ('todo', 0, {0,0}) → { canStart: true, blocked: false, readyToClose: false }
  it('blocked: an open blocker')                              // ('todo', 1, …) → canStart false, blocked true; ('in_progress', 2, …).blocked true
  it('ready to close: open with every sub-item completed')    // ('in_progress', 0, {3,3}) and ('todo', 0, {7,7}) → readyToClose true
  it('counts the rollup\'s completed, which includes cancelled sub-items') // ('todo', 0, { total: 2, completed: 2 }) → true
  it('never ready to close when done or cancelled')           // ('done', 0, {2,2}) and ('cancelled', 0, {2,2}) → false
  it('not ready to close with no sub-items or one still open') // ('todo', 0, {0,0}) and ('todo', 0, {3,2}) → false
  it('gives an unknown category no state but blocked')        // Review Focus 1: ('', 0, {2,2}) → all false; ('', 1, null).blocked → true
})
describe('buildWorkItemGraph', () => {
  it('keys nodes by item id and copies what the tooltip needs')
  it('draws a stand-in parent in the child\'s namespace and the parent\'s project')
  // child namespace_slug 'ops', parent { id: 'p9', project_key: 'Q', item_number: 9, display_id: 'Q-9', status_category: 'done' }
  // → node p9 toMatchObject({ standIn: true, namespaceSlug: 'ops', projectKey: 'Q', type: null, subItems: null, category: 'done',
  //   canStart: false, blocked: false, readyToClose: false }); edge { key: 'sub:i1', kind: 'subItem', source: 'i1', target: 'p9' }
  it('draws a stand-in for an off-page relation end from the related item') // type 'bug', namespaceSlug from the related item
  it('makes one node for a parent that is also a related item')            // Review Focus 3: nodes.size === 2, p9.type === 'bug'
  it('turns blocked_by into blocker → blocked')        // rel('x','i1','i2','blocked_by') → { kind: 'blocks', source: 'i2', target: 'i1' }
  it('points duplicates and caused by from source to target, and relates to has no direction kind of its own')
  it('gives one blocks edge for a pair joined by both blocks and blocked_by') // rel(a,i1,i2,blocks) + rel(b,i2,i1,blocked_by) → 1
  it('keeps a sub-item edge and a blocks edge between one pair') // Review Focus 2: keys ['sub:i2', 'b']
  it('drops a relation of an unknown type or with an end that is no node')
  it('puts unlinked items apart, keeping a parent linked by its rollup')
  // i1 alone; i2 with sub_item_summary { total: 2, completed: 0 } and no sub-items loaded; i3 blocks i4
  // → unlinked == {'i1'}; linked has i2, i3, i4
  it('keeps two items with one display id apart')      // Review Focus 4: OPS-1 in 'one' and in 'two' → 2 nodes; find 'ops-1' → both
})
describe('findGraphNodes', () => {
  it('matches a display id by case-insensitive prefix, before title matches') // 'p-1' over P-1 Alpha, P-12 Beta, P-3 "Fix p-1 crash" → P-1, P-12, P-3
  it('matches a title by case-insensitive substring')  // 'ALPH' → P-1
  it('searches hidden unlinked nodes too')
  it('finds nothing for a blank query')                // '  ' → []
  it('stops at the limit')
})
describe('nodeLinks', () => {
  it('lists a node\'s links by kind')
  // i2 sub-item of i1; i3 blocks i2; i2 blocks i4; i5 relates_to i2; i2 duplicates i6; i7 caused_by i2 →
  // { parent: i1, subItems: [], blockedBy: [i3], blocks: [i4], relatesTo: [i5], duplicates: [i6], duplicatedBy: [], causedBy: [], causes: [i7] }
})
describe('graphViewState', () => {
  it('loads until the first data, and errors if that failed') // (null, false) → 'loading'; (null, true) → 'error'
  it('is empty with no items')
  it('says nothing is linked only while unlinked items are hidden')
  it('keeps the graph when a refetch fails')
})
```

- [ ] **Step 2: Run and check it fails.** Run: `loom job run -d "graph model tests" -- nix develop -c sh -c 'cd web && npm test -- src/utils/workItemGraph.test.ts'`. Expected: FAIL, because the module can't be resolved.
- [ ] **Step 3: Implement** the module to the rules above.
- [ ] **Step 4: Run and check it passes.** Run: `loom job run -d "graph model tests + lint" -- nix develop -c sh -c 'cd web && npm test -- src/utils/workItemGraph.test.ts && npm run typecheck && npm run lint'`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/utils/workItemGraph.ts web/src/utils/workItemGraph.test.ts
git commit -m "[ADEVT-478] Web: the work item graph model: states, edges, unlinked items, find"
```

### Task 7: Web: paint rules

**Files:**
- Create: `web/src/utils/workItemGraphPaint.ts` (pure)
- Test: `web/src/utils/workItemGraphPaint.test.ts`

**Interfaces:**
- Consumes: `GraphNode` and `EdgeKind` (Task 6).
- Produces:
  - `export interface WorkItemGraphColors { background: string; label: string; todo: string; inProgress: string; done: string; cancelled: string; canStart: string; blocked: string; halo: string; subItemEdge: string; blocksEdge: string; relatedEdge: string; faded: string }`
  - `export function workItemGraphColors(theme: 'light' | 'dark'): WorkItemGraphColors`. Use hex values from the status badge palette, with dark variants.
  - `export function fadeColor(colors: WorkItemGraphColors, base: string): string`, which mixes `base` toward `colors.background`.
  - `export interface NodePaint { color: string; ringColor: string; gapColor: string; haloColor: string; size: number; label: string; labelColor: string }`
  - `export function nodePaint(colors: WorkItemGraphColors, node: GraphNode): NodePaint`
  - `export interface EdgePaint { color: string; size: number; dashSize: number; head: 'arrow' | 'none' }`
  - `export function edgePaint(colors: WorkItemGraphColors, kind: EdgeKind): EdgePaint`
  - `export function nodeSize(subItemTotal: number): number`. It returns the disc radius plus the halo, gap and ring widths, in pixels, and grows with the square root of the count up to a cap.
  - Exported constants `HALO_PX`, `GAP_PX` and `RING_PX`, which Task 8's node program uses.

**Rules:**
- **Fill:** `todo` and `''` take `todo`; `in_progress` takes `inProgress`; `done` takes `done`; `cancelled` takes `cancelled`.
- **Fading:** done, cancelled and stand-in nodes take `fadeColor` of their fill, applied once.
- **Ring:** blocked takes `blocked`, can start takes `canStart`, and every other node gets `'transparent'`.
- **Halo:** a ready-to-close node gets `haloColor = halo` and `gapColor = background`. Every other node gets both as `'transparent'`.
- **Label:** the display ID.
- **Edges:**
  - sub-item: thin, solid, `subItemEdge`, no head;
  - blocks: solid, `blocksEdge`, head `arrow`;
  - relates to: dashed (`dashSize > 0`), `relatedEdge`, no head;
  - duplicates and caused by: dashed, `relatedEdge`, head `arrow`.

- [ ] **Step 1: Write the failing tests:**
  - `fills by status category, and an unknown category is to-do gray` (Review Focus 1)
  - `fades done, cancelled and stand-in nodes, and leaves open ones as they are`
  - `rings can-start green and blocked red, and leaves the others bare`
  - `halos a ready-to-close node with a gap in the canvas colour`
  - `grows with sub-items, up to a cap`: `nodeSize(0) < nodeSize(4) < nodeSize(16)`, and `nodeSize(400) === nodeSize(4000)`
  - `draws each line kind as the legend says`: a table over the five kinds
  - `has dark colours of its own`: the dark `background` differs from the light one
- [ ] **Step 2: Run and check it fails.** Run: `loom job run -d "paint tests" -- nix develop -c sh -c 'cd web && npm test -- src/utils/workItemGraphPaint.test.ts'`. Expected: FAIL, because the module can't be resolved.
- [ ] **Step 3: Implement** to the rules above.
- [ ] **Step 4: Run and check it passes.** Run the same command plus `npm run lint`. Expected: PASS.
- [ ] **Step 5: Commit**

```bash
git add web/src/utils/workItemGraphPaint.ts web/src/utils/workItemGraphPaint.test.ts
git commit -m "[ADEVT-478] Web: paint rules for work item graph nodes and lines"
```

### Task 8: Web: the canvas, the view and their strings

**Files:**
- Create: `web/src/components/ui/ChunkErrorBoundary.tsx`. This is `CanvasBoundary` moved out of `web/src/components/repositories/memories/MemoryGraphView.tsx` (lines 24–40 and 168–181), together with its fallback markup.
- Modify: `web/src/components/repositories/memories/MemoryGraphView.tsx`, to use `ChunkErrorBoundary`.
- Create: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx`, the lazy chunk and its default export.
- Create: `web/src/components/workitems/graph/WorkItemGraphView.tsx`
- Modify: `web/src/i18n/en.json`, the eight other locale files, and `web/src/i18n/i18n.test.ts`. Add `'workitems.view.graph', // de: "Graph" is the German word too` to `SAME_VALUE_ALLOWED`.
- Modify: `docs/claude/sigma-v4-styles-and-headless-perf.md`. Add a `## A dashed node ring` section: `layerBorder` draws only solid concentric borders, so a dashed ring is impossible, and a halo is a solid outer border set apart by a gap border in the canvas colour.

**Interfaces:**
- Consumes:
  - `WorkItemGraph`, `GraphNode`, `nodeLinks`, `findGraphNodes` and `graphViewState` (Task 6);
  - the paint module (Task 7);
  - `LayoutNode.radius` (Task 4);
  - `GraphData` and `GraphItem` (Task 5);
  - from `web/src/utils/memoryGraphModel.ts`: `seedPosition` and `placeNear`, and the `Point` type.
- Produces:
  - **`ChunkErrorBoundary`:** props `{ message: string; retryLabel: string; children: ReactNode }`. Once its children throw, it renders a `role="alert"` with the message and a Retry button that calls `window.location.reload()`.
  - **`WorkItemGraphCanvas`:**
    - `export interface WorkItemGraphCanvasProps { graph: WorkItemGraph; colors: WorkItemGraphColors; showUnlinked: boolean; focusRequest: { nodeId: string; seq: number } | null; fitSeq: number; label: string; onHover: (hover: { node: GraphNode; point: Point } | null) => void; onOpen: (node: GraphNode, newTab: boolean) => void }`
    - `export interface WorkItemGraphTestHandle { ready(): boolean; layoutCount(): number; visibleNodeCount(): number; node(displayId: string): { canStart: boolean; blocked: boolean; readyToClose: boolean; standIn: boolean; fill: string; visible: boolean } | null; viewportPoint(displayId: string): Point | null; highlightedNodes(): string[] }`. `highlightedNodes` returns display IDs, sorted.
    - The handle sits on the container element as `workItemGraph`. The container is `role="img"` with `aria-label={label}`.
  - **`WorkItemGraphView`:** props `{ query: UseQueryResult<GraphData<GraphItem>>; layoutKey: string; namespaceSlug: string; onOpen: (node: GraphNode, newTab: boolean) => void }`. Task 9 renders it on both pages.

**The canvas.** Model it on `MemoryGraphCanvas.tsx`, using `createRenderer`, the worker effect, the focus and fit helpers, and the test handle. What it must do:
1. **Build:** a `MultiDirectedGraph`, with node key = `GraphNode.id` and edge key = `GraphEdge.key`. Nodes and edges carry their `nodePaint` and `edgePaint` attributes, plus a `fadedColor` attribute (`colors.faded`).
2. **Render:**
   - The node program is `layerFill()` plus `layerBorder({ borders: [halo HALO_PX, gap GAP_PX, ring RING_PX, { size: 0, fill: true, color: 'transparent' }] })`, all in `pixels` mode, with each colour read from its attribute variable.
   - The edge program has paths `pathLine()` and `pathCurved()` with `parallelPath: 'curved'`, extremities `extremityArrow()` with `head: { attribute: 'head' }`, and the memory graph's `layerPlain` plus `layerDashed` pair.
   - Settings: `itemSizesReference: 'screen'` and no edge labels.
   - Node states are `{ hidden, highlighted, faded }` and edge states `{ highlighted, faded }`, and every style branches with `whenState` only.
3. **First layout (once per mount):**
   1. Post the layout request to the shared worker (`new Worker(new URL('../../../workers/memoryGraphLayout.worker.ts', import.meta.url), { type: 'module' })`). Seed each node from `seedPosition(id, 10 * Math.sqrt(n))`, with `radius` set to the node's `size`.
   2. Apply the positions, and hide the unlinked nodes unless `showUnlinked`.
   3. Fit the camera to the visible nodes, then count the layout in `layoutCount`.
   4. Until then, show an overlay spinner with the sr-only text `workitems.graph.layingOut`.
4. **A new `graph` prop on the same mount** is a refetch, and is merged in place:
   - drop nodes and edges that are gone;
   - add new nodes at `placeNear` of their placed neighbours;
   - repaint every node and edge, and add the new edges;
   - run no layout and don't move the camera.
5. **`showUnlinked`:** set `hidden` on the unlinked nodes, then refit the camera to the visible ones. Nothing is laid out again.
6. **Hover:**
   - `enterNode` highlights the node, its neighbours and its edges, and fades everything else. It calls `onHover` with the node and its viewport point, computed as `MemoryGraphTestHandle.viewportPoint` does.
   - `leaveNode` clears that and calls `onHover(null)`, and so does the camera's `updated` event.
7. **Open:**
   - `clickNode` with the primary button calls `onOpen(node, ctrlKey || metaKey)`;
   - `downNode` with `event.original.button === 1` calls `preventDefault()` on the native event, then `onOpen(node, true)`.
8. **Focus and fit:**
   - a new `focusRequest.seq` animates the camera to the node, as the memory graph's focus effect does, and highlights the node and its neighbours until the next hover ends or the stage is clicked;
   - a new `fitSeq` refits to the visible nodes.
9. **Theme:** a new `colors` repaints the attributes and lays nothing out.
10. **Unmount:** kill the renderer, terminate the worker and delete the handle.

**The view:**
- Build the model with `useMemo(() => data && buildWorkItemGraph(data, { namespaceSlug }))`. Take the colours from `useResolvedTheme()` and `workItemGraphColors`.
- Pick what to render with `graphViewState`. The view never unmounts while its query is in error.
- **Loading:** a spinner.
- **Error:** a `role="alert"` with `getLocalizedError(error, t, 'workitems.graph.loadError')`. A refetch error over a drawn graph shows the same line above the canvas.
- **Empty:** `workitems.empty`.
- **Nothing linked:** `workitems.graph.nothingLinked`, with a button labelled `workitems.graph.showUnlinkedButton` that turns the toggle on.
- **Capped:** when `data.truncated`, `workitems.graph.capped` with `shown` = `data.items.length.toLocaleString()` and `total` = `data.total.toLocaleString()`.
- **Toolbar:**
  - a Find input labelled `workitems.graph.find`. Its `role="listbox"` shows up to 8 matches from `findGraphNodes`, each a display ID and title, or `workitems.graph.findNoMatch`. Choosing one turns the toggle on if the node is unlinked, sends a `focusRequest`, and clears the field;
  - a checkbox `workitems.graph.showUnlinked` with `{{count}}` = `graph.unlinked.size`, off on every mount;
  - a Fit button (`workitems.graph.fit`).
- **Legend:** a compact one in a corner of the canvas:
  - the four fills, using the `global.categories.*` keys;
  - `workitems.graph.legend.canStart`, `workitems.graph.legend.blocked`, `workitems.graph.legend.readyToClose`, `workitems.graph.legend.standIn`;
  - `workitems.graph.legend.subItem`, `workitems.graph.legend.blocks`, `workitems.graph.legend.related`.
- **Tooltip:** a `role="tooltip"` overlay at the hover point, with pointer events off. It shows:
  - the display ID, the status, a `workitems.blocked.badge` chip when blocked, and the title;
  - the `nodeLinks` sections, headed by `workitems.graph.links.{parent,subItems,blockedBy,blocks,relatesTo,duplicates,duplicatedBy,causedBy,causes}`, each listing up to 5 display IDs and then `workitems.graph.more` with the rest as `{{count}}`;
  - Parent and Sub-items add `workitems.graph.progress` (`{{completed}}`, `{{total}}`) from the parent's and the node's own `subItems`, when those are set and their total is above zero.
- **Canvas:** lazy (`lazy(() => import('./WorkItemGraphCanvas'))`), inside `ChunkErrorBoundary` (message `workitems.graph.loadFailed`, Retry `workitems.graph.retry`) and a `Suspense` spinner. Render it as `<WorkItemGraphCanvas key={layoutKey} …/>`, so a new load mounts afresh and lays out once while a refetch merges in place, with `label={t('workitems.graph.canvasLabel')}`.

**English strings** (`en.json`):

| Key | Text |
|---|---|
| `workitems.view.graph` | Graph |
| `workitems.graph.canvasLabel` | Work item graph |
| `workitems.graph.find` | Find an item |
| `workitems.graph.findNoMatch` | No matching items |
| `workitems.graph.showUnlinked` | Unlinked items ({{count}}) |
| `workitems.graph.showUnlinkedButton` | Show unlinked items |
| `workitems.graph.fit` | Fit |
| `workitems.graph.nothingLinked` | None of these items are linked |
| `workitems.graph.capped` | Showing the first {{shown}} of {{total}} items. Narrow the filters to see the rest. |
| `workitems.graph.loadError` | Couldn't load the graph |
| `workitems.graph.loadFailed` | Couldn't load the graph view |
| `workitems.graph.retry` | Retry |
| `workitems.graph.layingOut` | Laying out the graph… |
| `workitems.graph.progress` | {{completed}} of {{total}} done |
| `workitems.graph.more` | and {{count}} more |
| `workitems.graph.links.parent` | Parent |
| `workitems.graph.links.subItems` | Sub-items |
| `workitems.graph.links.blockedBy` | Blocked by |
| `workitems.graph.links.blocks` | Blocks |
| `workitems.graph.links.relatesTo` | Relates to |
| `workitems.graph.links.duplicates` | Duplicates |
| `workitems.graph.links.duplicatedBy` | Duplicated by |
| `workitems.graph.links.causedBy` | Caused by |
| `workitems.graph.links.causes` | Causes |
| `workitems.graph.legend.canStart` | Can start |
| `workitems.graph.legend.blocked` | Blocked |
| `workitems.graph.legend.readyToClose` | Ready to close |
| `workitems.graph.legend.standIn` | Outside these filters |
| `workitems.graph.legend.subItem` | Sub-item of |
| `workitems.graph.legend.blocks` | Blocks |
| `workitems.graph.legend.related` | Relates to, duplicates, caused by |

- [ ] **Step 1: Add the strings** to `en.json` only. Run `loom job run -d "i18n suite" -- nix develop -c sh -c 'cd web && npm test -- src/i18n/i18n.test.ts'`. Expected: FAIL, with the new keys reported missing in each of the eight locales.
- [ ] **Step 2: Translate the new keys** into ar, de, es, fr, ja, ko, pt and zh, keeping the `{{…}}` placeholders, and add the `SAME_VALUE_ALLOWED` entry. Run the same command. Expected: PASS.
- [ ] **Step 3: Move the boundary into `ChunkErrorBoundary`**, and point `MemoryGraphView` at it, keeping its two `memories.graph.*` strings.
- [ ] **Step 4: Write the canvas and the view**, to the two lists above.
- [ ] **Step 5: Add the `## A dashed node ring` section** to the Sigma guide.
- [ ] **Step 6: Check that it builds, with the canvas as its own chunk.** Run: `loom job run -d "web typecheck, lint, unit, build" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint && npm test && npm run build && ls dist/assets | grep -E "^WorkItemGraphCanvas-.*\.js$"'`. Expected: every step passes, and the last command prints one chunk name.
- [ ] **Step 7: Commit**

```bash
git add web/src/components/ui/ChunkErrorBoundary.tsx web/src/components/repositories/memories/MemoryGraphView.tsx web/src/components/workitems/graph/WorkItemGraphCanvas.tsx web/src/components/workitems/graph/WorkItemGraphView.tsx web/src/i18n/*.json web/src/i18n/i18n.test.ts docs/claude/sigma-v4-styles-and-headless-perf.md
git commit -m "[ADEVT-478] Web: the work item graph canvas and view"
```

### Task 9: Web: Graph on both items pages, proved end to end

**Files:**
- Modify: `web/src/components/workitems/ItemsPageHeader.tsx`
- Modify: `web/src/pages/WorkItemListPage.tsx`:
  - line 47, the `ViewMode` type;
  - line 169, the initial view parse;
  - lines 448–462, the queries;
  - lines 700–730, the two refresh buttons;
  - line 784, the render branches.
- Modify: `web/src/pages/GlobalItemsPage.tsx`:
  - line 97, the queries;
  - lines 250–259, the refresh button;
  - line 300, the render branches.
- Modify: `web/src/utils/globalItemsParams.ts`
- Test: `web/src/utils/globalItemsParams.test.ts`
- Modify: `web/src/api/savedSearches.ts:24`
- Create: `test/e2e/tests/workitems/graph-view.spec.ts`
- Modify: `web/CLAUDE.md`, `docs/ARCHITECTURE.md`

**Interfaces:**
- Consumes:
  - `useWorkItemGraph`, `graphLayoutKey` and the `enabled` options (Task 5);
  - `WorkItemGraphView` and `WorkItemGraphTestHandle` (Task 8);
  - `itemPath` (`web/src/utils/globalView.ts`) and `openInNewWindow` (`web/src/utils/middleClick.ts`).
- Produces:
  - `export type ItemsViewMode = 'list' | 'board' | 'graph'` and `export function parseItemsView(value: string | null): ItemsViewMode` in `globalItemsParams.ts`. `parseItemsView` maps `'board'` and `'graph'` to themselves and anything else to `'list'`. Both pages parse `view` with it.
  - `view_mode: 'list' | 'board' | 'graph'` in `savedSearches.ts`.
  - The header's local `ViewMode` and the project page's `ViewMode` widen the same way.

**Wiring decisions:**
- **Header:** a three-column toggle (`grid-cols-3`). The third button uses lucide's `Network` icon, `aria-pressed`, and `t('workitems.view.graph')`. Wrap every button label in `<span className="sr-only sm:not-sr-only">`, so the toggle collapses to icons at phone width and keeps its accessible names. Fix the borders and rounding for three buttons.
- **Project page:**
  - `useWorkItems(…, refreshInterval, viewMode !== 'graph')`.
  - Memoize `source = { kind: 'project', projectKey, filter: activeFilter }` and call `useWorkItemGraph(source, { enabled: viewMode === 'graph', refetchInterval: refreshInterval })`.
  - Both refresh buttons call and watch the graph query in Graph view.
  - When `viewMode === 'graph'`, render `<WorkItemGraphView query layoutKey={graphLayoutKey(source)} namespaceSlug={activeNamespace?.slug ?? 'default'} onOpen>` before the `isLoading` branch. `activeNamespace` comes from `useNamespaceContext()`.
  - `onOpen(node, newTab)`:
    1. `href` is `p('/projects/${projectKey}/items/${node.itemNumber}')` for a node that isn't a stand-in and is in this project; otherwise it is `itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)`.
    2. A new tab goes to `openInNewWindow(href)`.
    3. Otherwise, save `filterStorageKey`, as the board's `onItemClick` does, then `navigate(href)`.
- **Global page:**
  - `useGlobalItems(scope, itemFilter, { refetchInterval: refreshInterval, enabled: params.view !== 'graph' })` and the matching `useWorkItemGraph({ kind: 'global', scope, filter: itemFilter }, …)`.
  - The refresh button switches to the graph query the same way.
  - In Graph view, render `WorkItemGraphView` in place of the `isLoading`/`isError`/list/board block, with `namespaceSlug={activeSlug ?? 'default'}`.
  - `href` is always `itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)`.
  - A new tab goes to `openInNewWindow`; otherwise `navigate(href)`.

- [ ] **Step 1: Write the failing unit tests** in `globalItemsParams.test.ts`:
  - `reads view=graph`: `parseGlobalItemsParams(new URLSearchParams('view=graph')).view === 'graph'`
  - `writes view=graph`: `buildGlobalItemsParams({ ...parseGlobalItemsParams(new URLSearchParams()), view: 'graph' }).toString() === 'view=graph'`
  - `parses a view value`: `parseItemsView('board') === 'board'`, `parseItemsView('graph') === 'graph'`, `parseItemsView('grid') === 'list'` and `parseItemsView(null) === 'list'`

- [ ] **Step 2: Write the failing E2E spec** `test/e2e/tests/workitems/graph-view.spec.ts`.
  - Follow `test/e2e/tests/projects/memory-graph.spec.ts`: the `testUser` and `testProject` fixtures from `../../lib/fixtures`, and `api` from `../../lib/api`.
  - Reach the handle with `page.getByLabel('Work item graph').evaluate(el => el.workItemGraph…)`.
  - Mark an item done by walking open → in_progress → in_review → done, as `test/e2e/tests/workitems/children-progress.spec.ts:10-15` does.
  - Move the mouse to `viewportPoint` plus the canvas's bounding box to hover.
  - Every test waits for `ready()` first.

```ts
test.describe('include=relations', () => {
  // Proves the new SQL against Postgres (Go tests stop at the repository interface).
  test('returns a relation with its off-page end, and drops it once that end is deleted', ...)
  // a task relates_to a bug; GET /api/v1/default/projects/KEY/items?include=relations&type=task:
  //   relations has the edge; related_items[0] toMatchObject({ display_id, project_key, item_number,
  //   namespace_slug: 'default', type: 'bug', status_category: 'todo' }); data[0].status_category === 'todo'.
  //   api.deleteWorkItem(the bug) → the same GET returns relations [] and related_items [].
  test('leaves the response unchanged without include, and refuses another include', ...)
  // no 'relations' key without include; ?include=children → 400
})
test('Graph draws linked items with their states and hides unlinked ones', ...)
// blocker and blocked (created with relation_type 'blocked_by' on the blocked item), an epic with two sub-items
// both done, and a loner. ?view=graph: blocker canStart, blocked blocked, epic readyToClose, loner not visible,
// visibleNodeCount 5. Check "Unlinked items (1)" → loner visible, 6 visible, layoutCount still 1.
test('hovering shows the tooltip, and clicking opens the item', ...)
// hover the blocked node: role=tooltip has its display id, "Blocked", "Blocked by" and the blocker's display id;
// highlightedNodes() includes both. A middle-click opens a new page at the item URL (context.waitForEvent('page')).
// A click navigates to /d/projects/KEY/items/N.
test('Find moves to a match and shows a hidden unlinked item', ...)
// type the loner's display id, choose the option → loner visible, highlightedNodes() includes it
test('view=graph survives a reload, and a saved search made in Graph restores Graph', ...)
// reload keeps Graph pressed with the canvas ready; save the search through the UI as saved-searches.spec.ts's
// 'save current filters via UI' test does (Save current filters → name → Save Search), switch to List, apply the
// search → URL has view=graph and the canvas is ready
test('a filter that hides the parent draws it as a stand-in', ...)
// an epic with a task sub-item; ?view=graph&type=task → node(epic).standIn true and visible
test('a refresh merges changes without a new layout', ...)
// after ready: create a new relation to a fresh item and delete another linked item through the API, click
// the Refresh button (name 'Refresh', exact) → the new node appears, the deleted one is gone, layoutCount still 1
test('the global page draws items from two projects joined by a cross-project relation', ...)
// a second project (a unique key, as the testProject fixture makes one); X in project 1 blocks Y in project 2;
// /d/items?view=graph → node(X).canStart, node(Y).blocked, both visible
test('a canvas chunk that fails to load shows the error with Retry', ...)
// one linked pair, so the view loads the canvas; page.route('**/assets/WorkItemGraphCanvas-*.js', r => r.abort())
// → role=alert with "Couldn't load the graph view" and Retry; unroute, Retry → ready
test('the header fits at phone width with three views', ...)
// Review Focus 5: setViewportSize({ width: 375, height: 800 }) on /d/projects/KEY/items → document.documentElement.scrollWidth
// <= window.innerWidth; buttons named List, Board and Graph are visible
```

- [ ] **Step 3: Run them and check they fail.**
  - Unit: `loom job run -d "global params tests" -- nix develop -c sh -c 'cd web && npm test -- src/utils/globalItemsParams.test.ts'`. Expected: FAIL, because `parseItemsView` isn't exported.
  - E2E: use the per-spec stack from `docs/claude/e2e-one-spec-docker.md`, with `-p weaver-e2e-adevt478` and `/tmp/e2e-auth-adevt478`. Run it as `loom job run --mem 4 -d "graph-view spec" -- sh -c '<that procedure, ending with the spec run>'`. Expected: the UI tests FAIL, because there's no Graph button. The `include=relations` API tests already PASS, since Task 3 shipped the endpoint.
- [ ] **Step 4: Implement the wiring** to the decisions above.
- [ ] **Step 5: Run them and check they pass.**
  - Unit tests, typecheck and lint: `loom job run -d "web checks" -- nix develop -c sh -c 'cd web && npm test && npm run typecheck && npm run lint'`. Expected: PASS.
  - E2E: rebuild `web` and `playwright` in the same stack (`$C build web playwright && $C up -d --wait web`), then rerun the spec. Expected: every test PASSes. Fix the canvas or view (Task 8 files) where a test shows a fault.
- [ ] **Step 6: Update the docs:**
  - **`web/CLAUDE.md`:**
    - the Sigma styles rule's subject becomes "the memory graph's and the work item graph's Sigma styles";
    - the lazy-chunk rule's **Enforced** clause becomes "for the memory graph and work item graph canvases by `test/e2e/tests/projects/memory-graph.spec.ts` and `test/e2e/tests/workitems/graph-view.spec.ts`".
  - **`docs/ARCHITECTURE.md`**, the `### Work item graph` web paragraph:
    - the Graph view on both items pages, loaded page by page with `include=relations` up to 1,000 items;
    - the pure model in `web/src/utils/workItemGraph.ts`;
    - the lazy canvas, which shares the memory graph's layout worker;
    - one layout per load, and in-place merges on refetch.
  - Run `loom job run -d "docs lint" -- nix develop -c make lint-docs`. Expected: clean, with `web/CLAUDE.md` inside its budget.
- [ ] **Step 7: Commit**

```bash
git add web/src/components/workitems/ItemsPageHeader.tsx web/src/pages/WorkItemListPage.tsx web/src/pages/GlobalItemsPage.tsx web/src/utils/globalItemsParams.ts web/src/utils/globalItemsParams.test.ts web/src/api/savedSearches.ts test/e2e/tests/workitems/graph-view.spec.ts web/CLAUDE.md docs/ARCHITECTURE.md
git commit -m "[ADEVT-478] Web: a Graph view on the project and global items pages"
```

## Final verification (after the last task)

- `loom job run -d "make test" -- nix develop -c make test`. Expected: every target passes. `make test` runs `npm ci` in `web/`, so nothing may build the E2E images at the same time.
- `loom job submit --lock weaver-e2e --mem 4 -d "full e2e" -- nix develop -c make test-e2e`. Expected: the whole suite passes, including `memory-graph.spec.ts`, which proves the shared boundary and the layout change.
