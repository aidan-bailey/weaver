# Graph page, piece 1: the page — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Give the existing work item Graph view a page of its own, under Overview in the sidebar, at project level and at the All level, with the Items pages' filters and a canvas that fills the window.

**Architecture:** The filter, URL and saved-search logic that lives inside the two Items pages moves into hooks, so the Items pages and two new Graph pages share it. The Graph pages render the existing `WorkItemGraphView` in a new fill mode. Navigation comes from the existing tables in `scope.ts` and `sidebarNav.ts`. No API change, no new behaviour in the graph itself.

**Tech Stack:** React 19, TypeScript, TanStack Query, React Router, i18next, Vitest (pure modules only), Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-10-dedicated-graph-page-design.md`, section "Piece 1: the page". Pieces 2 to 5 are out of scope: a click on a node still opens the item page.

## Global Constraints

- Commit messages start with `[ADEVT-565]` and carry no `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path, never `git add -A` or `git commit -a`.
- Every UI string is a key in `web/src/i18n/en.json` and in the eight other locale files (ar, de, es, fr, ja, ko, pt, zh).
- Vitest has no DOM: unit-test pure modules only, in `*.test.ts` beside the source, and keep them free of `@/api/client` (type-only imports of `@/api/*` are fine).
- Anything that fills the window is sized with `--app-fill-h`; an ancestor of the sticky title row clips with `overflow-x-clip`, never `overflow-hidden` or `overflow-auto`; the title row (`sticky-page-header`) is the first child of the page's root.
- A component that observes a query stays mounted while the query is in error.
- No native `title` tooltips, no `window.confirm`, no `eslint-disable`.
- The Items pages must behave exactly as before: same URLs, same remembered state under `workitem_view_state`, same saved searches.
- Run Node through the pinned toolchain and loom's queue. On this machine:
  - web checks: `loom job run --mem 3 -d "web checks" -- nix develop -c sh -c 'cd web && npm ci --no-audit --no-fund && npx vitest run <files> && npm run lint && npm run typecheck'`
  - E2E: `loom job run --lock weaver-e2e --mem 4 -d "E2E" -- nix develop -c make test-e2e` (the full suite, about 6 minutes). Never run `npm ci` while an E2E build is copying `web/`.
  - Run loom jobs in the foreground and wait for the result.

## Review Focus

