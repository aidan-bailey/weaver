# Unified Items List and Board Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the global Items page and a project's Items page from the same table, board, card, header and keyboard components. The global page gains every project feature that works across projects, and the API sends SLA on the global list.

**Architecture:** Shared building blocks in `web/src/components/workitems/` with pure helpers in `web/src/utils/workItemBoard.ts`. Each page keeps its own data fetching and filter/URL state. The board is one generic `WorkItemBoard`. The project's `BoardView` becomes a thin wrapper that adds drag and drop and "Move to". The global page uses `WorkItemBoard` directly with four category columns. The API batches SLA for a cross-project page in a fixed number of queries.

**Tech Stack:** React 19 + TypeScript, TanStack Query, i18next, Vitest (no DOM), Playwright E2E; Go (chi, database/sql) for the API.

**Spec:** `docs/superpowers/specs/2026-12-03-unified-items-views-design.md` (read it first; its "Decided" and "Calls made after the builder check" sections are binding).

## Global Constraints

- Prefix every commit message with `[ADEVT-108]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage by path; never `git add -A`/`.`/`commit -a`.
- Every new UI string goes in `web/src/i18n/en.json` **and every other locale file in `web/src/i18n/`** (the `i18n completeness` suite in `web/src/i18n/i18n.test.ts` fails otherwise). Reuse existing keys wherever one fits (`workitems.table.*`, `workitems.view.*`, `global.items.*`, `global.categories.*`, `sla.columnHeader`, `common.*`).
- Show API errors with `getLocalizedError(err, t, 'fallback.key')`, never `error.message`.
- No native `title` tooltips; use `Tooltip` (`web/src/components/ui/Tooltip.tsx`).
- Unit tests only for pure, client-free modules (`*.test.ts` beside the source; never import `@/api/client` directly or transitively). Functional coverage comes from E2E.
- Keep `npm run lint` and `npm run typecheck` in `web/` passing. Turn a rule off only in `web/eslint.config.js` with a reason, never with `eslint-disable`.
- Go: `handler → service → repository` only; interfaces declared in `service`; wrap errors `fmt.Errorf("…: %w", err)`; never one query per project on a cross-project list (batch with `= ANY($1)`).
- Run heavy commands (Go tests, `npm` lint/typecheck/vitest/build, E2E) through `loom job run -d "<what>" -- <cmd>`. mise is absent on this machine, so wrap toolchain commands in `nix develop -c …`, e.g. `loom job run -d "web vitest" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/workItemBoard.test.ts'`.
- E2E for one spec: follow `docs/claude/e2e-one-spec-docker.md`. In this worktree, `.env` needs its own `COMPOSE_PROJECT_NAME` and `POSTGRES_PORT` first (`docs/claude/worktree-dev-stack.md`).
- The project page's behaviour must not regress: drag and drop, "Move to", start-blocked confirm, bulk actions, selection, `x`/`#`, saved searches, remembered view state, Back restoring the highlighted row and filters (sessionStorage `weaver_activeRow_<KEY>` / `weaver_listParams_<KEY>`).

## Review Focus

1. **Watch toggle on the global page for an item outside the active namespace, where both namespaces have a project with the same key.** It must watch that item, not the same-numbered item in the active namespace's project. Test: Task 2 (unit test on the URL) and Task 6 (E2E).
2. **Back from an item opened via the new title link on the project page.** The highlighted row and filters must be restored, exactly as with a row click. Test: Task 3 (E2E step).
3. **A global page whose items span projects where only some have SLA targets.** Rows without targets show no SLA and the list still loads. A failed SLA lookup omits `sla` instead of returning a 500. Test: Task 1 (handler tests).
4. **An item whose `status_category` is empty or unknown on the global board.** It lands in To do, as today. Test: Task 2 (`groupIntoColumns`/`categoryColumnOf` unit test).
5. **The global board when loom is off.** No agent-session request is made and cards render without agent badges. Test: Task 6 (the hook is passed `enabled=false`; E2E environments run with loom off, so the board spec covers it).

