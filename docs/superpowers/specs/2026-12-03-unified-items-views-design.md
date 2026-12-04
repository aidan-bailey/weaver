# Unified items list and board (global and project)

Work item: ADEVT-108. Status: implemented.

## Intent

The global Items page (`/d/items`, `/<ns>/items`; `web/src/pages/GlobalItemsPage.tsx`)
and a project's Items page (`/<ns>/projects/<KEY>/items`;
`web/src/pages/WorkItemListPage.tsx`) look and behave differently. The owner
wants both built from the same table and board components, so a feature added
to one reaches the other, and the global page differs only where crossing
projects forces it to.

## Why they diverged

- The data is not the cause. `GlobalWorkItem` (`web/src/api/global.ts`) is
  `WorkItem` plus namespace labels (`namespace_slug`, `namespace_name`,
  `namespace_icon`, `namespace_color`, `project_name`) and `status_category`.
  `WorkItemService.ListAcross` (`api/internal/service/workitem.go`) attaches
  the same repo summaries, hierarchy and blocker data as `List`. The one gap:
  it computes no SLA.
- ADEVT-14 (`d2ecc22`) wrote `GlobalItemsPage` from scratch with its own six
  columns and a separate read-only `CategoryBoardView`. Nothing was extracted
  from `WorkItemListPage`, so every feature added there since never reached
  the global page.
- The one forced difference: the global board's columns are the four status
  categories (`todo`, `in_progress`, `done`, `cancelled`). A category covers
  several per-workflow statuses, so a drop can't choose a status.

## Differences today

| | Project page | Global page |
|---|---|---|
| ID column | display ID (mono) | `NamespaceBadge` with display ID |
| Type column | yes | no |
| Title cell | title, description preview, tooltip, agent / blocked / parent / sub-item / repo badges, watch and inbox buttons | title link only |
| Status | per-workflow `StatusBadge` | category pseudo-status `StatusBadge` |
| SLA column | yes | no (API sends no SLA) |
| Assignee column | no | yes ("Me" / "Someone" / "Unassigned") |
| Strikethrough preference | yes | always on |
| Resizable columns | yes (`useColumnWidths`) | no |
| Keyboard navigation (j/k, arrows, Enter/o, Escape) | yes | no |
| Mobile | `WorkItemMobileCard` list | the table with hidden columns |
| Board | `BoardView`: columns per status, drag and drop, "Move to" menu, rich cards, scroll arrows | `CategoryBoardView`: four category columns, plain link cards |
| Search box | `/` shortcut, clear button, Escape blurs | plain `Input` |
| Refresh button, "show dates" option | yes | no |
| Saved searches, bulk actions, delete, selection, remembered view state | yes | no |

## Goals

- One set of components renders both pages' tables, boards, mobile cards and
  headers.
- The global page gains every project feature that works across projects:
  the type column, the full title cell (description preview, every badge,
  watch and inbox), SLA, the strikethrough preference, resizable columns,
  keyboard navigation (j/k, arrows, Enter/o, Escape), mobile cards, rich board
  cards, board scroll arrows, the search box's `/` and clear button, the
  refresh button and the "show dates" option.
- The project page looks and behaves the same as today, apart from the small
  improvements listed under "Decided".

## Non-goals

- Bulk status, assign and milestone, selection checkboxes, `x` and `#`
  shortcuts and delete on the global page. Each depends on one project's
  statuses, members or milestones. Possible follow-ups.
- Saved searches on the global page. They are stored per project.
- Drag and drop or "Move to" on the global board.
- Remembered (user-setting) view state on the global page. It stays URL-only.
- Unifying the two pages' data fetching or filter/URL state. The project page
  keeps `useWorkItems` with manual cursor pages; the global page keeps
  `useGlobalItems` (infinite query).

## Anti-goals

- A regression on the project page, which is the most-used page: drag and
  drop, "Move to", bulk actions, saved searches, keyboard shortcuts and the
  start-blocked confirm must all keep working.
