# Scope switcher, desktop and mobile (ADEVT-138)

Status: approved by the owner · 2026-12-04 · parent ADEVT-133 (UX navigation restructure) ·
builds on ADEVT-134 (scope state, merged into `main` and into this branch) ·
runs in parallel with ADEVT-136 (one nav list instead of two sections), which
is not merged

## Intent

ADEVT-133 exists because the sidebar shows the same labels twice and reaching
another project, namespace or the global view takes too many clicks. Its answer
is one nav list scoped by two dropdowns: **Namespace** (Global or one namespace)
and **Project** (All or one project). This item builds those dropdowns, once,
for the desktop sidebar and the mobile hamburger menu, and makes a switch feel
like a filter change rather than a page change: you stay on the page you were
on, your filters and list/board mode come along where they still mean
something, and only the data changes.

ADEVT-134 already provides the scope layer: `useScope()` returns
`{ scope, fromUrl, setScope }`, and `setScope` navigates client-side, through
the unsaved-changes guard, to the same page in the new scope (or Items where
that page doesn't exist). This item is the UI on top of it, plus the layout and
query-string work that "only the data changes" needs.

## Goals

1. A `ScopeSwitcher` component with the Namespace and Project dropdowns,
   rendered at the top of the sidebar content: the desktop sidebar (expanded
   and collapsed) and the mobile hamburger menu. It's one component, not two copies.
2. A switch keeps you on the same page, carries the Items page's filters and
   view mode where they still apply, uses client-side navigation, never does
   a full reload, and never remounts the frame or the desktop sidebar.
3. The dropdowns are the only way to switch scope in the chrome. The owner
   chose to remove the other three switchers: the top bar's namespace icon,
   the sidebar's namespace banner, and the top bar's project badge with the
   `ProjectSwitcherModal` it opens.
4. Tests: an E2E proving a switch neither reloads the page nor remounts the
   sidebar, an updated `mobile-hamburger.spec.ts`, and new strings in all 9
   locales.

## Non-goals

- The nav list itself: merging the namespace and project sections, greying out
  project-only entries under Project = All, and the palette catalog all belong
  to ADEVT-136, running in parallel.
- Cmd/Ctrl+K scope commands (ADEVT-140). The palette's existing "Switch to
  namespace" and "Namespace settings" rows stay as they are.
- Namespace-level Overview, Queues, Workflows and Settings (ADEVT-141).
- Keeping the *page component* mounted across scope levels. The namespace and
  project Items pages are different components (`GlobalItemsPage`,
  `WorkItemListPage`), so the page itself remounts when you cross between them.
  Only the frame and the sidebar stay mounted.
- New routes or API changes.

## Anti-goals

- A full page load on a switch.
- The sidebar, with the dropdown just used, vanishing behind a spinner during
  a switch.
- A carried filter that silently empties the list: an ID, a status name or a
  user that doesn't exist in the new scope.
- Losing what the removed switchers offered: creating a namespace, opening a
  namespace's settings, and finding a project by typing.
- A dropdown entry that leads a customer to a 403.

## Facts this rests on

- **Scope.** `Scope = { namespace, projectKey | null }`, with `default` as
  Global (URL segment `d`). A default-namespace project lives at
  `/d/projects/KEY`, so Namespace shows Global for it. Project keys are unique
  per namespace only, so a project entry always carries its namespace.
  `setScope` drops the query string today (`web/src/hooks/useScope.ts`).
- **Projects.** `useAllProjects()` (`['projects', 'all']`) lists the user's
  projects across namespaces with `namespace_slug`. A customer's portal
  projects come from `user.portal_projects`, because `/projects/:key` 403s for
  customers (see `AppShell`'s `customerActiveProject`).
- **The reset trap.** On every namespace change `NamespaceContext.syncFromUrl`
  calls `queryClient.resetQueries({ queryKey: ['projects'] })`. That wipes
  `['projects', 'all']` too, so the Project dropdown's list goes blank and
  refetches after each namespace switch.
- **Desktop sidebar today.** Each page draws its own: `SidebarLayout` (Items,
  Milestones, Repositories and Agents at namespace level), `ProjectDetailPage`
  (customer and member branches), `ProjectListPage` (three branches) and
  `NamespaceSettingsPage` (two branches). `ProjectDetailPage` returns a bare
  spinner or "not found" with no frame or sidebar while a project loads or
  fails. `/:namespace` renders `NamespaceGuard`, which stays mounted while the
  `:namespace` param changes. The `/user/*` pages (e.g. `InboxPage`) draw their
  own sidebar; `/preferences` and `/admin` have their own settings sidebars.
- **Mobile menu today.** `AppShell` renders `<AppSidebar mobileOnly>`: a
  `w-52` popover under the hamburger that draws the same `renderContent()` as
  the desktop sidebar and closes on every `location.pathname` change.
- **Items page URL state.** Only the Items pages keep state in the URL.

  | Meaning | Project page param | Namespace/Global page param |
  |---|---|---|
  | search | `q` | `q` |
  | list/board | `view` | `view` |
  | sort | `sort`, `order` | `sort`, `order` |
  | type | `type` | `type` |
  | priority | `priority` | `priority` |
  | assignee | `assignee` (`me`, `unassigned`, user IDs) | `assignees` |
  | status | `status` (workflow status names) | `status_category` (todo, in_progress, done, cancelled) |
  | milestone | `milestone` (IDs) | `milestones` (IDs) |
  | repositories | `repositories` (IDs) | `repositories` (IDs) |
  | project-only | `hierarchy`, `dependency` | — |
  | global-only | — | `namespace`, `label` |

  `WorkItemListPage` reads its URL once (`initialUrlRef`). If any filter,
  `q`, `view` or `sort` param is present, it uses the URL and skips the
  project's saved view state; otherwise it restores the saved view.
- **Rules and tests that name the removed switchers.** `web/CLAUDE.md`'s
  overflow rule says the top bar's namespace switcher's capped,
  internally scrolling list is enforced by
  `test/e2e/tests/projects/namespace-frontend.spec.ts`. These nine specs use
  the old switchers: `command-palette`, `keyboard-shortcuts-namespace`,
  `keyboard-shortcuts`, `mobile-search`, `project-switcher-namespaces`,
  `project-switcher-section` (all under `tests/navigation/`), and
  `namespace-frontend`, `namespace-limit`, `namespace-toggle` (under
  `tests/projects/`).

## Approaches

How to keep the sidebar mounted across a switch. The owner picked the first.

1. **One shared layout for every namespace route (chosen).** A layout route
   under `/:namespace` draws the page frame and the desktop sidebar once;
   every namespace page renders inside it. Every scope switch moves between
   namespace routes, so the sidebar never remounts on one. Going from Inbox
   to Items still remounts it, but that's a page change, not a scope switch.
2. **The desktop sidebar moves into `AppShell` for every page** except
   `/preferences` and `/admin`. It never remounts, but every page that draws
   its own frame changes, `/user/*` included, and the page container moves.
   That's more layout risk (`sticky-chrome.spec.ts`) for a benefit no scope
   switch needs.
3. **Keep each page's own sidebar and only stop the spinner hiding it.** This
   is the smallest change, but the sidebar still remounts between project and
   namespace pages, which misses "the layout doesn't remount", and the test
   could only check for no full reload.

## Design

### The shared layout

- A layout route sits directly under `/:namespace` (inside `NamespaceGuard`)
  and wraps `projects`, `projects/:projectKey/*`, the four namespace-level
  pages and `settings`. It draws what `SidebarLayout` draws today: the
  container, the gap, `<AppSidebar />` and an `<Outlet />`. `SidebarLayout`
  becomes this layout, or this layout replaces it.
- `ProjectDetailPage`, `ProjectListPage` and `NamespaceSettingsPage` stop
  drawing a frame or `AppSidebar`. Their loading, error and customer branches
  render inside the content area, so the sidebar stays put while a project
  loads or isn't found.
- The sidebar takes its project from the scope (`useScope`), not from a
  `projectKey` prop, so it doesn't need the route's project to render.
  `ProjectDetailPage`'s customer branch passes `customerProject` today; under
  the shared layout the sidebar works that out from the scope and
  `user.portal_projects`, which `isCustomerProject` in `sidebarNav.ts` already
  does. The layout renders `<AppSidebar />` with no props for every user,
  customers included.
- `ProjectDetailPage` keys its routed content on the project key, so a
  project → project switch remounts the page (and `WorkItemListPage` reads the
  carried params) while the sidebar stays mounted. Without the key, a cached
  project skips the spinner and the old page instance keeps the old project's
  filter state. *(My call.)*
- The `/user/*` pages keep drawing their own sidebar, unchanged.

### The last-project store

`useLastProjectKey` (`weaver_last_project_key`) has readers this item doesn't
touch: the command palette, `useNavigationCatalog`, `CreateWorkItemModal`, the
`g o` shortcut, and the clears in `ProjectSettingsPage` and
`NamespaceContext.setActiveNamespace`. *(My call:)* it stays for them. Today
`AppSidebar` writes it from its `projectKey` prop, which the shared layout
removes, so the write moves to `NamespaceGuard`, next to `rememberScope`,
whenever the URL names a project. The sidebar and the top-bar label read the
scope. `AppShell`'s cleanup effect for a deleted or 403 project stays as it is.
Merging the two stores into one is a later cleanup, outside this item.

### `ScopeSwitcher`

A new component, `web/src/components/ScopeSwitcher.tsx`, rendered by
`AppSidebar` as the first thing in its content, above the Inbox/Watchlist/Feed
section, in both the desktop sidebar and the mobile popover. ADEVT-136 owns the
rest of `AppSidebar`'s content (see Coordination).

**Namespace dropdown**
- The trigger shows the scope's namespace icon and name, or Global.
- The list shows Global first, then every other namespace the user can open,
  each with its settings gear (as today), then "Create namespace" at the
  bottom, which opens the existing `CreateNamespaceModal`. These carry over
  the removed banner's entry points.
- Picking a namespace calls `setScope({ namespace, projectKey: null })`.
  Projects belong to one namespace, so Project resets to All.
- It's hidden when namespaces are off (`showSwitcher` false). That's the
  condition the banner and the top-bar icon use today.

**Project dropdown**
- The trigger shows the project's key badge and name, or "All projects".
- The list opens with a search box focused at the top, then "All projects",
  then the projects:
  - under Global, projects from every namespace, grouped under namespace
    headings;
  - under a namespace, only that namespace's projects.
  Typing filters on key and name. Arrow keys, Enter and Escape work the way
  they did in `ProjectSwitcherModal`.
- Picking a project calls `setScope({ namespace: project.namespace, projectKey })`.
  Under Global that switches Namespace to match (ADEVT-133 requirement 4).
- Projects come from `useAllProjects()`, filtered by namespace client-side,
  so there's one cached query for both cases.
- Namespace headings show each namespace's display name, and they're hidden
  when the list has only one group (e.g. namespaces off). *(My call.)*
- When the scope names a project that isn't in the list (it was deleted, the
  user lost access, or the URL was typed by hand), the trigger still shows the
  scope's key. The URL is the truth, and the content area shows "not found".
  *(My call.)*

**Both lists**
- The current entry is highlighted as it is in today's namespace list.
- Height is capped with internal scroll (`max-h-[40dvh] overflow-y-auto`), as
  `web/CLAUDE.md`'s overflow rule requires for a dropdown in the sticky
  sidebar. The enforcement moves from the top bar's switcher to this one (see Tests).
- Clicking outside or pressing Escape closes the list.
- To keep spec churn down, the Namespace trigger keeps
  `aria-label={t('namespaces.switchNamespace')}` and
  `data-testid="namespace-switcher"`, which move from the top bar's icon to it.

**Collapsed desktop sidebar (`w-14`)**
- Two stacked icon buttons: the namespace icon, and the project key badge (or
  a folder icon for All). Each opens its list as a flyout to the right, the
  way the banner does today (`left-full top-0 ml-2`), with a hover tooltip
  following the `web/CLAUDE.md` tooltip rule.

**Customers**
- A customer-only user (`isCustomerOnly`) sees no Namespace dropdown, and the
  Project list shows only their portal projects, with no "All projects".
  Picking one lands on its Support page; `ProjectDetailPage`'s customer branch
  already redirects any project path there.
- A user who is a customer in some projects sees those projects in the list
  too, taken from `user.portal_projects` when `useAllProjects()` doesn't
  return them.

### The reset trap

A namespace switch must not blank the Project list. Leave `['projects', 'all']`
out of `syncFromUrl`'s reset. It lists every namespace, so a namespace change
doesn't make it stale. Narrow the reset with a predicate rather than dropping
it, since the per-namespace and per-project queries still need it.
`listAllProjects` takes no namespace slug, so leaving it out is safe.

### Carrying filters and view mode

- `setScope` keeps the query string where it still applies, through a new
  pure function in `web/src/utils/scope.ts`. It takes the current page, the
  current search params, the source scope and the target scope, and returns
  the params for the target. Only the Items page carries anything; every
  other page carries nothing.
- **The rule:** a param carries when the target page reads it and its values
  still exist in the new scope. Anything else is dropped, so a carried filter
  can't empty the list. *(My call; the owner checks the table.)*

  | Param | Global ⇄ namespace (same `GlobalItemsPage`) | Project → its namespace or Global (wider) | Namespace or Global → project (narrower) | Project → project |
  |---|---|---|---|---|
  | `q`, `view`, `type`, `priority` | carry | carry | carry | carry |
  | `sort`/`order` | carry | carry if the target can sort by that key | carry if the target can sort by that key | carry |
  | assignee | carry | carry the values the target's filter offers, renamed `assignee` → `assignees` | carry the values the target's filter offers, renamed `assignees` → `assignee` | carry `me` and `unassigned`; drop user IDs (the person may not be a member) |
  | status | `status_category` carries | dropped (names don't map to categories) | dropped | dropped (workflows can differ) |
  | milestone, repositories (IDs) | carry when widening (namespace → Global); drop when narrowing | carry, renamed `milestone` → `milestones` (the IDs exist in the wider scope) | dropped | dropped |
  | `namespace` | kept only when the target is Global; its control exists only there | — | dropped | — |
  | `label` | carry | — | dropped | — |
  | `hierarchy`, `dependency` | — | dropped (the global page doesn't read them) | — | carry |

- If nothing carries, the target URL has no query string, so
  `WorkItemListPage` restores the project's saved view as it does today.
  Carried params win over the saved view, consistent with the URL being the
  source of truth. Known effect: carrying only `view=board` into a project
  shows its board without the project's saved status filter.

### Mobile menu

- The popover widens from `w-52` to fit the dropdowns: about 18rem, never
  wider than the viewport minus its margins.
- The dropdown lists open within the popover's width, height-capped as above.
- **A scope switch doesn't close the menu.** You can pick a namespace and then
  a project, and the nav list underneath updates to the new scope. Tapping a
  nav entry, tapping outside, or any other route change still closes it.
  How the menu tells a switch from a nav change is the builder's call.

### Removed

- **Top bar:** the namespace icon and its dropdown (with the state, refs and
  `CreateNamespaceModal` that only it used), and `ProjectSwitcherModal` with
  everything that opens it.
- **Top bar, kept:** the project key and name stay as a plain, non-interactive
  label showing the scope's project, and nothing under Project = All. On
  mobile, the home icon and the key label stay.
- **Sidebar:** `renderNamespaceBanner` and its dropdown.
- `projectSwitchSuffix` (TF-412) stays only if something else still uses it;
  `scopeTarget` replaces it for switching. The stored
  `project_switcher_all_namespaces` preference stays unused in the database,
  with no API change.

### Strings

New keys in `web/src/i18n/en.json` and all 8 other locales: the Namespace and
Project labels, "Global", "All projects", the search placeholder, and the
"no projects match" message. Remove keys that only the removed switchers used.
`web/src/i18n/i18n.test.ts` enforces completeness.

### Tests

- **Vitest** for the carry-over function: every row of the table, each
  direction (project ⇄ namespace ⇄ Global, project → project), sort keys a
  target page lacks, and empty input.
- **E2E, new `test/e2e/tests/navigation/scope-switcher.spec.ts`:**
  - **No full reload, no remount:** set a marker on `window` and a property on
    the sidebar's DOM element, switch scope with the dropdowns, then assert
    the URL changed and both markers survived. Cover namespace → project on
    Items, project → project, and project → All.
  - Stays on the page: Milestones stays Milestones; a project-only page
    switched to All lands on Items.
  - Filters: `view=board` and `type` carry from namespace to project and from
    project to project. A milestone filter doesn't carry into another
    project. `status_category` carries from Global to a namespace.
  - Under Global, picking a project in another namespace switches Namespace.
  - Project search filters the list.
  - Create namespace and namespace settings are reachable from the Namespace dropdown.
  - The Namespace list is height-capped with internal scroll, and Create
    namespace stays reachable with many namespaces. This replaces the check in
    `namespace-frontend.spec.ts` for the removed top-bar switcher.
- **`mobile-hamburger.spec.ts`:** the dropdowns show at the top of the menu,
  and picking a namespace then a project keeps the menu open and lands in the
  project on the same page. Its existing tests keep passing, rewritten where
  ADEVT-136's merged list changes what they click.
- **The nine specs that use the removed switchers** move to the dropdowns.
  `project-switcher-namespaces` and `project-switcher-section` become tests of
  the Project dropdown: Global lists every namespace's projects, and a switch
  keeps the section.
- **`web/CLAUDE.md`:** the overflow rule's enforcement note names the sidebar
  Namespace dropdown and its new spec instead of the top bar's switcher.

### Coordination with ADEVT-136

Both items edit `web/src/components/AppSidebar.tsx`. The split, sent to the
ADEVT-136 session with the owner's approval:
- **ADEVT-138:** `ScopeSwitcher` and its slot at the top of the content, the
  mobile popover wrapper, removing `renderNamespaceBanner`, and the shared layout.
- **ADEVT-136:** the nav list, the `sidebarNav` builders, greyed-out entries,
  the palette catalog and its four specs.

ADEVT-136 confirmed the split. What it changes, so the merge goes cleanly:
- **`AppSidebar.tsx`:** it replaces the namespace and project sections with
  one scoped list (`scopedNavItems(t, scope, user, agentsEnabled)`, read via
  `useScope()`), drops the `customerProject` prop (the builder applies the
  customer gate from the user), and adds a `DisabledNavItem` for greyed-out
  entries. It leaves `renderNamespaceBanner` and its call alone for 138 to
  remove. It keeps the `projectKey` prop and the `setLastProjectKey` effect,
  which 138 retires when it lifts the sidebar (the write moves to
  `NamespaceGuard`, as above). It doesn't touch the `mobileOnly` branch, the
  desktop `<nav>` wrapper, the collapse toggle or `createModal`.
- **`AppShell.tsx`:** in the effect that calls `clearLastProjectKey()` on a
  404/403, it also resets the remembered scope's project to All when that
  project is the dead key. 138 keeps that behaviour when it reworks the top bar.
- **`mobile-hamburger.spec.ts`:** it fixes a comment and adds "greys out
  project-only pages in the hamburger menu under All". 138's new tests go
  beside it.
- **Also 136's:** `CommandPalette.tsx`, `useNavigationCatalog.ts`,
  `sidebarNav.ts`, `navigationCatalog.ts`, `sidebar.spec.ts`,
  `command-palette.spec.ts`.

**Base and order** *(my call)*: build on this branch as it is (`main` with
ADEVT-134), without waiting for ADEVT-136. Whichever lands second merges the
other's `AppSidebar.tsx` changes; both items move the sidebar's own project
read onto `useScope`, so expect that hunk to overlap. ADEVT-138 rewrites only
the specs its own changes break. Assertions about the nav list's sections
(e.g. `mobile-hamburger.spec.ts` picking the project's Items link by `href`
because the namespace section has its own) stay as they are for ADEVT-136
to change.

## Left to the builder

- Component and helper names, and whether the layout replaces or renames `SidebarLayout`.
- How the mobile menu tells a scope switch from a nav change.
- Exact widths, spacing and the collapsed flyout's styling, within the existing
  dropdown look (`bg-white/40 … backdrop-blur-sm`).
- How the reset predicate is written.
