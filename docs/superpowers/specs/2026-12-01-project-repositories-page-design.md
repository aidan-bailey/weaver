# Project Repositories Page

## Intent & Why
Give all project members a dedicated **Repositories** page in the project sidebar (alongside Overview, Items, Milestones, Queues, Workflows, and Settings) to see the repositories linked to the project and their basic details, with a structure that can naturally grow into deeper per-repository views (such as browsing branches) later. Adding and removing repositories stays in **Project Settings → Repositories**.

## Goals, Non-Goals & Anti-Goals
- **Goals:**
  - Add a **Repositories** entry to the project sidebar (`projectNavItems`) and command palette, visible to all non-customer project members.
  - Render a read-only `ProjectRepositoriesPage` at `/:namespace/projects/:projectKey/repositories` listing all repositories assigned to the project with their basic details.
  - Provide project owners/admins (and system admins) a convenient **Manage** link to `../settings?tab=repositories` without duplicating assign/unassign controls on this page.
- **Non-goals:**
  - Adding, removing, or editing repositories on this page (remains in Project Settings → Repositories and Namespace/System Repositories).
  - Building a repository detail page or branch browser yet.
  - Backend API changes (`GET /projects/:key/repositories` already allows any project member).
- **Anti-goals:**
  - Triggering admin-only API calls (like `useAvailableProjectRepos`) for non-admin members and causing 403s.
  - Creating a sparse/dead-end detail route before there is per-repo functionality to show.

## Constraints
- Follow Weaver's page-addition rules (`docs/claude/adding-a-page.md`): add the entry to `projectNavItems` in `web/src/utils/sidebarNav.ts` (keep client-free for Vitest), update `web/src/utils/navigationCatalog.test.ts`, and add any new i18n keys to `en.json` and all other locale files in `web/src/i18n/`.
- Customers in portal projects continue to see only Support (`customerProject` branch unchanged).
- Match sibling project list pages (`MilestonesPage`, `QueuesPage`) in layout (`max-w-3xl`, bordered `divide-y` list).

## Approaches Considered
1. **List page now, structured to drill into `/repositories/:repoId` later (Picked):** A single `ProjectRepositoriesPage` using `RepositorySummary` in a `max-w-3xl` list with a right-side action slot (external-link icon to open the repo on its host) and an admin-only **Manage** link to Settings.
   - *Trade-off:* No detail route yet, so nothing extra to maintain before branches exist; when branches arrive, rows link to `/repositories/:repoId` just like Milestones → Milestone Dashboard.
   - *Why picked:* Cleanest fit for today's basic details while leaving a proven path for future per-repo views.
2. **List page + Repository Detail page (`/repositories/:repoId`) upfront:** Add a tabbed detail route immediately with an Overview tab ready for Branches later.
   - *Trade-off:* Adds routing and a mostly sparse detail page that repeats list metadata until branches exist.
3. **Expandable accordion cards inline on the list page:** Expand each repo inline for future tabs/sections.
   - *Trade-off:* Gets cramped once full branch lists or filters are added.

## Decided Design
- **Navigation (`web/src/utils/sidebarNav.ts`):** Add `{ to: `${base}/repositories`, label: t('sidebar.repositories'), icon: FolderGit2, end: false }` to `projectNavItems` right before Settings (after Workflows). *(Placement is our call, confirmed with the user.)*
- **Routing (`web/src/pages/ProjectDetailPage.tsx`):** Add `<Route path="repositories" element={<ProjectRepositoriesPage />} />` in the non-customer routes.
- **Page (`web/src/pages/ProjectRepositoriesPage.tsx`):**
  - Uses `useProjectRepos(projectKey)` (accessible to all project members) and `useMembers(projectKey)` + `useAuth()` to compute `canManage` (`owner`, `admin`, or `global_role === 'admin'`).
  - Header with title (`repositories.title`), short description, and—when `canManage` is true—a secondary link/button to `../settings?tab=repositories` (Manage).
  - Empty state: dashed box matching `MilestonesPage` / `QueuesPage` with `repositories.projectEmpty` (and the Manage link for admins).
  - List: `border rounded-lg divide-y` where each row displays `RepositorySummary` and a right-side action slot with an external-link icon button opening `safeRepoHref(repo.url)` in a new tab.
- **i18n:** Add `sidebar.repositories` and any new page copy keys (e.g., page subtitle, manage button, open-repository aria label) to `en.json` and all other locale files in `web/src/i18n/`.

## Left to the Builder
- Exact wording/keys for new i18n strings (reusing existing `repositories.*` keys where they fit cleanly) and translations across all locale files.
- Whether `max-w-3xl` also includes `mx-auto` if the expanded-layout work is already on this branch (check `MilestonesPage` / `QueuesPage` on current `HEAD`).
- Unit test update in `web/src/utils/navigationCatalog.test.ts` and E2E coverage in `test/e2e/tests/workitems/repositories.spec.ts` (verifying both member read-only view and admin Manage link).
