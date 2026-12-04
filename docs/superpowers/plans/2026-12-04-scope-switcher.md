# Scope Switcher (desktop + mobile) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Namespace and Project dropdowns at the top of the desktop sidebar and the mobile hamburger menu. Switching keeps the page and the filters that still apply, with no full reload and no sidebar remount. The top bar's and sidebar's old switchers go.

**Architecture:** The desktop sidebar moves into one layout route under `/:namespace`, so it stays mounted across scope switches. A `ScopeSwitcher` rendered by `AppSidebar` drives ADEVT-134's `useScope().setScope`. `setScope` gains query-string carry-over (a pure function in `scope.ts`) and tags its navigation with `location.state` so the mobile menu can stay open.

**Tech Stack:** React 19, React Router 7 (`react-router-dom` 7.13), TanStack Query 5.90, i18next, Tailwind; Vitest (no DOM); Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-04-scope-switcher-design.md` (approved). Read it first; this plan argues from it.

## Global Constraints

- Commit messages start with `[ADEVT-138]`. No `Co-Authored-By` trailer (the commit-msg hook rejects it). Stage by path (`git add <paths>`), never `git add -A`/`.`/`commit -a`.
- Toolchain: mise isn't installed on this machine. Run Node through `nix develop -c` from the repo root, and run anything that compiles or tests through loom's queue: `loom job run -d "<what>" -- nix develop -c sh -c 'cd web && <cmd>'`. `web/node_modules` doesn't exist yet in this worktree; Task 1 Step 1 installs it.
- Every UI string goes in `web/src/i18n/en.json` and all 8 other locales (`ar de es fr ja ko pt zh`), translated, never copied English. `web/src/i18n/i18n.test.ts` enforces this.
- Unit tests only for pure, client-free modules (`*.test.ts` beside the source). Never import `@/api/client` from a tested module, directly or indirectly.
- No `eslint-disable` comments. Fix the finding instead. `npm run lint` must pass.
- No native `title` tooltips. Use the `relative group/<name>` + absolutely positioned `<span>` pattern `AppSidebar` already uses.
- Dropdowns in the sticky sidebar cap their height and scroll inside: `max-h-[40dvh] overflow-y-auto`.
- Never use `overflow-hidden`/`overflow-auto` on an ancestor of the sidebar or a page's title row; keep each page's `sticky-page-header` a direct child of the page's root element.
- ADEVT-136 edits `AppSidebar.tsx`, `AppShell.tsx` (the clear-on-404/403 effect) and `mobile-hamburger.spec.ts` on another branch. Don't touch the nav-list builders (`sidebarNav.ts`, `navigationCatalog.ts`), `CommandPalette.tsx`, `useNavigationCatalog.ts`, `sidebar.spec.ts` or `command-palette.spec.ts` beyond what a task names. Keep `AppShell`'s clear-on-404/403 effect.
- E2E runs only as the full Docker suite (`scripts/e2e-docker.sh` takes no spec argument). Run it with the shared lock: `loom job run --lock weaver-e2e -d "e2e" -- nix develop -c make test-e2e`. Specs needing namespaces go in files whose name contains `namespace` (the `namespace` Playwright project matches the path).

## Review Focus

1. **Mobile menu after a project switch that lands on Items with no carried params.** `WorkItemListPage` then `setSearchParams(..., {replace: true})` with no state. The menu must stay open (Task 6's ref reads the state only when the pathname changes; Task 8 asserts the menu is still visible after landing).
2. **Switching into an uncached project.** The spinner must render inside the content area while the sidebar stays (Task 3). Task 8's sidebar-marker test switches to a freshly created project, so it is uncached.
3. **A remembered or typed scope naming a project not in `useAllProjects()`.** The Project trigger shows the bare key, and the dropdown still opens and lists the rest (Task 5; Task 4's `scopeProjectLabel` test).
4. **Namespace switch blanking the Project list.** `['projects','all']` must survive `syncFromUrl`'s reset (Task 5 Step 1; Task 8's namespace spec opens the Project dropdown straight after a namespace switch and expects rows without a loading state).
5. **The unsaved-changes guard on a switch.** When the guard blocks (a comment draft on a work item), "Keep editing" must leave the user in place, and "Discard" must complete the switch with its stored options (Task 2's `confirmNavigation` replays them; Task 8's `a switch with an unsaved comment asks first` test covers both).

---

### Task 1: Query-string carry-over and the scope-switch marker (pure)

**Files:**
- Modify: `web/src/utils/scope.ts`
- Test: `web/src/utils/scope.test.ts`

**Interfaces:**
- Produces:
  - `carryParams(from: Scope, to: Scope, page: ScopePage | null, search: string): string`, the query string for the target URL without the leading `?`, or `''` when nothing carries. `search` may start with `?`.
  - `SCOPE_SWITCH_STATE: { readonly scopeSwitch: true }`
  - `isScopeSwitch(state: unknown): boolean`

The rules (spec, "Carrying filters and view mode"). "Project page" means `to`/`from` has a `projectKey`; anything else is a namespace-level page (`GlobalItemsPage`).
- Only `page === 'items'` carries anything.
- Always: `q`, `view`, `type`, `priority`, `sort`, `order`. Both Items pages share `useWorkItemColumns`, so they offer the same sort keys.
- Assignee: read `assignee` (project) or `assignees` (namespace level), keep only `me` and `unassigned`, write to the target's name, and drop the param if nothing remains. The global page offers only those two values; user IDs are dropped.
- `status_category`: only when both sides are namespace level. Project `status` never carries.
- Milestone and repositories: only when `to` contains `from`, meaning `to.projectKey === null` and (`to.namespace === 'default'` or `to.namespace === from.namespace`). Project `milestone` becomes `milestones`; `repositories` keeps its name.
- `namespace`: only when both sides are namespace level and `to.namespace === 'default'`.
- `label`: only when both sides are namespace level.
- `hierarchy`, `dependency`: only when both sides are project pages.
- Everything else is dropped.

- [ ] **Step 1: Install web dependencies (once per worktree)**

Run: `loom job run -d "npm ci web" -- nix develop -c sh -c 'cd web && npm ci'`
Expected: exits 0; `web/node_modules` exists.

- [ ] **Step 2: Write the failing tests** in `scope.test.ts`. Compare results with `const q = (s: string) => Object.fromEntries(new URLSearchParams(s))`. Fixtures:

```ts
const GLOBAL = { namespace: 'default', projectKey: null }
const NS = { namespace: 'acme', projectKey: null }
const NS2 = { namespace: 'beta', projectKey: null }
const PA = { namespace: 'acme', projectKey: 'ALPHA' }
const PB = { namespace: 'acme', projectKey: 'BRAVO' }
const PD = { namespace: 'default', projectKey: 'DELTA' }
```

`describe('carryParams')`:
- `carries nothing from a page other than items`: `carryParams(NS, PA, 'milestones', 'view=board')` → `''`; `carryParams(NS, PA, null, 'view=board')` → `''`.
- `carries nothing when the source has no params`: `carryParams(NS, PA, 'items', '')` → `''`.
- `carries search, view, type, priority and sort at every level`: for each of `[NS,PA] [PA,NS] [PA,PB] [GLOBAL,NS] [NS,GLOBAL]`, `q(carryParams(a, b, 'items', 'q=bug&view=board&type=task&priority=high&sort=title&order=asc'))` equals `{ q:'bug', view:'board', type:'task', priority:'high', sort:'title', order:'asc' }`.
- `accepts a leading question mark`: `q(carryParams(NS, PA, 'items', '?view=board'))` → `{ view: 'board' }`.
- `keeps only me and unassigned of an assignee filter, under the target page's name`: `PA→NS 'assignee=me,u-123,unassigned'` → `{ assignees: 'me,unassigned' }`; `NS→PA 'assignees=me'` → `{ assignee: 'me' }`; `PA→PB 'assignee=u-123'` → `{}`; `PA→PB 'assignee=unassigned'` → `{ assignee: 'unassigned' }`.
- `carries status categories between namespace-level pages only`: `GLOBAL→NS 'status_category=todo,done'` → `{ status_category: 'todo,done' }`; `NS→PA 'status_category=todo'` → `{}`; `PA→NS 'status=open'` → `{}`; `PA→PB 'status=open'` → `{}`.
- `carries milestone and repository IDs only into a scope that contains the old one`: `PA→NS 'milestone=m1&repositories=r1'` → `{ milestones:'m1', repositories:'r1' }`; `PA→GLOBAL` same input → same; `PD→GLOBAL 'milestone=m1'` → `{ milestones:'m1' }`; `NS→GLOBAL 'milestones=m1&repositories=r1'` → `{ milestones:'m1', repositories:'r1' }`; `GLOBAL→NS 'milestones=m1'` → `{}`; `NS→NS2 'milestones=m1'` → `{}`; `PA→PB 'milestone=m1'` → `{}`; `NS→PA 'milestones=m1'` → `{}`.
- `keeps the namespace filter only when the target is Global`: `NS→GLOBAL 'namespace=acme'` → `{ namespace:'acme' }`; `GLOBAL→NS 'namespace=acme'` → `{}`; `GLOBAL→PA 'namespace=acme'` → `{}`.
- `carries label between namespace-level pages only`: `GLOBAL→NS 'label=x'` → `{ label:'x' }`; `NS→PA 'label=x'` → `{}`.
- `carries hierarchy and dependency between projects only`: `PA→PB 'hierarchy=top&dependency=blocked'` → `{ hierarchy:'top', dependency:'blocked' }`; `PA→NS` same input → `{}`.
- `drops params it does not know`: `NS→PA 'foo=1&view=board'` → `{ view:'board' }`.

