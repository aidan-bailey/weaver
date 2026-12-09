---
status: approved
item: ADEVT-478
builds_on:
  - docs/superpowers/specs/2026-12-08-memory-graph-sigma-design.md
---

# Graph view for work items (ADEVT-478)

## Intent

The items pages show work items as a **List** or a **Board**. Neither shows how items connect:
which epic an item belongs to and what is left before that epic is done, which items block which,
which items can be started now, and how all of that sits against status. The owner wants a third
view, **Graph**, that draws work items as nodes and their links as lines, as high-level context
for themselves: where the work stands, at a glance.

The owner sees this growing into a kind of state machine for the agentic workflows. That is future
work and out of scope here, but the graph keeps its lines directed (blocker → blocked, sub-item →
parent) so it can grow that way.

ADEVT's own data shapes the design. Of its 400 open items, 389 pass the Ready rule (to do, no open
blocker), 2 are blocked, 36 sit under a parent, 7 open parents hold sub-items, and about 350 are
linked to nothing at all. A graph that draws every item as an equal node buries the ~50 linked
items under ~350 loose dots, so the design treats unlinked items separately.

## Goals

- **A Graph option on both items pages.** The List/Board toggle that both pages share
  (`ItemsPageHeader`) gains **Graph**, on the project items page (`WorkItemListPage`) and the
  global Items page (`GlobalItemsPage`). The view is in the URL as `view=graph`, and the project
  page's saved searches remember it as they remember List and Board.
- **The same items as List and Board.** The graph draws the items the page's filters and search
  select. It loads every matching item, not one page, up to 1,000, and says so when the cap cuts
  it off.
- **Network layout** (the owner's choice over grouped boxes, from mockups of ADEVT's data): a
  free-form, force-directed picture on Sigma.js v4 and Graphology, like the repository memory
  graph. Linked items pull together into clusters: an epic or parent with its sub-items, a
  blocking chain.
- **Nodes.** Every drawn item is a node, labelled with its display ID.
  - **Fill by status category:** to do gray, in progress blue, done green, cancelled red, the
    status badges' colours. Done and cancelled nodes are drawn faded, so finished work recedes and
    a cancelled node never reads as blocked.
  - **Can start:** a green ring on an item whose status category is `todo` and that has no open
    blocker (`blocker_summary.open == 0`). This is the Ready filter's rule (`dependency=ready`).
  - **Blocked:** a red ring on an item with an open blocker (`blocker_summary.open > 0`), the
    Blocked badge's rule.
  - **Ready to close:** an amber halo on an open item (category `todo` or `in_progress`)
    whose sub-items are all done or cancelled (`sub_item_summary.total > 0` and
    `completed == total`; the rollup already counts cancelled as completed). On ADEVT today that
    flags ADEVT-116 (7 of 7), ADEVT-370 (2 of 2) and ADEVT-83 (1 of 1).
  - **Size** grows with the number of sub-items (`sub_item_summary.total`), so epics and parents
    stand out and win Sigma's label culling.
- **Lines.**
  - **Sub-item of:** a thin gray line between a sub-item and its parent.
  - **Blocks:** a red arrow from the blocker to the item it blocks. A `blocks` row and a
    `blocked_by` row both become blocker → blocked.
  - **Relates to, duplicates, caused by:** dashed gray lines. Duplicates and caused by carry an
    arrowhead pointing from the relation's source to its target; relates to has none.
- **Unlinked items are hidden by default.** An item is unlinked when it has no parent, no
  sub-items (`sub_item_summary.total == 0`) and no relation in the response. A parent whose
  sub-items are all filtered out still counts as linked, by its rollup, so a ready-to-close parent
  stays on the graph. A toggle in the canvas toolbar, **Unlinked items (N)**, shows them in a block
  beside the linked picture; it is off each time the view opens.
- **Faded stand-ins for items outside the set.** A parent that is not among the loaded items (the
  filter hides it, say a done epic) is drawn faded from the item's `parent` summary, so its
  sub-items stay grouped. The other end of a relation that is not loaded (filtered out, or in
  another project) is drawn faded from the response's related items. Stand-ins can be hovered and
  clicked like any node.
- **Hover.** Pointing at a node highlights it, its lines and the nodes at their other ends; every
  other node and line fades. A tooltip shows the display ID, the status, a **Blocked** chip when
  blocked, the title, and the item's links by kind: Blocked by, Blocks, Parent (with its "N of M
  done"), Sub-items ("N of M done"), Relates to, Duplicates, Caused by. Nothing moves.
