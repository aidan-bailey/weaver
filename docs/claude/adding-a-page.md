# Adding a page or sidebar section to the web app

**Symptom:** a new page works from its sidebar link but can't be found from the Cmd/Ctrl+K palette; or the palette lists a page that answers 403 when a member opens it.

**Cause:** the navigation is rendered from one set of builders, but the gate on a page lives in three places. `AppSidebar`, `PreferencesSidebar`, `SystemSettingsSidebar` and the palette's catalog (`web/src/utils/navigationCatalog.ts`) all render from the `*NavItems` builders in `web/src/utils/sidebarNav.ts`; the route guard and any page without a sidebar entry are separate.

**Rule:** every navigable page and sidebar section is reachable from the palette (`web/src/components/CommandPalette.tsx`), behind the same gate it has in the sidebar and the route guard.

## Procedure

1. **A page in an existing sidebar section:** add its item to the right builder in `web/src/utils/sidebarNav.ts` (`userNavItems`, `scopedNavItems`, `preferencesNavItems`, `systemSettingsNavItems`). The sidebar and the palette both pick it up; that is the whole navigation edit. A page that needs a project goes in `scopedNavItems`' project-only set: it is greyed out in the sidebar, and absent from the palette, while Project is All.
2. **A page with no sidebar entry:** add a hand-written entry in `buildNavigationCatalog` (`web/src/utils/navigationCatalog.ts`).
3. **A new sidebar section:** export a new `*NavItems` builder, wire it into `buildNavigationCatalog`, and add it to `builderCalls` in `web/src/utils/navigationCatalog.test.ts`. The test `covers every *NavItems builder sidebarNav exports` fails until you do.
4. **Label it** with `t(...)`: add the key to `web/src/i18n/en.json` and every other locale file.
5. **Gate it the same way everywhere.** Use the predicates `isSystemAdmin`, `isCustomerOnly` and `isCustomerProject` from `web/src/utils/sidebarNav.ts` in the catalog, the sidebar and the route guard. There is no `isSystemAdmin` field on the user: the gate is `global_role === 'admin'`.
6. **Verify:** `make test-web` (the catalog suite and the i18n suite), then open the palette as an admin, a member and a customer.

## Traps

- **Keep `web/src/utils/sidebarNav.ts` and `web/src/utils/navigationCatalog.ts` free of `@/api/client`.** Vitest runs with no DOM, and the client touches `localStorage` at import time, so importing it makes the catalog suite throw before a test runs.
- **A gate in only one place is the bug.** A page hidden in the sidebar but listed in the palette is a row that 403s on click; one guarded only in the palette is reachable by URL.
- **A page at `/:namespace/<segment>` shadows a same-named child of a splat route (`/admin/*`, `/user/*`, `/preferences/*`).** React Router ranks `/:namespace/repositories` above `/admin/*`, so `/admin/repositories` rendered the namespace Repositories page; the admin children are declared as nested routes in `web/src/App.tsx` (`/admin` with an `Outlet`) for that reason. Before adding a namespace-level segment, grep the splat pages' routes for it. The Agents workspace is declared as `/user/agents/*` in `web/src/App.tsx`, outside `UserPage`'s `/user/*`, because `/:namespace/agents` outranks `/user/*`. **Caught by** the `/admin/repositories` case in `test/e2e/tests/admin/admin-smoke.spec.ts` (E2E only: Vitest has no DOM).
- **A page's hooks all run before its early returns, so a gated page whose queries a URL-derived value enables puts the gate in each query's own input or `enabled`.** The stale-row hook (`web/src/hooks/useRefreshStaleAgentRows.ts`) moved from the Agents dock to the workspace page: the dock mounts only while open, and open implies loom is available, so it never needed a gate, but on the page it polled `GET …/agent-session` with loom off until the page passed it `available ? shown : null`. **Caught by** `with no agents, the rail says so; a customer-only user gets the loom-off text` in `test/e2e/tests/workitems/agents-workspace.spec.ts`.

- **A page draws its own desktop sidebar; `AppShell` renders only the mobile one.** Route a new page under the `SidebarLayout` layout route in `web/src/App.tsx` (`web/src/components/SidebarLayout.tsx`), or render the container and `<AppSidebar />` itself as `ProjectListPage` does. A page with neither loses the sidebar the moment its link is clicked. **Caught by** `the sidebar stays on every global page reached from it` in `test/e2e/tests/navigation/global-view-namespaces.spec.ts`, for the global pages only.

- **A per-entity sub-page has no palette entry.** The repository code viewer and the repository Memories page live under one repository's address, and a per-repository page can't be a static row of the catalog (`web/src/utils/navigationCatalog.ts`); reach them from the entity's own page (the Code | Memories tabs in `RepoHeader`).

- **A page's title row stays in view through `sticky-page-header` (`web/src/index.css`); give a new page's title row the class, as the first child of the page's root.** Sticky holds only within its parent, so a title row nested one level deeper than the page's content scrolls away with it. The class's bottom padding replaces the gap below the row: drop the row's `mb-*` and set `[--page-header-gap:1.5rem]` under a `space-y-6` root (1rem is the default). The work item page pins its whole header block (back link to title) with `lg:sticky-page-header`, as the first child of its left column, and its attributes panel with `sticky-below-header`, capped to the window and scrolling inside; a milestone dashboard and a repository viewer don't pin their headers. A pinned header taller than a title row hides what `scrollIntoView` and anchor jumps land on, because `html`'s `scroll-padding-top` covers only the top bar: pass `trackStickyHeaderHeight` (`web/src/utils/stickyHeader.ts`) as the header's `ref` and put `below-sticky-header` (`web/src/index.css`) on the content beneath it, never on the header or a pinned panel. Don't add the height to `html`'s scroll padding instead: that counts the pinned header and panel as hidden too, so focusing anything in them (the title's rename input) jumps the page. **Caught by** `test/e2e/tests/navigation/sticky-chrome.spec.ts`, for the pages it lists only.

## What the gates won't tell you

The catalog suite checks that every builder is wired in and that admin routes never reach a member's catalog. It doesn't check a hand-written entry's gate against the route guard, or that a page without a sidebar entry has a catalog entry at all.
