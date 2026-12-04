# Merge the nav sections Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace the sidebar's namespace and project sections with one scoped list, each entry once, greyed out where a page needs a project, with the same gates in the sidebar and the palette.

**Architecture:** One client-free builder, `scopedNavItems` in `web/src/utils/sidebarNav.ts`, returns every entry for a `Scope` with a `disabled` flag. `AppSidebar` renders it (disabled entries greyed out); the palette's catalog lists it minus the disabled entries. Both read the scope from `useScope()` (ADEVT-134).

**Tech Stack:** React 19, React Router, i18next, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-04-merge-nav-sections-design.md`

## Global Constraints

- Prefix every commit message with `[ADEVT-136]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- `web/src/utils/sidebarNav.ts` and `web/src/utils/navigationCatalog.ts` stay free of `@/api/client`, directly or through imports (`web/src/utils/scope.ts` is client-free).
- Every UI string goes through `t()`; a new key goes into all 9 locale files in `web/src/i18n/` (`i18n completeness` suite).
- No native `title` tooltips: a `relative group/<name>` trigger with an absolutely positioned `pointer-events-none ... opacity-0 group-hover/<name>:opacity-100 transition-opacity` span, as `AppSidebar` already does.
- Project-only pages under Project = All: Overview, Queues, Workflows, Settings (Settings greyed out in every namespace, though `scopePath` returns `/<ns>/settings`).
- Order: Overview, Items, Milestones, Repositories, Agents (loom on only), Queues, Workflows, Settings.
- Tooltip copy (en): `Pick a project to open this page`.
- Keep `sidebar.allNamespaces` and `namespaceSectionLabel`: `useGlobalScope` uses them.
- Run Node through `nix develop -c` (no mise on this machine) and through `loom job run`/`loom job submit` for anything that builds or tests.
- Stage by path (`git add <paths>`), never `git add -A`/`.`.

## Review Focus

- **A remembered project that was deleted, on an unscoped page (`/user/inbox`)**: the sidebar and palette must fall back to All, not link to a 404. Pinned by Task 1's AppShell step and its E2E test.
- **A customer project remembered on an unscoped page** (a user who is a customer in one project and a member elsewhere): Support only there too. Pinned by Task 1's builder test `gives a customer in the scope's project Support only`.
- **Settings under a non-default namespace's All**: greyed out, though `scopePath` would give `/<ns>/settings`. Pinned by Task 1's builder test `greys out Settings under a namespace's All`.
- **The collapsed sidebar**: a greyed-out entry keeps the label as its exact accessible name and has no `href`. Pinned by Task 2's E2E test.
- **A mixed user (customer in one project, member in others) under All**: gets the All entries, not the empty list. Pinned by Task 1's builder test `gives a mixed user the All entries`.

---

### Task 1: One scoped builder for the sidebar and the palette

