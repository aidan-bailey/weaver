# Merge the nav sections (ADEVT-136)

Short design for a small change. Part of ADEVT-133; builds on ADEVT-134 (scope state); the scope dropdowns are ADEVT-138.

## Why

The sidebar lists Items, Milestones, Repositories and Agents twice, once in the namespace section and once in the project section. ADEVT-133 replaces the two sections with one list, scoped by the namespace and project the user is in.

## Goals

- One list in the sidebar, each entry once, whatever the scope.
- Each entry opens the same page in the current scope, through `scopePath(scope, page)` (`web/src/utils/scope.ts`), so the sidebar and the router agree.
- Overview, Queues, Workflows and Settings are greyed out when Project is All: not a link, `aria-disabled="true"`, muted, with a hover tooltip "Pick a project to open this page". The same in the collapsed sidebar and the mobile menu.
- The palette lists the same entries minus the greyed-out ones, so no palette row leads to a 403 or 404.
- Gates match across the sidebar, the palette and the route guard: a customer in the selected project gets Support only; a customer-only user under All gets no scoped entries; Agents only while loom is on.

## Non-goals

- The scope dropdowns (ADEVT-138).
- Namespace-level Overview, Queues, Workflows or Settings (ADEVT-141).
- The palette's entity search scope: it keeps searching the last project opened.
- The Projects link and the Inbox / Watchlist / Feed section stay as they are, apart from the Projects badge following the scope.

## Decisions

- **Settings under Project = All is greyed out**, in every namespace (owner's decision). `scopePath` returns `/<ns>/settings` for a non-default namespace, but that is namespace administration, not the project page Settings means elsewhere; namespace settings stay reachable from the switcher's gear and the palette's "Namespace settings" row.
- **`sidebar.allNamespaces` and `namespaceSectionLabel` stay.** The global pages' headers use them (`useGlobalScope`), and the palette heads the merged group with them under All.

## Approaches

1. **One builder returning every entry with a `disabled` flag (picked).** The sidebar greys out disabled entries; the catalog skips them. One place decides entries, order and gates.
2. Keep `namespaceNavItems` and `projectNavItems` and de-duplicate in the sidebar. Rejected: the palette and the sidebar would derive their lists separately and drift.
3. A builder returning only enabled entries, with the sidebar adding the greyed-out ones. Rejected: the greyed-out set would live in `AppSidebar.tsx`, outside the shared, unit-tested builder.

## Design

- **`web/src/utils/sidebarNav.ts`:** `scopedNavItems(t, scope, user, agentsEnabled)` replaces `namespaceNavItems` and `projectNavItems`, client-free as before. `SidebarNavItem` gains `disabled?: boolean`. Order: Overview, Items, Milestones, Repositories, Agents (loom on), Queues, Workflows, Settings. A customer in `scope.projectKey` (`isCustomerProject`) gets Support only; with no project and a customer-only user (`isCustomerOnly`), the list is empty. The builder applies both gates itself from the user (builder's call), so its callers can't diverge; `AppSidebar`'s `customerProject` prop goes.
- **`web/src/components/AppSidebar.tsx`:** reads the scope from `useScope()`. Drops the namespace heading and the namespace list; the scoped list sits under the Projects link. A disabled entry renders as a non-link element with `aria-disabled="true"`, muted style and a group-hover tooltip span (never `title`). The Projects badge shows `scope.projectKey`. It keeps writing the last project key (`setLastProjectKey`), which the top bar, the palette's search and the New Item dialog read.
- **`web/src/utils/navigationCatalog.ts`:** the `project` and `namespacePages` groups merge into one group fed by `scopedNavItems`, skipping disabled entries; the input takes the scope instead of `activeProjectKey`. `useNavigationCatalog` reads `useScope()`. `CommandPalette` heads the group "Project KEY" (`palette.group.project`), or `namespaceSectionLabel` under All.
- **Strings:** one new key for the tooltip, in all 9 locales. None removed.
- **Docs:** `docs/claude/adding-a-page.md` names the new builder.

## Tests

- Unit (`sidebarNav.test.ts`, `navigationCatalog.test.ts`, `paletteResults.test.ts`): each page once per scope; the right entries disabled under All; customer gets Support only; customer-only under All gets nothing; Agents follows loom; `builderCalls` lists the new builder.
- E2E: update `sidebar.spec.ts`, `search-consistency.spec.ts`, `command-palette.spec.ts`, `global-view-namespaces.spec.ts`, `mobile-hamburger.spec.ts` (and `command-palette-namespace.spec.ts` if it checks the merged group); add a check that greyed-out entries under All are not links and are absent from the palette.

## Left to the builder

- The disabled entry's element and key (it has no path), and the tooltip's exact layout collapsed and expanded.
- The merged catalog group's id.
