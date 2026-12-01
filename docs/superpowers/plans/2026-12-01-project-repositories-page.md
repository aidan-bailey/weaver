# Project Repositories Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a read-only **Repositories** page under **Milestones** in the project sidebar that displays repositories linked to the project for all project members, with an admin-only **Manage** link to Project Settings.

**Architecture:** Wire `sidebar.repositories` into `projectNavItems` (`web/src/utils/sidebarNav.ts`) so both `AppSidebar` and the Cmd/Ctrl+K command palette pick it up automatically. Add `ProjectRepositoriesPage` at `/:namespace/projects/:projectKey/repositories` in `ProjectDetailPage.tsx`, reusing `useProjectRepos` and `RepositorySummary` in a `max-w-3xl` bordered list with a right-side action slot ready for future per-repository views.

**Tech Stack:** React 19, TypeScript, React Router, TanStack Query, i18next, Lucide icons, Vitest, Playwright E2E.

**Spec:** `docs/superpowers/specs/2026-12-01-project-repositories-page-design.md`

## Global Constraints

- Follow `docs/claude/adding-a-page.md`: keep `web/src/utils/sidebarNav.ts` free of `@/api/client`, update `web/src/utils/navigationCatalog.test.ts`, and keep all 9 locale files in `web/src/i18n/` complete (`en`, `ar`, `de`, `es`, `fr`, `ja`, `ko`, `pt`, `zh`).
- Never use the native `title` attribute for tooltips (`web/CLAUDE.md`); use `aria-label` on icon-only links/buttons.
- Never call admin-only repository endpoints (`useAvailableProjectRepos`) on `ProjectRepositoriesPage`.
- Never add a `Co-Authored-By` trailer to commit messages (`.githooks/commit-msg`).
- Run Node/npm through `mise exec -- <cmd>` or `make` targets (`CLAUDE.md`).

## Review Focus

- **Non-admin project member visiting `/projects/:key/repositories`:** Must load with zero 403 responses, show linked repositories, and hide the **Manage** link and any assign/unassign controls (pinned in Task 3 E2E test).
- **Customer in a portal project:** Must not see **Repositories** in the sidebar or command palette, and direct navigation falls through `ProjectDetailPage`'s customer catch-all to `support` (pinned in Task 1 catalog test).
- **Empty project repository list:** Must render the dashed empty state with a **Manage** link for project owners/admins and plain empty copy for regular members (pinned in Task 3 E2E test).
- **External link URL safety:** The right-side external-link anchor must use `safeRepoHref(repo.url)` from `@/utils/sourceRepo` so non-HTTP(S) URLs cannot become executable links (pinned in Task 2).
- **Locale completeness & interpolation:** All 9 locale files in `web/src/i18n/` must define every new key and preserve the `{{name}}` placeholder in `repositories.openExternal` (pinned in Task 1 `i18n.test.ts`).

---

### Task 1: Sidebar Navigation, Command Palette Catalog, and i18n Keys

**Files:**
- Modify: `web/src/utils/sidebarNav.ts:99-111`
- Modify: `web/src/utils/navigationCatalog.test.ts:65-80`
- Modify: `web/src/i18n/en.json`, `web/src/i18n/ar.json`, `web/src/i18n/de.json`, `web/src/i18n/es.json`, `web/src/i18n/fr.json`, `web/src/i18n/ja.json`, `web/src/i18n/ko.json`, `web/src/i18n/pt.json`, `web/src/i18n/zh.json`

**Interfaces:**
- Consumes: `FolderGit2` (already imported in `web/src/utils/sidebarNav.ts`)
- Produces:
  - `projectNavItems(t, base, customerProject)` includes `{ to: `${base}/repositories`, label: t('sidebar.repositories'), icon: FolderGit2, end: false }` immediately after `milestones` and before `queues`.
  - i18n keys in all 9 locale files:
    - `sidebar.repositories`: `"Repositories"`
    - `repositories.pageDescription`: `"Repositories linked to this project."`
    - `repositories.manage`: `"Manage"`
    - `repositories.openExternal`: `"Open {{name}} in a new tab"`
    - `repositories.loadFailed`: `"Could not load repositories."`

- [ ] **Step 1: Update `web/src/utils/navigationCatalog.test.ts` to assert `sidebar.repositories` right under `sidebar.milestones`**