`describe('isScopeSwitch')`: true for `SCOPE_SWITCH_STATE` and `{ scopeSwitch: true }`; false for `null`, `undefined`, `'x'`, `{}`, `{ scopeSwitch: false }`.

- [ ] **Step 3: Run the tests and see them fail**

Run: `loom job run -d "vitest scope" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/scope.test.ts'`
Expected: FAIL, `carryParams` / `isScopeSwitch` not exported.

- [ ] **Step 4: Implement** `carryParams`, `SCOPE_SWITCH_STATE` and `isScopeSwitch` in `scope.ts`. Build the output with `URLSearchParams`. Keep the module client-free, and update its header comment to mention the carry-over.

- [ ] **Step 5: Run the tests and see them pass** (same command). Expected: PASS, including the existing `scope.test.ts` cases.

- [ ] **Step 6: Commit**

```bash
git add web/src/utils/scope.ts web/src/utils/scope.test.ts
git commit -m "[ADEVT-138] Carry the Items page's filters across a scope switch"
```

---

### Task 2: `setScope` carries the query string and marks its navigation

**Files:**
- Modify: `web/src/contexts/NavigationGuardContext.tsx`
- Modify: `web/src/hooks/useScope.ts`

**Interfaces:**
- Consumes: `carryParams`, `SCOPE_SWITCH_STATE` (Task 1).
- Produces: `guardedNavigate(path: string, options?: { state?: unknown }) => void`. Existing one-argument callers are unchanged. `setScope` navigates to `scopeTarget(next, page) + (qs ? '?' + qs : '')` with `{ state: SCOPE_SWITCH_STATE }`.