- **Click opens the item**, as rows and cards do; middle-click or Ctrl/Cmd-click opens it in a new
  tab. Stand-ins open the same way.
- **Find.** A field in the toolbar finds a node by display ID or title; choosing a match moves the
  camera to it and highlights it. A match among the hidden unlinked items turns the toggle on.
- **Fit.** A toolbar button refits the camera to the drawn graph.
- **Legend.** A compact legend in a corner of the canvas explains the fills, rings, halo and lines.
- **Relations come with the item list** (the owner's choice of three): an opt-in
  `include=relations` on both list endpoints returns, with each page of items, the relations that
  touch those items and the details of their other ends, only where the caller can read the other
  end's project.
- **A stable picture.** A filter or search change loads a new graph and lays it out once, off the
  main thread. A refetch (the refresh button or the auto-refresh interval) merges into the graph in
  place: new nodes are placed near their neighbours, gone ones are dropped, changed ones restyled,
  and existing nodes keep their positions.
- Light and dark themes, as the memory graph.

## Non-goals

- Editing from the graph: no linking by drag, no status changes, no creating items, no saved node
  positions.
- The agentic-workflow state machine.
- A graph anywhere else: queues, milestones, the portal, the item page's relations list.
- The MCP tools and the MCPB bundle: unchanged; they never send `include`.
- Changing List or Board, or what the list endpoints return to callers that don't ask for
  relations.
- The "grouped flow" layout (boxes per epic, items ordered along the blocking arrows), which the
  owner turned down for the network.
- Fixing ADEVT-72 in the per-item relations endpoint (`ListRelations`); the new code only avoids
  repeating it.
- Raising the list endpoints' page size cap (100).

## Anti-goals

- **A hairball.** On ADEVT's data the default view shows its ~50 linked items readably, not 400
  equal dots.
- **A leak.** The bulk relations never reveal an item, its title or its status from a project the
  caller cannot read: ADEVT-72's leak, repeated in bulk.
- **A slower list.** List, Board and every caller that doesn't send `include=relations` pay nothing
  for this feature: no extra query, no extra bytes.
- **A janky or blank canvas.** No function-valued Sigma styles (each hover would restyle every
  node), and no white page when the canvas chunk fails to load.
- **Disagreeing with the rest of the page.** "Can start" and "blocked" match the Ready and Blocked
  filters and the Blocked badge; "N of M done" matches the sub-item rollup.

## Constraints

- **The API change is additive.** Without `include=relations` both list endpoints answer exactly as
  today. The root `CLAUDE.md` requires asking before a breaking change; this is not one.
- **`include` is a response option, not a filter.** It isn't saved with searches (the Go
  `model.SavedSearchFilters` struct and `docs/claude/adding-a-work-item-filter.md` don't apply),
  isn't in the page URL (the page has `view=graph` instead) and isn't in the filter bar.
- **Saved searches accept `graph`.** `isValidViewMode` (`api/internal/service/saved_search.go`)
  allows `list` and `board` today. The column is `VARCHAR(10)`, so there's no migration. The web
  type `view_mode: 'list' | 'board'` (`web/src/api/savedSearches.ts`) gains `graph`.
- **API rules** (`api/CLAUDE.md`): `handler → service → repository`, with the readability rule in
  the service; interfaces declared by the consumer; errors wrapped with context; handler tests
  through a chi router; 80%+ coverage per package. The global list keeps resolving its project set
  through `ProjectService.ResolveScope`. The relations lookup runs once per page with `= ANY($1)`
  over the page's item IDs, never once per item or per project. Both ends' items and projects must
  not be soft-deleted (`deleted_at IS NULL`).
- **Web rules** (`web/CLAUDE.md`):
  - Every string goes in `en.json` and the eight other locales (ar, de, es, fr, ja, ko, pt, zh).
  - The lazy-loaded canvas sits inside a local error boundary with Retry
    (`docs/claude/lazy-chunk-load-failure.md`).
  - Sigma styles take no function values; state goes through `whenState`
    (`docs/claude/sigma-v4-styles-and-headless-perf.md`).
  - A component that observes an errored query stays mounted
    (`docs/claude/query-error-remount-loop.md`).
  - Unit tests cover pure modules only, and those must not import `@/api/client`.
  - No native `title` tooltips.
- **Bundles.** Sigma, Graphology and the layout libraries load only in the canvas's chunk and the
  layout worker, as the memory graph keeps them.
- **Paging.** The list endpoints cap a page at 100 items (`prepareListFilter`), so the graph pages
  through by cursor: four requests for ADEVT's 400 open items, at most ten at the cap.

## Approaches

**Drawing.** There was one sensible way: Sigma.js v4 and Graphology, as the memory graph uses
(ADEVT-386).
- Both libraries are already dependencies, and WebGL handles thousands of nodes.
- The memory graph's patterns carry over: the lazy canvas chunk, its error boundary, the layout
  worker and the E2E test handle.
- Its layout suits work items, where parents and blocking chains are the clusters. `computeLayout`
  in `web/src/utils/memoryGraphLayout.ts` finds Louvain communities, runs a cluster-weighted
  ForceAtlas2, packs small components in a block beside the main ones and removes overlaps.

React Flow or Cytoscape would add a library to draw what Sigma already draws.

**Arrangement.** The owner chose between two mockups drawn from ADEVT's data:
- **Grouped flow:** each epic or parent is a box of its open sub-items, ordered along the blocking
  arrows, with unlinked items in a strip below. It reads like a plan, but it needs a custom
  layered layout, and links between boxes get messy.
- **Network (chosen):** free-form, like the memory graph. It shows the overall shape and reuses the
  memory graph's renderer and layout.

**Relations data.** Three ways; the owner picked the first.
1. **`include=relations` on the list endpoints (chosen).**
   - *For:* one change covers both pages, whose handlers share `parseWorkItemListFilter`. Filters,
     search and paging keep working unchanged.
   - *Against:* responses are bigger when relations are asked for, and a relation arrives with the
     pages of both its items, so the client drops the duplicates.
2. **A relations endpoint per scope** (`…/projects/{key}/relations`, plus a global one).
   - *For:* a resource of its own.
   - *Against:* two new routes, and a new top-level route also goes in `reservedSlugs`. It returns
     the relations of items the filters hide, which the graph throws away.
3. **A graph endpoint** returning nodes and edges, with the server working out the states.
   - *For:* the fewest requests.
   - *Against:* it repeats the list endpoints' filtering and paging in a second place, for two
     scopes.

## Design

### The API: `include=relations`

Both list endpoints, `GET /api/v1/{namespace}/projects/{projectKey}/items` and the global
`GET /api/v1/items`, accept `include=relations`. Any other `include` value is a 400 validation
error. With it, the response gains two top-level arrays beside `data` and `meta`:

```json
{
  "data": [ … ],
  "meta": { "cursor": "…", "has_more": true, "total": 400 },
  "relations": [
    { "id": "…", "source_id": "…", "target_id": "…", "relation_type": "blocked_by" }
  ],
  "related_items": [
    {
      "id": "…", "display_id": "OPS-12", "project_key": "OPS", "item_number": 12,
      "namespace_slug": "ops", "type": "task", "title": "…",
      "status": "open", "status_category": "todo"
    }
  ]
}
```

- **`relations`** holds every relation with at least one end on this page and both ends readable,
  each once.
- **`related_items`** holds the ends of those relations that aren't on this page, each once.
  `namespace_slug` lets the web build a link to an item in another namespace.
- **Readable** means the caller is a global admin, uses a system API key, or holds a membership
  other than `customer` in the item's project. This is the rule the list already applies to parent
  summaries, in `api/internal/service/sub_item.go`:
  - `isPrivilegedAuth` lets admins and system keys read everything;
  - otherwise `members.GetRolesForUser` loads the caller's roles, and `isReadRole` accepts owner,
    admin, member and viewer.

  Reuse that rule rather than write a second one. It is the same for both endpoints: an end that is
  readable but outside the current page's scope (another project, or a namespace the global page's
  scope narrows away) still comes back, as a related item.
