---
status: approved
item: ADEVT-385
builds_on:
  - docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md
  - docs/superpowers/specs/2026-12-07-memory-fact-search-design.md
---

# Memory graph view (ADEVT-385)

## Intent

Graphiti reads each repository's memory files into a knowledge graph of entities and the
facts (edges) between them, and Weaver mirrors the facts into Postgres (`memory_facts`,
`memory_fact_sources`). Today the only way to see them is one file at a time, in the facts
panel beside each file. Nobody can see the graph itself: which entities were extracted, how
they connect, where two facts say nearly the same thing, which facts a newer file
contradicted.

This item adds a **Graph** view to a repository's memories page so a person can inspect what
was extracted and spot bad, duplicate or stale facts, then fix them on the same page (edit the
file, accept a curation proposal, or, as a system admin, **Rebuild facts**).

## Goals

- A **Graph** entry in the memories sidebar, under **Proposals**, shown only when facts are on
  (the list response's `facts` is non-null, the same gate as Proposals).
- The view draws one repository's entities as nodes and its facts as directed links labelled
  by `relation`, with `@falkordb/canvas` (2D), lazy-loaded only when the Graph view opens.
- By default it draws **current facts only**: the facts the latest ingested version of each live
  file states, unresolved. These are the same facts the per-file facts panels show, minus
  resolved ones. A **Show older facts** toggle adds every other fact in the mirror (facts that
  only earlier versions of a file state, and facts an accepted curation resolved everywhere).
- **Invalidated facts** are drawn as dashed, faded links by default, with a **Show invalidated**
  toggle that hides them. "Invalidated" means exactly what the facts panel means by `valid:
  false`: a live version of a file contradicted the fact (`computeFactView`'s rule, including
  the deleted-invalidator rule). `invalid_at` alone does not make a link dashed.
- A **file filter** (All files, or one live file) keeps only the facts that file contributes:
  with older facts hidden, the facts current in that file (`current_in` holds the path); with
  older facts shown, the facts any version of that file states (a source has that path).
- Clicking a link shows that fact in a detail panel beside the canvas. Clicking a node shows
  the entity's facts (those visible under the current filters) in the panel. Each fact in the
  panel shows its relation, text, source versions as links into the file's history, and its
  status lines (below). Clicking the background clears the panel.
- A file's facts panel gains a **Show in graph** link that opens the Graph view filtered to that
  file.
- The canvas follows Weaver's light and dark themes, including a `system` theme that changes
  while the view is open.
- Visible to anyone who can read the repository's memories, the same as the facts panel.

### Fact status lines in the detail panel

- Invalid, with `invalid_at`: "Invalid since <date>, contradicted by `<path>` v<N>", the
  path and version linking to that version in the file's history (`invalidated_by`).
- Invalid, no `invalid_at`: "Contradicted by `<path>` v<N>", linked the same way.
- Valid, with `invalid_at` (Graphiti read an end date in the text, or the contradicting file was
  deleted): "Ended <date>". Drawn as a normal solid link.
- `valid_at`, when set: "From <date>".
- `replaced_by`, when non-empty: the facts that took over, as in the facts panel.
- Not current (only shown with older facts on): "Older fact: no current file states it".
- Dates are shown as dates (no time) in the user's timezone; the API sends UTC.

## Non-goals

- Reading FalkorDB or calling the Graphiti service at view time. The mirror is the only source.
- Entities with no facts, entity summaries or types, `expired_at`. None are in the mirror; if
  one turns out to matter it is added to the mirror at ingest time, in a separate item.
- A cross-repository graph. Entity IDs are per Graphiti group, so it would need name matching.
- Editing anything from the graph (no curation, delete or merge actions on nodes or links).
- 3D, tree or radial layouts. The 2D force layout only.
- An MCP tool or MCPB change.
- Changing the facts panel, proposals, ranking, search or ingest behaviour.

## Anti-goals

- A graph that disagrees with the facts panel about whether a fact is valid or current. Both
  read status from `computeFactView` (`api/internal/service/memory_facts.go`); there is no
  second definition.
- A canvas library that loads on every page. The main bundle must not grow by the canvas,
  d3 or three.js; they load only when the Graph view opens, and three.js never loads in 2D.
- A Graph entry that appears with facts off, or a graph endpoint that answers someone who can't
  read the repository's memories.
- A view that is unusable in dark mode (black labels on a dark canvas, or the reverse).

## Constraints

- `@falkordb/canvas` is pinned to an exact version (the repo pins every npm dependency
  exactly). Checked at 0.4.1: MIT licence; plain `{ nodes, links }` input through `setData`;
  `backgroundColor`/`foregroundColor` config and per-node and per-link `color`; `linkLineDash`
  for dashed links; `isLinkSelected`/`isNodeSelected`; click and hover handlers; three.js is
  behind a dynamic `import("./canvas-3d.js")` that only runs when 3D is switched on.
  Dependencies: `force-graph`, `d3`, `d3-force-3d`, `three`, `3d-force-graph`.
- Web rules (`web/CLAUDE.md`): every string in `web/src/i18n/en.json` and every other locale;
  errors through `getLocalizedError`; no native `title` tooltips; a component that observes a
  query stays mounted while the query is in error; unit tests only for pure, client-free
  modules.
- API rules (`api/CLAUDE.md`): `handler → service → repository`; access is checked in the
  service (`canRead`); errors wrapped; a handler test that sends the request through a chi
  router; 80%+ coverage per package.
- Times in the API are UTC (`memoryTime`); the web converts.
- No breaking change to any existing endpoint. The new endpoint is additive.

## Approaches

1. **One graph endpoint, filtering in the browser (chosen).** `GET
   /api/v1/repositories/{repoId}/memories/graph` returns every fact in the repository's mirror
   with its status worked out by `computeFactView`, plus the entities. The file filter and both
   toggles run on the client with no further requests. A repository's facts number in the
   hundreds, so the whole set is a small response, and the toggles are instant.
2. **Server-side filtering** (`?file=&older=&invalid=`). A request per toggle and three
   query parameters to keep stable for little gain at these sizes. Rejected.
3. **Stitching the per-file facts endpoint.** One request per file, and it returns neither
   relations nor entities. Rejected.

For drawing, `@falkordb/canvas` was the item's choice, conditional on the checks above, which
it passes. The user approved approach 1 and the view layout below.

## Design

### API

`GET /api/v1/repositories/{repoId}/memories/graph`, registered next to `/facts` in
`api/cmd/server/main.go`.

- Handler `MemoryHandler.Graph` (`api/internal/handler/memory_graph.go`), using `begin` and
  `handleMemoryError` like `Facts`.
- Service `MemoryService.Graph(ctx, info, repoID)`: `canRead`, then `errMemoryFactsDisabled()`
  when `s.facts == nil` (404 `memory_facts_disabled`, the key the facts endpoint already uses
  and that `en.json` already translates), then `s.facts.FactGraph`, then `computeFactView`.
  For each fact row it takes `describe(f, false)` for `valid`, `sources`, `invalidated_by` and
  `replaced_by`, and `currentPaths(id)` for `current_in`.
- Repository: `mgFactRowsQuery` and `model.MemoryFactRow` gain `relation`, `source_entity`,
  `target_entity`, `valid_at`, `invalid_at` and `updated_at`. `FactGraph` stays one
  repeatable-read transaction. Existing callers ignore the new fields.
- Entities: one per distinct `source_entity_id`/`target_entity_id` across all facts, named
  by the fact row with the latest `updated_at` that mentions it (Graphiti can rename an entity,
  and the mirror stores the name per fact); ties broken by fact ID so the name is stable.

Response (`writeData`, so wrapped in `data`):

```json
{
  "entities": [{ "id": "uuid", "name": "Postgres" }],
  "facts": [{
    "id": "uuid",
    "fact": "Weaver stores times in UTC",
    "relation": "STORES",
    "source_entity_id": "uuid",
    "target_entity_id": "uuid",
    "valid": true,
    "current_in": ["project.md"],
    "valid_at": "2026-12-01T00:00:00Z",
    "invalid_at": null,
    "sources": [{ "path": "project.md", "version": 3, "version_id": "uuid" }],
    "invalidated_by": null,
    "replaced_by": [{ "id": "uuid", "fact": "..." }]
  }],
  "extracting": false
}
```

`extracting` is true while any live file's newest version is pending extraction (the facts
panel's `extracting` state), so the graph may still change.

`current_in` is never null (empty means older). `sources`, `replaced_by` and both arrays at the
top are never null. Entities and facts are sorted (entities by name then ID, facts by ID) so the
response is deterministic.

### Web

- **Types and client.** `MemoryGraph`, `MemoryGraphEntity` and `MemoryGraphFact` in
  `web/src/utils/memoryTypes.ts`; `memoriesApi.graph(repoId)` in `web/src/api/memories.ts`;
  `useMemoryGraph(repoId, enabled, polling)` in `web/src/hooks/useMemories.ts`, with a query
  key under the repository's memory keys (`memoryKeys.all`) so the existing invalidations
  after a write, accept, retry or rebuild refresh it too. *(My call)* While the list's facts
  status is not caught up (the condition `memoryListRefetchInterval` in
  `web/src/utils/memoryFacts.ts` already uses), or while the last graph said `extracting`
  (`graphRefetchInterval` in `web/src/utils/memoryGraph.ts`), the graph query polls every
  `FACTS_POLL_MS`, so the graph fills in as the worker extracts, including a new version in a
  repository that caught up long ago; the view says "Extracting facts…" meanwhile.
- **Pure module** `web/src/utils/memoryGraph.ts` (client-free, unit-tested): given the graph,
  the filters (`file`, `showInvalid`, `showOlder`) and theme colours, it returns the visible
  facts, the visible entities (only those with a visible fact), the counts, and the canvas
  `{ nodes, links }` with colours and a `dashed` flag per link. Also the status lines of a
  fact (which lines apply, with their parameters), so the panel stays a thin renderer.
  *(My call)* The canvas types want numeric `id`/`source`/`target` and a `labels` array on
  every node, so the module assigns each entity and fact a numeric ID and returns the maps
  back from those IDs to the entity and fact, which the click handlers use.
- **Page state in the URL**, like `proposals=1`: `graph=1`, `file=<path>` (empty = all),
  `invalid=0` when invalidated facts are hidden, `older=1` when older facts are shown. The
  toggles and filter update the query with `replace: true`. `memoriesPath` builds the links.
  With facts off, `graph=1` falls through to the MEMORY.md view, as `proposals=1` does.
  *(My call)* The Graph view lives on the root path only, as Proposals does: `graph=1` with a
  file path shows the file. A `file=` that names no live file (a stale link, a deleted file)
  is treated as All files, and the filter shows All files.
- **Sidebar.** `MemorySidebar` gets a Graph row (lucide `Network` icon) under Proposals, with
  `aria-current` when active; the MEMORY.md and Proposals rows stop being active while the
  Graph view is.
- **`MemoryGraphView`** (`web/src/components/repositories/memories/MemoryGraphView.tsx`):
  toolbar (file `<Select>` of live files, Show invalidated and Show older facts checkboxes),
  a `role="status"` summary line ("14 entities · 21 facts"), the canvas and the detail panel.
  States: loading (spinner), error (`getLocalizedError` and Retry, keeping the view mounted),
  no facts at all ("No facts have been extracted yet"), no facts under the current filters
  ("No facts match these filters"). The existing backfill note in the sidebar covers "still
  extracting".
- **`MemoryGraphCanvas`**, its own module, loaded with `React.lazy` + `Suspense` from the
  view, is the only module that imports `@falkordb/canvas`. It mounts `<falkordb-canvas>`,
  sizes it to its container with a `ResizeObserver`, calls `setData` when the visible set
  changes and `setConfig` when the theme or selection changes, and reports clicks up. The
  canvas element has an `aria-label`; the facts panels remain the text alternative.
- **Theme.** The resolved theme (`light`/`dark`, resolving `system` through
  `prefers-color-scheme` and following its changes) picks the canvas colours from Tailwind's
  palette: background white / gray-900, foreground gray-900 / gray-100, nodes indigo, links
  gray, invalid links amber at reduced opacity with a dash, older links lighter gray. Label
  font: the app's sans font, not the library default.
- **Detail panel.** Beside the canvas on `md` and wider, under it on small screens. Source
  and invalidating versions link with `sourceHref` (the page's existing helper:
  `memoriesPath(base, path, { tab: 'history', v: version_id })`).
- **Show in graph.** `MemoryFactsPanel` gets a link to `memoriesPath(base, '', { graph: '1',
  file: path })`.

### Tests

- Repository: the fact rows read carries the new columns (`api/internal/repository/
  memory_graph_test.go`, in whatever style that file already tests `FactGraph`).
- Service: `Graph` checks access before the facts gate, returns the disabled error with facts
  off, and returns `valid`/`current_in` that agree with `Facts` for a graph with an
  invalidated fact, a deleted invalidator, an older fact, a resolved fact and a renamed entity.
- Handler: a chi-routed request returns the JSON shape above; 404 `memory_facts_disabled`
  with facts off; the service's not-found and forbidden map as for `/facts`.
- Vitest: `web/src/utils/memoryGraph.test.ts` covers every filter combination, entity
  pruning, dashed/colour flags, and each status line.
- E2E: `test/e2e/tests/projects/memory-graph.spec.ts` against the Graphiti stub (Docker stack
  only, skipped as `memory-facts.spec.ts` is): two files whose facts share a subject, one
  contradicting the other. It checks the Graph row appears, the summary counts, that hiding
  invalidated facts lowers the count, that the file filter narrows it, that editing a file to
  drop a fact makes **Show older facts** raise it, that **Show in graph** from a file's facts
  panel lands filtered to that file, and that clicking an entity fills the detail panel with
  a link that opens its source version. Clicking a node on a canvas needs its screen position;
  the spec reads it from the canvas (`getGraph()` and force-graph's `graph2ScreenCoords`).
- Bundle: *(my call)* a one-time check, not an automated one. Build `web/` on `main` and on
  the branch, and confirm that the canvas, d3 and three.js appear only in lazy chunks and that
  the entry chunk grows by no more than the new view's own code (a few KB). Record both entry
  sizes and the canvas chunk's gzipped size in the closing comment and any PR description. An
  automated chunk budget has no precedent in the repo and is out of scope.

### Docs

- `docs/ARCHITECTURE.md`, memory facts section: one bullet on the Graph view and its endpoint.
- `RELEASE_NOTES.md` (Unreleased): the Graph view and `GET .../memories/graph`.

## Left to the builder

- Exact component split inside the view, and the colour shades.
- How the canvas element's TypeScript JSX typing is declared, if the package doesn't.
- The force simulation settings, as long as a ~200-fact graph settles and fits the view.
- Translations of the new strings into the other locales.