---

### Task 1: API sends SLA on the global items list

**Files:**
- Modify: `api/internal/service/sla.go` (interface `SLARepository`, new method on `SLAService`)
- Modify: `api/internal/service/project.go` (interface `ProjectRepository`)
- Modify: `api/internal/repository/sla.go`, `api/internal/repository/project.go`
- Modify: `api/internal/handler/global.go`, `api/cmd/server/main.go` (pass `slaService` to `NewGlobalHandler`)
- Modify: `api/internal/service/workitem.go` (the `ListAcross` doc comment: drop "It computes no SLA")
- Modify the test fakes that implement the changed interfaces: `mockSLARepo` in `api/internal/handler/workitem_test.go` and `api/internal/service/workitem_test.go`; `inMemorySLARepo` in `api/internal/handler/sla_test.go` and `api/internal/service/sla_test.go`; `mockProjectRepo` in `api/internal/handler/project_test.go` and `api/internal/service/project_test.go`
- Test: `api/internal/service/sla_test.go`, `api/internal/handler/global_test.go`, `api/internal/repository/sla_test.go` or an existing query-shape test file in that package

**Interfaces:**
- Produces (repository, declared in `service`):
  - `SLARepository.ListTargetsByProjects(ctx context.Context, projectIDs []uuid.UUID) ([]model.SLAStatusTarget, error)`: `WHERE project_id = ANY($1)`, same columns and order as `ListTargetsByProject`.
  - `ProjectRepository.GetBusinessHours(ctx context.Context, projectIDs []uuid.UUID) (map[uuid.UUID]*model.BusinessHoursConfig, error)`: one query over `projects WHERE id = ANY($1) AND deleted_at IS NULL`; a project with NULL `business_hours` maps to nil.
- Produces (service): `func (s *SLAService) ComputeSLAAcross(ctx context.Context, items []model.WorkItem) map[uuid.UUID]*model.SLAInfo`. It groups items by `ProjectID`. It makes exactly one `ListTargetsByProjects`, one `GetBusinessHours` and one `ListElapsedByWorkItemIDs` call whatever the number of projects, and computes each item's info with the same rules as `ComputeSLAInfoBatch`. Any lookup error returns an empty map. Extract the per-item computation that `ComputeSLAInfoBatch` does today into a shared unexported helper so both paths use it; `ComputeSLAInfoBatch`'s behaviour is unchanged.
- Produces (handler): `NewGlobalHandler(projects, items, milestones, repos, agents, sla *service.SLAService, baseURL string)`. `Items` sets `resp.SLA = slaMap[item.ID]` on each row.

- [ ] **Step 1: Write the failing service tests** in `api/internal/service/sla_test.go`:
  - `TestComputeSLAAcross_TwoProjects`: items in project A (has a target for type/status/priority, elapsed record) and project B (no targets); want a non-nil `SLAInfo` for A's item with the expected `TargetSeconds`, and no entry for B's item.
  - `TestComputeSLAAcross_QueryCountFixed`: with items across 3 projects, the fake repos record calls; want exactly 1 `ListTargetsByProjects`, 1 `GetBusinessHours`, 1 `ListElapsedByWorkItemIDs`, 0 `ListTargetsByProject`, 0 `GetByKey`.
  - `TestComputeSLAAcross_LookupErrorEmpty`: `ListTargetsByProjects` returns an error; want an empty (non-nil) map.
  - `TestComputeSLAAcross_BusinessHoursPerProject`: two projects with `CalendarModeBusinessHours` targets and different business hours; each item's `Paused` follows its own project's hours (use a fixed config where one project is always closed, e.g. no working days, and the other always open).