- **A relation with an unreadable end is left out entirely**, not sent with its details blanked, so
  the response never shows that the unreadable item exists.
- **No graph states from the API.** Every item already carries `blocker_summary`,
  `sub_item_summary` and `parent`, which hold everything the states need.
- **Status categories** (found while planning). Every graph state reads an item's status
  category, but the project list leaves `status_category` empty; only the global list fills it
  (`ListAcross`, through `CategoriesFor`). With `include=relations`, the project list fills it the
  same way, from the item type's own workflow. Without `include` it stays as it is today.
- Without `include` nothing extra runs.

### The web: loading

- A loader for each scope (project and global) adds `include=relations` and `limit=100` to the
  page's current filter and search, then follows `cursor` until `has_more` is false or 1,000 items
  are in. It merges the pages:
  - items, relations and related items, each de-duplicated by ID;
  - a related item that turns up as an item on a later page is dropped from the related items.

  It returns the items, relations, related items, `meta.total`, and whether the cap cut it short.
  With the cap, the page's sort decides which items make it in.
- **One query per view.** While Graph shows, the page's List/Board query is disabled, and the
  graph's query is disabled in List and Board. The graph query's key holds the scope, the filter
  and the search, so a change loads a new graph.
- The page's refresh button and auto-refresh interval refetch the graph query, as they do List and
  Board.

