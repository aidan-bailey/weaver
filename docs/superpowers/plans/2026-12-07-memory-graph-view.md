# Memory Graph View Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Graph view on a repository's memories page that draws the Graphiti entities and facts from the Postgres mirror, with a file filter, a hide-invalidated toggle, a show-older toggle and a fact detail panel.

**Architecture:** One new read endpoint, `GET /api/v1/repositories/{repoId}/memories/graph`, builds the whole repository's graph from `FactGraph` and `computeFactView`, so validity and currency match the facts panel. The web filters it client-side in a pure module and draws it with `@falkordb/canvas`, which is lazy-loaded in its own component.

**Tech Stack:** Go (chi, database/sql, Postgres), React 19, TanStack Query, i18next, Vite, Vitest, Playwright, `@falkordb/canvas` 0.4.1.

**Spec:** `docs/superpowers/specs/2026-12-07-memory-graph-view-design.md` (read it before any task; the plan argues from it).

## Global Constraints

- Commit messages start with `[ADEVT-385]`. Never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it). Stage and commit by path (`git add <paths>`, `git commit -- <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- On this machine mise is not installed: run Go, Node and npm as `nix develop -c <cmd>`.
- Every build, test run, lint or typecheck goes through loom's queue, in the **foreground**: `loom job run -d "<what>" -- <cmd>` (wait for the result; never background it).
- `@falkordb/canvas` is pinned exactly: `"@falkordb/canvas": "0.4.1"` in `web/package.json`.
- Every new UI string goes in `web/src/i18n/en.json` and in every other locale file in `web/src/i18n/` (`ar de es fr ja ko pt zh`), translated, keeping `{{var}}` placeholders. Keys are flat strings under `memories.graph.*`.
- Show API errors with `getLocalizedError(err, t, '<fallback key>')`. No native `title` attribute anywhere.
- The API sends times as RFC 3339 UTC; the web shows the fact dates as dates only, in the user's timezone (`new Date(iso).toLocaleDateString()`).
- No existing endpoint, JSON field or route changes shape. `/memories/facts` output is unchanged.
- "Invalid" is `valid: false` from `computeFactView` (a live version contradicted the fact). `invalid_at` alone never makes a link dashed.
- "Current" is `current_in` non-empty. With older facts hidden, only current facts are drawn.

## Review Focus

1. **A fact whose source and target are the same entity** (a self-loop). The entity should appear once, and the link should be drawn as a loop, not dropped. Pinned by the self-loop case in Task 3.
2. **A `file=` link naming a file that is no longer live** (deleted since the link was made). It should show All files, not an empty graph. Pinned by `readGraphFilters` in Task 3.
3. **Filters that match nothing** (a file with no current facts, invalidated hidden). It should say "No facts match these filters", not show a blank canvas. Pinned by `visibleGraph` returning empty in Task 3, and the view's empty branch in Task 4.
4. **The graph read failing** (500, or 404 `memory_facts_disabled` racing a list that still says facts are on). The view should stay mounted and show the error with Retry, never swap to a spinner (that remount loops; see `docs/claude/query-error-remount-loop.md`). A reviewer checks Task 4's error branch.
5. **The theme changing while the Graph view is open** (Appearance page in another tab, or the OS flipping a `system` theme). The canvas should recolour without a reload. Pinned by `graphColors` in Task 3, plus a reviewer check that Task 4 re-runs `setConfig` when `useResolvedTheme` changes.

---

### Task 1: API graph read model

**Files:**
- Modify: `api/internal/model/memory_graph.go` (`MemoryFactRow`)
- Modify: `api/internal/repository/memory_graph.go` (`mgFactRowsQuery`, `readMemoryFactRows`)
- Create: `api/internal/service/memory_graph_view.go`
- Test: `api/internal/repository/memory_graph_test.go`, `api/internal/service/memory_graph_view_test.go`

**Interfaces:**
- Produces (model): `MemoryFactRow` gains `Relation, SourceEntity, TargetEntity string`, `ValidAt, InvalidAt *time.Time`, `UpdatedAt time.Time`.
- Produces (service):
  ```go
  type MemoryGraphEntity struct { ID uuid.UUID; Name string }
  type MemoryGraphFact struct {
      MemoryFact                      // ID, Fact, Valid, Sources, InvalidatedBy, ReplacedBy; Resolved is always false
      Relation                        string
      SourceEntityID, TargetEntityID  uuid.UUID
      ValidAt, InvalidAt              *time.Time
      CurrentIn                       []string // never nil; empty = older
  }
  type MemoryGraph struct { Entities []MemoryGraphEntity; Facts []MemoryGraphFact } // both never nil
  func buildMemoryGraph(g *model.MemoryFactGraph) *MemoryGraph
  func (s *MemoryService) Graph(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*MemoryGraph, error)
  ```

- [ ] **Step 1: Write the failing repository test.** In `api/internal/repository/memory_graph_test.go`, add `TestMemoryGraphQueries_FactRowsCarryGraphColumns`. It calls `requireContains(t, "mgFactRowsQuery", mgFactRowsQuery, "f.relation", "f.source_entity", "f.target_entity", "f.valid_at", "f.invalid_at", "f.updated_at", "GROUP BY f.id")`. Note that `"f.source_entity"` also matches `f.source_entity_id`, so assert `"f.source_entity,"` and `"f.target_entity,"` (with the comma) as well, against the column order you write.

- [ ] **Step 2: Write the failing service tests** in `api/internal/service/memory_graph_view_test.go`, using `newFactFixture`, `newFactsEnv`, `memFacts`, `memGraphStatus` and `errKey` from `memory_facts_test.go`. The fixture's `fact` helper fills only `Fact`, the entities, `InvalidatedBy` and `Sources`. Set the new fields by editing `x.g.Facts[i]` after the call.
  - `TestBuildMemoryGraph_StatusMatchesFactView`. File `a.md` at v2 (source `va2`), and v1 recorded as a non-latest live version (`va1 := x.version(fa, 1, true)`). File `b.md` at v1 (`vb`). Facts: `current` sourced by `va2`; `older` sourced only by `va1`; `invalid` sourced by `va2` with `InvalidatedBy: &vb`; `deletedInv` sourced by `va2` with `InvalidatedBy` pointing at a version recorded `live=false`; `resolved` sourced by `va2` and resolved for `fa` at curation version 3.
    - Assert by fact ID: `current.CurrentIn == ["a.md"]` and `Valid`.
    - `older.CurrentIn` is empty (non-nil) and `Valid`.
    - `invalid.Valid == false`, and `InvalidatedBy.Path == "b.md"`.
    - `deletedInv.Valid == true` and `InvalidatedBy == nil`.
    - `resolved.CurrentIn` is empty.
    - Every fact's `Resolved == false`.
    - For every fact current in `a.md`, `Valid` equals the `Valid` that `computeFactView(x.g).fileFacts("a.md")` reports for the same ID.
  - `TestBuildMemoryGraph_EntitiesNamedByNewestFact`. Entity `e` appears as the source of fact 1 (`SourceEntity "Postgres"`, `UpdatedAt` t0) and as the target of fact 2 (`TargetEntity "PostgreSQL"`, `UpdatedAt` t0+1h). Assert there is one entity with ID `e` and `Name == "PostgreSQL"`. Then add a test with two rows that have equal `UpdatedAt` and different names: the name comes from the fact with the greater ID string, and stays the same across 20 calls with `x.g.Facts` shuffled.
  - `TestBuildMemoryGraph_CarriesEdgeFields`. `Relation`, both entity IDs, `ValidAt` and `InvalidAt` pass through. A self-loop fact (source = target = `e`) yields one entity.
  - `TestBuildMemoryGraph_SortedAndNeverNil`. An empty graph gives non-nil empty `Entities` and `Facts`. Otherwise entities are sorted by `Name`, then `ID.String()`, and facts by `ID.String()`.
  - `TestMemoryService_GraphDisabled`. `newFactsEnv(nil, nil)`, then `Graph` returns `errors.Is(err, model.ErrNotFound)` with `errKey(err) == "memory_facts_disabled"`.
  - `TestMemoryService_GraphChecksAccessFirst`. Mirror `TestMemoryService_FactsChecksAccessFirst`: a caller with no access gets a bare not found (`errKey == ""`), even with facts on.
  - `TestMemoryService_GraphStoreError`. `memFacts{err: boom}` gives an error that `errors.Is(err, boom)`.

- [ ] **Step 3: Run both test files and confirm they fail.**
  Run: `loom job run -d "ADEVT-385 task1 red" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -run "FactRowsCarryGraphColumns|BuildMemoryGraph|MemoryService_Graph" -race'`
  Expected: FAIL. The new query clauses are missing, and `buildMemoryGraph` and `MemoryGraph` are undefined.

- [ ] **Step 4: Extend the read.** In `mgFactRowsQuery`, select `f.relation, f.source_entity, f.target_entity, f.valid_at, f.invalid_at, f.updated_at` after `f.invalidated_by_version_id` and before the `array_agg`. `GROUP BY f.id` stays, because `f.id` is the primary key. Scan them in `readMemoryFactRows`, using `sql.NullTime` for the two nullable times, converted to `*time.Time` in UTC. Add the fields to `model.MemoryFactRow` with a doc line each.

- [ ] **Step 5: Implement `buildMemoryGraph` and `MemoryService.Graph`** in `api/internal/service/memory_graph_view.go`.
  - `buildMemoryGraph` runs `computeFactView(g)` once. For each row it uses `view.describe(row, false)` for the embedded `MemoryFact`, and `append([]string{}, view.currentPaths(row.ID)...)` for `CurrentIn`.
  - It names each entity from the row with the greatest `(UpdatedAt, ID.String())` that mentions it, on either side.
  - It sorts both slices as the test says.
  - `Graph` follows `Facts`: `canRead`, then `errMemoryFactsDisabled()` when `s.facts == nil`, then `s.facts.FactGraph`, wrapped `"reading memory graph: %w"`.

- [ ] **Step 6: Run the tests and confirm they pass**, along with the existing memory tests.
  Run: `loom job run -d "ADEVT-385 task1 green" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ -race -cover'`
  Expected: PASS, with `internal/service` coverage still at 80% or more.

- [ ] **Step 7: Commit**
  ```bash
  git add api/internal/model/memory_graph.go api/internal/repository/memory_graph.go api/internal/repository/memory_graph_test.go api/internal/service/memory_graph_view.go api/internal/service/memory_graph_view_test.go
  git commit -m "[ADEVT-385] Memory graph read model: entities and facts with the facts panel's status" -- api/internal/model/memory_graph.go api/internal/repository/memory_graph.go api/internal/repository/memory_graph_test.go api/internal/service/memory_graph_view.go api/internal/service/memory_graph_view_test.go
  ```

### Task 2: API graph endpoint

**Files:**
- Modify: `api/internal/handler/memory.go` (`MemoryServicer` gains `Graph`)
- Modify: `api/internal/handler/memory_graph.go` (JSON types, `toMemoryGraphResponse`, `MemoryHandler.Graph`)
- Modify: `api/cmd/server/main.go` (route `r.Get("/graph", memories.Graph)` beside `/facts`)
- Modify: `docs/ARCHITECTURE.md` (memory facts section: one bullet)
- Test: `api/internal/handler/memory_test.go` (`fakeMemory`, `serveMemory`), `api/internal/handler/memory_graph_test.go`

**Interfaces:**
- Consumes: `service.MemoryGraph`, `service.MemoryGraphEntity`, `service.MemoryGraphFact`, `(*service.MemoryService).Graph` from Task 1.
- Produces: `GET /api/v1/repositories/{repoId}/memories/graph` → `{"data": {"entities": [{"id","name"}], "facts": [{"id","fact","relation","source_entity_id","target_entity_id","valid","current_in","valid_at","invalid_at","sources","invalidated_by","replaced_by"}]}}`. `valid_at` and `invalid_at` are RFC 3339 UTC strings or `null`. `invalidated_by` is a source object or `null`. Every array is `[]` when empty, never `null`. There is no `resolved` field.

- [ ] **Step 1: Wire the fake.** Add `graph *service.MemoryGraph` to `fakeMemory` and a `Graph` method that counts the call, records `repo`, and returns `f.graph, f.err`. Add `r.Get("/graph", h.Graph)` to `serveMemory`'s route block.

- [ ] **Step 2: Write the failing handler tests** in `api/internal/handler/memory_graph_test.go`:
  - `TestMemoryHandler_Graph`. The fake returns one entity and two facts. One fact is invalid, with `InvalidatedBy`, `ValidAt`, `InvalidAt` (a non-UTC `time.Time`, to prove the conversion), one source and one `ReplacedBy`. The other is valid and older, with `CurrentIn: []string{}` and nil times. Assert status 200 and `f.repo` equals the URL's repo.
    - `entities[0]` is `{"id": <uuid>, "name": "Postgres"}`.
    - The first fact has every listed key with the right value, and `invalid_at` is the UTC RFC 3339 string.
    - The second fact has `valid_at`, `invalid_at` and `invalidated_by` present and `null`, and `current_in`, `sources` and `replaced_by` as `[]`.
    - No fact has a `resolved` key.
  - `TestMemoryHandler_GraphEmptyArrays`. A `&service.MemoryGraph{Entities: []service.MemoryGraphEntity{}, Facts: []service.MemoryGraphFact{}}` gives `entities` and `facts` as `[]`.
  - `TestMemoryHandler_GraphDisabledIsKeyed404`. As `TestMemoryHandler_FactsDisabledIsKeyed404`, on `/graph`.
  - Extend `TestMemoryHandler_FactsRoutesNeedAuth`'s table with `{http.MethodGet, memBase(uuid.New()) + "/graph"}`.

- [ ] **Step 3: Run them and confirm they fail.**
  Run: `loom job run -d "ADEVT-385 task2 red" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run "MemoryHandler_Graph|FactsRoutesNeedAuth" -race'`
  Expected: FAIL to compile. `MemoryServicer` has no `Graph`, and `h.Graph` is undefined.

- [ ] **Step 4: Implement.**
  - Add `Graph(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (*service.MemoryGraph, error)` to `MemoryServicer`.
  - In `memory_graph.go`, add `memoryGraphEntityJSON`, `memoryGraphFactJSON` (reusing `memoryFactSourceJSON` and `memoryFactRefJSON`, with times as `*string` through `memoryTime`), `memoryGraphResponse` and `toMemoryGraphResponse`.
  - Add `func (h *MemoryHandler) Graph(w http.ResponseWriter, r *http.Request)` shaped exactly like `Facts`, with the log text `"reading repository memory graph"`. Its doc comment names the route.
  - Register `r.Get("/graph", memories.Graph)` in `api/cmd/server/main.go` next to `/facts`.

- [ ] **Step 5: Document the endpoint.** In `docs/ARCHITECTURE.md`, add one bullet to the **Memory facts** section, after **What counts as invalid**:

  > **The Graph view** (`GET .../memories/graph`, `MemoryService.Graph` in `api/internal/service/memory_graph_view.go`) returns every fact in the copy, with entities named by their newest fact, and status from the same `computeFactView` as the facts panel (`valid`, and `current_in`, where empty means older). The web filters it client-side and draws it with `@falkordb/canvas`, lazy-loaded.

- [ ] **Step 6: Run the API tests and the docs lint, and confirm they pass.**
  Run: `loom job run -d "ADEVT-385 task2 green" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ ./internal/service/ ./cmd/server/ -race -cover && cd .. && make lint-docs'`
  Expected: PASS, with `internal/handler` coverage at 80% or more and lint-docs clean.

- [ ] **Step 7: Commit**
  ```bash
  git add api/internal/handler/memory.go api/internal/handler/memory_graph.go api/internal/handler/memory_test.go api/internal/handler/memory_graph_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
  git commit -m "[ADEVT-385] GET .../memories/graph" -- api/internal/handler/memory.go api/internal/handler/memory_graph.go api/internal/handler/memory_test.go api/internal/handler/memory_graph_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
  ```

### Task 3: Web graph data layer

**Files:**
- Modify: `web/package.json`, `web/package-lock.json` (add `@falkordb/canvas` 0.4.1, exact)
- Modify: `web/src/utils/memoryTypes.ts`, `web/src/api/memories.ts`, `web/src/hooks/useMemories.ts`
- Create: `web/src/utils/memoryGraph.ts`
- Test: `web/src/utils/memoryGraph.test.ts`

**Interfaces:**
- Consumes: the JSON from Task 2.
- Produces (types, `memoryTypes.ts`):
  ```ts
  export interface MemoryGraphEntity { id: string; name: string }
  export interface MemoryGraphFact {
    id: string; fact: string; relation: string
    source_entity_id: string; target_entity_id: string
    valid: boolean; current_in: string[]
    valid_at: string | null; invalid_at: string | null
    sources: MemoryFactSource[]; invalidated_by: MemoryFactSource | null
    replaced_by: { id: string; fact: string }[]
  }
  export interface MemoryGraph { entities: MemoryGraphEntity[]; facts: MemoryGraphFact[] }
  ```
- Produces (client and hook): `memoriesApi.graph(repoId: string): Promise<MemoryGraph>`; `memoryKeys.graph(repoId) = [...memoryKeys.all(repoId), 'graph']`; `useMemoryGraph(repoId: string, enabled: boolean, polling: boolean)`, with `refetchInterval: polling ? FACTS_POLL_MS : false` and `retry: retryUnlessClientError`. The caller passes `polling = memoryListRefetchInterval(list.data) !== false`.
- Produces (`memoryGraph.ts`, client-free):
  ```ts
  export interface GraphFilters { file: string; showInvalid: boolean; showOlder: boolean } // file '' = all files
  export function readGraphFilters(params: URLSearchParams, livePaths: string[]): GraphFilters
  export function graphFilterParams(f: GraphFilters): Record<string, string> // for memoriesPath; always graph: '1'
  export interface VisibleGraph { entities: MemoryGraphEntity[]; facts: MemoryGraphFact[] }
  export function visibleGraph(g: MemoryGraph, f: GraphFilters): VisibleGraph
  export function entityFacts(v: VisibleGraph, entityId: string): MemoryGraphFact[]
  export interface GraphColors { background: string; foreground: string; node: string; link: string; invalidLink: string; olderLink: string }
  export function graphColors(theme: 'light' | 'dark'): GraphColors
  export function toCanvasData(g: MemoryGraph, v: VisibleGraph, colors: GraphColors): Data // import type { Data } from '@falkordb/canvas'
  export type FactStatusLine =
    | { kind: 'invalidSince'; date: string; by: MemoryFactSource }
    | { kind: 'contradictedBy'; by: MemoryFactSource }
    | { kind: 'ended'; date: string }
    | { kind: 'from'; date: string }
    | { kind: 'replacedBy'; facts: { id: string; fact: string }[] }
    | { kind: 'older' }
  export function factStatusLines(f: MemoryGraphFact): FactStatusLine[] // `date` fields are the ISO strings as sent
  ```
  Canvas data: node `id` is the entity's 1-based index in `g.entities`, and link `id` is the fact's 1-based index in `g.facts`. That keeps an entity's number the same across filter changes. Each node has `labels: ['Entity']`, `visible: true`, `color: colors.node` and `data: { name, entityId }`. Each link has `relationship: fact.relation`, `visible: true`, a `color` (`invalidLink` when `!valid`, else `olderLink` when `current_in` is empty, else `link`) and `data: { factId, dashed: !fact.valid }`.

- [ ] **Step 1: Add the dependency.**
  Run: `loom job run -d "ADEVT-385 add canvas dep" -- nix develop -c sh -c 'cd web && npm install --save-exact @falkordb/canvas@0.4.1'`
  Expected: `web/package.json` lists `"@falkordb/canvas": "0.4.1"`, and the lock file is updated. No other dependency changes.

- [ ] **Step 2: Write the failing Vitest suite** `web/src/utils/memoryGraph.test.ts`. Build a fixture graph with these facts:
  - `cur`: valid, current in `a.md`, sourced by `a.md` v2.
  - `inv`: invalid, current in `a.md`, `invalidated_by` `b.md` v1, `invalid_at` set.
  - `old`: valid, `current_in: []`, sourced by `a.md` v1.
  - `bOnly`: valid, current in `b.md`.
  - `loop`: self-loop on entity `E1`, current in `b.md`.
  - `ended`: valid, current in `b.md`, `invalid_at` set and no `invalidated_by`.

  Entities `E1` to `E5` are spread so that `old` alone uses `E5`. Tests:
  - `readGraphFilters`: with no params, the result is `{file: '', showInvalid: true, showOlder: false}`. `file=a.md&invalid=0&older=1` reads back as written. `file=gone.md` with live paths `['a.md','b.md']` gives `file: ''`.
  - `graphFilterParams` round-trips through `readGraphFilters`. The default filters give exactly `{ graph: '1' }`, with empty values left out, as `memoriesPath` drops them.
  - `visibleGraph`:
    - The defaults give every fact except `old`, and the entities omit `E5`.
    - `showOlder` adds `old` and `E5`.
    - `showInvalid: false` drops `inv`, and an entity used only by `inv` goes with it.
    - `file: 'a.md'` with older hidden gives `cur` and `inv`, matched by `current_in`.
    - `file: 'a.md'` with older shown also gives `old`, matched by `sources[].path`.
    - `file: 'b.md'` with `showInvalid: false` keeps `loop`, with `E1` listed once.
    - A filter that matches nothing returns empty `entities` and `facts`.
  - `entityFacts`: the visible facts whose source or target is the entity. A self-loop is listed once.
  - `toCanvasData`:
    - Node and link IDs are the 1-based indexes in the full graph, and they are unchanged when a filter hides other facts.
    - `inv` has `data.dashed === true` and `color === colors.invalidLink`.
    - `old` (with older shown) has `color === colors.olderLink` and `data.dashed === false`.
    - `loop` has `source === target`.
    - Every node has `labels` non-empty and `data.name` set.
  - `graphColors`: light and dark differ in `background` and `foreground`, and within each theme `invalidLink !== link`.
  - `factStatusLines`:
    - `inv` gives `invalidSince` (with its `invalid_at` and `invalidated_by`), then `from` when `valid_at` is set, then `replacedBy` when non-empty.
    - An invalid fact with no `invalid_at` gives `contradictedBy`.
    - `ended` gives `ended` and no `invalidSince` or `contradictedBy`.
    - `old` includes `{ kind: 'older' }`.
    - `cur`, with no dates, gives `[]`.

- [ ] **Step 3: Run it and confirm it fails.**
  Run: `loom job run -d "ADEVT-385 task3 red" -- nix develop -c sh -c 'cd web && npx vitest run src/utils/memoryGraph.test.ts'`
  Expected: FAIL. `memoryGraph.ts` doesn't exist.

- [ ] **Step 4: Implement** the types, `memoriesApi.graph` (GET `${base(repoId)}/graph`), `memoryKeys.graph`, `useMemoryGraph`, and `web/src/utils/memoryGraph.ts`. Its only import from `@falkordb/canvas` is `import type`, so neither the main bundle nor Vitest loads the package. Keep `memoryGraph.ts` free of `@/api/client`.

- [ ] **Step 5: Run the suite, lint and typecheck, and confirm they pass.**
  Run: `loom job run -d "ADEVT-385 task3 green" -- nix develop -c sh -c 'cd web && npx vitest run && npm run lint && npm run typecheck'`
  Expected: PASS.

- [ ] **Step 6: Commit**
  ```bash
  git add web/package.json web/package-lock.json web/src/utils/memoryTypes.ts web/src/api/memories.ts web/src/hooks/useMemories.ts web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts
  git commit -m "[ADEVT-385] Web: memory graph client, filters and canvas data" -- web/package.json web/package-lock.json web/src/utils/memoryTypes.ts web/src/api/memories.ts web/src/hooks/useMemories.ts web/src/utils/memoryGraph.ts web/src/utils/memoryGraph.test.ts
  ```

### Task 4: Graph view on the memories page

**Files:**
- Create: `web/src/hooks/useResolvedTheme.ts`
- Create: `web/src/components/repositories/memories/MemoryGraphCanvas.tsx` (the only importer of `@falkordb/canvas`)
- Create: `web/src/components/repositories/memories/MemoryGraphView.tsx`
- Modify: `web/src/components/repositories/memories/MemorySidebar.tsx` (Graph row, `graphActive` prop)
- Modify: `web/src/pages/RepositoryMemoriesPage.tsx` (`graphActive` state, body branch, sidebar prop)
- Modify: `web/src/i18n/*.json` (all nine locales)
- Modify: `RELEASE_NOTES.md` (Unreleased → New Features)
- Test: `test/e2e/tests/projects/memory-graph.spec.ts`

**Interfaces:**
- Consumes: everything Task 3 produces.
- Produces:
  - `useResolvedTheme(): 'light' | 'dark'` reads the `dark` class on `document.documentElement`, which `ThemeContext` keeps up to date, including `system` changes. It subscribes through `useSyncExternalStore` and a `MutationObserver` on that element's `class` attribute.
  - `MemoryGraphCanvas` props: `{ data: Data; colors: GraphColors; selectedFactId: string | null; selectedEntityId: string | null; label: string; onFactClick(factId: string): void; onEntityClick(entityId: string): void; onBackgroundClick(): void }`. Default export, for `React.lazy`.
  - `MemoryGraphView` props: `{ repoId: string; files: MemoryFile[]; polling: boolean; filters: GraphFilters; onFiltersChange(f: GraphFilters): void; sourceHref(src: MemoryFactSource): string }`.
  - `MemorySidebar` gains `graphActive: boolean`.

- [ ] **Step 1: Write the E2E spec** `test/e2e/tests/projects/memory-graph.spec.ts`.
  - Copy `memory-facts.spec.ts`'s setup: the `repo` fixture, `putMemory`, `sidebar`, `IN_DOCKER_STACK` and its `test.skip`.
  - Content: `feedback-tests.md` with `- tests: use the dev DB` and `- commits: small`, and `db-setup.md` with `- tests: run on a worktree DB`. The stub turns `- subject: text` into an edge from entity `subject` to entity `text`, with relation `STATES`. The second file expires the first `tests` fact.
  - Test 1, "the graph shows current facts, hides invalidated ones on request and filters by file":
    - Open the memories root, then click the sidebar link `/^Graph/`. Expect the URL to contain `graph=1`.
    - Poll with reload, as the facts spec does, until the `role="status"` summary reads `5 entities · 3 facts`. The entities are `tests`, `use the dev DB`, `commits`, `small` and `run on a worktree DB`.
    - Uncheck **Show invalidated**. Expect `4 entities · 2 facts` and `invalid=0` in the URL.
    - Choose `db-setup.md` in the **File** combobox. Expect `2 entities · 1 fact`.
    - Check that `getByLabel('Memory graph')` is visible.
  - Test 2, "older facts and the entity detail panel". This test has its own repository, from the per-test `repo` fixture.
    - Content: `feedback-tests.md` with only `- tests: use the dev DB`, `db-setup.md` with `- tests: run on a worktree DB`, and `style.md` v1 with `- indent: tabs`, then v2 with `- quotes: double`.
    - Don't rewrite a file that restates a `tests` line. In the stub, restating a fact expires the other `tests` edge as a side effect.
    - Poll until the summary reads `5 entities · 3 facts`: `use the dev DB` (invalid), `run on a worktree DB` and `quotes: double`.
    - Check **Show older facts**. Expect `7 entities · 4 facts`, adding `indent: tabs`.
    - Click the `tests` node. Read its screen position in the page from the `falkordb-canvas` element: `getGraphData().nodes`, find the node whose `data.name === 'tests'`, then `getGraph().graph2ScreenCoords(x, y)` plus the element's bounding box. Click with `page.mouse.click`.
    - Expect the detail region (`getByRole('complementary', { name: 'Graph details' })`) to list both `tests` facts as list items.
    - Scope link lookups to one fact's item, because `db-setup.md v1` is also the worktree fact's source link. The item with `use the dev DB` contains `Invalid since` and a `db-setup.md v1` link.
    - Click that link. Expect `tab=history&v=` in the URL.
  - Optionally run it red first (it fails at the missing Graph row). That costs one Docker stack build, so skipping it is fine.

- [ ] **Step 2: Implement `useResolvedTheme` and `MemoryGraphCanvas`.** In `MemoryGraphCanvas`:
  - Create the element imperatively in a mount effect (`document.createElement('falkordb-canvas')`, appended to a container `div` with `aria-label={label}` and `role="img"`). This avoids React 19's custom element JSX typing; the package declares the global `JSX` namespace, which `@types/react` 19 no longer reads.
  - Remove the element on unmount.
  - Size it from a `ResizeObserver` on the container (`setWidth`, `setHeight`). Give the container a fixed height, `h-[60vh] min-h-80`.
  - Call `setData(data)` when `data` changes.
  - Call `setConfig` when `colors` or the selection changes, with:
    - `backgroundColor` and `foregroundColor` from `colors`
    - `captionsKeys: ['name']`
    - `linkLineDash: (l) => (l.data.dashed ? [4, 4] : [])`
    - `isLinkSelected` and `isNodeSelected` comparing `data.factId` and `data.entityId`
    - `nodeStyle.fontFamily` and `linkStyle.fontFamily` set to `getComputedStyle(document.body).fontFamily`
    - `eventHandlers` that read `data.factId` and `data.entityId`
  - Use `'2d'` only, never `setDimension`.

- [ ] **Step 3: Implement `MemoryGraphView`.**
  - Call `useMemoryGraph(repoId, true, polling)`, then `visibleGraph`, `toCanvasData` and `graphColors(useResolvedTheme())`.
  - Toolbar:
    - a `Select` labelled **File**, with **All files** plus each live path, sorted
    - checkboxes **Show invalidated** and **Show older facts**
    - each calling `onFiltersChange`
  - A `role="status"` summary: `t('memories.graph.summary', { entities: t('memories.graph.entityCount', { count }), facts: t('memories.graph.factCount', { count }) })`. One `count` can't pluralise two numbers, so each number gets its own plural key.
  - States:
    - pending: a spinner in place of the canvas
    - error: `getLocalizedError(err, t, 'memories.graph.loadFailed')` and a Retry button, with the component kept mounted
    - no facts in the graph: `memories.graph.empty`
    - no visible facts: `memories.graph.noMatch`
    - otherwise: `<Suspense fallback={<Spinner />}>` around `const MemoryGraphCanvas = lazy(() => import('./MemoryGraphCanvas'))`
  - Detail panel: an `<aside aria-label={t('memories.graph.details')}>`, beside the canvas on `md` and wider, below it on small screens. It shows:
    - nothing selected: a hint
    - a fact: relation, text, source links, and its `factStatusLines` rendered with the keys below
    - an entity: its name and `entityFacts`, each rendered the same way
  - Clear the selection when filters hide it.
  - Strings, under `memories.graph.*`:

    | Key | Text |
    |---|---|
    | `title` | Graph |
    | `canvasLabel` | Memory graph |
    | `file` | File |
    | `allFiles` | All files |
    | `showInvalid` | Show invalidated |
    | `showOlder` | Show older facts |
    | `summary` | {{entities}} · {{facts}} |
    | `entityCount_one` / `entityCount_other` | {{count}} entity / {{count}} entities |
    | `factCount_one` / `factCount_other` | {{count}} fact / {{count}} facts |
    | `loadFailed` | Couldn't load the graph |
    | `retry` | Retry |
    | `empty` | No facts have been extracted yet. |
    | `noMatch` | No facts match these filters. |
    | `details` | Graph details |
    | `hint` | Click a fact or an entity to see its details. |
    | `invalidSince` | Invalid since {{date}}, contradicted by `<0>{{label}}</0>` (`<Trans>`, link in tag 0) |
    | `contradictedBy` | Contradicted by `<0>{{label}}</0>` |
    | `ended` | Ended {{date}} |
    | `from` | From {{date}} |
    | `older` | Older fact: no current file states it |

    Reuse `memories.facts.replacedBy`. `label` is `sourceLabel(src, '')`.
  - Add every new key to all nine locale files, translated.

- [ ] **Step 4: Wire the page and the sidebar.**
  - In the page, `graphActive = searchParams.get('graph') === '1'`.
  - Add a body branch `path === '' && graphActive && list.data.facts` after the proposals branch. It renders `MemoryGraphView` with:
    - `files: list.data.files`
    - `polling: memoryListRefetchInterval(list.data) !== false`
    - `filters: readGraphFilters(searchParams, list.data.files.map((f) => f.path))`
    - `onFiltersChange`, which writes `graphFilterParams(f)` merged over `keep` with `setSearchParams(..., { replace: true })`
    - `sourceHref`
  - Pass `graphActive={graphActive && !!list.data?.facts}` to the sidebar.
  - In `MemorySidebar`, add a Graph row under Proposals, with the lucide `Network` icon and `t('memories.graph.title')`, linking to `memoriesPath(base, '', { ...params, graph: '1' })`, behind the same `list?.facts` gate.
  - The MEMORY.md row is active only when neither proposals nor graph is active. Each of the Proposals and Graph rows is active only on its own flag.

- [ ] **Step 5: Add the release note.** In `RELEASE_NOTES.md`, add one bullet under the Unreleased **New Features**, after **Memory fact search**:

  > **Memory graph view**: a repository's memories page gains a **Graph** view (with the `graphiti` profile on) that draws the entities and facts extracted from its memory files. It can be filtered by file, can hide invalidated facts or show older ones, and opens a fact's source version from its details. New endpoint `GET /api/v1/repositories/{repoId}/memories/graph`; existing endpoints are unchanged.

- [ ] **Step 6: Run the web gates and confirm they pass.**
  Run: `loom job run -d "ADEVT-385 task4 web gates" -- nix develop -c make test-web`
  Expected: PASS (eslint, Vitest including `i18n completeness`, `tsc -b && vite build`).

- [ ] **Step 7: Check the bundle once.**
  - In `web/dist/assets`, confirm that `three` and `force-graph` code appears only in non-entry chunks: `grep -l "falkordb-canvas" web/dist/assets/*.js` names no `index-*.js` entry chunk.
  - Note the entry chunk's size, and the canvas chunk's gzipped size (`gzip -c <chunk> | wc -c`).
  - Build `main` the same way in a scratch export (`git archive main | tar -x -C <tmpdir>`, then `npm ci && npx vite build` there, through `loom job run`). Record its entry size.
  - Expected: the entry grows by only the view's own code (a few KB). Put the numbers in the task report.

- [ ] **Step 8: Run the E2E spec in its own Docker stack** (procedure in `docs/claude/e2e-one-spec-docker.md`, compose project `weaver-e2e-adevt385`, no lock needed), with `memory-facts.spec.ts` alongside.
  Run: `loom job run -d "ADEVT-385 e2e graph" -- sh -c '<the procedure, ending with $R --project=chromium --no-deps tests/projects/memory-graph.spec.ts tests/projects/memory-facts.spec.ts and the down -v>'`
  Expected: both specs pass.

- [ ] **Step 9: Commit**
  ```bash
  git add web/src/hooks/useResolvedTheme.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx web/src/components/repositories/memories/MemoryGraphView.tsx web/src/components/repositories/memories/MemorySidebar.tsx web/src/pages/RepositoryMemoriesPage.tsx web/src/i18n/*.json RELEASE_NOTES.md test/e2e/tests/projects/memory-graph.spec.ts
  git commit -m "[ADEVT-385] Graph view on the memories page" -- web/src/hooks/useResolvedTheme.ts web/src/components/repositories/memories/MemoryGraphCanvas.tsx web/src/components/repositories/memories/MemoryGraphView.tsx web/src/components/repositories/memories/MemorySidebar.tsx web/src/pages/RepositoryMemoriesPage.tsx web/src/i18n/ RELEASE_NOTES.md test/e2e/tests/projects/memory-graph.spec.ts
  ```

### Task 5: "Show in graph" from a file's facts panel

**Files:**
- Modify: `web/src/components/repositories/memories/MemoryFactsPanel.tsx` (prop `graphHref: string`, link under the title)
- Modify: `web/src/pages/RepositoryMemoriesPage.tsx` (`PaneProps.graphHref: (path: string) => string`; pass `graphHref(file.path)` to the panel)
- Modify: `web/src/i18n/*.json` (`memories.graph.showInGraph`: "Show in graph")
- Test: `test/e2e/tests/projects/memory-graph.spec.ts`

**Interfaces:**
- Consumes: `graphFilterParams` (Task 3), the Graph view (Task 4).
- Produces: `graphHref = (p: string) => memoriesPath(base, '', { ...keep, ...graphFilterParams({ file: p, showInvalid: true, showOlder: false }) })`.

- [ ] **Step 1: Write the failing E2E test**, test 3 in `memory-graph.spec.ts`, "Show in graph opens the graph filtered to the file". On `feedback-tests.md`'s page, once its facts are extracted, click `getByRole('complementary', { name: 'Facts' }).getByRole('link', { name: 'Show in graph' })`. Use the same content as test 1: `feedback-tests.md` with `- tests: use the dev DB` and `- commits: small`, and `db-setup.md` with `- tests: run on a worktree DB`. Expect:
  - a URL with `graph=1` and `file=feedback-tests.md`
  - the **File** combobox showing `feedback-tests.md`
  - the summary `4 entities · 2 facts` (the file's two current facts; the invalid one is shown by default)

- [ ] **Step 2: Implement** the prop, the link (styled as the panel's `SOURCE_LINK`-class links, under the heading) and the page wiring. Add the key to all nine locales.

- [ ] **Step 3: Run the web gates and the E2E specs, and confirm they pass.**
  Run: `loom job run -d "ADEVT-385 task5 web gates" -- nix develop -c make test-web`, then the Task 4 Step 8 E2E command.
  Expected: PASS, with all three graph tests and the facts spec green.

- [ ] **Step 4: Commit**
  ```bash
  git add web/src/components/repositories/memories/MemoryFactsPanel.tsx web/src/pages/RepositoryMemoriesPage.tsx web/src/i18n/*.json test/e2e/tests/projects/memory-graph.spec.ts
  git commit -m "[ADEVT-385] Show in graph from a file's facts panel" -- web/src/components/repositories/memories/MemoryFactsPanel.tsx web/src/pages/RepositoryMemoriesPage.tsx web/src/i18n/ test/e2e/tests/projects/memory-graph.spec.ts
  ```

## Final gates

- `loom job run -d "ADEVT-385 final api" -- nix develop -c make test-api`
- `loom job run -d "ADEVT-385 final web" -- nix develop -c make test-web`
- `loom job run -d "ADEVT-385 final docs" -- nix develop -c make lint-docs`
- `loom job submit -d "ADEVT-385 full e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e`
