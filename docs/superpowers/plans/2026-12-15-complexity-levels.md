# Complexity as Named Levels Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn a work item's numeric `complexity` into an optional `low`/`medium`/`high`/`xhigh` field, modelled on priority, and show, sort and filter it across the API, web app, MCP and assistant context.

**Architecture:** Two migrations: one drops the per-project allowed-values setting, and one converts `work_items.complexity` to a CHECKed `TEXT` after logging a `complexity_cleared` event for each item it clears. The Go model carries `*string` with level constants. The list filter and sort follow `docs/claude/adding-a-work-item-filter.md`. The web app gets one `web/src/utils/complexity.ts` (levels and filter parsing) and one `ComplexityBadge`. MCP and the assistant context gain the field the way they carry priority.

**Tech Stack:** Go (chi, database/sql, lib/pq, golang-migrate, zerolog), Postgres 16, React + TypeScript (react-i18next, TanStack Query, Vitest without a DOM), Playwright, the Go MCP server in `mcp/`.

**Spec:** `docs/superpowers/specs/2026-12-15-complexity-levels-design.md`

## Global Constraints

- Levels, exactly and in this order: `low`, `medium`, `high`, `xhigh`. The filter's unset sentinel is `none`. English labels: Low, Medium, High, Extra high.
- Complexity is optional, with no default. An unset complexity is NULL in the database, omitted from item JSON (`omitempty`), `null` in a PATCH to clear, and never shown as a level.
- Approved breaking change (root `CLAUDE.md`'s ask-first rule is satisfied by the owner's approval of the spec): a number for `complexity` is a 400, and so is any `allowed_complexity_values` key on a project update.
- Errors: wrap with context (`fmt.Errorf("…: %w", err)`). A service validation error is `model.NewKeyedError(model.ErrValidation, "complexity_invalid", …)`, with `errors.complexity_invalid` in `web/src/i18n/en.json` and every other locale (`ar de es fr ja ko pt zh`); `web/src/i18n/i18n.test.ts` fails on a key missing from any locale.
- Every new user-visible string goes in all nine locale files (flat dotted keys, e.g. `"workitems.complexities.low": "Low"`). Removed keys go from all nine.
- Commit messages start with `[ADEVT-10]`. **Never add a `Co-Authored-By` trailer**: the repo's commit-msg hook that rejects it is not installed in loom worktrees. Stage and commit by path, never `git add -A`, `git add .` or `git commit -a`.
- Edit only under `/tb/Source/Personal/weaver/.loom/worktrees/aidanb/adevt-10-restructure-complexi_18f15d1e01d97b53`, never the main checkout.
- Run every build and test through loom's queue **in the foreground** (`loom job run …`, not backgrounded), with the pinned toolchain through `nix develop -c` (mise isn't installed on this machine):
  - Go package tests: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd api && go test ./internal/<pkg>/... -run "<regex>" -race -count=1'`
  - DB tests (`TestDB_*`, Docker Postgres on a random port): `loom job run -d "<what>" --mem 3 -- nix develop -c make test-db`
  - A new or changed SQL query, per `api/CLAUDE.md`: `loom job run -d "<what>" --mem 2 -- nix develop -c scripts/pg-scratch.sh <file.sql>` with a `PREPARE` of the query (guide: `docs/claude/checking-sql-against-postgres.md`)
  - MCP: `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd mcp && go test ./... -run "<regex>" -race -count=1'`
  - Web, once per worktree first: `loom job run -d "web npm ci" --mem 3 -- nix develop -c sh -c 'cd web && npm ci'`; then `loom job run -d "<what>" --mem 3 -- nix develop -c sh -c 'cd web && npx vitest run <files>'`, and `… sh -c 'cd web && npm run typecheck && npm run lint'`
  - E2E: `loom job run -d "<what>" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`; a single spec per `docs/claude/e2e-one-spec-docker.md` with `--workers=2`
- A task may update existing tests outside its file list when its change breaks their assertions (whole-object expectations, call signatures, a fixture that lacks the new field), and must name each one in its report.
- Tests: in-package mocks and `httptest` with a chi route context for handlers (the existing `workItemTestSetup`, `listWithQuery`, `srRequest` helpers in `api/internal/handler/workitem_test.go`). MCP tool tests use `newFakeAPI` and `runTool` (`mcp/testkit_test.go`) and never `t.Parallel()`.

## Review Focus