- Global-only special cases inside the shared components (`if (global)`
  branches spread through them). Differences enter through props and options.
- A global watch toggle that hits the wrong namespace (see "Constraints").

## Constraints

- Repo rules (`web/CLAUDE.md`): strings go in `web/src/i18n/en.json` and every
  locale; API errors go through `getLocalizedError`; unit tests cover only pure
  modules (Vitest has no DOM), and functional coverage comes from E2E.
- `api/CLAUDE.md`: a cross-namespace list must not query once per project or
  namespace. Batch with `= ANY($1)`. Board grouping derives from a status's
  category, never its name.
- `toggleWatch` (`web/src/api/workitems.ts`) builds its URL with `nsPrefix()`,
  the *active* namespace. On the global page an item from another namespace
  would hit the wrong namespace, and the same project key can exist in two
  namespaces. The shared watch button must pass the item's namespace slug
  (`nsPrefix(slug)`).
- The global E2E spec (`test/e2e/tests/navigation/global-view-namespaces.spec.ts`)
  finds rows with `getByRole('row')` and title links with `getByRole('link')`,
  and finds board columns as named `region`s (headings level 3) whose cards are
  links containing the namespace name. Update its assertions where the shared
  card's structure changes, keeping what they prove: rows and cards are told
  apart by namespace, links point at the item's own namespace, and Done holds
  none of the items.

## Approaches

1. **Shared building blocks, each page keeps its own state (chosen).** Extract
   the column builder, one board component with a status mode and a category
   mode, the card, the header and the mobile card. Each page keeps its own
   data and filter state. Low risk to the project page; a little page layout
   stays in each page.
2. **One `ItemsView` behind a project/global source.** The most unified, but it
   moves the project page's saved-search and settings state machine into
   shared code, where the global page has to switch it off. A riskier rewrite
   of the busiest page.
3. **Minimal reuse.** The global page feeds `BoardView` four fake category
   statuses and reuses the columns as they are. The smallest diff, but
   `BoardView` stays project-bound (`useUpdateWorkItem(projectKey)`) and the
   pages would drift again.

The owner picked approach 1.

## Decided

### Shared components (in `web/src/components/workitems/`)

- **A table column builder** (a hook or function returning `Column<T>[]` for
  `T extends WorkItem`). It renders the ID, type, title cell, status,
  priority, SLA and updated columns identically for both pages. Options cover
  the differences:
  - the ID cell (plain display ID, or `NamespaceBadge`)
  - how to resolve an item's statuses for `StatusBadge`, and whether it is
    completed (project: the workflow's statuses; global: `categoryStatus` from
    `status_category`)
  - an optional selection column (project, when editable)
  - an optional assignee column (global)
  - the agent session map, watched IDs and inbox map
  - the strikethrough setting
  - each item's href
- **One board component** replacing `BoardView` and `CategoryBoardView`. It
  owns the column layout, headings, counts, category dots, scroll arrows and
  the card. It takes a list of columns (key, label, category) and a function
  that places an item in a column:
  - project mode: one column per workflow status, drag and drop, "Move to",
    the start-blocked confirm and the update error banner, all as today
  - global mode: the four category columns, read-only
  The project-only mutation logic stays out of the global path (for example a
  project wrapper that supplies the move handlers).
- **One board card** rendering the project card's content for both modes
  (display ID or namespace badge, type, priority, title, description, agent /
  blocked / parent / sub-item / repo badges, SLA), with the "…" menu only when
  move handlers are given.
- **`WorkItemMobileCard`**, already shared in shape, used by the global page
  too. On the global page, `assigneeName` is the global "Me / Someone /
  Unassigned" label.
- **The page header**: the title (heading level set by the page: `h1` global,
  `h2` project), the list/board toggle with `aria-pressed` on both pages, the
  search bar (`/` shortcut, clear button, Escape blurs) and the New button.
- **List keyboard navigation**: arrows, j/k, Enter/o and Escape, shared. The
  project page adds `x` and `#` as today.

### Global page specifics