- [ ] **Step 1: Extend `guardedNavigate`.** Change the interface type and the implementation to pass `options` through to `navigate(path, options)`. When the guard blocks, store `options` in a ref beside `pendingPath`; `confirmNavigation` navigates with the stored options and clears both. `pendingPath` stays a `string | null`.

- [ ] **Step 2: Carry params in `setScope`.** Read `search` from `useLocation()`. On a scoped route, call `guardedNavigate(target, { state: SCOPE_SWITCH_STATE })`, where `target` is `scopeTarget(next, pageFromPath(pathname))` plus `?` and `carryParams(scope, next, pageFromPath(pathname), search)` when non-empty. Add `search` to the `useCallback` deps. Rewrite the doc comment's "The query string is not carried over" sentence to say which params carry (point at `carryParams`) and that the navigation carries `SCOPE_SWITCH_STATE`. The unscoped-page branch is unchanged.

- [ ] **Step 3: Typecheck and lint**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint'`
Expected: both exit 0.

- [ ] **Step 4: Commit**

```bash
git add web/src/contexts/NavigationGuardContext.tsx web/src/hooks/useScope.ts
git commit -m "[ADEVT-138] Carry filters and mark the navigation when the scope changes"
```

---

### Task 3: One shared layout for every namespace route

**Files:**
- Modify: `web/src/App.tsx:98-108`
- Modify: `web/src/components/SidebarLayout.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx`
- Modify: `web/src/pages/ProjectListPage.tsx` (the three branches at about lines 249-290)
- Modify: `web/src/pages/NamespaceSettingsPage.tsx` (the two branches at about lines 96-107 and 237-241)
- Modify: `web/src/components/AppSidebar.tsx`
- Modify: `web/src/components/NamespaceGuard.tsx`
- Modify: `web/src/components/AppShell.tsx:397`