### The web: graph model

A pure module builds the graph from the loaded data. It has no `@/api/client` import, so Vitest can
load it.

- **Nodes are keyed by item ID**, not display ID, because the global page can hold the same project
  key in two namespaces. Each node carries:
  - its display ID, title, status, category, type and sub-item counts;
  - its namespace slug and project key, for its link;
  - whether it is a stand-in, and its `canStart`, `blocked` and `readyToClose` states (rules in
    Goals).

  A stand-in carries only what its source holds: the `parent` summary or a related item. So it gets
  a fill but no ring or halo.
- **A stand-in parent** comes from the child's `parent` summary (`model.ParentSummary`): ID,
  display ID, project key, item number, title, status and category.
  - The parent can be in another project, so the link uses the summary's own `project_key`.
  - It is always in the child's namespace (the API refuses a cross-namespace sub-item with
    `sub_item_cross_namespace`), so the namespace slug comes from the child.
  - The summary has no type or sub-item counts, so a stand-in parent's tooltip leaves them out.
  - The list already clears `parent` when the caller can't read the parent's project, so a
    stand-in never shows anything unreadable.
- **Edges** are of five kinds:
  - sub-item (child → parent);
  - blocks (blocker → blocked);
  - relates to;
  - duplicates (source → target);
  - caused by (source → target).

  They're de-duplicated: one edge per relation ID, and a single blocks edge when both a `blocks`
  row and a `blocked_by` row join the same pair the same way.
- **Linked partition**, as defined in Goals. Stand-ins are always linked: they only exist because
  something links to them.
- **Find** matches a display ID by case-insensitive prefix and a title by case-insensitive
  substring, over drawn and hidden nodes.

### The web: the view

- **The toggle.** `ItemsPageHeader`'s toggle gets a third button, Graph, with a lucide icon and
  `aria-pressed` like the other two. The header must not overflow at phone width.
- **URL and types.** Both pages read and write `view=graph`:
  - in `WorkItemListPage`, the initial URL parse and `buildUrlParams`;
  - in `globalItemsParams.ts`, the parse and build functions;
  - in every `ViewMode` type: `ItemsPageHeader.tsx`, `WorkItemListPage.tsx`, `globalItemsParams.ts`
    and `savedSearches.ts`.
- **Components.** A view component renders the toolbar (Find, Unlinked items, Fit), the legend, the
  loading, empty and error states, and the lazy canvas inside a local error boundary with Retry. The
  canvas is its own chunk; it imports Sigma, Graphology and `@sigma/node-border`, and is labelled
  "Work item graph".
- **Layout.** Use the memory graph's layout worker and `computeLayout`, so one worker serves both
  graphs. Generalize the node weight the layout reads today (`facts`) rather than copy the module.
  Positions are seeded from the node ID, as the memory graph's `seedPosition` does, so the same data
  lays out the same way each time.
- **Unlinked items** are laid out with everything else, once per load. They sit in the block of
  small components that `computeLayout` packs beside the main picture, and stay hidden through node
  state. The **Unlinked items** toggle flips that state and never lays the graph out again. Fit and
  the first camera fit cover only the visible nodes.
- **Styles** read colours from node and edge attributes, with hover, highlight, fade and hide as
  states through `whenState`. Rings and the halo use `@sigma/node-border`'s `layerBorder`, arrows
  `extremityArrow`, and dashed lines `layerDashed`; the memory graph's canvas imports all three
  today.
- **The halo is solid** (found while planning). `layerBorder` draws concentric solid borders and
  cannot dash them. So "ready to close" is an amber outer border, set apart from the node's own
  ring by a gap in the canvas colour; the mockup's dashes aren't possible.
- **Tooltip.** An HTML overlay at the node's viewport point, hidden while the camera moves.
- **Links.** On the project page an item's link is the page's own item link. On the global page and
  for stand-ins it is `itemPath(namespaceSlug, projectKey, itemNumber)`. Middle-click and
  Ctrl/Cmd-click go through `openInNewWindow`.
- **Test handle.** A read-only test handle on the canvas element, as the memory graph's
  `memoryGraph` handle. It reports:
  - whether the graph is ready;
  - a node's states, fill and visibility by display ID;
  - a node's viewport point;
  - the highlighted nodes;
  - the visible node count;
  - how many layouts have run.