In `describe('buildNavigationCatalog — active project')`, update the expected labels array and add a route assertion:

```ts
    expect(labels(project)).toEqual([
      'sidebar.overview',
      'sidebar.items',
      'sidebar.milestones',
      'sidebar.repositories',
      'sidebar.queues',
      'sidebar.workflows',
      'sidebar.settings',
    ])
    expect(project[0].target).toEqual({ kind: 'route', to: '/d/projects/TF/' })
    expect(project[1].target).toEqual({ kind: 'route', to: '/d/projects/TF/items' })
    expect(project[3].target).toEqual({ kind: 'route', to: '/d/projects/TF/repositories' })
```

- [ ] **Step 2: Run the catalog test to verify it fails**

Run: `cd web && mise exec -- npx vitest run src/utils/navigationCatalog.test.ts`
Expected: FAIL — `project` labels array is missing `'sidebar.repositories'`.

- [ ] **Step 3: Add the Repositories item to `projectNavItems` in `web/src/utils/sidebarNav.ts`**

Insert `{ to: `${base}/repositories`, label: t('sidebar.repositories'), icon: FolderGit2, end: false }` in `projectNavItems` immediately after the `milestones` entry and before `queues`. Keep the `if (customerProject)` branch returning only `support`.

- [ ] **Step 4: Add the 5 new i18n keys to `web/src/i18n/en.json` and translate them into all 8 other locale files**

Add `sidebar.repositories`, `repositories.pageDescription`, `repositories.manage`, `repositories.openExternal` (preserving `{{name}}`), and `repositories.loadFailed` to `en.json`, `ar.json`, `de.json`, `es.json`, `fr.json`, `ja.json`, `ko.json`, `pt.json`, and `zh.json`.

- [ ] **Step 5: Run the catalog and i18n test suites**

Run: `cd web && mise exec -- npx vitest run src/utils/navigationCatalog.test.ts src/i18n/i18n.test.ts`
Expected: PASS — all catalog and i18n completeness assertions pass.

- [ ] **Step 6: Commit**

```bash
git add web/src/utils/sidebarNav.ts web/src/utils/navigationCatalog.test.ts web/src/i18n/*.json
git commit -m "feat(web): add repositories sidebar entry and i18n keys"
```

---

### Task 2: `ProjectRepositoriesPage` and Route Wiring

**Files:**
- Create: `web/src/pages/ProjectRepositoriesPage.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx:10-25,83-97`

**Interfaces:**
- Consumes:
  - `useProjectRepos(projectKey)` from `@/hooks/useRepositories`
  - `useMembers(projectKey)` from `@/hooks/useProjects`
  - `useAuth()` from `@/contexts/AuthContext`
  - `useNamespacePath()` from `@/hooks/useNamespacePath`
  - `RepositorySummary` from `@/components/repositories/RepositorySummary`
  - `safeRepoHref` from `@/utils/sourceRepo`
  - `getLocalizedError` from `@/utils/apiError`
  - i18n keys from Task 1 (`repositories.title`, `repositories.pageDescription`, `repositories.manage`, `repositories.projectEmpty`, `repositories.openExternal`, `repositories.loadFailed`)
- Produces:
  - Exported component `ProjectRepositoriesPage()` rendered at `/:namespace/projects/:projectKey/repositories`.

- [ ] **Step 1: Create `web/src/pages/ProjectRepositoriesPage.tsx`**

Implement `export function ProjectRepositoriesPage()` matching the layout and permission pattern of `MilestonesPage.tsx` and `QueuesPage.tsx`:
- Read `projectKey` via `useParams<{ projectKey: string }>()`, `p` via `useNamespacePath()`, `user` via `useAuth()`, `members` via `useMembers(projectKey ?? '')`, and `{ data: repos, isLoading, error }` via `useProjectRepos(projectKey ?? '')`.
- Compute `canManage` identically to `MilestonesPage`:
  `currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'`.