**Interfaces:**
- Consumes: `useScope()` (ADEVT-134), `setLastProjectKey` (`web/src/hooks/useLastProjectKey.ts`).
- Produces:
  - `AppSidebar` props become `{ mobileOnly?: boolean }`; `projectKey` and `customerProject` are gone.
  - The desktop sidebar `<nav>` carries `data-testid="app-sidebar"` (Task 8 tags it to prove it wasn't remounted).
  - Every `/:namespace/*` page renders inside `SidebarLayout`.

- [ ] **Step 1: Route tree.** In `App.tsx`, make `<Route element={<SidebarLayout />}>` the only child of the `/:namespace` route, wrapping `projects`, `projects/:projectKey/*`, `items`, `milestones`, `repositories`, `agents` and `settings`. Rewrite `SidebarLayout`'s doc comment: it's the frame and desktop sidebar for every namespace page, drawn once, so a scope switch keeps the sidebar mounted (ADEVT-138).

- [ ] **Step 2: Pages stop drawing the frame.**
  - `ProjectDetailPage`: no container, gap div or `AppSidebar`; drop the `useSidebar`/`useLayout` imports. The customer branch returns its `<Routes key={projectKey}>` directly. Loading returns `<div className="flex items-center justify-center py-24"><Spinner size="lg" /></div>`. The error branch returns `<p className="text-red-600">{t('projects.notFound')}</p>`. The member branch returns `<Routes key={project.key}>`. The key makes a project → project switch remount the page so `WorkItemListPage` reads the carried params.
  - `ProjectListPage` and `NamespaceSettingsPage`: every branch drops the frame and `AppSidebar`, keeping only what was inside `flex-1 min-w-0`. Return a fragment where the old content div held several children, so `sticky-page-header` stays a direct child of `SidebarLayout`'s content div, which is where it sits today. Drop imports that become unused.

- [ ] **Step 3: Sidebar reads the scope.** In `AppSidebar`: remove the `projectKey` and `customerProject` props, the `setLastProjectKey` effect and the `useLastProjectKey` import. Set `const activeProjectKey = scope.projectKey ?? undefined` from `useScope()`, and set `isCustomerProject = isCustomerInProject(user, activeProjectKey)`. Add `data-testid="app-sidebar"` to the desktop `<nav>`. In `AppShell`, render `<AppSidebar mobileOnly />`.

- [ ] **Step 4: The last-project write moves.** In `NamespaceGuard`'s scope effect, also call `setLastProjectKey(scopeProjectKey)` when `scopeProjectKey` is non-null.

- [ ] **Step 5: Gates**

Run: `loom job run -d "test-web" -- nix develop -c make test-web`
Expected: lint, Vitest, typecheck and build all pass. Then `grep -rn "<AppSidebar" web/src`: only `SidebarLayout`, `AppShell` (`mobileOnly`), `InboxPage` and `NamespaceCreatePage` remain, none with `projectKey` or `customerProject`.

- [ ] **Step 6: Commit**

```bash
git add web/src/App.tsx web/src/components/SidebarLayout.tsx web/src/pages/ProjectDetailPage.tsx web/src/pages/ProjectListPage.tsx web/src/pages/NamespaceSettingsPage.tsx web/src/components/AppSidebar.tsx web/src/components/NamespaceGuard.tsx web/src/components/AppShell.tsx
git commit -m "[ADEVT-138] Draw the desktop sidebar once for every namespace page"
```

---

### Task 4: The Project dropdown's list (pure)

**Files:**
- Create: `web/src/utils/scopeProjects.ts`
- Test: `web/src/utils/scopeProjects.test.ts`

**Interfaces:**
- Consumes: `Scope` (`web/src/utils/scope.ts`).
- Produces:

```ts
export interface ScopeProjectOption { key: string; name: string; namespace: string /* backend slug; 'default' = Global */; customer: boolean }
export interface ScopeProjectGroup { namespace: string; heading: string | null; projects: ScopeProjectOption[] }
export function scopeProjectOptions(
  projects: { key: string; name: string; namespace_slug?: string }[],
  portalProjects: { project_key: string; project_name: string; namespace?: string }[],
  customerOnly: boolean,
): ScopeProjectOption[]
export function scopeProjectGroups(
  options: ScopeProjectOption[], scope: Scope, query: string, namespaceNames: Record<string, string>,
): ScopeProjectGroup[]
export function scopeProjectLabel(options: ScopeProjectOption[], scope: Scope): { key: string; name: string | null } | null
```

Rules:
- `scopeProjectOptions`: member projects take `namespace_slug || 'default'` with `customer: false`. Portal projects not already listed (same key and namespace) are appended with `namespace || 'default'` and `customer: true`. When `customerOnly`, only portal projects.
- `scopeProjectGroups`: under Global (`scope.namespace === 'default'`, whatever the project), every option; under namespace X, only X's. The query is trimmed and matched case-insensitively against key or name. Groups: `'default'` first, then by heading A–Z; projects within a group sorted by key. Empty groups are omitted. `heading` is `namespaceNames[ns] ?? ns`, or `null` for every group when one group or none remains.
- `scopeProjectLabel`: `null` when `scope.projectKey` is null; otherwise the option matching key and namespace (`{ key, name }`), or `{ key, name: null }` when none matches.

- [ ] **Step 1: Write the failing tests:**
  - `lists every namespace's projects under Global, default first`
  - `treats a default-namespace project scope as Global`
  - `lists only the namespace's projects under a namespace`
  - `filters on key and name, case-insensitively` (`'alp'` matches key `ALPHA`; `'billing'` matches name `Billing API`)
  - `omits empty groups and hides headings when one group remains`
  - `sorts projects by key within a group`
  - `adds portal projects missing from the member list, marked customer`
  - `lists only portal projects for a customer-only user`
  - `labels the scope's project, or its bare key when the list lacks it`

  Each asserts the exact returned arrays.

- [ ] **Step 2: Run them and see them fail**

Run: `loom job run -d "vitest scopeProjects" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/scopeProjects.test.ts'`
Expected: FAIL, module not found.

- [ ] **Step 3: Implement** the three functions. Keep the module client-free.

- [ ] **Step 4: Run them and see them pass** (same command). Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/scopeProjects.ts web/src/utils/scopeProjects.test.ts
git commit -m "[ADEVT-138] Build the Project dropdown's grouped, filtered list"
```

---

### Task 5: `ScopeSwitcher` in the sidebar

**Files:**
- Create: `web/src/components/ScopeSwitcher.tsx`
- Create: `web/src/components/NamespaceScopeDropdown.tsx`
- Create: `web/src/components/ProjectScopeDropdown.tsx`
- Modify: `web/src/components/AppSidebar.tsx`
- Modify: `web/src/contexts/NamespaceContext.tsx:114`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: `useScope()`; `scopeProjectOptions`, `scopeProjectGroups`, `scopeProjectLabel` (Task 4); `useAllProjects()` (`web/src/hooks/useProjects.ts`); `useNamespaceContext()` (`namespaces`, `showSwitcher`, `setActiveNamespace`); `isCustomerOnly` (`web/src/utils/sidebarNav.ts`); `CreateNamespaceModal`, `NamespaceIcon`, `ProjectKeyBadge` (`@/components/ui/ProjectKeyBadge`); `toUrlSegment` (`web/src/utils/namespaceUrl.ts`).
- Produces:
  - `ScopeSwitcher({ showLabels }: { showLabels: boolean })`, the first element of `AppSidebar`'s `renderContent`.
  - `NamespaceScopeDropdown({ showLabels }: { showLabels: boolean })`
  - `ProjectScopeDropdown({ showLabels, customerOnly }: { showLabels: boolean; customerOnly: boolean })`
  - Test hooks Tasks 8–9 rely on: Namespace trigger `data-testid="namespace-switcher"` with `aria-label` = `t('namespaces.switchNamespace')`; Namespace list `data-testid="scope-namespace-list"`; Project trigger `data-testid="project-switcher-badge"` with `aria-label` = `t('scope.switchProject')`; Project list `data-testid="scope-project-list"`; search box `aria-label` and placeholder = `t('projects.switcher.search')`; project rows are `<button>`s whose text holds the key and name; the All row is a `<button>` with text `t('scope.allProjects')`.

- [ ] **Step 1: Keep the cross-namespace list on a namespace change.** In `syncFromUrl`, change the reset to `queryClient.resetQueries({ queryKey: ['projects'], predicate: (q) => q.queryKey[1] !== 'all' })`. Extend the comment: `['projects','all']` lists every namespace, so a namespace change doesn't make it stale, and resetting it would blank the Project dropdown.

- [ ] **Step 2: Strings.** Add to `en.json` and the 8 other locales, translated: `scope.global` = "Global", `scope.allProjects` = "All projects", `scope.switchProject` = "Switch project". Reuse `projects.switcher.search` (search box) and `projects.noProjectsFound` (empty list).

- [ ] **Step 3: `NamespaceScopeDropdown`.** The trigger shows the scope namespace's `NamespaceIcon` and `display_name`, or `t('scope.global')` with icon `globe` and colour `slate` for `default`. The list shows, in order: a `t('namespaces.title')` heading; inside a `max-h-[40dvh] overflow-y-auto` scroller, the Global row and then every `!is_default` namespace with its settings gear (as in today's `renderNamespaceBanner`, which this replaces); then, outside the scroller, the "Create namespace" row, which opens `CreateNamespaceModal`. `onCreated` calls `setActiveNamespace(ns.slug)` and then `guardedNavigate(`/${toUrlSegment(ns.slug)}/settings`)`. Picking a row calls `setScope({ namespace: slug, projectKey: null })`, with Global as `'default'`. The current row is highlighted with the classes `renderNamespaceBanner` uses today. The list closes on outside mousedown, Escape and pick.

- [ ] **Step 4: `ProjectScopeDropdown`.** The trigger shows `ProjectKeyBadge` and the name from `scopeProjectLabel` (key alone when the name is null), or a `FolderKanban` icon and `t('scope.allProjects')`. The list shows the search box, focused on open; then the All row (omitted when `customerOnly`); then `scopeProjectGroups(...)` with headings styled like the namespace list's heading; then `t('projects.noProjectsFound')` when no rows match. Options come from `scopeProjectOptions(useAllProjects().data ?? [], user.portal_projects ?? [], customerOnly)`, and `namespaceNames` maps each namespace's slug to its `display_name`. ArrowUp and ArrowDown move a highlighted index over All plus the flattened project rows, Enter picks, and Escape closes and refocuses the trigger. Picking a project calls `setScope({ namespace: option.namespace, projectKey: option.key })`; picking All calls `setScope({ namespace: scope.namespace, projectKey: null })`. Wrap the project rows in `max-h-[40dvh] overflow-y-auto`.

- [ ] **Step 5: Shared layout of both dropdowns.** Expanded (`showLabels`): a full-width trigger; the list sits at `absolute left-0 top-full mt-1 w-64 max-w-[calc(100vw-2rem)] z-50`, with the surface classes today's namespace list uses (`bg-white/40 dark:bg-gray-800/40 backdrop-blur-sm rounded-md shadow-lg border …`). Collapsed: an icon-only trigger (namespace icon; key badge or `FolderKanban`) with the hover-tooltip pattern, and the list at `left-full top-0 ml-2`.

- [ ] **Step 6: `ScopeSwitcher` and `AppSidebar`.** `ScopeSwitcher` renders `NamespaceScopeDropdown` when `showSwitcher && !isCustomerOnly(user)`, then `ProjectScopeDropdown` with `customerOnly={isCustomerOnly(user)}`, followed by a separator `border-t border-gray-200 dark:border-gray-700 my-2`. In `AppSidebar`, render `<ScopeSwitcher showLabels={showLabels} />` first in `renderContent`. Delete `renderNamespaceBanner` and its call, the `nsDropdownOpen`/`nsCreateOpen`/`nsRef` state and click-outside effect, `setNsDropdownOpen(false)` in the route-change effect, `createModal` and its renders, and imports that become unused.

- [ ] **Step 7: Gates**

Run: `loom job run -d "test-web" -- nix develop -c make test-web`
Expected: all pass, including `i18n completeness`.

- [ ] **Step 8: Commit**

```bash
git add web/src/components/ScopeSwitcher.tsx web/src/components/NamespaceScopeDropdown.tsx web/src/components/ProjectScopeDropdown.tsx web/src/components/AppSidebar.tsx web/src/contexts/NamespaceContext.tsx web/src/i18n/*.json
git commit -m "[ADEVT-138] Namespace and Project dropdowns at the top of the sidebar"
```

---

### Task 6: Mobile menu fits the dropdowns and stays open on a switch

**Files:**
- Modify: `web/src/components/AppSidebar.tsx` (the route-change effect, about lines 90-94, and the `mobileOnly` popover, about line 428)

**Interfaces:**
- Consumes: `isScopeSwitch` (Task 1); the navigation state set by `setScope` (Task 2).

- [ ] **Step 1: Width.** The popover's `w-52` becomes `w-72 max-w-[calc(100vw-2rem)]`.

- [ ] **Step 2: Don't close on a scope switch.** Assign `scopeSwitchRef.current = isScopeSwitch(location.state)` during render (a `useRef<boolean>`). In the route-change effect, which keeps its `[location.pathname, closeMobile]` deps, return before `closeMobile()` when `scopeSwitchRef.current` is true. Leave `location.state` out of the deps: a later `setSearchParams(…, { replace: true })` clears the state without changing the pathname, and must not close the menu (Review Focus 1). Comment that reason beside the ref.

- [ ] **Step 3: Gates**

Run: `loom job run -d "web typecheck+lint" -- nix develop -c sh -c 'cd web && npm run typecheck && npm run lint'`
Expected: exit 0.

- [ ] **Step 4: Commit**

```bash
git add web/src/components/AppSidebar.tsx
git commit -m "[ADEVT-138] Keep the mobile menu open across a scope switch"
```

---

### Task 7: Remove the top bar's switchers

**Files:**
- Modify: `web/src/components/AppShell.tsx`
- Delete: `web/src/utils/projectSection.ts`, `web/src/utils/projectSection.test.ts` (their only user is the removed switcher)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`

**Interfaces:**
- Consumes: `useScope()`.
- Produces: the desktop top-bar label `data-testid="scope-project-label"` (plain, not a button).

- [ ] **Step 1: Delete from `AppShell`:**
  - the namespace switcher block (about lines 261-339);
  - the `nsDropdownOpen`/`nsCreateOpen`/`nsRef` state and their branch of the mousedown effect;
  - the `CreateNamespaceModal` render;
  - `ProjectSwitcherModal` (the component and its render) and the `switcherOpen` state;
  - `projectSection` and the `projectSwitchSuffix` import;
  - imports that become unused.

  Keep `activeProjectKey`, the `useProject` fetch, the clear-on-404/403 effect, the `g o` combo and `CommandPalette`'s `projectKey`.

- [ ] **Step 2: Plain label from the scope.** `const labelProject = scope.projectKey && activeProject?.key === scope.projectKey ? activeProject : undefined`. On desktop, replace the `project-switcher-badge` button with a non-interactive `<div className="hidden sm:flex items-center gap-2.5 min-w-0" data-testid="scope-project-label">` holding the badge and the name. On mobile, keep the home button and render the key badge in a plain `<span>` (not a button). With no `labelProject`, mobile shows the brand button (as today with no project) and desktop shows nothing. The admin and preferences title branches are unchanged.

- [ ] **Step 3: Strings.** Remove `projects.switcher.title` and `projects.switcher.showAllNamespaces` from all 9 locales. First confirm with `grep -rn "projects.switcher.title\|projects.switcher.showAllNamespaces" web/src --include='*.tsx' --include='*.ts'` that nothing references them.

- [ ] **Step 4: Gates**

Run: `loom job run -d "test-web" -- nix develop -c make test-web`
Expected: all pass.

- [ ] **Step 5: Commit**

```bash
git add web/src/components/AppShell.tsx web/src/utils/projectSection.ts web/src/utils/projectSection.test.ts web/src/i18n/*.json
git commit -m "[ADEVT-138] Remove the top bar's namespace and project switchers"
```

---

### Task 8: E2E for switching scope

**Files:**
- Create: `test/e2e/tests/navigation/scope-switcher.spec.ts` (Playwright project `chromium`; no namespaces needed)
- Create: `test/e2e/tests/navigation/scope-switcher-namespace.spec.ts` (project `namespace`; admin storage state, `enableNamespaces`, a second namespace and one project in each, as `project-switcher-namespaces.spec.ts` sets up)
- Modify: `test/e2e/tests/navigation/mobile-hamburger.spec.ts` (add tests; leave ADEVT-136's existing ones alone)
- Modify: `test/e2e/lib/palette.ts` (`openProjectSwitcher`)

**Interfaces:**
- Consumes: the test hooks from Task 5, `data-testid="app-sidebar"` from Task 3.
- Produces: `openProjectSwitcher(page): Promise<Locator>`, which clicks `getByTestId('project-switcher-badge')`, waits for the `textbox` named `/search projects/i`, and returns `page.getByTestId('scope-project-list')`. `switchProject` keeps its signature and searches inside that locator.

Marker helper, used in both specs: before a switch, `page.evaluate(() => { (window as any).__scope = 1; (document.querySelector('[data-testid="app-sidebar"]') as any).__scope = 1 })`; after it, assert both read back `1`.

- [ ] **Step 1: Update `openProjectSwitcher`** as above.

- [ ] **Step 2: `scope-switcher.spec.ts`.** Each test creates a second project for `testUser` with the retrying helper from `project-switcher-section.spec.ts`.
  - `switching project keeps the page without a reload or a sidebar remount`: `/d/projects/A/items`, set the markers, `switchProject(page, B)`, then assert URL `/d/projects/B/items$` and both markers.
  - `switching a project to All keeps the page and the sidebar`: `/d/projects/A/milestones`, set the markers, open the dropdown, click "All projects", then assert URL `/d/milestones$` and both markers.
  - `switching All to a project keeps the page and the sidebar`: `/d/items`, set the markers, `switchProject(page, A)`, then assert URL `/d/projects/A/items$` and both markers.
  - `a project-only page switched to All lands on Items`: `/d/projects/A/queues`, pick All, then assert URL `/d/items$`.
  - `filters carry where they still apply`: `/d/items?view=board&type=task&milestones=m1`, `switchProject(page, A)`, then assert `searchParams` has `view=board` and `type=task` and no `milestone`. Then from `/d/projects/A/items?view=board&milestone=m1`, `switchProject(page, B)`, and assert `view=board` with no `milestone`.
  - `the project search filters the list`: open, fill the search with B's key, then assert the B row is visible and the A row isn't.
  - `a switch with an unsaved comment asks first`: create an item in A (`api.createWorkItem`), open `/d/projects/A/items/<n>`, and type into the textbox with placeholder `/Add a comment/`. Then `switchProject(page, B)`. A dialog titled "Unsaved comment" appears: click "Keep editing" and assert the URL is unchanged. Switch again, click "Discard", then assert URL `/d/projects/B/items$`.

- [ ] **Step 3: `scope-switcher-namespace.spec.ts`** (serial):
  - `under Global, picking another namespace's project switches Namespace`: `/d/items`, open the Project dropdown, assert both projects are listed under headings, pick the namespace's project, then assert URL `/<ns>/projects/<KEY>/items$` and that the Namespace trigger shows the namespace's display name.
  - `picking a namespace keeps the page and resets Project to All`: `/d/projects/<defaultKey>/milestones`, then Namespace trigger, then the namespace row; assert URL `/<ns>/milestones$` and both markers. Then open the Project dropdown and assert the namespace's project row is visible within 1 s (Review Focus 4).
  - `status categories carry from Global to a namespace`: `/d/items?status_category=todo`, pick the namespace, then assert URL `/<ns>/items?status_category=todo`.
  - `create namespace and namespace settings open from the Namespace dropdown`: open; "Create namespace" opens a dialog (close it); the namespace row's settings gear leads to `/<ns>/settings$`.

- [ ] **Step 4: `mobile-hamburger.spec.ts`**, at a 375×667 viewport:
  - `shows the scope dropdowns at the top of the hamburger menu`: `/d/projects/<key>/items`, open the menu, assert `getByTestId('project-switcher-badge')` inside `.fixed.inset-0.z-40` is visible.
  - `switching project from the hamburger menu keeps the menu open and the page`: with a second project, open the menu, then the Project trigger in the menu; fill the search, click B's row. Assert URL `/d/projects/B/items$`, the menu still visible after `page.waitForLoadState('networkidle')`, and an `a[href$="/projects/B/items"]` link inside the menu.

- [ ] **Step 5: Commit** (the specs run in Task 9's full suite)

```bash
git add test/e2e/tests/navigation/scope-switcher.spec.ts test/e2e/tests/navigation/scope-switcher-namespace.spec.ts test/e2e/tests/navigation/mobile-hamburger.spec.ts test/e2e/lib/palette.ts
git commit -m "[ADEVT-138] E2E: switching scope keeps the page, filters and sidebar"
```

---

### Task 9: Move the existing specs and the CLAUDE.md rule to the dropdowns; full gates

**Files:**
- Modify: `test/e2e/tests/navigation/project-switcher-namespaces.spec.ts`, `project-switcher-section.spec.ts`, `keyboard-shortcuts.spec.ts:57`, `keyboard-shortcuts-namespace.spec.ts:91`, `command-palette.spec.ts:204`
- Modify: `test/e2e/tests/projects/namespace-frontend.spec.ts`, `namespace-limit.spec.ts`, `namespace-toggle.spec.ts`
- Modify: `web/CLAUDE.md` (the overflow rule under "Components and feedback")

- [ ] **Step 1: Specs.** Where a spec asserts something only the removed UI had, assert the dropdown equivalent:
  - the "Switch Project" heading or `role="dialog"` becomes the `scope-project-list` locator;
  - the "All namespaces" toggle and the `project_switcher_all_namespaces` preference are dropped: under Global the dropdown always lists every namespace;
  - the top bar's namespace icon becomes the sidebar Namespace trigger. It keeps `data-testid="namespace-switcher"`; a spec on a page with no app sidebar (`/preferences`, `/admin`) goes to `/d/projects` first.

  `namespace-frontend.spec.ts`'s height-cap check targets `scope-namespace-list`: the list stays capped, scrolls inside, and keeps "Create namespace" reachable. `project-switcher-section.spec.ts` keeps its assertions (the page survives a switch); only the helper underneath changed.

- [ ] **Step 2: `web/CLAUDE.md`.** In the overflow rule, "(the namespace switchers' `max-h-[40dvh] overflow-y-auto` list)" becomes "(the scope dropdowns' `max-h-[40dvh] overflow-y-auto` lists)", and "for the top bar's namespace switcher by `test/e2e/tests/projects/namespace-frontend.spec.ts`" becomes "for the sidebar's Namespace dropdown by `test/e2e/tests/projects/namespace-frontend.spec.ts`".

- [ ] **Step 3: Docs lint**

Run: `loom job run -d "lint-docs" -- nix develop -c make lint-docs`
Expected: PASS.

- [ ] **Step 4: Full web gates**

Run: `loom job run -d "test-web" -- nix develop -c make test-web`
Expected: PASS.

- [ ] **Step 5: Full E2E**

Run: `loom job run --lock weaver-e2e -d "e2e ADEVT-138" -- nix develop -c make test-e2e`
Expected: every project passes, including `scope-switcher*`, `mobile-hamburger`, `sticky-chrome` and the nine migrated specs. If a spec unrelated to this branch fails, rerun it once; report it if it fails again rather than changing it.

- [ ] **Step 6: Commit**

```bash
git add test/e2e/tests/navigation/project-switcher-namespaces.spec.ts test/e2e/tests/navigation/project-switcher-section.spec.ts test/e2e/tests/navigation/keyboard-shortcuts.spec.ts test/e2e/tests/navigation/keyboard-shortcuts-namespace.spec.ts test/e2e/tests/navigation/command-palette.spec.ts test/e2e/tests/projects/namespace-frontend.spec.ts test/e2e/tests/projects/namespace-limit.spec.ts test/e2e/tests/projects/namespace-toggle.spec.ts web/CLAUDE.md
git commit -m "[ADEVT-138] Move the switcher specs and the overflow rule to the scope dropdowns"
```