**Files:**
- Modify: `web/src/utils/sidebarNav.ts` (replace `namespaceNavItems`, `projectNavItems`; header comment)
- Modify: `web/src/utils/sidebarNav.test.ts`
- Modify: `web/src/utils/navigationCatalog.ts`
- Modify: `web/src/utils/navigationCatalog.test.ts`
- Modify: `web/src/utils/paletteResults.test.ts`
- Modify: `web/src/hooks/useNavigationCatalog.ts`
- Modify: `web/src/components/CommandPalette.tsx` (`navGroupLabel`, `useNavigationCatalog` call)
- Modify: `web/src/components/AppSidebar.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (drop `customerProject` prop)
- Modify: `web/src/components/AppShell.tsx` (stale-project effect, ~line 106)
- Modify: `docs/claude/adding-a-page.md` (builder list in step 1)
- Modify: `test/e2e/tests/navigation/sidebar.spec.ts`, `test/e2e/tests/navigation/command-palette.spec.ts`, `test/e2e/tests/navigation/mobile-hamburger.spec.ts` (comments only there)

**Interfaces:**
- Consumes: `Scope`, `ScopePage`, `scopePath`, `GLOBAL_SCOPE` from `web/src/utils/scope.ts`; `projectPath` from `web/src/utils/globalView.ts`; `useScope()` from `web/src/hooks/useScope.ts`; `getRememberedScope`, `rememberScope` from `web/src/hooks/useRememberedScope.ts`.
- Produces:
  ```ts
  // web/src/utils/sidebarNav.ts
  export interface ScopedNavItem extends SidebarNavItem {
    /** Stable key: the page this entry opens, or `support` for a customer's only entry. */
    page: ScopePage | 'support'
    /** A project-only page while Project is All: shown greyed out, never linked; `to` is ''. */
    disabled: boolean
  }
  export function scopedNavItems(
    t: Translate, scope: Scope, user: NavUser | null | undefined, agentsEnabled = false,
  ): ScopedNavItem[]
  // web/src/utils/navigationCatalog.ts
  export type NavigationGroupId = 'scope' | 'user' | 'preferences' | 'admin' | 'namespace'
  // NavigationCatalogInput: `activeProjectKey?: string` replaced by `scope: Scope`
  // web/src/hooks/useNavigationCatalog.ts
  export function useNavigationCatalog(): NavigationEntry[]  // no parameter
  ```

- [ ] **Step 1: Write the failing builder tests** in `web/src/utils/sidebarNav.test.ts` (keep the `namespaceSectionLabel` block). `t` echoes `[key]`.

```ts
const PROJECT: Scope = { namespace: 'personal', projectKey: 'ADEVT' }
const NS_ALL: Scope = { namespace: 'personal', projectKey: null }
const MEMBER: NavUser = { global_role: 'member', total_project_count: 3 }
const keys = (items: ScopedNavItem[]) => items.map((i) => i.label)
const ALL_PAGES = ['[sidebar.overview]', '[sidebar.items]', '[sidebar.milestones]', '[sidebar.repositories]',
  '[sidebar.queues]', '[sidebar.workflows]', '[sidebar.settings]']

