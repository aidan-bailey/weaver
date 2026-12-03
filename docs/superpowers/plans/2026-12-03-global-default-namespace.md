# Global Default Namespace Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make `/d` a global view of items (list and board), milestones, repositories and agent sessions across every project the caller can reach, with the same pages per namespace, each row labelled with its namespace and project.

**Architecture:** Four new top-level read endpoints (`GET /api/v1/items`, `/milestones`, `/repositories`, `/agent-sessions`) each run two queries: `ProjectService.ResolveScope` (one SQL query for the caller's in-scope projects with their namespaces) and the list query with `project_id = ANY(scope)`. The web adds `/:namespace/{items,milestones,repositories,agents}` pages that call them with no namespace filter in `d` and `namespace=<slug>` elsewhere. MCP `list_work_items` uses the items endpoint when no project is given.

**Tech Stack:** Go 1.25 (chi, lib/pq, zerolog), Postgres, React + TanStack Query + i18next (Vite, Vitest), Playwright, Go MCP server (mark3labs/mcp-go).

**Spec:** `docs/superpowers/specs/2026-12-03-global-default-namespace-design.md`. Its "Amendments during planning" section wins over earlier text.

## Global Constraints

- Prefix every commit message with `[ADEVT-14]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Run Go and Node through `make` targets or `nix develop -c` (mise is absent on this machine); heavy commands go through `loom job run -d "<what>" -- <cmd>`.
- Stage by path only (`git add <paths>`), never `git add -A`/`.`/`commit -a`.
- No existing endpoint changes meaning: `/api/v1/{namespace}/...`, `GET /api/v1/projects`, and every MCP tool's behaviour when given a `project` stay as they are.
- Scope rule (spec decision 2): non-admins and admins with `hide_non_member_projects` on see projects where they have a `project_members` row with role `<> 'customer'`; admins with it off see every non-deleted project. Checked on every request; never cached.
- `namespace` and `project` query params only narrow the scope, never widen it; an unknown or out-of-scope slug yields nothing, never 404.
- Status filtering across projects is by category only: `todo`, `in_progress`, `done`, `cancelled`.
- Every soft-deletable table in new SQL is filtered with `deleted_at IS NULL` (in the `ON` clause on the right side of a `LEFT JOIN`).
- Serialize source repositories only through `toSourceRepoResponse` (`api/internal/handler/source_repo.go`).
- User-facing validation errors: `model.NewKeyedError(sentinel, "key", "message", params)`, keys added to `web/src/i18n/en.json` and every locale file in `web/src/i18n/`.
- Every UI string in `en.json` and every other locale; read with `useTranslation()`.
- Web links to an item: `/${toUrlSegment(namespace_slug)}/projects/${project_key}/items/${item_number}` (`toUrlSegment` from `web/src/utils/namespaceUrl.ts`; `default` → `d`).
- Unit tests in the web are for pure modules only, which must not import `@/api/client`.

## Review Focus

1. **A user removed from a project or namespace**, then loading `/d/items` again: that project's items vanish with no reload of the app. Pinned by the E2E in Task 12.
2. **Two namespaces holding the same project key** (`TF` in both): both projects' items appear, each with its own namespace badge and a link to the right namespace; the "New item" picker shows both and creates in the one chosen. Pinned by Task 1 (`project=TF` ambiguity), Task 8 (picker by ID) and Task 12.
3. **A customer-role project:** none of its items, milestones or sessions appear in any global list, even with `namespace=` naming its namespace. Pinned by Task 1 tests and Task 12.
4. **A paging cursor from page 1 reused after the filter changes**, or a malformed cursor: an invalid UUID gets 400, and a valid but foreign cursor never leaks rows outside the scope (the scope condition is always present). Pinned in Task 2's handler tests.
5. **A user in no project at all** (fresh account): every global endpoint returns an empty list with `has_more: false` and runs no list query. Pinned in Task 1 (`ResolveScope` returns an empty scope) and Task 2 (`ListAcross` short-circuits).

---

## File Structure

API (`api/`):
- `internal/model/scope.go` (create): `ScopedProject`, `ProjectScope`, `ScopeQuery`.
- `internal/repository/project.go` (modify): `ListScope` and its two query constants; `internal/repository/project_scope_test.go` (create): query-shape tests.
- `internal/service/project.go` (modify): `ProjectRepository` interface gains `ListScope`; `ResolveScope` method; `internal/service/project_scope_test.go` (create).
- `internal/model/workitem.go`, `internal/repository/workitem.go`, `internal/service/workitem.go` (modify): `ProjectIDs`, `StatusCategories`, `ListAcross`.
- `internal/repository/milestone.go`, `internal/service/milestone.go` (modify): `ListWithProgressAcross`, `ListAcross`.
- `internal/repository/source_repo.go`, `internal/service/source_repo.go` (modify): `ListAcross`.
- `internal/repository/loom_session.go`, `internal/service/agent_session.go` (modify): `ActiveAcross`, `ListActiveAcross`.
- `internal/handler/global.go` (create): `GlobalHandler` with `Items`, `Milestones`, `Repositories`, `AgentSessions`, and the shared scope/page parsing; `internal/handler/global_test.go` (create).
- `internal/handler/workitem.go` (modify): extract `parseWorkItemListFilter`; add `namespace_icon`, `namespace_color`, `project_name` to `workItemResponse`.
- `cmd/server/main.go` (modify): wire `GlobalHandler` and the four routes in the authenticated group, beside `r.Get("/projects", projects.List)`.

Web (`web/src/`):
- `api/global.ts` (create): `listGlobalItems`, `listGlobalMilestones`, `listGlobalRepositories`, `listGlobalAgentSessions` and their types.
- `hooks/useGlobal.ts` (create): TanStack hooks for the four.
- `utils/globalView.ts` + `utils/globalView.test.ts` (create): pure helpers.
- `components/NamespaceBadge.tsx` (create).
- `components/workitems/CategoryBoardView.tsx` (create).
- `pages/GlobalItemsPage.tsx`, `pages/GlobalMilestonesPage.tsx`, `pages/GlobalRepositoriesPage.tsx`, `pages/GlobalAgentsPage.tsx` (create).
- `App.tsx`, `utils/sidebarNav.ts`, `components/AppSidebar.tsx`, `utils/navigationCatalog.ts` (+ test), `pages/ProjectListPage.tsx`, `components/workitems/CreateWorkItemModal.tsx` (modify).
- `i18n/*.json` (modify).

MCP: `mcp/client.go`, `mcp/tools.go`, `mcp/tools_test.go` (modify).

E2E: `test/e2e/tests/navigation/global-view.spec.ts` (create).

Docs: `docs/ARCHITECTURE.md` (modify).

---

### Task 1: Project scope resolution

**Files:**
- Create: `api/internal/model/scope.go`
- Modify: `api/internal/repository/project.go`, `api/internal/service/project.go` (interface at line 21, method beside `List` at ~line 262)
- Create: `api/internal/repository/project_scope_test.go`, `api/internal/service/project_scope_test.go`
- Modify: every mock implementing `service.ProjectRepository` in `api/internal/service/*_test.go` and `api/internal/handler/*_test.go` (add a `ListScope` stub; compile errors list them)

**Interfaces:**
- Produces (in `model`):
  ```go
  type ScopedProject struct {
      ProjectID      uuid.UUID
      ProjectKey     string
      ProjectName    string
      NamespaceID    uuid.UUID
      NamespaceSlug  string
      NamespaceName  string
      NamespaceIcon  string // COALESCE(ns.icon, 'building2')
      NamespaceColor string // COALESCE(ns.color, 'slate')
      Role           string // caller's project role; "" for an admin who is not a member
  }
  // ProjectScope is built only by ProjectService.ResolveScope.
  type ProjectScope struct {
      Projects []ScopedProject
      AllProjects bool // admin without hide_non_member_projects
  }
  func (s *ProjectScope) IDs() []uuid.UUID
  func (s *ProjectScope) ByID() map[uuid.UUID]ScopedProject
  func (s *ProjectScope) NamespaceIDs() []uuid.UUID // distinct, from Projects
  type ScopeQuery struct {
      Namespaces []string // slugs; "default" = the default namespace
      Projects   []string // "<ns>/<KEY>" or bare "<KEY>"
  }
  ```
- Produces (repository): `func (r *ProjectRepository) ListScope(ctx context.Context, userID uuid.UUID, all bool) ([]model.ScopedProject, error)`
- Produces (service): `func (s *ProjectService) ResolveScope(ctx context.Context, info *model.AuthInfo, q model.ScopeQuery) (*model.ProjectScope, error)`; error key `project_ref_ambiguous` (sentinel `model.ErrValidation`; params `{"key": "<KEY>"}`).

- [ ] **Step 1: Write the failing query-shape test** in `api/internal/repository/project_scope_test.go`:

```go
func TestScopeQueries_Shape(t *testing.T) {
    for _, want := range []string{
        "JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1 AND pm.role <> 'customer'",
        "JOIN namespaces ns ON ns.id = p.namespace_id",
        "p.deleted_at IS NULL",
    } {
        if !strings.Contains(scopeMemberQuery, want) { t.Errorf("scopeMemberQuery lacks %q", want) }
    }
    for _, want := range []string{
        "LEFT JOIN project_members pm ON pm.project_id = p.id AND pm.user_id = $1",
        "p.deleted_at IS NULL",
    } {
        if !strings.Contains(scopeAllQuery, want) { t.Errorf("scopeAllQuery lacks %q", want) }
    }
    if strings.Contains(scopeAllQuery, "'customer'") { t.Error("scopeAllQuery must not exclude customers: admins see every project") }
}
```

- [ ] **Step 2: Write the failing service tests** in `api/internal/service/project_scope_test.go`, using the package's existing project-repo mock (extend it with `ListScope` returning a configured slice and recording `all`), and the user-settings mock that `adminHidesNonMemberProjects` reads:
  - `TestResolveScope_MemberUsesMemberQuery`: non-admin → `ListScope(all=false)`; result `AllProjects == false`.
  - `TestResolveScope_AdminWithoutHidePrefSeesAll`: admin, pref off → `all=true`, `AllProjects == true`.
  - `TestResolveScope_AdminWithHidePrefSeesMembersOnly`: admin, pref on → `all=false`.
  - `TestResolveScope_NamespaceFilterNarrows`: rows in `personal` and `default`; `Namespaces: ["personal"]` → only `personal` rows; `Namespaces: ["nope"]` → empty, no error.
  - `TestResolveScope_ProjectRefQualified`: rows `personal/TF`, `team/TF`; `Projects: ["team/TF"]` → only `team/TF`.
  - `TestResolveScope_BareKeyUniqueAccepted`: one `ADEVT` row; `Projects: ["ADEVT"]` → that row.
  - `TestResolveScope_BareKeyAmbiguousRejected`: two `TF` rows; `Projects: ["TF"]` → error with `errors.Is(err, model.ErrValidation)` and key `project_ref_ambiguous`.
  - `TestResolveScope_NoProjectsEmpty`: repo returns none → non-nil scope, `len(Projects) == 0`, no error.

- [ ] **Step 3: Run both test files to see them fail**

Run: `loom job run -d "scope tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -run "TestScopeQueries|TestResolveScope" -v'`
Expected: FAIL (undefined `scopeMemberQuery`, `ResolveScope`).

- [ ] **Step 4: Implement** `model/scope.go`; `scopeMemberQuery` / `scopeAllQuery` constants and `ListScope` in `repository/project.go` (select the `ScopedProject` columns, `ORDER BY ns.slug, p.key`; `COALESCE(pm.role, '')` in the all-query); add `ListScope` to the `ProjectRepository` interface; `ResolveScope` picks `all` exactly as `List` does (`info.GlobalRole == model.RoleAdmin && !s.adminHidesNonMemberProjects(ctx, info.UserID)`), then narrows in Go by `Namespaces` (match `NamespaceSlug`) and `Projects` (a ref containing `/` matches slug and key; a bare key matches key, and more than one match is the ambiguity error). Wrap repository errors (`fmt.Errorf("resolving project scope: %w", err)`). `projects.namespace_id` is nullable but backfilled at startup (`backfillProjects`), so the inner join to `namespaces` drops nothing in practice. Add the `project_ref_ambiguous` error key to `web/src/i18n/en.json` and every locale. Add `ListScope` stubs to every other mock the compiler names.

- [ ] **Step 5: Run the tests to see them pass**, then the whole API suite to catch mocks: `loom job run -d "api tests" -- make test-api`. Expected: PASS.

- [ ] **Step 6: Commit**

```bash
git add api/internal/model/scope.go api/internal/repository/project.go api/internal/repository/project_scope_test.go api/internal/service/project.go api/internal/service/project_scope_test.go web/src/i18n/ <each mock file you changed>
git commit -m "[ADEVT-14] Resolve the caller's project scope across namespaces"
```

---

### Task 2: `GET /api/v1/items`

**Files:**
- Modify: `api/internal/model/workitem.go:176-206` (`WorkItemFilter`), `api/internal/repository/workitem.go:110-246` (`buildWorkItemListFilter`), `api/internal/service/workitem.go` (beside `List`, ~line 671), `api/internal/handler/workitem.go` (`List` at 258; `workItemResponse` at 62)
- Create: `api/internal/handler/global.go`, `api/internal/handler/global_test.go`
- Create: `api/internal/repository/workitem_scope_test.go` (query shape)
- Modify: `api/cmd/server/main.go`; mocks implementing `service.WorkItemRepository` (stub `CategoriesFor`) (authenticated group, beside `r.Get("/projects", projects.List)` at ~601)

**Interfaces:**
- Consumes: `ProjectService.ResolveScope`, `model.ProjectScope` (Task 1).
- Produces:
  - `model.WorkItem` gains `StatusCategory string` (not scanned by existing queries; set only by `ListAcross`), and `WorkItemRepository` gains `CategoriesFor(ctx context.Context, itemIDs []uuid.UUID) (map[uuid.UUID]string, error)` (`SELECT work_item_id, category FROM work_item_categories WHERE work_item_id = ANY($1)`); `workItemResponse` gains `StatusCategory string \`json:"status_category,omitempty"\`` filled from it in `toWorkItemResponse` (empty, so omitted, on per-project lists).
  - `WorkItemFilter` fields `ProjectIDs []uuid.UUID` (when non-empty, replaces the single `project_id = ?` with `project_id = ANY(?)`) and `StatusCategories []string`.
  - `func (s *WorkItemService) ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, filter *model.WorkItemFilter) (*model.WorkItemList, error)`
  - `func parseWorkItemListFilter(q url.Values) (*model.WorkItemFilter, string)` in `handler/workitem.go` — returns the filter, or a non-empty 400 message (the exact messages the inline code uses today). Covers every param `List` parses today, including the deprecated `assignee`/`milestone` handling and its warning log (pass `ctx` if the log needs it: `parseWorkItemListFilter(ctx context.Context, q url.Values)`).
  - `type GlobalHandler struct` and `func NewGlobalHandler(projects *service.ProjectService, items *service.WorkItemService, milestones *service.MilestoneService, repos *service.SourceRepoService, agents *service.AgentSessionService, baseURL string) *GlobalHandler` (Tasks 3-5 add their methods; pass all services now).
  - `func (h *GlobalHandler) Items(w http.ResponseWriter, r *http.Request)`
  - `func parseScopeQuery(q url.Values) model.ScopeQuery` (splits `namespace` and `project` on commas, trims, drops empties) — reused by Tasks 3-5.
  - `workItemResponse` gains `NamespaceIcon string \`json:"namespace_icon,omitempty"\``, `NamespaceColor string \`json:"namespace_color,omitempty"\``, `ProjectName string \`json:"project_name,omitempty"\``.
  - Response: `{"data": [workItemResponse...], "meta": {"cursor", "has_more", "total"}}`, same as the per-project list.

- [ ] **Step 1: Write the failing query-shape test** `TestBuildWorkItemListFilter_ProjectIDsAndCategories` in `api/internal/repository/workitem_scope_test.go`: build with `ProjectIDs: []uuid.UUID{a, b}` and `StatusCategories: []string{"todo","in_progress"}`; assert `qb.whereClause()` contains `project_id = ANY(` and not `project_id = $`, and contains `EXISTS (SELECT 1 FROM work_item_categories sc` and `sc.category = ANY(`. A second case with no `ProjectIDs` still contains `project_id = $1` (per-project path unchanged).

- [ ] **Step 2: Write the failing handler tests** in `api/internal/handler/global_test.go`, wiring a chi router with `r.Get("/api/v1/items", h.Items)` and real services over the handler package's existing mocks (`mockWorkItemRepo` records `lastFilter` and `lastProjectID`; extend the project mock's `ListScope`). Auth info is put in the request context the way `workitem_test.go` does.
  - `TestGlobalItems_ListsAcrossNamespacesWithLabels`: scope rows `personal/ADEVT` and `team/TF`; repo returns one item in each → 200; each row's `namespace_slug`, `namespace_name`, `namespace_icon`, `namespace_color`, `project_key`, `project_name` match its project, and `url` contains `/team/projects/TF/items/`; `lastFilter.ProjectIDs` holds both project IDs.
  - `TestGlobalItems_NamespaceParamNarrows`: `?namespace=team` → `lastFilter.ProjectIDs == [teamTF]`.
  - `TestGlobalItems_EmptyScopeSkipsQuery`: no scope rows → 200, `data == []`, `meta.has_more == false`, repo `List` never called.
  - `TestGlobalItems_StatusCategoryParsed`: `?status_category=todo,done` → `lastFilter.StatusCategories == ["todo","done"]`.
  - `TestGlobalItems_InvalidStatusCategory400`: `?status_category=open` → 400.
  - `TestGlobalItems_StatusByNameRejected`: `?status=open` → 400 with a message naming `status_category`.
  - `TestGlobalItems_ParentDisplayIDRejected`: `?parent=TF-1` → 400; `?parent=none` → 200.
  - `TestGlobalItems_InvalidCursor400`: `?cursor=nope` → 400.
  - `TestGlobalItems_AmbiguousProjectRef400`: two `TF` rows, `?project=TF` → 400 with `error_key` `project_ref_ambiguous`.
  - `TestGlobalItems_StatusCategoryInRows`: the mock's `CategoriesFor` maps one item to `in_progress` → that row's `status_category == "in_progress"`.
  - `TestGlobalItems_AssigneeMeResolved`: `?assignees=me` → `lastFilter.AssigneeIDs` contains the caller.
  - `TestGlobalItems_Unauthenticated401`.
  - And the existing per-project `List` tests in `handler/workitem_test.go` keep passing unchanged (the extraction must not change them).

- [ ] **Step 3: Run to see them fail**

Run: `loom job run -d "global items tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/handler/ -run "TestBuildWorkItemListFilter_ProjectIDs|TestGlobalItems" -v'`
Expected: FAIL (undefined fields / handler).

- [ ] **Step 4: Implement.**
  - Repository: in `buildWorkItemListFilter`, `ProjectIDs` non-empty → `qb.add("project_id = ANY(?)", pq.Array(filter.ProjectIDs))` in place of the single-project condition; `StatusCategories` → `qb.add("EXISTS (SELECT 1 FROM work_item_categories sc WHERE sc.work_item_id = wi.id AND sc.category = ANY(?))", pq.Array(...))`.
  - Service `ListAcross`: empty scope → `&model.WorkItemList{Items: []model.WorkItem{}}` without calling the repo; copy the filter, set `ProjectIDs = scope.IDs()`, resolve `AssigneeMe`, sanitize limit/sort/order exactly as `List` does (extract that sanitizing into a helper both call), call `s.items.List(ctx, uuid.Nil, &effective)`, then `CategoriesFor` on the page's IDs (set each `StatusCategory`), `attachRepoSummaries` and `enrichWorkItemsWithHierarchy`. No hierarchy filter and no SLA (amendment 4).
  - Handler: move `List`'s parsing into `parseWorkItemListFilter` and call it from `List`; `Items` parses with it, rejects `filter.Statuses` non-empty and `filter.ParentDisplayID != ""` with 400, parses `status_category` (each value must be one of the four; else 400 `"invalid status_category parameter"`), calls `ResolveScope(parseScopeQuery(q))` (errors through `writeErrorFromService`), `ListAcross`, then builds each row with `toWorkItemResponse(item, sp.ProjectKey, h.baseURL, sp.NamespaceSlug)` and sets the namespace and project fields from `scope.ByID()[item.ProjectID]`.
  - Wire `globalHandler := handler.NewGlobalHandler(...)` and `r.Get("/items", globalHandler.Items)` in the authenticated group of `api/cmd/server/main.go`.

- [ ] **Step 5: Run the tests to see them pass**, then `loom job run -d "api tests" -- make test-api`. Expected: PASS, handler package coverage ≥ 80%.

- [ ] **Step 6: Commit**

```bash
git add api/internal/model/workitem.go api/internal/repository/workitem.go api/internal/repository/workitem_scope_test.go api/internal/service/workitem.go api/internal/handler/workitem.go api/internal/handler/global.go api/internal/handler/global_test.go api/cmd/server/main.go
git commit -m "[ADEVT-14] List work items across the caller's projects"
```

---

### Task 3: `GET /api/v1/milestones`

**Files:**
- Modify: `api/internal/repository/milestone.go` (beside `ListWithProgress`, line 126), `api/internal/service/milestone.go` (`MilestoneRepository` interface line 16; method beside `List` line 136), `api/internal/handler/global.go`, `api/internal/handler/global_test.go`, `api/cmd/server/main.go`
- Create: `api/internal/repository/milestone_scope_test.go`
- Modify: mocks implementing `service.MilestoneRepository` (stub the new method)

**Interfaces:**
- Consumes: `ResolveScope`, `parseScopeQuery`, `GlobalHandler` (Tasks 1-2).
- Produces:
  - `type MilestonePage struct { Status string; Cursor *uuid.UUID; Limit int }` in `model/milestone.go` (`Status`: `""`, `open` or `closed`, matching `Milestone.Status` values; `Limit` default 50, max 100).
  - `func (r *MilestoneRepository) ListWithProgressAcross(ctx context.Context, projectIDs []uuid.UUID, page model.MilestonePage) ([]model.MilestoneWithProgress, bool, error)` — returns rows and `hasMore`; ordered `COALESCE(m.due_date, '9999-12-31'::date), m.id`; cursor is keyset on that tuple via the cursor milestone's values.
  - `func (s *MilestoneService) ListAcross(ctx context.Context, scope *model.ProjectScope, page model.MilestonePage) ([]model.MilestoneWithProgress, bool, error)` (empty scope → empty, no repo call).
  - `func (h *GlobalHandler) Milestones(w http.ResponseWriter, r *http.Request)`: params `namespace`, `project`, `status`, `cursor`, `limit`. Response `{"data": [...], "meta": {"cursor", "has_more"}}`; each row is the existing milestone JSON plus flat `namespace_slug`, `namespace_name`, `namespace_icon`, `namespace_color`, `project_key`, `project_name`.

- [ ] **Step 1: Write the failing query-shape test** `TestMilestonesAcrossQuery_Shape`: the query constant contains `m.project_id = ANY($1)`, `ORDER BY COALESCE(m.due_date, '9999-12-31'::date), m.id`, and the progress counts come from the same subquery/columns `ListWithProgress` uses (assert one distinctive fragment of it).
- [ ] **Step 2: Write the failing handler tests** in `global_test.go`: `TestGlobalMilestones_LabelsAndScope` (two namespaces, rows labelled, repo got both project IDs), `TestGlobalMilestones_StatusFilter` (`?status=closed` reaches the repo), `TestGlobalMilestones_InvalidStatus400` (`?status=bogus`), `TestGlobalMilestones_EmptyScope` (200, `[]`, repo not called), `TestGlobalMilestones_NamespaceNarrows`.
- [ ] **Step 3: Run to see them fail** (`go test ./internal/repository/ ./internal/handler/ -run "MilestonesAcross|GlobalMilestones"` via `loom job run`). Expected: FAIL.
- [ ] **Step 4: Implement** the repository method, the interface addition and stubs, the service method, the handler, and `r.Get("/milestones", globalHandler.Milestones)`.
- [ ] **Step 5: Run the tests, then `make test-api`** via `loom job run`. Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-14] List milestones across the caller's projects` (stage the files above by path).

---

### Task 4: `GET /api/v1/repositories`

**Files:**
- Modify: `api/internal/repository/source_repo.go`, `api/internal/service/source_repo.go` (`SourceRepoRepository` interface line 17, `SourceRepoNamespaceMembers` line 41; method beside `ListNamespaceRepos` line 174), `api/internal/handler/global.go`, `api/internal/handler/global_test.go`, `api/cmd/server/main.go`
- Create: `api/internal/repository/source_repo_scope_test.go`

**Interfaces:**
- Consumes: Tasks 1-2.
- Produces:
  - `type ScopedSourceRepo struct { Repo SourceRepo; NamespaceSlug, NamespaceName, NamespaceIcon, NamespaceColor string; LinkedProjectIDs []uuid.UUID }` in `model`.
  - `func (r *SourceRepoRepository) ListAcross(ctx context.Context, catalogNamespaceIDs, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error)` — non-deleted repos whose `namespace_id = ANY(catalogNamespaceIDs)` **or** linked through `project_source_repositories` to `project_id = ANY(projectIDs)`, distinct by repo ID, `LinkedProjectIDs` limited to `projectIDs`, ordered `ns.slug, sr.name, sr.id`, keyset cursor on that tuple.
  - `func (s *SourceRepoService) ListAcross(ctx context.Context, info *model.AuthInfo, scope *model.ProjectScope, namespaceFilter []string, cursor *uuid.UUID, limit int) ([]model.ScopedSourceRepo, bool, error)`. Catalog namespaces: if `scope.AllProjects`, every namespace (pass the IDs of all namespaces; add the lookup the service needs to its namespace interface); otherwise the namespaces where the caller has a `namespace_members` row. Both narrowed by `namespaceFilter` slugs when given. For repositories only, a namespace the caller is a member of contributes its catalog even with no project in scope (spec "Calls settled").
  - `func (h *GlobalHandler) Repositories(w http.ResponseWriter, r *http.Request)`: params `namespace`, `project`, `cursor`, `limit`. Each row is `toSourceRepoResponse(&row.Repo)` embedded with flat `namespace_slug`, `namespace_name`, `namespace_icon`, `namespace_color` and `projects: [{"namespace_slug","project_key","project_name"}]` from `scope.ByID()`.

- [ ] **Step 1: Write the failing query-shape test** `TestSourceReposAcrossQuery_Shape`: contains `sr.deleted_at IS NULL`, `sr.namespace_id = ANY($1)`, `psr.project_id = ANY($2)`, and `ORDER BY ns.slug, sr.name, sr.id`.
- [ ] **Step 2: Write the failing handler tests:** `TestGlobalRepositories_CatalogOfMemberNamespace` (caller is a namespace member of `team` with no project there; `?namespace=team` → team's catalog row), `TestGlobalRepositories_LinkedRepoOfNonMemberNamespace` (repo in a namespace the caller isn't a member of, linked to a project in scope → listed, `projects` names that project), `TestGlobalRepositories_NoTokenInResponse` (the JSON has no `token` or `token_enc` key), `TestGlobalRepositories_EmptyScopeNoMembership` (200, `[]`).
- [ ] **Step 3: Run to see them fail.**
- [ ] **Step 4: Implement** repository, interfaces and stubs, service, handler, `r.Get("/repositories", globalHandler.Repositories)`.
- [ ] **Step 5: Run the tests, then `make test-api`.** Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-14] List repositories across the caller's namespaces and projects`.

---

### Task 5: `GET /api/v1/agent-sessions`

**Files:**
- Modify: `api/internal/repository/loom_session.go` (beside `activeForProjectQuery`), `api/internal/repository/loom_session_test.go`, `api/internal/service/agent_session.go` (`AgentSessionRepository` interface line 37; method beside `ListActiveForProject` line 554), `api/internal/handler/global.go`, `api/internal/handler/global_test.go`, `api/cmd/server/main.go`

**Interfaces:**
- Consumes: Tasks 1-2; `toActiveAgentSessionResponse` (`handler/agent_session.go`).
- Produces:
  - `func (r *LoomSessionRepository) ActiveAcross(ctx context.Context, projectIDs []uuid.UUID, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)` — same shape as `activeForProjectQuery` with `w.project_id = ANY($1)`, plus `w.project_id` selected so rows map back to the scope (add `ProjectID uuid.UUID` to `model.ActiveLoomSession`); ordered `ls.created_at DESC, ls.id DESC`, keyset cursor.
  - `func (s *AgentSessionService) ListActiveAcross(ctx context.Context, scope *model.ProjectScope, cursor *uuid.UUID, limit int) ([]model.ActiveLoomSession, bool, error)` — when `!s.Enabled()`, returns an empty list (the Agents pages are hidden then); empty scope → empty, no repo call.
  - `func (h *GlobalHandler) AgentSessions(w http.ResponseWriter, r *http.Request)`: params `namespace`, `project`, `cursor`, `limit`; each row is `toActiveAgentSessionResponse` plus flat namespace fields, `project_key`, `project_name`, and `display_id` (`<KEY>-<item_number>`).

- [ ] **Step 1: Write the failing query-shape test** `TestActiveAcrossQuery_Shape` in `loom_session_test.go`: contains `ls.ended_at IS NULL`, `w.project_id = ANY($1)`, `w.deleted_at IS NULL`, `LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id AND sr.deleted_at IS NULL`, `ORDER BY ls.created_at DESC, ls.id DESC`.
- [ ] **Step 2: Write the failing handler tests:** `TestGlobalAgentSessions_LabelsAndDisplayID`, `TestGlobalAgentSessions_LoomDisabledEmpty`, `TestGlobalAgentSessions_EmptyScope`.
- [ ] **Step 3: Run to see them fail.**
- [ ] **Step 4: Implement** and wire `r.Get("/agent-sessions", globalHandler.AgentSessions)`.
- [ ] **Step 5: Run the tests, then `make test-api`.** Expected: PASS.
- [ ] **Step 6: Commit** `[ADEVT-14] List active agent sessions across the caller's projects`.

---

### Task 6: Web API client, hooks and pure helpers

**Files:**
- Create: `web/src/api/global.ts`, `web/src/hooks/useGlobal.ts`, `web/src/utils/globalView.ts`, `web/src/utils/globalView.test.ts`

**Interfaces:**
- Consumes: the four endpoints (Tasks 2-5).
- Produces:
  - `api/global.ts`: `interface GlobalScope { namespace?: string[]; project?: string[] }`; `interface GlobalItemFilter extends Omit<WorkItemFilter, 'status'> { status_category?: StatusCategory[] }`; `GlobalWorkItem = WorkItem & { namespace_slug: string; namespace_name: string; namespace_icon: string; namespace_color: string; project_name: string }`; similarly `GlobalMilestone`, `GlobalRepo`, `GlobalAgentSession`; `listGlobalItems(scope, filter)`, `listGlobalMilestones(scope, {status?, cursor?})`, `listGlobalRepositories(scope, {cursor?})`, `listGlobalAgentSessions(scope, {cursor?})`, each `GET` on `/items` etc. **without** `nsPrefix()`, returning `{ data, meta }`. Reuse `listWorkItems`'s param building (extract it into an exported `workItemFilterParams(filter): URLSearchParams` in `api/workitems.ts`).
  - `hooks/useGlobal.ts`: `useGlobalItems(scope, filter)`, `useGlobalMilestones(scope, status)`, `useGlobalRepositories(scope)`, `useGlobalAgentSessions(scope, enabled)`; query keys start with `['global', ...]`.
  - `utils/globalView.ts` (no `@/api/client` import):
    - `type StatusCategory = 'todo' | 'in_progress' | 'done' | 'cancelled'`; `STATUS_CATEGORIES: StatusCategory[]` in that order.
    - `scopeForNamespace(slug: string | null): { namespace?: string[] }` — `null` or `'default'` → `{}`; otherwise `{ namespace: [slug] }`.
    - `itemPath(namespaceSlug: string, projectKey: string, itemNumber: number): string` and `projectPath(namespaceSlug, projectKey)`.
    - `groupByNamespace<T extends { namespace_slug?: string }>(rows: T[]): { slug: string; rows: T[] }[]` — default namespace group first, then by slug.
    - `groupByCategory<T extends { status_category?: string }>(items: T[]): Record<StatusCategory, T[]>` — an item with an empty or unknown category goes to `todo`.

- [ ] **Step 1: Write the failing tests** in `utils/globalView.test.ts`: `scopeForNamespace(null)` and `('default')` → `{}`, `('personal')` → `{ namespace: ['personal'] }`; `itemPath('default','TF',3) === '/d/projects/TF/items/3'`, `itemPath('team','TF',3) === '/team/projects/TF/items/3'`; `groupByNamespace` puts `default` first and keeps two `TF` projects in separate groups; `groupByCategory` buckets all four and sends `''` to `todo`.
- [ ] **Step 2: Run to see them fail:** `loom job run -d "web unit" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/globalView.test.ts'`. Expected: FAIL.
- [ ] **Step 3: Implement** the three modules; `GlobalWorkItem` adds `status_category: string` (sent only by the global endpoint, Task 2).
- [ ] **Step 4: Run the tests to see them pass.**
- [ ] **Step 5: Commit** `[ADEVT-14] Add the web client for the global endpoints`.

---

### Task 7: Routes, sidebar section and command palette

**Files:**
- Modify: `web/src/App.tsx:49-53`, `web/src/utils/sidebarNav.ts`, `web/src/components/AppSidebar.tsx`, `web/src/utils/navigationCatalog.ts`, `web/src/utils/navigationCatalog.test.ts`, `web/src/i18n/*.json`
- Create: `web/src/pages/GlobalItemsPage.tsx`, `GlobalMilestonesPage.tsx`, `GlobalRepositoriesPage.tsx`, `GlobalAgentsPage.tsx`, each rendering only its translated heading for now; Tasks 9-10 give them their content.

**Interfaces:**
- Produces:
  - `namespaceNavItems(t: Translate, nsBase: string, agentsEnabled = false): SidebarNavItem[]` in `sidebarNav.ts` → `${nsBase}/items` (ClipboardList, `sidebar.items`), `${nsBase}/milestones` (Target), `${nsBase}/repositories` (FolderGit2), and `${nsBase}/agents` (Bot) only when `agentsEnabled`. Hidden for `isCustomerOnly` users.
  - Routes under `/:namespace`: `items` → `GlobalItemsPage`, `milestones` → `GlobalMilestonesPage`, `repositories` → `GlobalRepositoriesPage`, `agents` → `GlobalAgentsPage`.
  - Sidebar: a section rendered above the project section, headed `sidebar.allNamespaces` ("All namespaces") in `d` and the active namespace's display name elsewhere.
  - i18n keys: `sidebar.allNamespaces`, `global.items.title`, `global.milestones.title`, `global.repositories.title`, `global.agents.title`, `global.namespaceFilter`, `global.categories.todo|in_progress|done|cancelled`, `global.empty`, plus any the pages add.

- [ ] **Step 1: Write the failing catalog test** in `navigationCatalog.test.ts`: the catalog built for a non-customer user in namespace `d` contains entries to `/d/items`, `/d/milestones`, `/d/repositories`; for a customer-only user it contains none of them; `/d/agents` only when agents are enabled.
- [ ] **Step 2: Run to see it fail** (`npx vitest run src/utils/navigationCatalog.test.ts` via `loom job run`).
- [ ] **Step 3: Implement** the builder, wire it into the catalog, the sidebar section, the routes and the strings in every locale.
- [ ] **Step 4: Run `make test-web`** via `loom job run` (lint, Vitest incl. i18n completeness, typecheck, build). Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-14] Route and link the namespace-level pages`.

---

### Task 8: "New item" picker selects by project, limited per namespace

**Files:**
- Modify: `web/src/components/workitems/CreateWorkItemModal.tsx`, its callers if the prop rename touches them, `web/src/i18n/*.json`

**Interfaces:**
- Produces: `CreateWorkItemModalProps` gains `namespaceSlug?: string` (limits the picker to that namespace's projects). Internally the selection is held as the project's `id`, not its `key`; `lockedProjectKey` keeps its meaning (callers inside a project resolve it within the active namespace). The picker groups options by namespace (`groupByNamespace`) and labels each `Namespace name / KEY — Project name`. Projects whose `member_role` is `customer` stay excluded (existing `CREATABLE_ROLES`).

- [ ] **Step 1:** Implement; keep `useLastProjectKey` as the initial selection only when it matches exactly one creatable project.
- [ ] **Step 2:** Run `make test-web`. Expected: PASS.
- [ ] **Step 3:** Commit `[ADEVT-14] Pick the new item's project by ID, grouped by namespace`.

---

### Task 9: Global Items page (list and category board)

**Files:**
- Modify: `web/src/pages/GlobalItemsPage.tsx`
- Create: `web/src/components/NamespaceBadge.tsx`, `web/src/components/workitems/CategoryBoardView.tsx`
- Modify: `web/src/i18n/*.json`

**Interfaces:**
- Consumes: `useGlobalItems`, `useGlobalMilestones`, `useGlobalRepositories`, `scopeForNamespace`, `itemPath`, `groupByCategory`, `STATUS_CATEGORIES` (Task 6); `WorkItemFilters` (`web/src/components/workitems/WorkItemFilters.tsx`); `useNamespaceContext` for the active slug and the namespace list; `NamespaceIcon`.
- Produces:
  - `NamespaceBadge({ slug, name, icon, color, displayId }: {...})` — namespace icon and name, then the display ID (`personal · ADEVT-14`).
  - `CategoryBoardView({ items, onItemClick }: { items: GlobalWorkItem[]; onItemClick: (item: GlobalWorkItem) => void })` — four columns from `STATUS_CATEGORIES` with translated headers and counts; each card shows `NamespaceBadge`, title, real `status` name and priority; no drag and drop.
- Page behaviour:
  - `?view=board` toggles board vs list, as `WorkItemListPage` does; filter state lives in the URL (`namespace`, `status_category`, `type`, `priority`, `assignees`, `label`, `milestones`, `repositories`, `q`, `sort`, `order`).
  - Status filter: pass `WorkItemFilters` four pseudo-statuses `{ name: <category>, display_name: t('global.categories.<category>'), category: <category> }` and map its `status` selection to `status_category` when calling the API.
  - Namespace filter (multi-select of `namespaces` from `useNamespaceContext`) shown only in `d`, passed as `leadingContent`; in another namespace the scope is fixed by `scopeForNamespace`.
  - Milestone and repository filter options come from `useGlobalMilestones(scope)` / `useGlobalRepositories(scope)`; assignee options are "me" and "unassigned" (no `members`).
  - List rows: `NamespaceBadge`, title, status, priority, assignee, updated; clicking navigates to `itemPath(...)`; middle-click opens it in a new tab (`middleClickProps`).
  - "Load more" uses `meta.cursor` / `has_more`.
  - "New item" opens `CreateWorkItemModal` (Task 8's `namespaceSlug` prop) with `namespaceSlug` set outside `d`.

- [ ] **Step 1:** Implement `NamespaceBadge` and `CategoryBoardView`, then the page.
- [ ] **Step 2:** Run `make test-web` via `loom job run`. Expected: PASS.
- [ ] **Step 3:** Commit `[ADEVT-14] Add the global items list and category board`.

(Functional coverage for this page is the E2E in Task 12; the pure parts are tested in Task 6.)

---

### Task 10: Global Milestones, Repositories and Agents pages; grouped `/d/projects`

**Files:**
- Modify: `web/src/pages/GlobalMilestonesPage.tsx`, `GlobalRepositoriesPage.tsx`, `GlobalAgentsPage.tsx`, `web/src/pages/ProjectListPage.tsx`, `web/src/i18n/*.json`

**Interfaces:**
- Consumes: Task 6 hooks and helpers, `NamespaceBadge` (Task 9), `useAllProjects` (`web/src/hooks/useProjects.ts`), `useLoomSettings`.
- Behaviour:
  - Milestones: open/closed toggle (`status`), rows grouped by namespace with project name, due date and the progress bar the per-project page uses; a row links to `/${toUrlSegment(ns)}/projects/${key}/milestones/${id}`.
  - Repositories: rows with `NamespaceBadge` (no display ID), name, description, and the linked projects as links to each project's repositories page; no write actions.
  - Agents: active sessions with the item's `NamespaceBadge` + display ID linking to `itemPath(...)`, status, repository and started time; the page is reachable only when loom is enabled (route renders the empty state otherwise).
  - `ProjectListPage` in `d`: uses `useAllProjects()` and renders one section per namespace (`groupByNamespace`, heading with `NamespaceIcon` and name); project cards link to `projectPath(ns, key)`. In other namespaces it is unchanged. The "New Project" modal preselects the default namespace in `d` (existing picker).
  - Each page has the namespace filter in `d` only, the same as Items.

- [ ] **Step 1:** Implement the three pages and the `ProjectListPage` change.
- [ ] **Step 2:** Run `make test-web`. Expected: PASS.
- [ ] **Step 3:** Commit `[ADEVT-14] Add the global milestones, repositories and agents pages`.

---

### Task 11: MCP `list_work_items` across projects

**Files:**
- Modify: `mcp/client.go` (`ListWorkItemsParams` line 359, `ListWorkItems` line 375), `mcp/tools.go` (tool at line 128 and `handleListWorkItems`), `mcp/tools_test.go`

**Interfaces:**
- Produces: `project` loses `mcp.Required()`; new `status_category` array argument (values `todo`, `in_progress`, `done`, `cancelled`); `ListWorkItemsParams` gains `StatusCategories []string` and `Namespace string`; with `Project == ""` the client calls `GET /api/v1/items` (no namespace prefix), adding `namespace=<activeNamespace>` unless it is `""` or `"default"`. Without a project, `status` or `parent` returns a tool error: `"status and parent need a project; use status_category to filter across projects"`. Each output row includes the namespace slug and display ID. The tool description says that omitting `project` lists across every project the user can reach (limited to the active namespace unless it is default).

- [ ] **Step 1: Write the failing tests** in `tools_test.go` with `useServer`:
  - `TestListWorkItems_NoProjectCallsGlobalEndpoint`: active namespace `default` → request path `/api/v1/items`, no `namespace` param; output contains `team` and `TF-1`.
  - `TestListWorkItems_NoProjectPassesActiveNamespace`: active namespace `personal` → `namespace=personal`.
  - `TestListWorkItems_NoProjectStatusRejected`: `status: ["open"]`, no project → error result naming `status_category`, no request sent.
  - `TestListWorkItems_StatusCategoryPassed`: `status_category: ["in_progress"]` → `status_category=in_progress`.
  - `TestListWorkItems_WithProjectUnchanged`: `project: "TF"` → path `/api/v1/<ns>/projects/TF/items` as before.
- [ ] **Step 2: Run to see them fail:** `loom job run -d "mcp tests" -- make test-mcp`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run `make test-mcp` and `make test-api`.** Expected: PASS.
- [ ] **Step 5: Commit** `[ADEVT-14] List work items across projects from MCP`.

---

### Task 12: E2E spec for the global view

**Files:**
- Create: `test/e2e/tests/navigation/global-view.spec.ts`
- Modify: `test/e2e/lib/api.ts` only if a helper is missing (e.g. removing a project member)

**Interfaces:**
- Consumes: `createNamespace`, `addNamespaceMember`, `createProject(request, token, key, name, namespace)`, `createWorkItem`, `addMember`/`addMemberInNamespace` from `test/e2e/lib/api.ts`; the `testUser` fixture; enable namespaces the way `test/e2e/tests/projects/namespace-frontend.spec.ts` does (do not disable them: only `namespace-toggle` specs may).

Tests (unique slugs/keys per run; same project key `G<rand>` in two namespaces):
- [ ] **Step 1: Write** `test('lists items from every namespace with badges and real links')`: user owns projects `KEY` in namespace A and `KEY` in namespace B, one item each; visit `/d/items`; both rows visible with namespace A's and B's names; clicking B's row lands on `/<B>/projects/<KEY>/items/1`.
- [ ] **Step 2: Write** `test('namespace filter and namespace page narrow the list')`: filtering to A in `/d/items` shows only A's item; `/<A>/items` shows only A's item and no namespace filter.
- [ ] **Step 3: Write** `test('board view groups by status category')`: `/d/items?view=board` shows the To do column holding both items.
- [ ] **Step 4: Write** `test('removal hides a project on the next load')`: a second user is a member of A's and B's projects; as that user B's item is visible; remove them from B's project via the API; reload `/d/items`; B's item is gone.
- [ ] **Step 5: Write** `test('customer-role project stays out of the global list')`: user is `customer` in a project in B; its items never appear in `/d/items`.
- [ ] **Step 6: Write** `test('new item from the global view asks for a project and creates in its namespace')`: open "New item" in `/d/items`, both `KEY` projects listed under their namespace names, pick B's, create; the item appears under B.
- [ ] **Step 7: Run the spec** in the Docker stack per `docs/claude/e2e-one-spec-docker.md`, via `loom job run --lock port:…` as that guide's ports require. Expected: PASS.
- [ ] **Step 8: Commit** `[ADEVT-14] E2E-test the global view`.

---

### Task 13: Architecture docs and final gates

**Files:**
- Modify: `docs/ARCHITECTURE.md` (namespaces section: the global view, the four endpoints, the two-query scope rule)

- [ ] **Step 1:** Update `docs/ARCHITECTURE.md`; if a procedure took longer than it should (e.g. adding a method to a service repository interface breaks mocks in two packages), add a short guide under `docs/claude/` and list it in `docs/claude/INDEX.md`.
- [ ] **Step 2:** Run `loom job run -d "full gates" -- make test` (api, mcp, web, lint-docs, lint-ci). Expected: PASS.
- [ ] **Step 3:** Commit `[ADEVT-14] Document the global view`.