- Watch state comes from `useWatchedItemIDs()` with no project key (all
  watched items). Agent badges come from `useGlobalAgentSessions(scope,
  loomEnabled)`, flattened into a map by work item ID.
- `useGlobalItems` takes a refetch interval so the refresh button works. It
  shares the `workitems_refresh_interval` preference with the project page.
- The board fetches the same pages as the list, and "Load more" stays below
  the board.

### API: SLA on the global list

- `GET /api/v1/items` returns `sla` on each item, computed for the whole page
  in a fixed number of queries, never per project:
  - SLA targets for the page's project IDs
  - those projects' business hours
  - elapsed records for the page's item IDs
  Add a batched `SLAService` method next to `ComputeSLAInfoBatch` that groups
  items by `ProjectID`, and use it in `GlobalHandler.Items`.
- Handler test in `api/internal/handler/global_test.go` sending the request
  and asserting `sla` on rows from two projects. Service test asserting the
  query count does not grow with the number of projects.
- Update `ListAcross`'s doc comment ("It computes no SLA") and the global
  list's facts in `docs/ARCHITECTURE.md`, if they mention it.

### Small project-page changes (my calls; the owner may veto)

- The title cell renders a real link (`<a href>`, as the global page does
  today), so it gets link semantics, middle-click and copy-link on both pages.
  Row click still opens the item.
- Board columns become `<section aria-labelledby>` regions with `h3`
  headings, as the global board's are today.
- The list/board toggle gets `aria-pressed`.

### Removed

- `CategoryBoardView.tsx`. Its grouping helper (`groupByCategory` in
  `web/src/utils/globalView.ts`) stays if the new board uses it; otherwise
  it goes along with its test.

## Tests

- E2E, the global page through the UI: the new columns and badges appear; the
  watch toggle on an item from a namespace other than the active one watches
  that item (the wrong-namespace trap); the board's category columns hold rich
  cards; mobile shows cards; keyboard Enter opens the highlighted row in its
  own namespace.
- E2E, the project page: the existing workitem specs (board drag and drop,
  move menu, bulk actions, saved searches, keyboard) pass unchanged or with
  locator updates only.
- Unit tests for any pure helpers extracted (the column-placement functions,
  the description preview).

## Calls made after the builder check

- **Global board cards keep a status badge.** A category column covers
  several statuses, so a card shows its real status
  (`categoryStatus(item.status, item.status_category)`), as the global board
  does today. The card takes a `showStatus` option; the project board leaves
  it off, since its column already is the status.
- **The global board requests the same limit as the project board** (200,
  which `prepareListFilter` clamps to 100 on both endpoints). `useGlobalItems`
  and `GlobalItemFilter` take a `limit`, set from the view mode; the list
  stays at 50. "Load more" stays below the board.
- **Global agent badges read every page** of `useGlobalAgentSessions`, looping
  `fetchNextPage` the way the page already does for milestones and
  repositories. The global endpoint returns active sessions only, while the
  project endpoint (`GET …/agent-sessions`) may include others. Active-only is
  accepted on the global page: the badge exists to flag running agents.
- **The title link routes its plain left click through the page's own open
  handler**, so the project page still writes `activeRowStorageKey` and
  `filterStorageKey` before navigating, and Back restores the highlighted row
  and filters. Middle and modified clicks follow the `href`. The href comes
  from each page's link builder (`p()` on the project page, `itemPath` on the
  global page).
- **The batched SLA method behaves like `ComputeSLAInfoBatch` on errors**: a
  failed lookup omits `sla` from the rows rather than failing the list. The
  board and the mobile cards hide SLA on completed items; the table shows it
  dimmed, as the project table always did.

## Left to the builder

- File names, the column builder's exact signature, and whether the board's
  project mode is a wrapper component or props.
- Column-width keys: whether the global ID column (wider, with the namespace
  badge) gets its own key in `useColumnWidths` so a saved project width
  doesn't squeeze it.
- Where the description-preview helper lives (it is duplicated today in
  `WorkItemListPage` and `WorkItemMobileCard`).