### Loading, empty, error and capped states

- **Loading:** a spinner in the canvas area until the pages are in.
- **Error:** the error in place, through `getLocalizedError(err, t, …)`, with the canvas area kept
  mounted.
- **No items:** List's empty message (`workitems.empty`).
- **Items but nothing linked, with the toggle off:** "None of these items are linked", and a button
  that shows the unlinked items.
- **Capped:** a line above the canvas: "Showing the first 1,000 of N items. Narrow the filters to
  see the rest."

### Strings

New keys sit under `workitems.view.graph` and `workitems.graph.*`, covering the toolbar, legend,
tooltip labels and states, in `en.json` and the eight other locales.

### Docs

- `docs/ARCHITECTURE.md`: the Graph view and `include=relations`.
- `web/CLAUDE.md`:
  - The Sigma styles rule names "the memory graph"; widen it to both graphs.
  - If the new spec tests the chunk failure, add it to the lazy-chunk rule's **Enforced** clause.
- `docs/claude/sigma-v4-styles-and-headless-perf.md`: still applies. Extend it only if the work
  teaches something new.

## Testing

- **API**, with handler tests through a chi router and service tests with in-package mocks:
  - Without `include`, both endpoints answer as today, with no `relations` key.
  - With `include=relations`, both return relations and related items.
  - An unknown `include` value is a 400.
  - A relation with both ends on the page comes back once.
  - An end filtered off the page comes back as a related item.
  - An end in a project where the caller has no membership, or only a `customer` membership,
    leaves its relation out.
  - An admin and a system key read every end.
  - Soft-deleted ends are excluded.
  - A saved search accepts `view_mode: graph`, and still rejects anything else.
- **Web unit tests** (Vitest, pure modules):
  - The states:
    - can start, blocked and ready to close;
    - a cancelled sub-item counts as completed;
    - a done parent is never ready to close;
    - stand-ins get no ring.
  - Edge handling:
    - `blocked_by` becomes blocker → blocked;
    - the arrow directions of duplicates and caused by;
    - a pair joined by both `blocks` and `blocked_by` gives one edge.
  - The linked partition, including a parent whose sub-items are all filtered out.
  - Page merging and the cap.
  - Find.
  - `view=graph` in `globalItemsParams`.
- **E2E**, driven through the canvas's test handle:
  - **Project page:**
    - switching to Graph draws the linked items with the right states: a blocked chain, a
      can-start item, a ready-to-close parent;
    - unlinked items stay hidden until the toggle shows them;
    - hover shows the tooltip, and clicking opens the item;
    - `view=graph` survives a reload, and a saved search made in Graph restores Graph.
  - A stand-in parent appears when the filter hides the parent.
  - **Global page:** Graph draws items from two projects, joined by a cross-project relation.
  - A canvas chunk that fails to load shows the error with Retry, as the memory graph spec checks.

## Calls I made (for the owner to check)

- "Can start" is the Ready filter's rule and "blocked" the Blocked badge's, so the graph never
  disagrees with the page.
- Unlinked items start hidden every time; the toggle isn't remembered.
- The cap is 1,000 items, and the page's sort decides which make it in.
- A relation to an item you can't read is left out entirely, not shown with its details blanked.
- A parent counts as linked by its sub-item rollup, not by the sub-items that happen to be drawn.
- Relation ends outside the loaded set get faded stand-ins, as parents do.
- Clicking opens the item page, as List and Board do; there is no side panel.
- Done and cancelled nodes are faded.
- Node size follows the number of sub-items.
- Duplicates and caused by carry arrowheads; relates to doesn't.
- An `include` value other than `relations` is a 400.
- One layout per load, then in-place merges on refetch.
- Unlinked items are laid out with the rest and hidden through node state, so the toggle never
  lays the graph out again; shown, they appear in a block beside the linked picture.
- The readability rule reuses the one the list already applies to parent summaries.
- Under `include=relations` the project list fills `status_category`, which every state needs
  (found while planning).
- The ready-to-close halo is a solid amber outer border, because `layerBorder` can't dash (found
  while planning).

## Left to the builder

- Module and component names and the split between them.
- How `computeLayout`'s node weight is generalized.
- Exact colours (the status badge palette and its dark variants), ring and halo widths, node sizes
  and label thresholds.
- How the toggle fits at phone width, and the Graph icon.
- The test handle's exact methods.
- The shape of the readability query.
- How loading progress shows while pages arrive.