1. **Paging a complexity-sorted list across unset items.** Sorted by complexity with a page boundary among unset items, every item must appear exactly once. Pinned by `TestDB_WorkItemList_SortByComplexityPagesThroughUnset` (Task 4).
2. **An old number in the history.** Events written before the change, and the migration's own events, hold numbers (`"3"`). The timeline must show them as the raw number, never as a blank or a missing-key string. A fresh E2E stack can't hold such an event, so this is pinned by `resolveActivityValue`'s test (Task 3), which feeds `'3'` through the real lookup.
3. **A stale or hand-edited URL or saved search** with `complexity=bogus`. The list must still load, dropping the bad value, rather than show a 400 error. Pinned by `parseComplexityFilter` tests and the params tests (Task 4).
4. **Clearing from every client.** A clear from the sidebar's "None", PATCH `null` and MCP `'none'` must all leave the item unset, with a `complexity_cleared` event. Pinned by `TestUpdateWorkItem_Handler_Complexity` (Task 2), `TestUpdateItems_SetsAndClearsComplexity` (Task 6) and the E2E spec (Task 7).
5. **Every transition-action placeholder renders.** `{{complexity}}` on an unset item renders `""`, and `TestRenderTransitionPrompt_EveryPlaceholderRenders` needs the fixture item to carry a level (Task 5).

---

### Task 1: Remove the per-project allowed-values setting

The setting goes end to end. The item field stays an integer until Task 2, now checked for positivity only.

**Files:**
- Create: `api/internal/database/migrations/000106_drop_allowed_complexity_values.up.sql`, `.down.sql`
- Create: `api/internal/database/allowed_complexity_migration_test.go`
- Modify:
  - `api/internal/model/project.go` (drop `AllowedComplexityValues`)
  - `api/internal/repository/project.go` (the insert, the five selects, the update and the two scans; drop `int64ArrayToIntSlice` if nothing else uses it)
  - `api/internal/service/project.go` (`Update`)
  - `api/internal/handler/project.go` (`updateProjectRequest`, `projectResponse`, `toProjectResponse`, `Update`)
  - `api/internal/service/workitem.go` (`validateComplexity` and its two callers)
  - `api/internal/service/workitem_split.go` (`splitCopyable`)
- Modify (web):
  - `web/src/api/projects.ts` (drop `allowed_complexity_values` from `Project` and the update type)
  - `web/src/pages/ProjectSettingsPage.tsx` (drop the complexity section and its state)
  - `web/src/pages/WorkItemDetailPage.tsx`, `web/src/components/workitems/CreateWorkItemModal.tsx`, `DetailSidebar.tsx`, `WorkItemForm.tsx` (drop the `allowedComplexityValues` prop, its `<Select>` branch and the `complexityNotAllowed` check; the number input stays until Task 3)
  - every `web/src/i18n/*.json` (drop the `projects.settings.complexity*` keys and `workitems.form.complexityNotAllowed`)
- Modify (tests):
  - `api/internal/service/project_test.go`: drop `TestUpdateProject_AllowedComplexityValues` and `…_InvalidValues`; every `svc.Update(...)` call loses the two arguments.
  - `api/internal/service/workitem_test.go`: drop `TestCreateWorkItem_ComplexityValidatedAgainstProject` and `TestUpdateWorkItem_ComplexityValidatedAgainstProject`.
  - `api/internal/service/workitem_split_test.go`: drop `TestSplit_DropsDisallowedComplexity`.
  - `test/e2e/tests/projects/settings-tabs.spec.ts`: drop "switching to Work Items tab shows complexity section", or, if the tab still has other content, assert that content instead of `Allowed values`.
- Test: `api/internal/handler/project_test.go`

**Interfaces:**
- Produces: `func (s *ProjectService) Update(ctx context.Context, info *model.AuthInfo, projectKey string, name, key *string, description *string, clearDescription bool, defaultWorkflowID *uuid.UUID, businessHours *model.BusinessHoursConfig, clearBusinessHours bool) (*model.Project, error)`
- Produces: `func validateComplexity(value int) error` (positive only; Task 2 replaces it)

- [ ] **Step 1: Write the failing tests**
  - `TestUpdateProject_Handler_RejectsAllowedComplexityValues` (`api/internal/handler/project_test.go`), table over the bodies `{"allowed_complexity_values":[1,2]}`, `{"allowed_complexity_values":[]}` and `{"allowed_complexity_values":null}`. Each expects 400 with a body containing `allowed_complexity_values was removed`, and the project is unchanged.
  - The same test sends `{"name":"Renamed"}` and expects 200, with no `allowed_complexity_values` key in `data`.
  - `TestDB_DropAllowedComplexityValuesMigration` (`api/internal/database/allowed_complexity_migration_test.go`), modelled on `TestDB_ViaAgentMigration`:
    - migrate to 105 and insert a project with `allowed_complexity_values = '{1,2,3}'`;
    - migrate to 106 and assert no `projects.allowed_complexity_values` column in `information_schema.columns`;
    - migrate back to 105 and assert the column exists and is NULL for the project;
    - migrate to 106 again.