- Compute `manageUrl = p(`/projects/${projectKey}/settings?tab=repositories`)`.
- While `isLoading`, return a centered `<Spinner />` (`flex items-center justify-center py-12`).
- Outer container: `<div className="max-w-3xl space-y-6">` (check `MilestonesPage.tsx` on current `HEAD` and match `mx-auto` if present).
- Header row: `h2` (`repositories.title`), subtitle (`repositories.pageDescription`), and when `canManage` is true, a `<Link to={manageUrl}>` wrapping or styled as a secondary `<Button variant="secondary" size="sm">` with `<Settings className="h-4 w-4 mr-1.5" aria-hidden="true" />` and `t('repositories.manage')`.
- If `error`, render `<p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'repositories.loadFailed')}</p>`.
- If `!error && (repos ?? []).length === 0`, render the dashed empty-state box (`border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-6 text-center`) with `t('repositories.projectEmpty')`, and when `canManage` is true, a secondary button/link to `manageUrl` labeled `t('repositories.manage')`.
- Otherwise, render `<ul className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">` where each `<li key={repo.id} className="flex items-start justify-between gap-3 p-4">` renders `<RepositorySummary repo={repo} />` on the left and a right-side action slot (`flex items-center gap-2 shrink-0`) with an `<a href={safeRepoHref(repo.url)} target="_blank" rel="noopener noreferrer" aria-label={t('repositories.openExternal', { name: repo.name })}>` rendering `<ExternalLink className="h-4 w-4" aria-hidden="true" />`.

- [ ] **Step 2: Wire the route in `web/src/pages/ProjectDetailPage.tsx`**

Import `ProjectRepositoriesPage` from `./ProjectRepositoriesPage` and add `<Route path="repositories" element={<ProjectRepositoriesPage />} />` inside the non-customer `<Routes>` block (right after the `milestones/:milestoneId` route). Leave the `isCustomerProject` `<Routes>` block untouched so customers still redirect to `support`.

- [ ] **Step 3: Run frontend typecheck, lint, unit tests, and build**

Run: `cd web && mise exec -- npm run typecheck && mise exec -- npm run lint && mise exec -- npm test && mise exec -- npm run build`
Expected: PASS with zero TypeScript, ESLint, Vitest, or Vite build errors.

- [ ] **Step 4: Commit**

```bash
git add web/src/pages/ProjectRepositoriesPage.tsx web/src/pages/ProjectDetailPage.tsx
git commit -m "feat(web): add read-only project repositories page"
```

---

### Task 3: E2E Coverage for Project Repositories Page

**Files:**
- Modify: `test/e2e/tests/workitems/repositories.spec.ts`

**Interfaces:**
- Consumes:
  - Sidebar link `Repositories` (from Task 1)
  - `ProjectRepositoriesPage` route `/d/projects/:key/repositories` (from Task 2)
  - Existing E2E helpers `registerRepo`, `dismissWelcomeModal`, `api.assignProjectRepository`, `api.createUser`, `api.addProjectMember`, `api.login`

- [ ] **Step 1: Add E2E tests in `test/e2e/tests/workitems/repositories.spec.ts`**

Add a test covering the Repositories sidebar page for both project admins and non-admin members:
1. As `testUser` (project owner):
   - Open `/d/projects/${testProject.key}/` and click the sidebar link `Repositories` (verifying URL ends with `/d/projects/${testProject.key}/repositories`).
   - Verify empty state (`No repositories are assigned to this project.`) and that the **Manage** link is visible and navigates to `/d/projects/${testProject.key}/settings?tab=repositories`.
   - Assign `repo` via `api.assignProjectRepository`, navigate back to `/d/projects/${testProject.key}/repositories`, and verify `repo.name`, host `git.example.test`, and the external link (`Open ${repo.name} in a new tab`) are visible, while `Assign` and `Unassign` controls are not present.
2. As a regular `member` user added to `testProject`:
   - Log in as the member, navigate to `/d/projects/${testProject.key}/repositories`, verify `repo.name` is visible, verify no **Manage** link or `Assign`/`Unassign` controls are visible, and verify no 403 responses occurred on `/repositories` API calls.

- [ ] **Step 2: Run the targeted E2E spec (or full `make test` if dev/E2E stack is available)**

Run: `cd test/e2e && npx playwright test tests/workitems/repositories.spec.ts` (or against the E2E stack per `docs/claude/e2e-dev-server.md`).
Expected: PASS — all tests in `repositories.spec.ts` pass.

- [ ] **Step 3: Commit**

```bash
git add test/e2e/tests/workitems/repositories.spec.ts
git commit -m "test(e2e): add project repositories page coverage"
```