describe('scopedNavItems', () => {
  it('links every page of a project', () => {
    const items = scopedNavItems(t, PROJECT, MEMBER)
    expect(keys(items)).toEqual(ALL_PAGES)
    expect(items.every((i) => !i.disabled)).toBe(true)
    expect(items.map((i) => i.to)).toEqual([
      '/personal/projects/ADEVT', '/personal/projects/ADEVT/items', '/personal/projects/ADEVT/milestones',
      '/personal/projects/ADEVT/repositories', '/personal/projects/ADEVT/queues',
      '/personal/projects/ADEVT/workflows', '/personal/projects/ADEVT/settings',
    ])
    expect(items.map((i) => i.end)).toEqual([true, false, false, false, false, false, false])
  })
  it('lists Agents between Repositories and Queues only while loom is on', () => {
    expect(keys(scopedNavItems(t, PROJECT, MEMBER, true))[4]).toBe('[sidebar.agents]')
    expect(scopedNavItems(t, PROJECT, MEMBER, true)[4].to).toBe('/personal/projects/ADEVT/agents')
    expect(keys(scopedNavItems(t, PROJECT, MEMBER, false))).not.toContain('[sidebar.agents]')
    expect(scopedNavItems(t, NS_ALL, MEMBER, true).find((i) => i.page === 'agents')?.to).toBe('/personal/agents')
  })
  it('greys out the project-only pages under All, with no path', () => {
    const items = scopedNavItems(t, GLOBAL_SCOPE, MEMBER)
    expect(keys(items)).toEqual(ALL_PAGES)
    expect(items.filter((i) => i.disabled).map((i) => i.page)).toEqual(['overview', 'queues', 'workflows', 'settings'])
    expect(items.filter((i) => i.disabled).every((i) => i.to === '')).toBe(true)
    expect(items.filter((i) => !i.disabled).map((i) => i.to)).toEqual(['/d/items', '/d/milestones', '/d/repositories'])
  })
  it("greys out Settings under a namespace's All", () => {
    const settings = scopedNavItems(t, NS_ALL, MEMBER).find((i) => i.page === 'settings')
    expect(settings).toMatchObject({ disabled: true, to: '' })
  })
  it('lists each label once in every scope', () => {
    for (const scope of [GLOBAL_SCOPE, NS_ALL, PROJECT]) {
      for (const agents of [false, true]) {
        const labels = keys(scopedNavItems(t, scope, MEMBER, agents))
        expect(new Set(labels).size).toBe(labels.length)
      }
    }
  })
  it("gives a customer in the scope's project Support only", () => {
    const customer: NavUser = { global_role: 'member', total_project_count: 3, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(scopedNavItems(t, PROJECT, customer, true)).toEqual([
      expect.objectContaining({ page: 'support', label: '[sidebar.support]', to: '/personal/projects/ADEVT/support', disabled: false }),
    ])
  })
  it('gives a system admin every page even for a portal project', () => {
    const admin: NavUser = { global_role: 'admin', portal_projects: [{ project_key: 'ADEVT' }] }
    expect(keys(scopedNavItems(t, PROJECT, admin))).toEqual(ALL_PAGES)
  })
  it('gives a customer-only user nothing under All', () => {
    const customerOnly: NavUser = { global_role: 'member', total_project_count: 1, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(scopedNavItems(t, GLOBAL_SCOPE, customerOnly, true)).toEqual([])
  })
  it('gives a mixed user the All entries', () => {
    const mixed: NavUser = { global_role: 'member', total_project_count: 3, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(keys(scopedNavItems(t, NS_ALL, mixed))).toEqual(ALL_PAGES)
  })
})
```

- [ ] **Step 2: Run them to see them fail**

Run: `loom job run -d "vitest sidebarNav" -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/sidebarNav.test.ts'`
Expected: FAIL, `scopedNavItems` is not exported.

- [ ] **Step 3: Implement `scopedNavItems` and `ScopedNavItem` in `web/src/utils/sidebarNav.ts`; delete `namespaceNavItems` and `projectNavItems`.** Paths come from `scopePath(scope, page)`; Support's path is `` `${projectPath(scope.namespace, scope.projectKey)}/support` ``. The customer gate is `isCustomerProject(user, scope.projectKey ?? undefined)`; the empty list is `!scope.projectKey && isCustomerOnly(user)`. Disable a page when `!scope.projectKey` and it is one of overview/queues/workflows/settings, regardless of `scopePath`. Icons as today (Overview `LayoutDashboard`, Items `ClipboardList`, Milestones `Target`, Repositories `FolderGit2`, Agents `Bot`, Queues `SquareStack`, Workflows `Route`, Settings `Settings`, Support `Headphones`). Update the module's header comment to name the new builder.

- [ ] **Step 4: Run the builder tests to see them pass** (same command). Expected: PASS.

- [ ] **Step 5: Rewrite the catalog tests** in `web/src/utils/navigationCatalog.test.ts`: `build()` takes `scope: GLOBAL_SCOPE` by default; `TF: Scope = { namespace: 'default', projectKey: 'TF' }` replaces `activeProjectKey: 'TF'`; group `'scope'` replaces `'project'` and `'namespacePages'`. Cases:
  - `build({ scope: TF })` lists the 7 project labels; targets `'/d/projects/TF'` (no trailing slash), `'/d/projects/TF/items'`, `'/d/projects/TF/repositories'` at indexes 0, 1, 3; with `agentsEnabled: true` Agents is index 4, `'/d/projects/TF/agents'`.
  - `build()` (Global All) lists `['sidebar.items', 'sidebar.milestones', 'sidebar.repositories']` routed `/d/items`, `/d/milestones`, `/d/repositories`, and no overview/queues/workflows/settings label.
  - `build({ scope: { namespace: 'acme', projectKey: null }, namespaces: [TEAM_NS] })`: scope group routes `['/acme/items', '/acme/milestones', '/acme/repositories']`; `'/acme/settings'` appears only in the `namespace` group.
  - Customer in TF → `['sidebar.support']` → `'/d/projects/TF/support'`; admin with portal TF → full list; customer-only under All → empty scope group.
  - `'lists each page once'`: `build({ scope: TF, agentsEnabled: true })` scope labels are unique (replaces `does not collide…`).
  - Projects row: still in `user`, present under All and under TF, never in `scope`.
  - Translation: `matchNavigationItems(french, 'elem')` and `matchNavigationItems(english, 'sidebar.items')` now have length 1 (`build({ scope: TF })`).
  - `builderCalls`: `scopedNavItems: () => scopedNavItems(keyEcho, TF, ADMIN, true)` replaces the two old builders (a project scope disables nothing, so the destinations loop needs no filter); the destinations test builds with `scope: TF`.

- [ ] **Step 6: Update `web/src/utils/paletteResults.test.ts`**: `catalog()` takes `scope?: Scope` (default `GLOBAL_SCOPE`) instead of `activeProjectKey`; `{ activeProjectKey: 'TF' }` becomes `{ scope: { namespace: 'default', projectKey: 'TF' } }`. Group expectations: `['scope', 'user', 'preferences', 'namespace']`; the admin/member pair `['scope', 'user', 'preferences', 'admin']` / `['scope', 'user', 'preferences']`; the empty-query admin case `['scope', 'user', 'preferences', 'admin', 'namespace']`. `"milestone"` under TF: `navSections` groups `['scope']`, one entry `'/d/projects/TF/milestones'`; `'puts navigation above entity results'` expects `['Milestones', 'Q3 milestone']`; the `moveSelection` fixture filters `group === 'scope'`.

- [ ] **Step 7: Run both suites to see them fail.**

Run: `loom job run -d "vitest catalog" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/navigationCatalog.test.ts src/utils/paletteResults.test.ts'`
Expected: FAIL (`scope` input and `'scope'` group don't exist yet).

- [ ] **Step 8: Switch `buildNavigationCatalog` to the scope**: one `fromSidebar('scope', scopedNavItems(t, scope, user, agentsEnabled).filter((i) => !i.disabled))` first, replacing both old blocks (the builder applies both customer gates); update the header and order comments. `useNavigationCatalog()` drops its parameter and passes `useScope().scope`. In `CommandPalette`, call `useNavigationCatalog()`, take `const { scope } = useScope()`, and head the `'scope'` group with `t('palette.group.project', { project: scope.projectKey })` when there is a project, else `namespaceSectionLabel(t, toUrlSegment(scope.namespace), namespaces.find((ns) => ns.slug === scope.namespace)?.display_name)`; drop `routeSegment`/`urlSegment` if nothing else uses them. Entity search keeps `activeProjectKey`.

- [ ] **Step 9: Run both suites to see them pass** (Step 7's command). Expected: PASS.

- [ ] **Step 10: Switch `AppSidebar` to the scope.** `const { scope } = useScope()`; the scoped list is `scopedNavItems(t, scope, user, agentsEnabled)`, rendered in one `<ul className="space-y-1 mt-1">` under the Projects link, keyed by `item.page`, skipping disabled entries for now (Task 2 renders them). Remove the namespace heading, the namespace list and its separators, `namespaceSectionLabel`/`fromUrlSegment`/`useParams` if unused, and the `customerProject` prop (and `customerProject` in `ProjectDetailPage.tsx`). The Projects badge shows `scope.projectKey`. Keep the `setLastProjectKey` effect and the `projectKey` prop that feeds it.

- [ ] **Step 11: Forget a dead remembered project in `AppShell`.** In the effect that calls `clearLastProjectKey()` on a 404/403, also: `const remembered = getRememberedScope(); if (remembered.projectKey === lastProjectKey) rememberScope({ namespace: remembered.namespace, projectKey: null })`.

- [ ] **Step 12: Update the E2E specs for one list.**
  - `sidebar.spec.ts` `shows user items on project pages`: for each of Overview, Items, Milestones, Repositories, Queues, Workflows, Settings, `sidebar.getByRole('link', { name, exact: true })` has count 1; Items' `href` is `` `/d/projects/${testProject.key}/items` ``.
  - `project list page remembers last project in sidebar` → rename `the project list shows the All scope`: after visiting the project and clicking Projects, `sidebar.getByText(testProject.key)` has count 0, `` sidebar.locator(`a[href*="/projects/${testProject.key}"]`) `` has count 0, and Items' `href` is `/d/items`.
  - `sidebar remembers last project on user pages`: replace the href comment; Items' `href` is the project's.
  - New `a deleted remembered project drops out of the sidebar on user pages`: create a project with `api.createProject`, open `/d/projects/<key>/items`, `api.deleteProject`, `page.goto('/user/inbox')`; `` a[href*="/projects/<key>"] `` count 0 and Items' `href` `/d/items`.
  - `command-palette.spec.ts`: Items and Milestones have count 1 (drop the "listed twice" comment); the `"milestone"` test expects count 1.
  - `mobile-hamburger.spec.ts`: replace the "namespace section has its own Items" comment; the locators stay.

- [ ] **Step 13: Update `docs/claude/adding-a-page.md`** step 1's builder list: `userNavItems`, `scopedNavItems`, `preferencesNavItems`, `systemSettingsNavItems`, adding that a page that needs a project goes in `scopedNavItems`' project-only set.

- [ ] **Step 14: Run lint, unit tests and typecheck.**

Run: `loom job run -d "web lint+unit+typecheck" -- nix develop -c sh -c 'cd web && npm run lint && npx vitest run && npm run typecheck'`
Expected: all pass.

- [ ] **Step 15: Commit.**

```bash
git add web/src/utils/sidebarNav.ts web/src/utils/sidebarNav.test.ts web/src/utils/navigationCatalog.ts \
  web/src/utils/navigationCatalog.test.ts web/src/utils/paletteResults.test.ts web/src/hooks/useNavigationCatalog.ts \
  web/src/components/CommandPalette.tsx web/src/components/AppSidebar.tsx web/src/pages/ProjectDetailPage.tsx \
  web/src/components/AppShell.tsx docs/claude/adding-a-page.md test/e2e/tests/navigation/sidebar.spec.ts \
  test/e2e/tests/navigation/command-palette.spec.ts test/e2e/tests/navigation/mobile-hamburger.spec.ts
git commit -m "[ADEVT-136] List each nav entry once, scoped"
```

### Task 2: Greyed-out entries in the sidebar

**Files:**
- Modify: `web/src/components/AppSidebar.tsx`
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- Modify: `test/e2e/tests/navigation/sidebar.spec.ts`, `test/e2e/tests/navigation/command-palette.spec.ts`, `test/e2e/tests/navigation/mobile-hamburger.spec.ts`

**Interfaces:**
- Consumes: `ScopedNavItem` (`disabled`, `page`) from Task 1.
- Produces: i18n key `sidebar.pickProject`.

- [ ] **Step 1: Write the failing E2E tests.**
  - `sidebar.spec.ts` `greyed-out entries under All are not links`: `page.goto('/d/items')`; for Overview, Queues, Workflows, Settings, `sidebar.getByRole('link', { name, exact: true })` has `aria-disabled="true"` and no `href` attribute (`expect(await entry.getAttribute('href')).toBeNull()`); `entry.click({ force: true })` leaves the URL at `/d/items`; the tooltip (`sidebar.getByText('Pick a project to open this page').first().locator('..')`, the span carrying the opacity; the hint span's own computed opacity is always 1) has `toHaveCSS('opacity', '0')`, then after `hover()` on Overview reaches `toHaveCSS('opacity', '1')`. Then collapse the sidebar (the `collapse` button) and check Overview again: `getByRole('link', { name: 'Overview', exact: true })` still has `aria-disabled="true"` and no `href`.
  - Extend `the project list shows the All scope`: Overview has `aria-disabled="true"`.
  - `command-palette.spec.ts` `under All the palette leaves out the greyed-out pages`: on `/d/items`, an empty query shows `navRow` Overview, Queues, Workflows, Settings with count 0 and Items, Milestones with count 1; clicking Items lands on `/d/items`.
  - `mobile-hamburger.spec.ts` `greys out project-only pages in the hamburger menu under All`: viewport 375×667, `/d/items`, open the menu; in the dropdown, Overview is `getByRole('link', { name: 'Overview', exact: true })` with `aria-disabled="true"`, and `a[href="/d/items"]` is visible.

- [ ] **Step 2: Add `sidebar.pickProject`** after `sidebar.projects` in each locale:
  en `Pick a project to open this page`; ar `اختر مشروعًا لفتح هذه الصفحة`; de `Wähle ein Projekt, um diese Seite zu öffnen`; es `Elige un proyecto para abrir esta página`; fr `Choisissez un projet pour ouvrir cette page`; ja `このページを開くにはプロジェクトを選択してください`; ko `이 페이지를 열려면 프로젝트를 선택하세요`; pt `Escolha um projeto para abrir esta página`; zh `选择一个项目以打开此页面`.

- [ ] **Step 3: Render disabled entries** with a file-local `DisabledNavItem({ item, showLabels }: { item: ScopedNavItem; showLabels: boolean })` in `AppSidebar.tsx`, used for `item.disabled` in place of the Task 1 skip. It is a `<span role="link" aria-disabled="true" aria-describedby={hintId}>` (`hintId` from `useId()`; no `href`, no `tabIndex`, no click handler) with the nav row's layout classes plus `cursor-not-allowed text-gray-400 dark:text-gray-600` and no hover background. Expanded: icon and label. Collapsed: icon and an `sr-only` label. Its tooltip span (`aria-hidden="true"`, the sidebar's tooltip classes, `left-full ml-2`, `group-hover/nav:opacity-100`) holds, collapsed only, the label on its own line, then `<span id={hintId}>{t('sidebar.pickProject')}</span>`. The accessible name is exactly the label; the hint is its description.

- [ ] **Step 4: Run lint, unit (i18n suite included) and typecheck** (Task 1 Step 14's command). Expected: all pass.

- [ ] **Step 5: Commit.**

```bash
git add web/src/components/AppSidebar.tsx web/src/i18n/*.json test/e2e/tests/navigation/sidebar.spec.ts \
  test/e2e/tests/navigation/command-palette.spec.ts test/e2e/tests/navigation/mobile-hamburger.spec.ts
git commit -m "[ADEVT-136] Grey out project-only pages under All"
```

### Task 3: Gates

- [ ] **Step 1: Frontend gate.** `loom job run -d "make test-web" -- nix develop -c make test-web`. Expected: eslint, Vitest, `tsc -b && vite build` pass.

- [ ] **Step 2: Docs gate.** `loom job run -d "lint-docs" -- nix develop -c make lint-docs`. Expected: pass.

- [ ] **Step 3: Targeted E2E in a stack of its own** (`docs/claude/e2e-one-spec-docker.md`; never beside an `npm ci` in this worktree). With `C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt136"` and `R="$C run --rm --no-deps -v /tmp/e2e-auth-136:/e2e/.auth playwright"`, through `loom job run`: `$C build`; `$C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub`; `$R --project=setup`; `$R --project=admin --no-deps tests/admin/system-projects.spec.ts` (namespaces on, which `customer-role` and the namespace specs need); `$R --project=chromium-setup --no-deps`; `$R --project=chromium --no-deps tests/navigation/sidebar.spec.ts tests/navigation/command-palette.spec.ts tests/navigation/mobile-hamburger.spec.ts tests/navigation/search-consistency.spec.ts tests/navigation/sticky-chrome.spec.ts tests/projects/customer-role.spec.ts tests/workitems/agents-page.spec.ts`; `$R --project=namespace --no-deps tests/navigation/global-view-namespaces.spec.ts tests/navigation/command-palette-namespace.spec.ts`; `$C down -v --rmi local --remove-orphans`. Expected: every spec passes.