- [ ] **Step 2: Run them and see them fail** (Go handler tests; `make test-db`). Expected: the handler returns 200 for the setting's bodies, and the migration doesn't exist.
- [ ] **Step 3: Implement.**
  - Migration up: `ALTER TABLE projects DROP COLUMN allowed_complexity_values;`. Down: `ALTER TABLE projects ADD COLUMN allowed_complexity_values INTEGER[];`.
  - The request field becomes `AllowedComplexityValues json.RawMessage `json:"allowed_complexity_values"``. A `json.RawMessage` receives the literal `null` (it implements `Unmarshaler`), so `len(req.AllowedComplexityValues) > 0` detects any presence. When present: `writeError(w, http.StatusBadRequest, CodeValidationError, "allowed_complexity_values was removed: complexity levels are fixed")`, before calling the service.
  - `splitCopyable` copies `item.Complexity` unchanged.
  - Remove the web code and keys listed above.
- [ ] **Step 4: Run the Go handler, service and DB tests, the web typecheck, lint and Vitest (`src/i18n/i18n.test.ts`), and expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-10] Remove the per-project allowed complexity values`.

### Task 2: Complexity becomes a level in the API (and MCP's read path)

**Files:**
- Create: `api/internal/database/migrations/000107_complexity_levels.up.sql`, `.down.sql`
- Create: `api/internal/database/complexity_levels_migration_test.go`
- Modify:
  - `api/internal/model/workitem.go`
  - `api/internal/repository/workitem.go` (scan struct, constructor and NullInt64 → NullString)
  - `api/internal/service/workitem.go` (`CreateWorkItemInput`, `UpdateWorkItemInput`, create and update handling, `validateComplexity`)
  - `api/internal/handler/workitem.go` (create request, response, PATCH parse)
  - `api/internal/handler/response.go` (new helper)
  - `mcp/client.go` (`WorkItem.Complexity *string`)
  - `mcp/tool_get_items.go` (the Complexity line prints the level)
  - every `web/src/i18n/*.json` (`errors.complexity_invalid`)
  - `RELEASE_NOTES.md` (new top entry)
  - `README.md:41`
- Test:
  - `api/internal/service/workitem_test.go`: replace `TestCreateWorkItem_WithComplexity`, `TestCreateWorkItem_ComplexityMustBePositive` and `TestUpdateWorkItem_SetAndClearComplexity`.
  - `api/internal/service/workitem_split_test.go`
  - `api/internal/handler/workitem_test.go`
  - `mcp/tool_items_test.go`

**Interfaces:**
- Produces (in `model`):
  - `const ComplexityLow = "low"`, `ComplexityMedium = "medium"`, `ComplexityHigh = "high"`, `ComplexityXHigh = "xhigh"`
  - `var Complexities = []string{ComplexityLow, ComplexityMedium, ComplexityHigh, ComplexityXHigh}`
  - `func IsValidComplexity(s string) bool`
  - `WorkItem.Complexity *string`
- Produces (in `service`):
  - `CreateWorkItemInput.Complexity *string`
  - `UpdateWorkItemInput.Complexity *string` and `ClearComplexity bool`
  - `func validateComplexity(value string) error`: a `*model.KeyedError` with key `complexity_invalid`, message `complexity must be one of low, medium, high or xhigh`, params `{"value": value}`
- Produces (in `handler`): `func parseComplexityField(w http.ResponseWriter, raw json.RawMessage) (value *string, clear bool, ok bool)`:
  - empty `raw` gives `nil, false, true`;
  - `null` gives `nil, true, true`;
  - a JSON string gives `&s, false, true`;
  - anything else writes `400 CodeValidationError "complexity must be one of low, medium, high or xhigh"` and returns `ok=false`.

- [ ] **Step 1: Write the failing tests**
  - `TestCreateWorkItem_WithComplexity`: `Complexity: ptr("high")` gives `*item.Complexity == "high"`. With no complexity, `item.Complexity == nil`.
  - `TestCreateWorkItem_RejectsUnknownComplexity`: for `"5"`, `"extreme"` and `""`, `errors.Is(err, model.ErrValidation)`, and `errors.As` to `*model.KeyedError` with `Key == "complexity_invalid"`.
  - `TestUpdateWorkItem_SetAndClearComplexity`:
    - set `"low"` gives event `complexity_updated`, field `complexity`, old `""`, new `"low"`;
    - set `"xhigh"` gives old `"low"`, new `"xhigh"`;
    - setting `"xhigh"` again records no event;
    - `ClearComplexity` gives event `complexity_cleared`, old `"xhigh"`, new nil, and the item is unset.
  - `TestUpdateWorkItem_RejectsUnknownComplexity`: `"extreme"` gives the keyed error, and the item is unchanged.
  - `TestSplit_CopiesComplexity` (`workitem_split_test.go`): the original has `"medium"`, and every split item has `"medium"`.
  - `TestCreateWorkItem_Handler_Complexity`:
    - `{"type":"task","title":"x","complexity":"high"}` gives 201 and `data.complexity == "high"`;
    - with `"complexity":3`, 400, the body contains `low, medium, high or xhigh`, and nothing is created;
    - with `"complexity":"extreme"`, 400;
    - with none, 201 and no `complexity` key in `data`.
  - `TestUpdateWorkItem_Handler_Complexity`:
    - `{"complexity":"medium"}` gives 200 and `"medium"`;
    - `{"complexity":null}` gives 200 and no key;
    - `{"complexity":2}` gives 400 and leaves the item unchanged.
  - `TestDB_ComplexityLevelsMigration`:
    - migrate to 106 and seed item A with `complexity = 3` and item B with NULL;
    - migrate to 107 and assert:
      - both are NULL;
      - exactly one event exists: on A, `event_type = 'complexity_cleared'`, `field_name = 'complexity'`, `old_value = '3'`, `new_value IS NULL`, `actor_id IS NULL`, `actor_type = 'system_key'`;
      - `UPDATE … SET complexity = 'high'` succeeds, and `'extreme'` fails with a check violation;
    - migrate to 106: the column's `data_type` is `integer`, the event remains, and A's complexity is NULL;
    - migrate to 107 again.
  - `TestGetItems_ShowsComplexityLevel` (`mcp/tool_items_test.go`): the fake item carries `"complexity":"xhigh"`, and the output contains `- **Complexity**: xhigh`. An item without the key prints no Complexity line.
- [ ] **Step 2: Run them and see them fail** (service, handler, `make test-db`, MCP). Expected: compile errors on `*string`, and the migration is missing.
- [ ] **Step 3: Implement.**
  - Migration up, in this order:
    - `INSERT INTO work_item_events (work_item_id, actor_id, actor_type, event_type, field_name, old_value, new_value) SELECT id, NULL, 'system_key', 'complexity_cleared', 'complexity', complexity::text, NULL FROM work_items WHERE complexity IS NOT NULL;`
    - `ALTER TABLE work_items ALTER COLUMN complexity TYPE TEXT USING NULL;`
    - `ALTER TABLE work_items ADD CONSTRAINT work_items_complexity_check CHECK (complexity IN ('low','medium','high','xhigh'));`
    - The events take the table's default v4 `id`. The timeline orders events by `created_at` (`repository/workitem_event.go`), and Postgres 16 has no `uuidv7()`.
  - Migration down: drop the constraint, then `ALTER COLUMN complexity TYPE INTEGER USING NULL`.
  - Create and update call `validateComplexity` before writing.
  - The handler's create request field becomes `Complexity json.RawMessage`, and both create and PATCH go through `parseComplexityField`. On create, `null` means unset.
  - Add `errors.complexity_invalid` ("Complexity must be Low, Medium, High or Extra high.") in all nine locales.
  - `RELEASE_NOTES.md` gets a new top entry stating:
    - the breaking change (`complexity` is now a level; `allowed_complexity_values` is gone);
    - existing numbers are cleared, with an event on each item;
    - the pre-upgrade query from the spec's Docs section;
    - the loom host's `weaver-mcp`, the assistant image and MCPB bundles must be rebuilt with the API.
  - `README.md:41` becomes "Complexity levels (low, medium, high, extra high)".
- [ ] **Step 4: Run all the tests above, and the `api/internal/service` and `api/internal/handler` packages in full, and expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-10] Complexity is a level: low, medium, high or xhigh`.

### Task 3: Web item page — the level dropdown, badge and timeline

**Files:**
- Create: `web/src/utils/complexity.ts`, `web/src/utils/complexity.test.ts`, `web/src/components/workitems/ComplexityBadge.tsx`
- Create: `web/src/utils/activityValues.ts`, `web/src/utils/activityValues.test.ts` (`resolveValue`, `translatedFields` and `userFields` moved out of `ActivityTimeline.tsx` unchanged except for the new field, so a DOM-free test can reach them)
- Modify:
  - `web/src/api/workitems.ts` (`WorkItem.complexity?: string | null`, create `complexity?: string`, update `complexity?: string | null`)
  - `web/src/components/workitems/DetailSidebar.tsx`, `WorkItemForm.tsx` (both layouts)
  - `web/src/components/workitems/ActivityTimeline.tsx` (imports `resolveActivityValue`)
  - every `web/src/i18n/*.json`

**Interfaces:**
- Produces (`web/src/utils/complexity.ts`, no imports from `@/api/client`):
  - `export const COMPLEXITIES = ['low', 'medium', 'high', 'xhigh'] as const`
  - `export type Complexity = typeof COMPLEXITIES[number]`
  - `export const COMPLEXITY_NONE = 'none'`
  - `export function isComplexity(v: unknown): v is Complexity`
  - `export function parseComplexityFilter(values: readonly string[] | null | undefined): string[] | undefined`: keeps levels and `none`, first occurrence only, in input order, and returns `undefined` when nothing survives.
- Produces: `export function ComplexityBadge({ complexity, variant }: { complexity: string | null | undefined; variant?: 'default' | 'list' }): JSX.Element | null`.
  - It renders `null` unless `isComplexity(complexity)`.
  - It uses `<Badge color="indigo">`: `aria-hidden` bars of `▮` filled up to the level's position (1 to 4) and `▯` for the rest, then `t('workitems.complexities.<level>')`.
  - Its wrapper has `data-testid="complexity-badge"` and `data-complexity={level}`, inside a `<Tooltip content={t('workitems.form.complexity')}>`.
  - The `list` variant sizes every badge to the widest label, as `PriorityBadge`'s does.
- Produces (`web/src/utils/activityValues.ts`): `export function resolveActivityValue(fieldName: string, value: string, members: ProjectMember[] | undefined, t: TFunction): string` (type-only imports), the body of today's `resolveValue`.

- [ ] **Step 1: Write the failing tests**
  - In `web/src/utils/complexity.test.ts`:
    - `parseComplexityFilter(['low','bogus','none','low'])` returns `['low','none']`;
    - `parseComplexityFilter(['bogus'])` and `parseComplexityFilter(undefined)` return `undefined`;
    - `isComplexity('xhigh')` is true; `isComplexity('3')` and `isComplexity(3)` are false;
    - `COMPLEXITIES` equals `['low','medium','high','xhigh']`.
  - In `web/src/utils/activityValues.test.ts`, with a fake `t` that looks keys up in `en.json` (imported as JSON) and returns `opts.defaultValue` for a missing key:
    - `resolveActivityValue('complexity','xhigh',undefined,t)` is `'Extra high'`;
    - `resolveActivityValue('complexity','3',undefined,t)` is `'3'`;
    - `resolveActivityValue('priority','high',undefined,t)` is `'High'`, which shows the move changed nothing else.
- [ ] **Step 2: Run** `npx vitest run src/utils/complexity.test.ts src/utils/activityValues.test.ts` and expect FAIL (modules missing).
- [ ] **Step 3: Implement.**
  - Sidebar and form show `<Select label={t('workitems.form.complexity')}>` with first option `value=""` → `t('workitems.form.complexityPlaceholder')` ("None"), then `COMPLEXITIES` labelled `t('workitems.complexities.<level>')`.
  - The sidebar sends `onUpdate({ complexity: v || null })`.
  - The form sends `complexity: complexity || undefined` on create, and on update `values.complexity = complexity || null` when it changed.
  - Remove the number input, `MAX_COMPLEXITY`, the form's `validateComplexity` and `complexityError`, and the keys `workitems.form.complexityMustBePositive` and `complexityTooLarge` from all locales.
  - `translatedFields` gains `complexity: 'workitems.complexities'`. Old numeric values already fall back through `defaultValue`.
  - Add `workitems.complexities.{low,medium,high,xhigh}` in all nine locales.
- [ ] **Step 4: Run** the Vitest file, `src/i18n/i18n.test.ts`, typecheck and lint, and expect PASS.
- [ ] **Step 5: Commit** `[ADEVT-10] Web: pick complexity from a level dropdown`.

### Task 4: Lists — filter, sort, column, URL and saved searches

Follow `docs/claude/adding-a-work-item-filter.md` step by step. Only the deviations from it are named here.

**Files:**
- Modify (API):
  - `api/internal/model/workitem.go` (`WorkItemFilter`)
  - `api/internal/repository/workitem.go` (`List`: condition and sort)
  - `api/internal/service/workitem.go` (`isValidSortField`)
  - `api/internal/handler/workitem.go` (`parseWorkItemListFilter` only; not the watchlist parse)
  - `api/internal/model/saved_search.go`
- Create: `api/internal/repository/workitem_complexity_db_test.go`
- Modify (web):
  - `web/src/api/workitems.ts` (`WorkItemFilter.complexity?: string[]`, `workItemFilterParams`; not `listWatchedItems`)
  - `web/src/api/savedSearches.ts`
  - `web/src/utils/projectItemsParams.ts`
  - `web/src/utils/globalItemsParams.ts`
  - `web/src/hooks/useGlobalItemsFilters.ts`
  - `web/src/utils/scope.ts` (`ALWAYS_CARRIED`)
  - `web/src/components/workitems/WorkItemFilters.tsx`
  - `web/src/components/workitems/useWorkItemColumns.tsx`
  - the pages that pass `showComplexityFilter`: `WorkItemListPage`, `GlobalItemsPage`, `ProjectGraphPage`, `GlobalGraphPage`
  - every `web/src/i18n/*.json`
  - `docs/overview.md` (the filter lists)
- Test:
  - `api/internal/handler/workitem_test.go`
  - `api/internal/model/saved_search_test.go` (create if absent)
  - `web/src/utils/projectItemsParams.test.ts`
  - `web/src/utils/globalItemsParams.test.ts`
  - `web/src/utils/scope.test.ts`

**Interfaces:**
- Consumes: `model.Complexities`, `model.IsValidComplexity` (Task 2); `parseComplexityFilter`, `COMPLEXITIES`, `COMPLEXITY_NONE`, `ComplexityBadge` (Task 3).
- Produces:
  - `WorkItemFilter.Complexities []string` and `WorkItemFilter.ComplexityNone bool`
  - `SavedSearchFilters.Complexity []string `json:"complexity,omitempty"``
  - TS `SavedSearchFilters.complexity?: string[]`
  - `GlobalItemsParams.complexity: string[]`
  - the `WorkItemFilters` prop `showComplexityFilter?: boolean` (default false)

- [ ] **Step 1: Write the failing tests**
  - `TestListWorkItems_ComplexityFilter`:
    - `complexity=low,+none,high` gives `Complexities == ["low","high"]` and `ComplexityNone == true`;
    - `complexity=extreme` gives 400 with body `invalid complexity parameter`, and `lastFilter == nil`;
    - `sort=complexity&order=asc` reaches the repository with `Sort == "complexity"`.
  - `TestSavedSearchFilters_KeepsComplexity`: JSON with `"complexity":["low","none"]` unmarshals and marshals back with the same list.
  - `TestDB_WorkItemList_SortByComplexityPagesThroughUnset`:
    - seed one project with items at `low`, `medium`, `high`, `xhigh` and three unset;
    - page `List` with `Sort: "complexity"`, `Limit: 2` and `Cursor` from each page's last item until no more;
    - ascending, the complexities are `[low, medium, high, xhigh, unset, unset, unset]`, each item exactly once;
    - descending, `[xhigh, high, medium, low, unset, unset, unset]`, each exactly once;
    - `Complexities: ["high"], ComplexityNone: true` returns exactly `high` and the three unset.
  - `projectItemsParams.test.ts`:
    - `parseUrlFilter(new URLSearchParams('complexity=low,bogus,none'))` gives `complexity: ['low','none']`;
    - `complexity=bogus` gives no `complexity` key;
    - `buildUrlParams({complexity:['high']}, …)` contains `complexity=high`;
    - `savedSearchFilter({complexity:['xhigh','bogus']})` gives `complexity: ['xhigh']`;
    - `pickSavedFilter` keeps `complexity`.
  - `globalItemsParams.test.ts`:
    - `parseGlobalItemsParams` drops `bogus` from `complexity=low,bogus`;
    - `toGlobalItemFilter` sends `complexity: ['low']`, and `undefined` when empty;
    - the build/parse round trip keeps it.
  - `scope.test.ts`: a scope switch carries `complexity`.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.**
  - Filter SQL, the milestone filter's shape with qualified `wi.complexity`:
    - both: `(wi.complexity IS NULL OR wi.complexity = ANY(?))`
    - none only: `wi.complexity IS NULL`
    - levels only: `wi.complexity = ANY(?)`
  - Sort: `case "complexity"` sets `sortCol = "CASE wi.complexity WHEN 'low' THEN 1 WHEN 'medium' THEN 2 WHEN 'high' THEN 3 WHEN 'xhigh' THEN 4 ELSE <s> END"`. `<s>` is `5` for ASC and `0` for DESC, chosen after `sortOrder` is known, as the `sla_target_at` COALESCE is. The cursor query then never reads NULL.
  - Check the filter and sort SQL with `scripts/pg-scratch.sh` and `PREPARE` before running the DB test.
  - Handler: param `complexity`, comma-split and trimmed. `none` sets `ComplexityNone`, a level appends, and anything else returns `"invalid complexity parameter: use low, medium, high, xhigh or none"`.
  - Web:
    - `'complexity'` is appended to `FILTER_PARAMS`;
    - `parseUrlFilter` and `savedSearchFilter` pass it through `parseComplexityFilter`;
    - `globalItemsParams` adds `complexity: 'complexity'` to `LIST_PARAMS`, filters it through `parseComplexityFilter(...) ?? []` and sends it from `toGlobalItemFilter`;
    - `useGlobalItemsFilters` converts and resets it;
    - `'complexity'` is added to `ALWAYS_CARRIED`.
  - `WorkItemFilters` (desktop bar and mobile modal), behind `showComplexityFilter`:
    - a `MultiSelect` over `COMPLEXITIES`, ascending, plus `{ value: 'none', label: t('workitems.filters.complexityNotSet') }`, placeholder `t('workitems.filters.allComplexities')`;
    - `'complexity'` in the `setArray` union and in `activeFilterCount`;
    - the sort option `{ key: 'complexity', label: t('workitems.sort.complexity') }`.
  - `useWorkItemColumns`: after the priority column, `{ key: 'complexity', header: t('workitems.table.complexity'), className: 'w-32', sortKey: 'complexity', render: <ComplexityBadge variant="list"> dimmed when completed }`.
  - New keys in all nine locales: `workitems.table.complexity`, `workitems.sort.complexity`, `workitems.filters.allComplexities` ("All complexities"), `workitems.filters.complexityNotSet` ("Not set").
- [ ] **Step 4: Run** the handler and model tests, `make test-db`, the three Vitest files, typecheck and lint, and expect PASS.
- [ ] **Step 5: Commit** `[ADEVT-10] Filter, sort and show complexity in item lists`.

### Task 5: Cards, graph, placeholders, assistant context and search index

**Files:**
- Modify (web):
  - `web/src/components/workitems/WorkItemBoard.tsx` and `WorkItemMobileCard.tsx` (`<ComplexityBadge>` after the priority badge, dimmed like it)
  - `web/src/utils/workItemGraphData.ts` (`GraphItem` union: `'complexity'`)
  - `web/src/utils/workItemGraph.ts` (`GraphNode.complexity: string | null`, from `item.complexity ?? null`; `null` on stand-ins)
  - `web/src/components/workitems/graph/GraphSelectionCard.tsx` (badge after priority)
  - `web/src/utils/transitionActions.ts` (`'complexity'` after `'priority'` in `ITEM_PLACEHOLDERS`)
  - `web/src/utils/assistantContext.ts` (`'complexity'` after `'priority'` in `LIST_FILTERS`)
- Modify (API):
  - `api/internal/model/transition_action.go` (`"complexity"` after `"priority"`)
  - `api/internal/service/transition_prompt.go` (`"complexity"` scalar: the level or `""`)
  - `api/internal/service/assistant_preamble.go` (`preambleFilterKeys` after `"priority"`; `savedSearchFilterText`)
  - `api/internal/repository/assistant_tag.go` (`tagWorkItemDetailQuery` selects `wi.complexity`; scan into `&d.Complexity`)
  - `api/internal/model/assistant_tag.go` (`TagWorkItemDetail.Complexity *string`)
  - `api/internal/service/assistant_tags_render.go`
  - `api/internal/service/indexer.go` (`extractWorkItemText`)
  - `docs/ARCHITECTURE.md:1741`
- Test:
  - `web/src/utils/workItemGraph.test.ts`
  - `web/src/utils/transitionActions.test.ts`
  - `web/src/utils/assistantContext.test.ts`
  - `api/internal/service/transition_prompt_test.go`
  - `api/internal/service/assistant_preamble_test.go`
  - `api/internal/service/assistant_tags_render_test.go`
  - `api/internal/service/indexer_test.go`

**Interfaces:**
- Consumes: `ComplexityBadge` (Task 3), `SavedSearchFilters.Complexity` (Task 4), `WorkItem.Complexity *string` (Task 2).

- [ ] **Step 1: Write the failing tests**
  - `TestRenderTransitionPrompt_ScalarPlaceholders`: the template and `want` gain `|{{complexity}}` and `|high`. Set `f.item.Complexity` to `"high"` in `newTPFixture`, so `TestRenderTransitionPrompt_EveryPlaceholderRenders` covers it.
  - `TestRenderTransitionPrompt_UnsetComplexityIsEmpty`: an item without complexity renders `<{{complexity}}>` as `<>`.
  - `TestBuildPreamble`: a page context with `complexity=low,none` prints the complexity filter after priority. A saved search with `Complexity: ["high"]` prints it in its filter text.
  - `TestAssistantTagRender_WorkItem`: the detail with `Complexity: ptr("high")` renders a line containing `· Priority: <p> · Complexity: high`. `TestAssistantTagRender_WorkItemDefaults` (nil) renders no `Complexity`.
  - `TestExtractWorkItemText_Complexity`: `"high"` gives text containing `\nComplexity: high`, and nil gives no `Complexity:`.
  - `workItemGraph.test.ts`: a node from an item with `complexity: 'xhigh'` has `complexity: 'xhigh'`; without it, `null`; a stand-in, `null`. Existing whole-node `toEqual` expectations gain `complexity: null`.
  - `transitionActions.test.ts`: the expected `PLACEHOLDERS` list gains `'complexity'` after `'priority'`.
  - `assistantContext.test.ts`: a URL with `complexity=high` yields the `complexity` filter.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement** as listed in Files. The tag line appends ` · Complexity: ` + `cleanText(level, preambleMaxValueLen)` only when set. `mcp/workflow_actions.go`'s `promptGrammarSentence` names no placeholders and needs no change; the MCP reads the list from the API's options.
- [ ] **Step 4: Run** the service tests, the Vitest files, typecheck and lint, and expect PASS.
- [ ] **Step 5: Commit** `[ADEVT-10] Complexity on cards, the graph, prompts and the assistant`.

### Task 6: MCP — set, clear, filter and sort complexity

**Files:**
- Modify:
  - `mcp/tool_create_items.go`
  - `mcp/tool_update_items.go`
  - `mcp/tool_find_items.go`
  - `mcp/client.go` (create and update bodies)
  - `mcp/server_test.go` (`maxDefinitionBytes`)
  - `api/internal/assistant/unattended.go` (`updateItemsFields`, `createItemsFields`)
- Test: `mcp/tool_create_items_test.go`, `mcp/tool_items_test.go`, `mcp/tool_find_items_test.go`, `api/internal/assistant/unattended_test.go`

**Interfaces:**
- Consumes: the API of Tasks 2 and 4 (`complexity` on create and PATCH; the `complexity` list param with `none`; `sort=complexity`).

- [ ] **Step 1: Write the failing tests**
  - `TestCreateItems_Complexity`: an item with `"complexity":"high"` POSTs a body whose `complexity` is `"high"`. A sub-item entry without complexity sends no `complexity` key, even when its parent has one.
  - `TestUpdateItems_SetsAndClearsComplexity`:
    - `"complexity":"medium"` PATCHes `{"complexity":"medium"}` and reports `complexity → medium`;
    - `"complexity":"none"` PATCHes `{"complexity":null}` and reports `complexity cleared`;
    - an update with only `complexity` is not empty.
  - `TestFindItems_ComplexityFilterAndSort`: `{"project":"P","complexity":["low","none"],"sort":"complexity"}` requests `complexity=low,none&sort=complexity`, and the applied-filters line names `complexity`. A result item with `"complexity":"high"` shows `high` in its line; one without shows no complexity.
  - `TestDecideUnattended_…`: the existing `ClassifiesEveryUpdateItemsField` and `ClassifiesEveryCreateItemsField` fail until `complexity` is classified. Add a case to the standard-rule table: `update_items` with `complexity` is allowed.
- [ ] **Step 2: Run them and see them fail.**
- [ ] **Step 3: Implement.**
  - Schemas:
    - create: `"complexity":{"type":"string","enum":["low","medium","high","xhigh"]}`;
    - update: `"complexity":{"type":"string","description":"low, medium, high, xhigh or 'none'"}`;
    - find: `"complexity":{"type":"array","items":{"type":"string","enum":["low","medium","high","xhigh","none"]}}`, and `"complexity"` added to `findItemsSorts`.
  - Update uses `isNone` and `set("complexity", nil, "complexity cleared")`, otherwise `set("complexity", v, "complexity → "+v)`.
  - Result lines append the level after the priority when set.
  - `"complexity"` goes in `updateItemsFields` and `createItemsFields` (allowed, not in `unattendedForbiddenFields`).
  - Raise `maxDefinitionBytes` by what the schemas add (log the new total from `TestToolDefinitions_FitTheSizeTarget`), and extend the comment's list of raises with ADEVT-10.
  - `mcpb/manifest.json`'s `version`: run `git log -p --follow mcpb/manifest.json` and bump it only if earlier tool-schema changes did; say which in the report.
- [ ] **Step 4: Run** the MCP suite and `api/internal/assistant`, and expect PASS.
- [ ] **Step 5: Commit** `[ADEVT-10] MCP: set, clear, filter and sort complexity`.

### Task 7: End-to-end spec, the field guide and the full gates

**Files:**
- Create: `test/e2e/tests/workitems/complexity.spec.ts`
- Modify: `test/e2e/lib/api.ts` (`complexity?: string | null` on the create and update helpers' data)
- Create: `docs/claude/adding-a-work-item-field.md`, and list it in `docs/claude/INDEX.md`

- [ ] **Step 1: Write the spec** (one project, items made through `test/e2e/lib/api.ts`):
  - "set from the sidebar":
    - pick High in the sidebar's Complexity select;
    - the list row shows `[data-testid=complexity-badge][data-complexity=high]`;
    - the activity shows "High";
    - choosing None removes the badge, and the activity shows a clear.
  - "sort and filter":
    - with items at low, xhigh and unset, sorting by Complexity ascending lists low, then xhigh, then the unset item;
    - filtering on Not set shows only the unset item.
  - "saved search keeps complexity": filter on High, save the search, reload, clear filters, re-select the search, and the filter shows High with the matching rows.
  - "board card": the board view shows the badge on the High item's card and none on an unset item's.
- [ ] **Step 2: Run the spec alone** (`docs/claude/e2e-one-spec-docker.md`, `--workers=2`), and expect PASS.
- [ ] **Step 3: Write `docs/claude/adding-a-work-item-field.md`**: the places a work item field like priority or complexity passes through, from the spec's Design sections (API, list filter via the filter guide, cards, graph field union, placeholders with `api/CLAUDE.md`'s pairing rule, assistant preamble and tag, indexer, MCP with `DecideUnattended` and the definition budget, locales). Plus the two traps this work met: an optional sort value must never be NULL under cursor pagination, and `TestRenderTransitionPrompt_EveryPlaceholderRenders` needs the fixture to carry the field.
- [ ] **Step 4: Run the full gates:** `loom job run -d "make test" --mem 4 -- nix develop -c env GOFLAGS=-p=2 make test`, `make test-db`, and `make test-e2e` (`--lock weaver-e2e --mem 4`). Expect all PASS.
- [ ] **Step 5: Commit** `[ADEVT-10] E2E for complexity levels, and the work item field guide`.