- [ ] **Step 2: Run them; expect FAIL** (method undefined). `loom job run -d "sla service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestComputeSLAAcross -v'`
- [ ] **Step 3: Add the two repository methods, the interface methods, the fake implementations, and `ComputeSLAAcross`.** Add a query-shape test beside the existing repository shape tests asserting each new query contains `= ANY($1)` and the project query contains `deleted_at IS NULL`.
- [ ] **Step 4: Run the service and repository tests; expect PASS.**
- [ ] **Step 5: Write the failing handler tests** in `api/internal/handler/global_test.go` (extend `newGlobalTestEnv` with an `SLAService` over in-package fakes):
  - `TestGlobalItems_SLAOnRows`: items in ADEVT (with a target and elapsed record) and TF (no target); `GET /api/v1/items`; want `data[i].sla` present with `target_seconds` for the ADEVT row and absent for the TF row.
  - `TestGlobalItems_SLALookupFailureStillOK`: SLA fake errors; want 200 and rows without `sla`.
- [ ] **Step 6: Wire `slaService` into `NewGlobalHandler` (handler and `api/cmd/server/main.go`), set `SLA` on each row, update the `ListAcross` comment. Run `cd api && go test ./internal/handler/ ./internal/service/ ./internal/repository/ -race`; expect PASS.** Then `go build ./...` and `go vet ./...` pass.
- [ ] **Step 7: Commit** `[ADEVT-108] Send SLA on the global items list, batched across projects`.

### Task 2: Pure board helpers, global-hook options and the namespace-aware watch toggle

**Files:**
- Create: `web/src/utils/workItemBoard.ts`, `web/src/utils/workItemBoard.test.ts`
- Modify: `web/src/api/workitems.ts` (`toggleWatch`), `web/src/hooks/useWorkItems.ts` (`useToggleWatch`), `web/src/components/workitems/WatchButton.tsx`
- Modify: `web/src/hooks/useGlobal.ts` (`useGlobalItems`), `web/src/utils/globalItemsParams.ts` (`toGlobalItemFilter`)
- Modify: `web/src/components/workitems/WorkItemMobileCard.tsx` (use the shared description preview; pass `namespaceSlug` to `WatchButton`)

