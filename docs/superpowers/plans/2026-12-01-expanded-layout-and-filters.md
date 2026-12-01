# Expanded Default Layout, Centered Narrow Pages & Unclipped Filter Bar Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Default Weaver to the `'expanded'` layout, center narrow settings/reading pages inside the content pane, and switch desktop `WorkItemFilters` to content-sized wrapping triggers so filter labels never clip.

**Architecture:** Flip the fallback layout in `LayoutContext` from `'centered'` to `'expanded'`, add `mx-auto` to the narrow (`max-w-3xl` / `max-w-4xl` / `max-w-xl`) page wrappers across project, system admin, preferences, and namespace views, and replace `flex-1 min-w-0` filter slots in `WorkItemFilters` with `shrink-0` triggers inside a `flex-wrap` row plus a right-aligned action group and viewport-aware `MultiSelect` dropdown alignment. Verify with `npm run lint`, `make test-web`, and Playwright E2E tests covering layout default/persistence, narrow-page centering, and unclipped filter labels.

**Tech Stack:** React 19, TypeScript, Tailwind CSS v4, Vitest, Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-01-expanded-layout-and-filters-design.md`

## Global Constraints

- Existing users with a saved `'centered'` preference in `localStorage` (`weaver_layout`) or the user preferences API (`layout`) must keep `'centered'`.
- Keep the `'centered'` vs `'expanded'` preference toggle in `web/src/pages/AppearancePage.tsx` working in both directions.
- Do not change root font sizes (`ThemeContext.tsx`), sidebar widths (`AppSidebar.tsx`), `DataTable` column definitions, or mobile (`< lg`) filter modal behavior.
- Do not add new UI strings or make backend/API/schema changes.
- Preserve explicit-width `MultiSelect` callers (`DirectoryUsersTab` `w-44`, mobile filter modal) and existing E2E filter selectors.
- Run `cd web && npm run lint` and `make test-web` (never bare `npm`/`go` without `mise` unless activated), and never add `Co-Authored-By` trailers to commits.

## Review Focus

- **Saved `'centered'` preference survives default flip:** A user who explicitly selected `'centered'` must remain `'centered'` after navigation/reload rather than reverting to `'expanded'` (pinned in Task 1 E2E).
- **No filter label clipping with active count badges at narrow desktop widths (`1024px` and `1280px`):** With milestones, repositories, and active selection badges rendered simultaneously on `WorkItemListPage`, every desktop filter button label satisfies `scrollWidth <= clientWidth` and the page has no horizontal overflow (pinned in Task 3 E2E).
- **Long saved search name truncates within `max-w-[15rem]`:** A 60-character saved search name must truncate cleanly inside `SavedSearchSelector` without pushing the filter bar into horizontal overflow (pinned in Task 3 E2E).
- **Dropdown near right viewport edge does not overflow off-screen:** Opening a `MultiSelect` positioned near the right edge of a wrapped row aligns its menu to `right-0` when `left + 180px > window.innerWidth` (pinned in Task 3).
- **Narrow pages center inside the content pane on wide screens and fit cleanly on narrow screens:** On a wide viewport (`1600px+`) in `'expanded'` mode, `ProjectWorkflowsPage` and `PreferencesPage` have balanced left/right whitespace inside the content pane to the right of the sidebar, while `TeamDetailPage` stays flush-left for its 70/30 `OncallTab` calendar (pinned in Task 2 E2E).

---

### Task 1: Switch Default Layout to `'expanded'`

**Files:**
- Modify: `web/src/contexts/LayoutContext.tsx:21-25`
- Test: `test/e2e/tests/preferences/layout.spec.ts`

**Interfaces:**
- Produces: `LayoutContext` defaults `getStoredLayout()` to `'expanded'` when `localStorage.getItem('weaver_layout')` is unset or invalid; `'centered'` stored in `localStorage` or returned by the `layout` preference API still activates `'centered'`.

- [ ] **Step 1: Update `test/e2e/tests/preferences/layout.spec.ts` to assert `'expanded'` default and `'centered'` toggle/persistence**

Update the two existing tests in `test/e2e/tests/preferences/layout.spec.ts`:
- Test 1 (`switch between expanded and centered layout modes`):
  - Navigate to `/preferences/appearance` with fresh user state; assert `nav > div` does **not** contain `max-w-7xl` by default.
  - Check `/d/projects/${testProject.key}/items` and `/user/inbox` in default expanded mode (`main > div` does not contain `max-w-7xl`).
  - Click `Centered` button; assert `nav > div` and `/d/projects/${testProject.key}/items` `main > div` contain `max-w-7xl`.
  - Click `Expanded` button; assert `nav > div` and `/d/projects/${testProject.key}/items` `main > div` no longer contain `max-w-7xl`.
- Test 2 (`centered layout preference persists across page navigation`):
  - Set `Centered` on `/preferences/appearance`, navigate to `/d/projects/${testProject.key}/items` and reload; assert `main > div` still contains `max-w-7xl`.
  - Reset back to `Expanded` at the end of the test.

- [ ] **Step 2: Change default fallback in `web/src/contexts/LayoutContext.tsx:21-25`**

In `getStoredLayout(): Layout`, return `'expanded'` instead of `'centered'` when `localStorage.getItem(LAYOUT_KEY)` is not a valid `Layout`.

- [ ] **Step 3: Run frontend lint and build checks**

Run: `cd web && mise exec -- npm run lint && cd .. && make test-web`
Expected: ESLint passes with 0 errors, Vitest passes, `tsc -b && vite build` succeeds.

- [ ] **Step 4: Commit Task 1**

```bash
git add web/src/contexts/LayoutContext.tsx test/e2e/tests/preferences/layout.spec.ts
git commit -m "feat(web): default layout preference to expanded"
```

---

### Task 2: Center Narrow Config and Reading Pages

**Files:**
- Modify: `web/src/pages/ProjectWorkflowsPage.tsx:148`
- Modify: `web/src/pages/ProjectOverviewPage.tsx:102`
- Modify: `web/src/pages/ProjectSettingsPage.tsx:488`
- Modify: `web/src/pages/MilestonesPage.tsx:65`
- Modify: `web/src/pages/MilestoneDashboardPage.tsx:181`
- Modify: `web/src/pages/QueuesPage.tsx:65`
- Modify: `web/src/pages/QueueSettingsPage.tsx:52,65`
- Modify: `web/src/pages/TeamsPage.tsx:83`
- Modify: `web/src/pages/SystemWorkflowsPage.tsx:78`
- Modify: `web/src/pages/SystemGeneralPage.tsx:48`
- Modify: `web/src/pages/SystemFeaturesPage.tsx:37`
- Modify: `web/src/pages/SystemIntegrationsPage.tsx:121`
- Modify: `web/src/pages/SystemAuthenticationPage.tsx:314`
- Modify: `web/src/pages/SystemAPIKeysPage.tsx:168`
- Modify: `web/src/pages/PreferencesPage.tsx:50`
- Modify: `web/src/pages/NamespaceSettingsPage.tsx:240`
- Modify: `web/src/pages/NamespaceCreatePage.tsx:47`
- Test: `test/e2e/tests/preferences/layout.spec.ts`

**Interfaces:**
- Consumes: `LayoutContext` defaulting to `'expanded'` from Task 1.
- Produces: Every listed narrow page centers its `max-w-3xl` / `max-w-4xl` / `max-w-xl` container horizontally inside the content area via `mx-auto`. `TeamDetailPage` remains untouched (flush-left) so its header, full-width tabs, and 70/30 `OncallTab` calendar stay aligned.

- [ ] **Step 1: Add `mx-auto` to all Project narrow pages**

Add `mx-auto` to the outer `max-w-3xl` / `max-w-4xl` container in:
- `web/src/pages/ProjectWorkflowsPage.tsx:148` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/ProjectOverviewPage.tsx:102` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/ProjectSettingsPage.tsx:488` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/MilestonesPage.tsx:65` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/MilestoneDashboardPage.tsx:181` (`max-w-4xl mx-auto space-y-6`)
- `web/src/pages/QueuesPage.tsx:65` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/QueueSettingsPage.tsx:52` (`max-w-3xl mx-auto`) and `:65` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/TeamsPage.tsx:83` (`max-w-3xl mx-auto space-y-6`)

- [ ] **Step 2: Add `mx-auto` to all System Admin, Preferences, and Namespace narrow pages**

Add `mx-auto` to:
- `web/src/pages/SystemWorkflowsPage.tsx:78` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/SystemGeneralPage.tsx:48` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/SystemFeaturesPage.tsx:37` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/SystemIntegrationsPage.tsx:121` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/SystemAuthenticationPage.tsx:314` (`max-w-3xl mx-auto space-y-6`)
- `web/src/pages/SystemAPIKeysPage.tsx:168` (`max-w-3xl mx-auto`)
- `web/src/pages/PreferencesPage.tsx:50` — wrap `<Routes>` inside `<div className="flex-1 min-w-0"><div className="max-w-3xl mx-auto">...</div></div>` so `flex-1` occupies the full right-hand pane and `mx-auto` centers cleanly inside it without shifting `gap-*` flex behavior.
- `web/src/pages/NamespaceSettingsPage.tsx:240` — wrap content inside `<div className="flex-1 min-w-0"><div className="max-w-3xl mx-auto space-y-6">...</div></div>`.
- `web/src/pages/NamespaceCreatePage.tsx:47` — wrap content inside `<div className="flex-1 min-w-0"><div className="max-w-xl mx-auto">...</div></div>`.

- [ ] **Step 3: Add narrow-page centering E2E test to `test/e2e/tests/preferences/layout.spec.ts`**

Add a test `narrow pages are centered inside content pane in expanded mode`:
- Set viewport to `{ width: 1680, height: 900 }`.
- Navigate to `/d/projects/${testProject.key}/workflows` and `/preferences/appearance`.
- On each page, measure the content pane (`main > div > div > div.flex-1`) and its inner `max-w-3xl` child bounding boxes: assert `Math.abs((child.x - pane.x) - ((pane.x + pane.width) - (child.x + child.width))) < 4` and `(child.x - pane.x) > 40`, plus `document.documentElement.scrollWidth <= window.innerWidth`.

- [ ] **Step 4: Run frontend lint and build checks**

Run: `cd web && mise exec -- npm run lint && cd .. && make test-web`
Expected: ESLint passes with 0 errors, Vitest passes, `tsc -b && vite build` succeeds.

- [ ] **Step 5: Commit Task 2**

```bash
git add web/src/pages/ProjectWorkflowsPage.tsx web/src/pages/ProjectOverviewPage.tsx web/src/pages/ProjectSettingsPage.tsx web/src/pages/MilestonesPage.tsx web/src/pages/MilestoneDashboardPage.tsx web/src/pages/QueuesPage.tsx web/src/pages/QueueSettingsPage.tsx web/src/pages/TeamsPage.tsx web/src/pages/SystemWorkflowsPage.tsx web/src/pages/SystemGeneralPage.tsx web/src/pages/SystemFeaturesPage.tsx web/src/pages/SystemIntegrationsPage.tsx web/src/pages/SystemAuthenticationPage.tsx web/src/pages/SystemAPIKeysPage.tsx web/src/pages/PreferencesPage.tsx web/src/pages/NamespaceSettingsPage.tsx web/src/pages/NamespaceCreatePage.tsx test/e2e/tests/preferences/layout.spec.ts
git commit -m "feat(web): center narrow config and reading pages inside content pane"
```

---

### Task 3: Content-Sized Wrapping Desktop Filter Bar

**Files:**
- Modify: `web/src/components/ui/MultiSelect.tsx:27-115`
- Modify: `web/src/components/workitems/SavedSearchSelector.tsx:254-268`
- Modify: `web/src/components/workitems/WorkItemFilters.tsx:135-195`
- Test: `test/e2e/tests/workitems/filters-layout.spec.ts`

**Interfaces:**
- Produces:
  - `MultiSelect` keeps `w-full` on its trigger `<button>` (preserving explicit-width callers like `DirectoryUsersTab` `w-44` and full-width mobile modals), adds `whitespace-nowrap` on the trigger `<span className="truncate whitespace-nowrap">` so unconstrained `shrink-0` parents measure full label width, and aligns its open dropdown with `right-0` if `ref.current.getBoundingClientRect().left + 180 > window.innerWidth` (else `left-0`).
  - `SavedSearchSelector` desktop trigger label uses `truncate whitespace-nowrap` so `"Saved search"` fits naturally while long names truncate at the parent's `max-w-[15rem]`.
  - `WorkItemFilters` desktop bar (`hidden lg:flex flex-wrap items-center gap-2`) wraps `leadingContent` and each `MultiSelect` in `shrink-0`, wraps `savedSearchSelector` in `shrink-0 max-w-[15rem]`, and groups `onSave`, `onClearFilters`, and `trailingContent` in a single `ml-auto flex items-center gap-2 shrink-0` container.

- [ ] **Step 1: Update `web/src/components/ui/MultiSelect.tsx`**

- Add `const [alignRight, setAlignRight] = useState(false)` state.
- When opening the dropdown (`!open`), check `const rect = ref.current?.getBoundingClientRect()` and set `setAlignRight(!!rect && rect.left + 180 > window.innerWidth)`.
- Update trigger label span at line 101 to `className="truncate whitespace-nowrap"`.
- Update dropdown container at line 113 to apply `${alignRight ? 'right-0' : 'left-0'}` alongside `absolute z-20 mt-1 ${dropdownWidthClass ?? 'w-full'} min-w-[180px] ...`.

- [ ] **Step 2: Update `web/src/components/workitems/SavedSearchSelector.tsx:254-267`**

Ensure the desktop button keeps `w-full` and updates the label span at line 262 to `className="truncate whitespace-nowrap"` so unconstrained default `"Saved search"` never clips while long custom saved search names truncate at `max-w-[15rem]`.

- [ ] **Step 3: Refactor desktop filter bar in `web/src/components/workitems/WorkItemFilters.tsx:135-195`**

Replace the `hidden lg:flex items-end gap-2` container and `flex-1 min-w-0` wrappers with:
- Outer container: `hidden lg:flex flex-wrap items-center gap-2` (add `data-testid="desktop-filter-bar"` for clear E2E targeting without fragile DOM traversal).
- `leadingContent`: `<div className="shrink-0">{leadingContent}</div>`
- `savedSearchSelector`: `<div className="shrink-0 max-w-[15rem]">{savedSearchSelector}</div>`
- Each `MultiSelect` filter (Type, Priority, Status, Assignee, Milestone, Repository): `<div className="shrink-0">...</div>`
- Trailing action group (rendered when `onSave || onClearFilters || trailingContent`): `<div className="ml-auto flex items-center gap-2 shrink-0">...</div>` containing the Save button, Clear button, and `trailingContent`.

- [ ] **Step 4: Write E2E test `test/e2e/tests/workitems/filters-layout.spec.ts`**

Create `test/e2e/tests/workitems/filters-layout.spec.ts` using `testUser` / `testProject` fixtures and API helpers (`createMilestone`, `createSavedSearch` with a 60-char name):
- Test 1 (`filter labels are not clipped at 1024px and 1280px with active badges`):
  - Create a milestone via API so the `Milestone` dropdown renders.
  - Navigate to `/d/projects/${testProject.key}/items` with `status` and `milestone` filters selected (count badges visible).
  - For both `{ width: 1280, height: 800 }` and `{ width: 1024, height: 800 }`:
    - Assert every filter button label inside `[data-testid="desktop-filter-bar"]` (excluding a long saved search name) satisfies `el.scrollWidth <= el.clientWidth`.
    - Assert `document.documentElement.scrollWidth <= window.innerWidth`.
- Test 2 (`long saved search name truncates within max-w-[15rem] without overflow`):
  - Select a 60-char saved search at `{ width: 1280, height: 800 }`.
  - Assert the saved search button's bounding box width is `<= 280` (within `15rem` at `17.6px` root font size) and `document.documentElement.scrollWidth <= window.innerWidth`.

- [ ] **Step 5: Run frontend lint, unit tests, build, and targeted E2E verification**

Run:
- `cd web && mise exec -- npm run lint`
- `make test-web`
- Run E2E verification (via `make test-e2e` or dev-server targeted specs per `docs/claude/e2e-dev-server.md` if stack is running, followed by full verification before completion).
Expected: Lint, Vitest, build, and Playwright tests all pass.

- [ ] **Step 6: Commit Task 3**

```bash
git add web/src/components/ui/MultiSelect.tsx web/src/components/workitems/SavedSearchSelector.tsx web/src/components/workitems/WorkItemFilters.tsx test/e2e/tests/workitems/filters-layout.spec.ts
git commit -m "feat(web): prevent desktop filter label clipping with wrapping content-sized triggers"
```