- **A shared link must not overwrite what the user remembered.** Opening the Graph page from a URL that carries filter params shows that filter and does not save it over the remembered one. (Task 2 keeps the moved `loadedFromUrlRef` rule; Task 4's "a shared link" E2E test pins it.)
- **A project with custom status names.** The first-visit filter is the project's own statuses in the to do and in progress categories, never a fixed list of names. (Task 1, `openStatusNames` unit test.)
- **A saved search that says List, chosen on the Graph page.** The page stays a graph and the URL carries no `view`. (Task 1 `buildUrlParams` unit test; Task 4 E2E test.)
- **No load of the whole project before the filter is known.** The graph query waits until the remembered state or the default is applied, so a first visit never loads up to 1,000 unfiltered items and lays out twice. (Task 4 E2E test counts layouts.)
- **A short or narrow window.** At desktop widths the page never scrolls the window; below `lg` it scrolls like any page and the canvas keeps its old height. (Task 4 E2E test.)

## Kept as it is

- **After a reload, filter changes are not remembered** unless a saved search is active. The Items page treats a URL that carries filter params as a shared link for the whole visit (`loadedFromUrlRef`, cleared only by choosing a saved search or by Clear), and a reload is such a URL. The Graph page inherits this with the hook. Changing it changes the Items page, which this plan must not do.

---

### Task 1: Pure helpers for the project Items view state

Moves the module-level helpers out of `WorkItemListPage.tsx` so a hook and a second page can use them, and adds the two the Graph page needs.

**Files:**
- Create: `web/src/utils/projectItemsParams.ts`
- Create: `web/src/utils/projectItemsParams.test.ts`
- Modify: `web/src/pages/WorkItemListPage.tsx:61-131` (delete the moved helpers, import them)

**Interfaces:**
- Consumes: `WorkItemFilter` (`@/api/workitems`, type only), `SavedSearchFilters` (`@/api/savedSearches`, type only), `ItemsViewMode` (`@/utils/globalItemsParams`), `parseDependency` (`@/utils/dependencies`).
- Produces, all exported from `web/src/utils/projectItemsParams.ts`:
  - `FILTER_PARAMS`, `type FilterParam`, `type SavedFilter` — as they are today at `WorkItemListPage.tsx:71-74`.
  - `interface ProjectViewState` — today's `ViewState` (`:77-85`), renamed.
  - `pickSavedFilter(f: WorkItemFilter): SavedFilter`
  - `urlHasFilterParams(sp: URLSearchParams): boolean`
  - `parseUrlFilter(sp: URLSearchParams): SavedFilter`
  - `buildUrlParams(filter: WorkItemFilter, search: string, view: ItemsViewMode, sort: string, order: string, includeView?: boolean): URLSearchParams` — `includeView` defaults to `true`; with `false` the result never has `view`.
  - `savedSearchFilter(filters: SavedSearchFilters): WorkItemFilter` — the mapping in `handleSelectSearch` (`:373-385`): each non-empty list copied, `dependency` through `parseDependency`, nothing else. Pruning stale label ids (`pruneLabelIds`) stays with the caller.
  - `openStatusNames(statuses: { name: string; category: string }[] | undefined): string[] | undefined` — today's `defaultOpenStatuses` computation (`:176-180`): `undefined` for an empty or missing list, else the distinct names whose category is neither `done` nor `cancelled`, in first-seen order.

- [ ] **Step 1: Write the failing tests** in `web/src/utils/projectItemsParams.test.ts`

```ts
import { describe, expect, it } from 'vitest'
import { buildUrlParams, openStatusNames, parseUrlFilter, pickSavedFilter, savedSearchFilter, urlHasFilterParams } from './projectItemsParams'

describe('buildUrlParams', () => {
  it('leaves out the list view and the default sort', () => {
    expect(buildUrlParams({}, '', 'list', 'created_at', 'desc').toString()).toBe('')
  })
  it('writes filters, search, view and a non-default sort', () => {
    const sp = buildUrlParams({ type: ['bug', 'task'], dependency: 'ready' }, 'leak', 'graph', 'title', 'asc')
    expect(sp.get('type')).toBe('bug,task')
    expect(sp.get('dependency')).toBe('ready')
    expect(sp.get('q')).toBe('leak')
    expect(sp.get('view')).toBe('graph')
    expect(sp.get('sort')).toBe('title')
    expect(sp.get('order')).toBe('asc')
  })
  it('never writes view when includeView is false', () => {
    expect(buildUrlParams({ type: ['bug'] }, '', 'graph', 'created_at', 'desc', false).toString()).toBe('type=bug')
  })
})

describe('parseUrlFilter and urlHasFilterParams', () => {
  it('round-trips what buildUrlParams wrote', () => {
    const filter = { status: ['open', 'in_progress'], labels_any: ['a'], dependency: 'blocked' as const }
    const sp = buildUrlParams(filter, '', 'list', 'created_at', 'desc')
    expect(parseUrlFilter(sp)).toEqual(filter)
    expect(urlHasFilterParams(sp)).toBe(true)
  })
  it('drops an unknown dependency value and reports an empty URL as having none', () => {
    expect(parseUrlFilter(new URLSearchParams('dependency=nonsense'))).toEqual({})
    expect(urlHasFilterParams(new URLSearchParams(''))).toBe(false)
    expect(urlHasFilterParams(new URLSearchParams('view=graph'))).toBe(true)
  })
})

describe('savedSearchFilter', () => {
  it('copies non-empty lists and a valid dependency, and nothing else', () => {
    expect(savedSearchFilter({ q: 'x', type: ['bug'], status: [], dependency: 'ready' })).toEqual({ type: ['bug'], dependency: 'ready' })
    expect(savedSearchFilter({ dependency: 'nonsense' })).toEqual({})
  })
})

describe('openStatusNames', () => {
  it("keeps a project's own names for the open categories", () => {
    const statuses = [
      { name: 'triage', category: 'todo' },
      { name: 'building', category: 'in_progress' },
      { name: 'shipped', category: 'done' },
      { name: 'dropped', category: 'cancelled' },
      { name: 'triage', category: 'todo' },
    ]
    expect(openStatusNames(statuses)).toEqual(['triage', 'building'])
  })
  it('is undefined until statuses have loaded', () => {
    expect(openStatusNames(undefined)).toBeUndefined()
    expect(openStatusNames([])).toBeUndefined()
  })
})

describe('pickSavedFilter', () => {
  it('keeps only the saved keys', () => {
    expect(pickSavedFilter({ type: ['bug'], q: 'x', sort: 'title', limit: 50 })).toEqual({
      type: ['bug'], status: undefined, priority: undefined, assignee: undefined, milestone: undefined, repositories: undefined,
      hierarchy: undefined, labels_all: undefined, labels_any: undefined, labels_none: undefined, dependency: undefined,
    })
  })
})
```

- [ ] **Step 2: Run them and see them fail**

Run the web checks job with `src/utils/projectItemsParams.test.ts`. Expected: FAIL, the module does not exist.

- [ ] **Step 3: Create `web/src/utils/projectItemsParams.ts`**

Move the bodies from `WorkItemListPage.tsx` unchanged, except `buildUrlParams`'s new last parameter. Start the file with a comment saying it is client-free and why.

- [ ] **Step 4: Make `WorkItemListPage.tsx` import them**

Delete `FILTER_PARAMS`, `FilterParam`, `SavedFilter`, `ViewState`, `pickSavedFilter`, `urlHasFilterParams`, `parseUrlFilter`, `buildUrlParams` and `closedCategories` from the page; use `ProjectViewState`, `openStatusNames(allStatuses)` and `savedSearchFilter(ss.filters)` in their places. `pruneLabelIds` and `isItemCompleted` stay in the page.

- [ ] **Step 5: Run the web checks** with `src/utils/projectItemsParams.test.ts`. Expected: tests PASS, lint and typecheck clean.

- [ ] **Step 6: Commit**

```bash
git add web/src/utils/projectItemsParams.ts web/src/utils/projectItemsParams.test.ts web/src/pages/WorkItemListPage.tsx
git commit -m "[ADEVT-565] Web: the project Items page's URL and filter helpers move to a pure module" -- web/src/utils/projectItemsParams.ts web/src/utils/projectItemsParams.test.ts web/src/pages/WorkItemListPage.tsx
```

---

### Task 2: Hooks for the project Items page's view state

Moves the view-state and saved-search logic out of `WorkItemListPage` into a hook, with the two options the Graph page needs. The Items page must behave exactly as before.

**Files:**
- Create: `web/src/hooks/useProjectItemsView.ts`
- Create: `web/src/hooks/useProjectRole.ts`
- Create: `web/src/hooks/useRefreshInterval.ts`
- Modify: `web/src/pages/WorkItemListPage.tsx` (use the three hooks)

**Interfaces:**
- Consumes: everything Task 1 produces.
- Produces:

```ts
// web/src/hooks/useProjectItemsView.ts
export interface ProjectItemsViewOptions {
  projectKey: string
  /** The per-project user setting the view state is remembered under. */
  settingsKey: string
  /** An older filter-only setting to fall back to. */
  legacySettingsKey?: string
  /** Pins the view: see "With fixedView" below. */
  fixedView?: ItemsViewMode
}

export interface ProjectItemsView {
  filter: WorkItemFilter
  search: string
  viewMode: ItemsViewMode
  sort: string
  order: 'asc' | 'desc'
  /** False until the URL, the remembered state or the default has been applied. */
  initialized: boolean
  setFilter: (f: WorkItemFilter) => void
  setSearch: (q: string) => void
  setViewMode: (v: ItemsViewMode) => void
  toggleSort: (sortKey: string) => void
  setOrder: (o: 'asc' | 'desc') => void
  clear: () => void
  /** The current state as a URL query string. */
  paramsString: () => string
  savedSearches: SavedSearch[]
  activeSearchId: string | null
  activeSearch: SavedSearch | null
  hasUnsavedChanges: boolean
  saveModalOpen: boolean
  setSaveModalOpen: (open: boolean) => void
  selectSearch: (s: SavedSearch) => void
  saveNew: (name: string, shared: boolean) => void
  updateExisting: () => void
  renameSearch: (s: SavedSearch, name: string) => void
  deleteSearch: (s: SavedSearch) => void
  reorderSearch: (s: SavedSearch, direction: 'up' | 'down') => void
}

export function useProjectItemsView(opts: ProjectItemsViewOptions): ProjectItemsView

// web/src/hooks/useProjectRole.ts
/** The caller's rights in a project: may change items; may manage shared saved searches. */
export function useProjectRole(projectKey: string): { canEdit: boolean; canManageShared: boolean }

// web/src/hooks/useRefreshInterval.ts
/** The items pages' auto-refresh interval, read from and saved to the `workitems_refresh_interval` preference. */
export function useRefreshInterval(): { refreshInterval: RefreshInterval; setRefreshInterval: (v: RefreshInterval) => void }
```

- [ ] **Step 1: Create `useProjectItemsView`**

Move these blocks of `WorkItemListPage.tsx` into it, keeping their logic and their order of effects:
- the saved view state and legacy setting reads and the save mutation (`:157-161`), keyed by `settingsKey` and `legacySettingsKey` (no legacy read when it is unset);
- the initial URL capture, the state, the three init effects, `saveViewState`, `syncUrl` and the five change handlers (`:182-335`);
- `currentParamsString` (`:345-348`);
- the saved searches (`:351-457`, without `canManageShared`) and `handleClearFilters` (`:459-472`).

The hook calls `useAvailableStatuses` and `useProjectLabels` itself for the default statuses and the label pruning. Handler names map as: `handleFilterChange` → `setFilter`, `handleSearchChange` → `setSearch`, `handleViewChange` → `setViewMode`, `handleSort` → `toggleSort`, `handleOrderChange` → `setOrder`, `handleClearFilters` → `clear`, `handleSelectSearch` → `selectSearch`, `handleSaveNew` → `saveNew`, `handleUpdateExisting` → `updateExisting`, `handleRenameSearch` → `renameSearch`, `handleDeleteSearch` → `deleteSearch`, `handleReorderSearch` → `reorderSearch`.

**With `fixedView`:**
- `viewMode` is always `fixedView`: the URL's `view`, a remembered `viewMode`, a chosen saved search's `view_mode` and `clear` never change it, and `setViewMode` does nothing.
- every URL write passes `includeView = false` to `buildUrlParams`.
- `saveNew` and `updateExisting` store `view_mode: fixedView`, and every snapshot holds `viewMode: fixedView`, so `hasUnsavedChanges` never fires on the view.

- [ ] **Step 2: Create `useProjectRole` and `useRefreshInterval`**

`useProjectRole` holds today's `currentUserRole`, `canEdit` (`:153-154`) and `canManageShared` (`:358`). `useRefreshInterval` holds the preference mirror (`:486-490`) and the save the `RefreshButton`'s `onIntervalChange` does (`:759-762`).

- [ ] **Step 3: Make `WorkItemListPage` use them**

```ts
const view = useProjectItemsView({ projectKey: projectKey ?? '', settingsKey: 'workitem_view_state', legacySettingsKey: 'workitem_filters' })
const { canEdit, canManageShared } = useProjectRole(projectKey ?? '')
const { refreshInterval, setRefreshInterval } = useRefreshInterval()
useAssistantPageExtras({ savedSearchId: view.activeSearchId })
```

The page keeps everything else: the queries, bulk actions, keyboard navigation, the row and filter `sessionStorage` keys, and its JSX, now reading from `view`. `useAssistantPageExtras` stays in the page.

- [ ] **Step 4: Run the web checks** (the whole Vitest suite: `npx vitest run`). Expected: PASS, lint and typecheck clean.

- [ ] **Step 5: Run the full E2E suite.** Expected: PASS. The specs that exercise the moved code are `workitems/filter-persistence.spec.ts`, `workitems/saved-searches.spec.ts`, `workitems/graph-view.spec.ts`, `workitems/workitems-refresh.spec.ts` and `workitems/label-filter.spec.ts`; a failure in any of them is this task's regression.

- [ ] **Step 6: Commit**

```bash
git add web/src/hooks/useProjectItemsView.ts web/src/hooks/useProjectRole.ts web/src/hooks/useRefreshInterval.ts web/src/pages/WorkItemListPage.tsx
git commit -m "[ADEVT-565] Web: the project Items page's view state and saved searches move into hooks" -- web/src/hooks/useProjectItemsView.ts web/src/hooks/useProjectRole.ts web/src/hooks/useRefreshInterval.ts web/src/pages/WorkItemListPage.tsx
```

---

### Task 3: A hook for the All-level filters

**Files:**
- Create: `web/src/hooks/useGlobalItemsFilters.ts`
- Modify: `web/src/utils/globalItemsParams.ts` (one constant)
- Modify: `web/src/utils/globalItemsParams.test.ts` (one test)
- Modify: `web/src/pages/GlobalItemsPage.tsx` (use the hook and `useRefreshInterval`)

**Interfaces:**
- Consumes: `useRefreshInterval` (Task 2).
- Produces:

```ts
// web/src/utils/globalItemsParams.ts
/** The categories of work that is not finished: the Graph page's first-visit filter. */
export const OPEN_CATEGORIES: StatusCategory[] = ['todo', 'in_progress']

// web/src/hooks/useGlobalItemsFilters.ts
export interface GlobalItemsFilters {
  params: GlobalItemsParams
  updateParams: (change: (current: GlobalItemsParams) => GlobalItemsParams) => void
  /** False only while a first visit's default status is being written to the URL. */
  ready: boolean
  /** The search box's text; `setSearch` writes it to the URL once typing pauses. */
  search: string
  setSearch: (q: string) => void
  /** The filter bar's value, and the API's. */
  filter: WorkItemFilter
  setFilter: (f: WorkItemFilter) => void
  itemFilter: GlobalItemFilter
  clear: () => void
  toggleSort: (sortKey: string) => void
  /** One pseudo-status per category, for the status filter. */
  categoryStatuses: WorkflowStatus[]
  /** Every milestone and repository in scope, each named with where it lives. */
  milestones: GlobalMilestone[]
  repositories: GlobalRepo[]
}

export function useGlobalItemsFilters(opts?: { defaultStatus?: StatusCategory[] }): GlobalItemsFilters
```

- [ ] **Step 1: Write the failing test** in `web/src/utils/globalItemsParams.test.ts`

```ts
it('OPEN_CATEGORIES filters to work that is not finished', () => {
  const params = { ...parseGlobalItemsParams(new URLSearchParams('')), status: OPEN_CATEGORIES }
  expect(toGlobalItemFilter(params).status_category).toEqual(['todo', 'in_progress'])
  expect(buildGlobalItemsParams(params).get('status_category')).toBe('todo,in_progress')
})
```

- [ ] **Step 2: Run it and see it fail** (web checks with `src/utils/globalItemsParams.test.ts`). Expected: FAIL, `OPEN_CATEGORIES` is not exported.

- [ ] **Step 3: Add `OPEN_CATEGORIES` and create `useGlobalItemsFilters`**

Move from `GlobalItemsPage.tsx`, unchanged: `params` and `updateParams` (`:58-62`), the search box state (`:64-84`), `itemFilter` (`:98`), the milestone and repository option loading (`:106-126`), `categoryStatuses` (`:128-131`), `filter` and `handleFilterChange` (`:133-159`), `handleClearFilters` (`:161-166`) and `handleSort` (`:168-174`). The hook calls `useGlobalScope` itself.

**With `defaultStatus`:**
- if the URL has no search params at all when the hook mounts, `ready` starts `false`; an effect writes `status: defaultStatus` to the URL with `replace`, then sets `ready` to `true`. It runs once per mount: emptying the status filter later leaves it empty.
- `clear` resets `status` to `defaultStatus` instead of `[]`.

Without `defaultStatus`, `ready` is always `true` and `clear` is today's.

- [ ] **Step 4: Make `GlobalItemsPage` use it** and `useRefreshInterval`. `handleViewChange`, the namespace `MultiSelect`, the queries and the JSX stay in the page.

- [ ] **Step 5: Run the web checks** (`npx vitest run`). Expected: PASS, lint and typecheck clean.

- [ ] **Step 6: Commit**

```bash
git add web/src/hooks/useGlobalItemsFilters.ts web/src/utils/globalItemsParams.ts web/src/utils/globalItemsParams.test.ts web/src/pages/GlobalItemsPage.tsx
git commit -m "[ADEVT-565] Web: the global Items page's filters move into a hook" -- web/src/hooks/useGlobalItemsFilters.ts web/src/utils/globalItemsParams.ts web/src/utils/globalItemsParams.test.ts web/src/pages/GlobalItemsPage.tsx
```

The E2E run of Task 4 is this task's regression gate too (`navigation/global-view-namespaces.spec.ts` and the global test in `workitems/graph-view.spec.ts` exercise the moved code).

---

### Task 4: The two Graph pages, reachable by URL

**Files:**
- Create: `web/src/pages/ProjectGraphPage.tsx`
- Create: `web/src/pages/GlobalGraphPage.tsx`
- Create: `test/e2e/lib/workItemGraph.ts`
- Create: `test/e2e/tests/workitems/graph-page.spec.ts`
- Modify: `web/src/components/workitems/graph/WorkItemGraphView.tsx` (a `fill` prop)
- Modify: `web/src/components/workitems/graph/WorkItemGraphCanvas.tsx:28-43,697` (a `fill` prop)
- Modify: `web/src/components/workitems/ItemsPageHeader.tsx:37-48,58-83` (the toggle becomes optional)
- Modify: `web/src/App.tsx:106` (route), `web/src/pages/ProjectDetailPage.tsx:74` (route)
- Modify: `web/src/i18n/*.json` (one key), `web/src/i18n/i18n.test.ts:20-30`
- Modify: `test/e2e/tests/workitems/graph-view.spec.ts:7-97` (import the moved helpers)

**Interfaces:**
- Consumes: `useProjectItemsView`, `useProjectRole`, `useRefreshInterval` (Task 2), `useGlobalItemsFilters`, `OPEN_CATEGORIES` (Task 3), `useWorkItemGraph`, `graphLayoutKey`, `GraphSource` (`@/hooks/useWorkItemGraph`).
- Produces:
  - `WorkItemGraphViewProps.fill?: boolean` and `WorkItemGraphCanvasProps.fill?: boolean`.
  - `ItemsPageHeaderProps.viewMode?` and `.onViewChange?`: with either unset, the header draws no toggle.
  - `export function ProjectGraphPage()`, `export function GlobalGraphPage()`.
  - Routes `/<ns>/projects/<KEY>/graph` and `/<ns>/graph` (`/d/graph` for all namespaces).
  - The i18n key `sidebar.graph` ("Graph"), which Task 5's sidebar entry also uses.
  - `test/e2e/lib/workItemGraph.ts`: `canvas`, `waitReady`, `nodeState`, `viewportPoint`, `layoutCount`, `visibleNodeCount`, `highlightedNodes`, `nodePagePoint`, `hoverNode`, `completeWorkItem`, `createBlockedPair`, with the `NodeState` and `GraphHandle` types, moved from `graph-view.spec.ts` unchanged.

- [ ] **Step 1: Move the E2E graph helpers** to `test/e2e/lib/workItemGraph.ts` and import them in `graph-view.spec.ts`. No assertion changes.

- [ ] **Step 2: Write the failing E2E spec** `test/e2e/tests/workitems/graph-page.spec.ts`

Use `testUser` and `testProject`, and set data up through `test/e2e/lib/api.ts`. Tests and what each asserts:

1. **`the project Graph page draws open items, with a finished one as a stand-in`**
   - Create a blocked pair; complete the blocker with `completeWorkItem`.
   - `goto('/d/projects/<KEY>/graph')`, `waitReady`.
   - `nodeState(blocked)` matches `{ standIn: false, visible: true }`; `nodeState(blocker)` matches `{ standIn: true }`.
   - The URL has a `status` param and no `view` param.
   - `layoutCount` is `1`.
   - A heading named `Graph` is visible, and no button named `List`, `Board` or `Graph` exists.

2. **`the Graph page remembers its own filter, apart from the Items page`**
   - On the Graph page, type `Blocked` into the search box; wait for the `PUT` that saves the `graph_view_state` setting (arm `waitForResponse` before typing; model: `workitems/filter-persistence.spec.ts`).
   - `goto` the Items page with no params: its search box is empty and its URL has no `q`.
   - `goto` the Graph page with no params: its search box holds `Blocked` and the URL has `q=Blocked`.

3. **`a saved search that says List keeps the page a graph`**
   - `api.createSavedSearch` with `view_mode: 'list'` and `filters: { type: ['bug'] }`.
   - On the Graph page, choose it from the selector (as `graph-view.spec.ts`'s saved-search test opens the selector).
   - The URL has `type=bug` and no `view`; the canvas or the page's empty-state note is still shown; no table is shown.

4. **`the canvas fills a desktop window and the page does not scroll`**
   - Create a blocked pair. At `1440x1200`: `waitReady`; the canvas's box is taller than `720` (60% of the window, its old cap); `document.documentElement.scrollHeight - clientHeight` is `0`.
   - At `1280x720`: the same scroll range is `0`.
   - At `390x844`: the canvas's height is within 2 px of `0.6 * 844`, as on the Items page.

5. **`the All-level Graph page draws items and starts on open categories`**
   - Create a blocked pair. `goto('/d/graph')`, `waitReady`.
   - Both nodes are visible; the URL has `status_category=todo%2Cin_progress` (or its unencoded form) and no `view`; `layoutCount` is `1`.
   - Use the Clear control of the filter bar: the URL still has `status_category=todo,in_progress`.

6. **`a viewer gets no New button`**
   - Model: `a viewer sees no Start button` in `workitems/agent-session.spec.ts`. `createLoggedInUser` (`test/e2e/lib/loom.ts`) with `getAdminToken()`, `api.addMember(…, 'viewer')`, a `browser.newContext` whose `storageState` holds the viewer's `weaver_token`.
   - Create a blocked pair as the owner. As the viewer, open the Graph page and `waitReady`; the header has no button the owner's header has for a new item (read its accessible name from `ItemsPageHeader`). Arm a `waitForResponse` on the project's members request before `goto` and await it before asserting absence (`test/e2e/CLAUDE.md`'s absence rule).

7. **`a shared link shows its filter, survives a reload, and leaves the remembered filter alone`**
   - Remember `Blocked` as in test 2.
   - `goto` the Graph page with `?type=bug`: the search box is empty and the URL keeps `type=bug`.
   - `page.reload()`: the URL still has `type=bug` and the search box is still empty.
   - `goto` the Graph page with no params: the search box holds `Blocked`.

8. **`a canvas chunk that fails to load shows the error with Retry`**
   - As the test of that name in `graph-view.spec.ts`, on `/d/projects/<KEY>/graph`: abort `**/assets/WorkItemGraphCanvas-*.js`, the alert `Couldn't load the graph view` and its `Retry` show, the page's heading and filter bar are still there; `unroute`, click `Retry`, `waitReady`.

- [ ] **Step 3: Run the E2E suite and see the new spec fail.** Expected: the eight tests FAIL (the route renders nothing); every other spec PASSES, which is Task 3's regression gate.

- [ ] **Step 4: Make the header's toggle optional** in `ItemsPageHeader.tsx`: `viewMode` and `onViewChange` become optional, and the `grid grid-cols-3` toggle renders only when both are set.

- [ ] **Step 5: Add fill mode to the view and the canvas**

- `WorkItemGraphCanvas`: with `fill`, the container keeps `h-[60vh] min-h-80` below `lg` and takes its parent's full height from `lg` up; its `relative` wrapper does the same. Without `fill` its classes are today's.
- `WorkItemGraphView`: with `fill`, from `lg` up its root is a flex column that takes the room its parent leaves (`min-h-0`, `flex-1`), the bordered box takes what the cap line, error and toolbar leave, and the stage fills the box. Without `fill` nothing changes. Export the page root's classes beside it:

```ts
/** The root of a page whose graph fills the window from `lg` up; the view must be a direct child. */
export const GRAPH_PAGE_CLASS = 'space-y-4 lg:flex lg:h-(--app-fill-h) lg:flex-col'
```

- [ ] **Step 6: Create `ProjectGraphPage`**

- Root: `<div className={GRAPH_PAGE_CLASS}>`, with `ItemsPageHeader` as its first child (`title={t('sidebar.graph')}`, `headingLevel={2}`, no `viewMode`, `onNew` only when `canEdit`).
- State: `useProjectItemsView({ projectKey, settingsKey: 'graph_view_state', fixedView: 'graph' })`, `useProjectRole`, `useRefreshInterval`, `useAssistantPageExtras({ savedSearchId: view.activeSearchId })`.
- Filter bar: `WorkItemFilters` with the props `WorkItemListPage` passes it (statuses, milestones, repositories, labels, members, the hierarchy and dependency filters, sort, show-dates, save, clear, the two `SavedSearchSelector`s, the `RefreshButton` refetching the graph query), then `SaveSearchModal`.
- Graph: `useWorkItemGraph({ kind: 'project', projectKey, filter: { ...view.filter, q: debouncedSearch || undefined, sort: view.sort, order: view.order } }, { enabled: view.initialized, refetchInterval: refreshInterval })`, search debounced 300 ms with `useDebounce`; `<WorkItemGraphView fill … />` with `namespaceSlug` and `onOpen` as `WorkItemListPage` passes them, minus the `sessionStorage` write.
- `CreateWorkItemModal` as the Items page mounts it, and the `c` shortcut when `canEdit`.

- [ ] **Step 7: Create `GlobalGraphPage`**

- Root and header as above, with the title `t('sidebar.graph')` followed by the `scopeLabel` span and `headingLevel={1}`, as `GlobalItemsPage` writes its title; `onNew` opens `CreateWorkItemModal` as `GlobalItemsPage` does.
- State: `useGlobalItemsFilters({ defaultStatus: OPEN_CATEGORIES })`, `useRefreshInterval`.
- Filter bar: `WorkItemFilters` with the props `GlobalItemsPage` passes it, including the namespace `MultiSelect` under All namespaces.
- Graph: `useWorkItemGraph({ kind: 'global', scope, filter: filters.itemFilter }, { enabled: filters.ready, refetchInterval: refreshInterval })`; `<WorkItemGraphView fill … />` with `namespaceSlug` and `onOpen` as `GlobalItemsPage` passes them.

- [ ] **Step 8: Add the routes**

`web/src/App.tsx`, beside `items` under `/:namespace` > `SidebarLayout`: `<Route path="graph" element={<GlobalGraphPage />} />`. `web/src/pages/ProjectDetailPage.tsx`, beside `items`: `<Route path="graph" element={<ProjectGraphPage />} />`. No `/admin`, `/user` or `/preferences` child is named `graph`; confirm with a grep of `web/src/App.tsx` and the three splat pages before adding it.

- [ ] **Step 9: Add the string**

`"sidebar.graph": "Graph"` in `en.json` after `sidebar.overview`; in each other locale, the value that locale already has for `workitems.view.graph`. Add `'sidebar.graph'` to `SAME_VALUE_ALLOWED` in `web/src/i18n/i18n.test.ts` with the comment the two existing `Graph` keys carry.

- [ ] **Step 10: Run the web checks** (`npx vitest run`). Expected: PASS, lint and typecheck clean.

- [ ] **Step 11: Run the full E2E suite.** Expected: PASS, including the eight new tests and `navigation/sticky-chrome.spec.ts`, `navigation/scroll-fit.spec.ts` and `workitems/graph-view.spec.ts` unchanged.

- [ ] **Step 12: Commit**

```bash
git add web/src/pages/ProjectGraphPage.tsx web/src/pages/GlobalGraphPage.tsx web/src/components/workitems/graph/WorkItemGraphView.tsx web/src/components/workitems/graph/WorkItemGraphCanvas.tsx web/src/components/workitems/ItemsPageHeader.tsx web/src/App.tsx web/src/pages/ProjectDetailPage.tsx web/src/i18n test/e2e/lib/workItemGraph.ts test/e2e/tests/workitems/graph-page.spec.ts test/e2e/tests/workitems/graph-view.spec.ts
git commit -m "[ADEVT-565] Web: a Graph page for a project and for All, with the Items filters and a canvas that fills the window" -- web/src/pages/ProjectGraphPage.tsx web/src/pages/GlobalGraphPage.tsx web/src/components/workitems/graph/WorkItemGraphView.tsx web/src/components/workitems/graph/WorkItemGraphCanvas.tsx web/src/components/workitems/ItemsPageHeader.tsx web/src/App.tsx web/src/pages/ProjectDetailPage.tsx web/src/i18n test/e2e/lib/workItemGraph.ts test/e2e/tests/workitems/graph-page.spec.ts test/e2e/tests/workitems/graph-view.spec.ts
```

---

### Task 5: The sidebar entry, the palette and the docs

**Files:**
- Modify: `web/src/utils/scope.ts:32-42,69,71`
- Modify: `web/src/utils/scope.test.ts:68-100` (the `TABLE`)
- Modify: `web/src/utils/sidebarNav.ts:122-132`
- Modify: `web/src/utils/sidebarNav.test.ts:29-57`
- Modify: `web/src/utils/navigationCatalog.test.ts:69-125`
- Modify: `test/e2e/tests/navigation/sidebar.spec.ts:29`
- Modify: `test/e2e/tests/workitems/graph-page.spec.ts` (two tests)
- Modify: `docs/ARCHITECTURE.md:798` (the Graph view paragraph)

**Interfaces:**
- Consumes: the routes and `sidebar.graph` from Task 4.
- Produces: `'graph'` in `ScopePage`, `PROJECT_PAGES` and `GLOBAL_PAGES`; a `SCOPED_PAGES` entry `{ page: 'graph', labelKey: 'sidebar.graph', icon: Network, end: false }` directly after `overview`.

- [ ] **Step 1: Change the unit tests first**

`scope.test.ts`, add to `TABLE`, each after its level's `overview` row:

```ts
[GLOBAL_SCOPE, 'graph', '/d/graph'],
[NS, 'graph', '/personal/graph'],
[PROJECT, 'graph', '/personal/projects/ADEVT/graph'],
[DEFAULT_PROJECT, 'graph', '/d/projects/TF/graph'],
```

`sidebarNav.test.ts`:
- `ALL_PAGES` gains `'[sidebar.graph]'` as its second entry.
- "links every page of a project": the `to` list gains `'/personal/projects/ADEVT/graph'` second, and the `end` list is `true` followed by eight `false`.
- Agents moves from index `5` to `6` in the two index assertions.
- "greys out the project-only pages under All": the disabled pages are unchanged (`overview`, `issues`, `queues`, `workflows`, `settings`), and the enabled paths are `['/d/graph', '/d/items', '/d/milestones', '/d/repositories']`.

`navigationCatalog.test.ts`:
- both project label lists gain `'sidebar.graph'` after `'sidebar.overview'`; the target assertions become `scope[2]` for items, `scope[5]` for repositories and `scope[6]` for agents, and add `expect(scope[1].target).toEqual({ kind: 'route', to: '/d/projects/TF/graph' })`.
- under All: labels `['sidebar.graph', 'sidebar.items', 'sidebar.milestones', 'sidebar.repositories']`, routes `['/d/graph', '/d/items', '/d/milestones', '/d/repositories']`.
- the namespace test: `['/acme/graph', '/acme/items', '/acme/milestones', '/acme/repositories']`.

- [ ] **Step 2: Run them and see them fail** (web checks with the three test files). Expected: FAIL on every changed assertion.

- [ ] **Step 3: Add `graph` to `scope.ts` and `sidebarNav.ts`**

`scope.ts`: `'graph'` in the `ScopePage` union, and after `'items'` in `PROJECT_PAGES` and `GLOBAL_PAGES`. `sidebarNav.ts`: the `SCOPED_PAGES` entry above, with `Network` added to the `lucide-react` import. It does not go in `PROJECT_ONLY_PAGES`. Leave `ProjectOverviewPage`'s hand-written mobile list alone.

- [ ] **Step 4: Run the web checks** (`npx vitest run`). Expected: PASS, lint and typecheck clean.

- [ ] **Step 5: Add the E2E tests**

`navigation/sidebar.spec.ts:29`: add `'Graph'` after `'Overview'` in the list of link names.

`workitems/graph-page.spec.ts`, two more tests:

1. **`the sidebar lists Graph under Overview, for a project and under All`**
   - On the project's Overview page, the sidebar (`getByTestId('app-sidebar')`) has a link named `Graph` whose `href` ends `/projects/<KEY>/graph`, and it is the link directly after `Overview` (compare the links' order).
   - Clicking it shows the `Graph` heading and marks the link current.
   - On `/d/items`, the sidebar's `Graph` link has `href` `/d/graph` and is not disabled; clicking it shows the `Graph` heading.

2. **`the palette opens the Graph page, for a project and under All`**
   - On the project's Items page, `openPaletteAndType(page, 'Graph')` (`test/e2e/lib/palette.ts`), choose the `Graph` row among `navRows(page)`, and the URL's path ends `/projects/<KEY>/graph`.
   - On `/d/items`, the same steps end at `/d/graph`.

- [ ] **Step 6: Update `docs/ARCHITECTURE.md`**

In the paragraph that begins the work item Graph view (line 798, "beside List and Board (`?view=graph`)"), add that the same view has a page of its own: the routes, `web/src/pages/ProjectGraphPage.tsx` and `web/src/pages/GlobalGraphPage.tsx`, that both draw `WorkItemGraphView` in fill mode, that the project page remembers its filter under the `graph_view_state` user setting through `useProjectItemsView` (`web/src/hooks/useProjectItemsView.ts`), and that the All-level page starts on the open categories.

- [ ] **Step 7: Run the docs lint**: `loom job run --mem 3 -d "docs lint" -- nix develop -c make lint-docs`. Expected: PASS.

- [ ] **Step 8: Run the full E2E suite.** Expected: PASS.

- [ ] **Step 9: Commit**

```bash
git add web/src/utils/scope.ts web/src/utils/scope.test.ts web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/utils/navigationCatalog.test.ts test/e2e/tests/navigation/sidebar.spec.ts test/e2e/tests/workitems/graph-page.spec.ts docs/ARCHITECTURE.md
git commit -m "[ADEVT-565] Web: Graph sits under Overview in the sidebar and the palette; docs name the page" -- web/src/utils/scope.ts web/src/utils/scope.test.ts web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/utils/navigationCatalog.test.ts test/e2e/tests/navigation/sidebar.spec.ts test/e2e/tests/workitems/graph-page.spec.ts docs/ARCHITECTURE.md
```