**Interfaces:**
- Produces, in `web/src/utils/workItemBoard.ts` (client-free):
  - `export interface BoardColumn { key: string; label: string; category: string }`
  - `export function statusBoardColumns(statuses: WorkflowStatus[], label: (s: WorkflowStatus) => string): BoardColumn[]`: sorted by `position`; `key` = status name; `category` = status category.
  - `export function categoryBoardColumns(label: (c: StatusCategory) => string): BoardColumn[]`: the four `STATUS_CATEGORIES` in order; `key` = `category` = the category.
  - `export function categoryColumnOf(item: { status_category?: string }): StatusCategory`: unknown or empty → `'todo'`. Re-implement `groupByCategory`'s rule here, Task 5 deletes `groupByCategory` and its test from `web/src/utils/globalView.ts`/`globalView.test.ts` once `CategoryBoardView` is gone.
  - `export function groupIntoColumns<T>(items: T[], columns: BoardColumn[], columnOf: (item: T) => string): Map<string, T[]>`: one entry per column in column order, items in input order; an item whose key matches no column is dropped (the project board's behaviour today).
  - `export function descriptionPreview(description: string): string`: the first non-blank line, trimmed, a leading `#…` heading marker removed, and `* _ ~ \` [ ]` stripped. Same as the two copies of `getDescriptionPreview` today, which both files must now import instead.
  - `export function isClosedCategory(category: string | undefined): boolean`: true for `done` and `cancelled`.
- Produces: `toggleWatch(projectKey: string, itemNumber: number, namespaceSlug?: string)` posts to `${nsPrefix(namespaceSlug)}/projects/…/watch`. `useToggleWatch(projectKey, itemNumber, namespaceSlug?)`. `WatchButton` gains an optional `namespaceSlug?: string` prop, passed through.
- Produces: `useGlobalItems(scope: GlobalScope, filter: GlobalItemFilter = {}, opts: { refetchInterval?: number } = {})`, with `refetchInterval` passed to `useInfiniteQuery` (0 or undefined = off). `toGlobalItemFilter(params)` sets `limit: params.view === 'board' ? 200 : 50`.

- [ ] **Step 1: Write failing unit tests** in `web/src/utils/workItemBoard.test.ts`:
  - `statusBoardColumns` sorts `[{name:'b',position:2},{name:'a',position:1}]` to keys `['a','b']` and carries categories and labels.
  - `categoryBoardColumns(c => c.toUpperCase())` yields keys `['todo','in_progress','done','cancelled']` with labels `['TODO',…]`.
  - `categoryColumnOf({status_category:''})`, `({})` and `({status_category:'weird'})` → `'todo'`; `'done'` → `'done'`.
  - `groupIntoColumns` keeps column order, keeps input order inside a column, gives empty arrays to empty columns, and drops an item whose key matches no column.
  - `descriptionPreview('\n\n## Heading **bold**\nnext')` → `'Heading bold'`; `descriptionPreview('   ')` → `''`.
  - `isClosedCategory('done')`, `('cancelled')` → true; `('todo')`, `(undefined)` → false.
  - Extend `web/src/utils/globalItemsParams.test.ts`: `toGlobalItemFilter` gives `limit` 200 for `view: 'board'` and 50 for `'list'`.
- [ ] **Step 2: Run; expect FAIL.**
- [ ] **Step 3: Implement the helpers, the `limit`, the `useGlobalItems` option, and the namespace-aware `toggleWatch` / `useToggleWatch` / `WatchButton`. Switch both `getDescriptionPreview` copies to `descriptionPreview`.** `WorkItemMobileCard` passes `namespaceSlug={item.namespace_slug}` to `WatchButton` only when it has one. `WorkItem` has no `namespace_slug`, so give the card an optional `namespaceSlug?: string` prop instead.
- [ ] **Step 4: Run the unit tests, `npm run lint` and `npm run typecheck` in `web/`; expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-108] Board helpers, global list options and a namespace-aware watch toggle`.

### Task 3: Shared table columns, title cell, header and keyboard navigation; the project page adopts them

**Files:**
- Create: `web/src/components/workitems/useWorkItemColumns.tsx`, `web/src/components/workitems/ItemsPageHeader.tsx`, `web/src/hooks/useListKeyboardNav.ts`
- Modify: `web/src/pages/WorkItemListPage.tsx`

**Interfaces:**
- Produces: `useWorkItemColumns<T extends WorkItem>(opts: WorkItemColumnOptions<T>): Column<T>[]` with
  ```ts
  interface WorkItemColumnOptions<T extends WorkItem> {
    idCell?: (row: T) => ReactNode          // default: mono display_id
    idColumnClassName?: string              // default 'w-[102px]'
    statusesFor: (row: T) => WorkflowStatus[] | undefined  // for StatusBadge
    isCompleted: (row: T) => boolean        // already accounts for the strikethrough preference
    hrefFor: (row: T) => string
    onOpen: (row: T) => void                // plain left click on the title link
    agentSessions: ReadonlyMap<string, AgentSession>
    watchedIds: ReadonlySet<string>
    inboxByWorkItemId: ReadonlyMap<string, string>
    watchNamespace?: (row: T) => string | undefined   // global: row.namespace_slug
    selection?: { selected: ReadonlySet<number>; toggle: (itemNumber: number) => void }
    assigneeLabel?: (row: T) => string      // adds the assignee column (global)
  }
  ```
  Column keys, order and classes are the project page's today: `select` (only with `selection`), `display_id`, `type`, `title`, `status`, `priority`, `sla`, `updated`. The optional `assignee` column goes after `priority`, with `hiddenOnMobile`. The title cell keeps today's project content (tooltip, description preview unless completed, agent / blocked / parent / sub-item / repo badges, hover watch and inbox buttons). The title text becomes `<a href={hrefFor(row)}>`. Its `onClick` calls `e.stopPropagation()`; on `isPlainLeftClick(e)` it calls `e.preventDefault()` and `onOpen(row)`; any other click is left to the browser.
- Produces: `ItemsPageHeader` props `{ title: ReactNode; headingLevel: 1 | 2; viewMode: 'list' | 'board'; onViewChange(v): void; search: string; onSearchChange(q: string): void; onNew?: () => void }`. It renders today's project header (the view toggle with `aria-pressed` on both buttons, the search bar with the `/` shortcut, clear button and Escape-to-blur, and the New button only when `onNew` is set), with the heading at the given level. `WorkItemSearchBar` moves into this file.
- Produces: `useListKeyboardNav(opts: { count: number; enabled: boolean; onOpen: (index: number) => void }): [number, Dispatch<SetStateAction<number>>]`. It handles ArrowDown/`j`, ArrowUp/`k` (bounded to `0..count-1`), Enter/`o` (calls `onOpen` when a row is active) and Escape (resets to -1), with the same `useKeyboardShortcut` calls and enable conditions the project page uses today.

- [ ] **Step 1: Create the three modules by moving the project page's code into them** (no new behaviour apart from the title link and `aria-pressed`).
- [ ] **Step 2: Rewrite `WorkItemListPage` on them.** Its `onOpen` is the existing row-click body (sessionStorage writes, then `navigate(p(...))`), shared by row click, title link and Enter. `x`, `#`, selection and sessionStorage restore stay in the page, driving `setActiveRow` from the hook.
- [ ] **Step 3: Run `npm run lint`, `npm run typecheck` and vitest in `web/`; expect PASS.**
- [ ] **Step 4: E2E regression for the project list.** Run `filter-persistence.spec.ts`, `saved-searches.spec.ts`, `filters-layout.spec.ts`, `sla-sorting.spec.ts`, `watchers.spec.ts`, `inbox.spec.ts`, `workitems-refresh.spec.ts` and `test/e2e/tests/navigation/keyboard-shortcuts-namespace.spec.ts`; expect PASS, changing locators only. Add to `filter-persistence.spec.ts` the test `title link keeps the highlighted row and filters on Back`: set a filter, press `j` twice, click the second row's title link, go back, and assert the filter is still applied and the second row is still highlighted (the row element carries DataTable's active-row class; assert on that).
- [ ] **Step 5: Commit** `[ADEVT-108] Shared item columns, header and list keyboard navigation`.

### Task 4: One board component; the project board becomes a wrapper

**Files:**
- Create: `web/src/components/workitems/WorkItemBoard.tsx` (layout, scroll arrows, columns, `BoardCard`)
- Modify: `web/src/components/workitems/BoardView.tsx` (becomes the project wrapper), `web/src/pages/WorkItemListPage.tsx` (passes `hrefFor`)

**Interfaces:**
- Consumes: `BoardColumn`, `groupIntoColumns`, `isClosedCategory` (Task 2).
- Produces:
  ```ts
  interface BoardMoveTarget { key: string; label: string; disabledReason?: string }
  interface BoardMoves<T> {
    canDrop: (item: T, toKey: string) => boolean
    targets: (item: T) => BoardMoveTarget[]        // the "Move to" menu
    onMove: (item: T, toKey: string) => void
  }
  interface WorkItemBoardProps<T extends WorkItem> {
    items: T[]
    columns: BoardColumn[]
    columnOf: (item: T) => string
    hrefFor: (item: T) => string
    onOpen: (item: T) => void
    idBadge?: (item: T) => ReactNode               // default: mono display_id
    statusesFor?: (item: T) => WorkflowStatus[]    // set → the card shows a StatusBadge
    strikethroughCompleted?: boolean               // default true
    agentSessions?: ReadonlyMap<string, AgentSession>
    moves?: BoardMoves<T>                          // absent → read-only: no drag, no menu
    banner?: ReactNode                             // shown above the columns (the project's update error)
  }
  export function WorkItemBoard<T extends WorkItem>(props: WorkItemBoardProps<T>): JSX.Element
  ```
  Each column is `<section aria-labelledby={id}>` with an `h3` label, a category dot and a count; cards sit in `<ul>`/`<li>`. Card content is today's project `BoardCard`, plus the status badge (after priority) when `statusesFor` is set. The display ID area renders `idBadge`. "Completed" means `isClosedCategory(column.category)`. The card is a `div` (draggable only with `moves`) with `onClick → onOpen` and `middleClickProps(() => openInNewWindow(hrefFor(item)))`. The title is an `<a href>` with the same click rule as the table's title link. Drag state, hover column, drag counters and scroll arrows move here from `BoardView` unchanged.
- Produces: `BoardView` keeps its current props plus `hrefFor: (item: WorkItem) => string`. Internally it builds `statusBoardColumns`, `BoardMoves` (transitions, the sub-item done rule with its `subItems.incompleteHint` reason, and the start-blocked confirm through `useStartBlockedConfirm`), and passes the `useUpdateWorkItem` error banner and the confirm dialog through `banner`.

- [ ] **Step 1: Create `WorkItemBoard` by moving the generic parts out of `BoardView`, and rewrite `BoardView` as the wrapper.** Behaviour is unchanged for the project board.
- [ ] **Step 2: Run `npm run lint`, `npm run typecheck` and vitest; expect PASS.**
- [ ] **Step 3: E2E regression for the project board.** Run `board-scroll-chevrons.spec.ts`, `dependencies-ui.spec.ts` (start-blocked confirm), `sub-items.spec.ts` (done rule) and `done-effect.spec.ts`; expect PASS, changing locators only.
- [ ] **Step 4: Commit** `[ADEVT-108] One board component; the project board wraps it`.

### Task 5: The global page adopts the shared components

**Files:**
- Modify: `web/src/pages/GlobalItemsPage.tsx`
- Delete: `web/src/components/workitems/CategoryBoardView.tsx`; remove `groupByCategory` and its tests from `web/src/utils/globalView.ts` / `globalView.test.ts`
- Modify: `web/src/i18n/*.json` only if a new key proves necessary

**Interfaces:**
- Consumes: everything from Tasks 2–4; `useWatchedItemIDs()` (no project key); `useInboxItems()`; `useLoomSettings()` and `useGlobalAgentSessions(scope, enabled)`; `useColumnWidths('globalItems')`; preferences `showDates`, `strikethrough_completed`, `workitems_refresh_interval` via `usePreference` / `useSetPreference`; `RefreshButton`; `WorkItemMobileCard`.

- [ ] **Step 1: Rewrite the page body.** Keep its URL state, search debounce, namespace filter, category filter, sort and the `CreateWorkItemModal` exactly as they are. Then:
  - **Header:** `ItemsPageHeader` with `headingLevel={1}`; the title is today's `global.items.title` plus the scope label span; `onNew` is always set.
  - **Table:** `useWorkItemColumns` with:
    - `idCell` = the `NamespaceBadge` and `idColumnClassName="w-56"`
    - `statusesFor` = `categoryStatus(row.status, row.status_category)`
    - `isCompleted` = `strikethrough && isClosedCategory(row.status_category)`
    - `hrefFor` = `itemPath(...)`; `onOpen` = navigate
    - `watchNamespace` = `row.namespace_slug`
    - `assigneeLabel` = today's Me / Someone / Unassigned
    - no `selection`
    DataTable gets `resizable`, `columnWidths` etc. from `useColumnWidths('globalItems')` and the `activeRowIndex` from `useListKeyboardNav` (`onOpen` navigates to that row). It sits in `hidden lg:block`, with a `lg:hidden` list of `WorkItemMobileCard` (`assigneeName` = the same label, `namespaceSlug`, `showDates`, `isCompleted`, `agentSession`, watch and inbox state), as on the project page.
  - **Board:** `WorkItemBoard` with:
    - `columns` = `categoryBoardColumns(c => t(\`global.categories.${c}\`))`
    - `columnOf` = `categoryColumnOf`
    - `idBadge` = the `NamespaceBadge`
    - `statusesFor` = as in the table
    - the strikethrough preference and the agent map
    - no `moves`
  - **Agent sessions:** while `hasNextPage && !isFetchingNextPage`, call `fetchNextPage` (the same effect pattern the page uses for milestones). Flatten with `sessionsByItem` from `web/src/utils/agentSession.ts`; `enabled` is `useLoomSettings().enabled`.
  - **Refresh and dates:** `RefreshButton` as `trailingContent` / `trailingContentMobileButton` of `WorkItemFilters`, wired to the `workitems_refresh_interval` preference, `refetch` and `isFetching`, with the interval passed to `useGlobalItems`. Also pass `showDates` and `onShowDatesChange` to `WorkItemFilters`.
  - **Load more:** stays below both views.
- [ ] **Step 2: Delete `CategoryBoardView.tsx` and `groupByCategory`. Run `npm run lint`, `npm run typecheck`, vitest and `npm run build` in `web/`; expect PASS.**
- [ ] **Step 3: Commit** `[ADEVT-108] Global items page on the shared table and board`.

### Task 6: E2E for the unified global page; docs

**Files:**
- Modify: `test/e2e/tests/navigation/global-view-namespaces.spec.ts`
- Modify: `docs/ARCHITECTURE.md` (only if it describes the global items list or board components; then name `WorkItemBoard`, the shared columns and SLA on `/api/v1/items`)

- [ ] **Step 1: Update the board test's locators** (`board view groups by status category`). Cards are now `listitem`s whose title is a link. Assert:
  - each card inside the `To do` region (`getByRole('listitem').filter({ hasText: itemTitle })`) contains its namespace name
  - its title link has `href` `/<slug>/projects/<KEY>/items/<n>`
  - the `Done` region has no `listitem`s
  Keep every existing security assertion.
- [ ] **Step 2: Add tests** in the same file, each building its own two-namespace world as the file's other tests do:
  - `list shows the shared columns and badges`: at `/d/items`, the column headers include Type and the SLA header (`sla.columnHeader`'s English text), and item A's row shows its type badge.
  - `watch toggles the item in its own namespace`: at `/d/items` (the active namespace is `default`, neither A nor B), hover B's row and click its watch button. Via the API (`/api/v1/user/watchlist`), B's item ID is watched and A's same-key, same-number item is not. This catches both failure modes: a request to the wrong namespace 404s, or watches the wrong item.
  - `Enter opens the highlighted row in its own namespace`: at `/d/items`, filter to B's title with the search box, press `j` then `Enter`; the URL is B's item path.
  - `mobile shows item cards`: with viewport 390×844, `/d/items` shows a `role="button"` card containing B's title, and no table.
  - `board cards show the status badge`: B's card in To do contains the English display name of its status.
- [ ] **Step 3: Run the spec; expect PASS.** Then run the Task 3 and Task 4 project specs once more on the final tree.
- [ ] **Step 4: Update `docs/ARCHITECTURE.md` if it describes the global items list or board (see Files); run `make lint-docs` through `loom job run`; expect PASS.**
- [ ] **Step 5: Commit** `[ADEVT-108] E2E for the unified global items page`.

### Final gates

- [ ] `loom job run -d "make test" -- nix develop -c make test` passes (Go, MCP, web lint/typecheck/vitest/build, docs lint, CI lint).
- [ ] The E2E specs named in Tasks 3, 4 and 6 pass.
