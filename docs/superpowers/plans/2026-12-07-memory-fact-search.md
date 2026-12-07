# Memory Fact Search Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** `search_memories` and `GET /api/v1/memories/search` return a ranked facts section (keyword + meaning, fused by RRF) above today's file hits, each fact with its validity, replacement and source versions.

**Architecture:** Search runs over the Postgres facts copy (`memory_facts`): a generated `tsvector` and a `vector(768)` column, filled by a new worker task `memory.embed` through the existing Ollama client. One SQL query fuses a keyword list and a cosine list per access scope; Go then describes each hit with the audit page's own rules (`computeFactView`). The MCP tool prints facts, then files.

**Tech Stack:** Go (chi, database/sql, lib/pq), Postgres 16 + pgvector, Ollama `/api/embed`, mcp-go, Playwright API-level E2E, Node stub servers.

**Spec:** `docs/superpowers/specs/2026-12-07-memory-fact-search-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-90]`; never add a `Co-Authored-By` trailer (`.githooks/commit-msg` rejects it).
- Stage and commit by path (`git add <paths>`, `git commit -- <paths>`), never `git add -A`, `git add .` or `git commit -a`.
- mise is not installed on this machine: run Go and make through `nix develop -c …`. Run builds, tests and lints through `loom job run -d "<what>" -- <cmd>` in the **foreground** (never backgrounded).
- Additive API change only: `GET /api/v1/memories/search` keeps its params, validation, `results` and `truncated`; it gains `facts`. Arrays in JSON are never `null`.
- Layering handler → service → repository; interfaces are declared in `service`; errors wrapped with `fmt.Errorf("…: %w", err)`; log with `log.Ctx(ctx)` (zerolog); `context.Context` first.
- Embeddings are 768-dimensional (`nomic-embed-text`); the model name is `OLLAMA_MODEL` (`cfg.OllamaModel`, default `nomic-embed-text`).
- Constants from the spec: candidate pool per list `MemorySearchMaxLimit + 1` (51); RRF `1 / (60 + rank)`; minimum cosine similarity `0.5`; query embedding timeout 2 s; `limit` default 10, max 50, bounds facts and files separately.
- `facts.mode` values: `off`, `catching_up`, `hybrid`, `keyword`. Fact results carry `kind: "memory"`.
- Search never reads `model.SettingOllamaAvailable`. The E2E Ollama stub never serves `/api/tags`.
- No Go test reaches Postgres: SQL is pinned by clause tests; real behaviour is proven in E2E.

## Review Focus

- A query of only stop words, operators or punctuation (`the`, `-`, `"`, `or`) answers 200 with an empty facts list, never 500. Pinned by `TestMemoryFactKeywordQuery` (Task 2) and the E2E stop-word test (Task 7).
- A hung (not down) Ollama costs a search at most ~2 s and ranks facts by keyword. Pinned by `TestMemoryFactSearch_EmbedHasTimeout` (Task 3).
- `repository_id` naming a repository with no memories at all reads as an ordinary empty search, not "still being extracted". Pinned by `TestMemoryFactSearch_EmptyRepoIsNotCatchingUp` (Task 3).
- `OLLAMA_MODEL` naming a model of another size: the query vector would make pgvector fail every search with a dimension error. Search must treat it as an embed failure (`keyword`), and the worker must write nothing. Pinned by `TestMemoryFactSearch_WrongDimensionIsKeyword` (Task 3) and `TestMemoryFactEmbed_WrongDimensionWritesNothing` (Task 4).
- The MCP server talking to an older Weaver that sends no `facts` prints today's output. Pinned by `TestSearchMemories_NoFactsFieldIsTodaysOutput` (Task 6).

---

### Task 1: Describe any fact by the audit page's rules

**Files:**
- Modify: `api/internal/service/memory_facts.go` (`computeFactView`, `memoryFactView`, around lines 110–230)
- Test: `api/internal/service/memory_facts_test.go`

**Interfaces:**
- Produces (used by Task 3):
  ```go
  // MemoryFactStatus is how fact search shows one fact: the audit page's
  // description of it (Resolved is always false) and the live files where it
  // is current and unresolved, sorted; empty means historical.
  type MemoryFactStatus struct {
      Fact      MemoryFact
      CurrentIn []string // never nil
  }

  // status describes any fact of the graph, including one that only older
  // versions state; false when the graph has no such fact.
  func (v *memoryFactView) status(id uuid.UUID) (MemoryFactStatus, bool)
  ```

`computeFactView` keeps its signature and results. Today its `toFact` closure only runs for facts of a file's latest ingested version; move what it closes over (the fact rows by ID, facts by source version, the version map) into the view so `status` can call the same code for any fact ID. `status` calls it with `resolved = false` and copies `currentPaths(id)` (an empty, non-nil slice when absent).

- [ ] **Step 1: Write the failing tests** (use `newFactFixture`; entities `e1, e2 := uuid.New(), uuid.New()`)

  - `TestFactView_StatusOfCurrentValidFact`: `a, v1 := x.file("a.md", 1)`; `id := x.fact("x", e1, e2, nil, v1)`. Want `ok`, `Fact.Valid`, `CurrentIn == []string{"a.md"}`, `Fact.Sources == [{a.md 1 v1}]`, `!Fact.Resolved`.
  - `TestFactView_StatusOfHistoricalFact`: `a, _ := x.file("a.md", 2)`; `v1 := x.version(a, 1, true)`; fact sourced only by `v1`. Want `ok`, `Fact.Valid`, `CurrentIn` non-nil and empty, `Sources == [{a.md 1 v1}]`.
  - `TestFactView_StatusOfInvalidFactNamesReplacement`: `a, va := x.file("a.md", 1)`, `b, vb := x.file("b.md", 1)`; `old := x.fact("db: dev", e1, e2, &vb, va)`; `x.fact("db: worktree", e1, uuid.New(), nil, vb)`. Want `!Fact.Valid`, `Fact.InvalidatedBy == &{b.md 1 vb}`, replacement texts `["db: worktree"]`, `CurrentIn == ["a.md"]`.
  - `TestFactView_StatusIgnoresDeletedInvalidator`: as above but the invalidating version is recorded with `x.version(b, 1, false)` (not live). Want `Fact.Valid`, `Fact.InvalidatedBy == nil`.
  - `TestFactView_StatusOfResolvedFactIsHistorical`: `a, v2 := x.file("a.md", 2)`; fact sourced by `v2`; `x.resolve(id, a, 3)`. Want `CurrentIn` empty.
  - `TestFactView_StatusUnknownFact`: `status(uuid.New())` returns `ok == false`.

- [ ] **Step 2: Run them and see them fail**

  Run: `loom job run -d "fact view tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestFactView -race'`
  Expected: FAIL, `v.status undefined`.

- [ ] **Step 3: Implement `MemoryFactStatus` and `(*memoryFactView).status` in `api/internal/service/memory_facts.go`**

- [ ] **Step 4: Run the whole service package**

  Run: `loom job run -d "service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race'`
  Expected: PASS, including every existing `TestFactView_*`, ranked-index and curation test, unchanged.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/service/memory_facts.go api/internal/service/memory_facts_test.go
  git commit -m "[ADEVT-90] Describe any fact of the graph by the audit page's rules" -- api/internal/service/memory_facts.go api/internal/service/memory_facts_test.go
  ```

---

### Task 2: Fact search columns, queries and the shared access predicate

**Files:**
- Create: `api/internal/database/migrations/000082_memory_fact_search.up.sql` and `.down.sql` (with `nix develop -c make migrate-new name=memory_fact_search`; if another branch has taken 000082 by merge time, renumber)
- Modify: `api/internal/model/memory_graph.go`
- Modify: `api/internal/repository/memory.go` (`searchMemoriesQuery`, lines 85–115)
- Modify: `api/internal/repository/memory_graph.go` (`mgUpsertFactQuery`, lines 100–111; new queries and methods)
- Test: `api/internal/repository/memory_graph_test.go`, `api/internal/repository/memory_test.go`

**Interfaces:**
- Produces (model, used by Tasks 3 and 4):
  ```go
  const MemoryEmbeddingDim = 768

  // MemoryFactSearch is an authorized fact search. MemorySearch carries the
  // query, the scope and Limit (rows to return). Vector is the query's
  // embedding from Model, nil to rank by keyword alone. Pool caps each
  // candidate list; MinSimilarity is the meaning list's cosine floor.
  type MemoryFactSearch struct {
      MemorySearch
      Vector        []float32
      Model         string
      Pool          int
      MinSimilarity float64
  }

  // MemoryFactSearchHit is one ranked fact and its repository.
  type MemoryFactSearchHit struct {
      FactID, RepoID          uuid.UUID
      RepoName, NamespaceSlug string
      Score                   float64
  }

  // MemoryFactText is a fact waiting for an embedding.
  type MemoryFactText struct {
      ID   uuid.UUID
      Fact string
  }
  ```
- Produces (repository, `*MemoryGraphRepository`):
  ```go
  func (r *MemoryGraphRepository) SearchFacts(ctx context.Context, s model.MemoryFactSearch) ([]model.MemoryFactSearchHit, error)
  func (r *MemoryGraphRepository) FactsToEmbed(ctx context.Context, embedModel string, limit int) ([]model.MemoryFactText, error)
  // SetFactEmbedding writes the vector only while the fact's text is still
  // fact; false when it changed or the fact is gone.
  func (r *MemoryGraphRepository) SetFactEmbedding(ctx context.Context, id uuid.UUID, fact string, vec []float32, embedModel string) (bool, error)
  ```

- [ ] **Step 1: Write the migration**

  Up:
  ```sql
  -- Fact search (ADEVT-90): keyword and meaning search over the facts copy.
  ALTER TABLE memory_facts
      ADD COLUMN search_vector tsvector GENERATED ALWAYS AS (to_tsvector('english', fact)) STORED,
      ADD COLUMN embedding vector(768),
      ADD COLUMN embedding_model TEXT,
      ADD CONSTRAINT memory_facts_embedding_pair CHECK ((embedding IS NULL) = (embedding_model IS NULL));
  CREATE INDEX idx_memory_facts_search ON memory_facts USING gin (search_vector);
  CREATE INDEX idx_memory_facts_unembedded ON memory_facts (created_at) WHERE embedding IS NULL;
  ```
  Down drops the two indexes, the constraint and the three columns. No HNSW index (spec: exact scan stays correct under the access filter).

- [ ] **Step 2: Write the failing clause tests**

  In `memory_graph_test.go` (use `requireContains`):
  - `TestMemorySearchAccess_SharedByBothSearches`: both `searchMemoriesQuery` and `mgSearchFactsQuery` contain `memorySearchAccess`; `memorySearchAccess` contains `"sr.id = $2::uuid"`, `"sr.namespace_id = ANY($4)"`, `"psr.project_id = ANY($5)"`, `"p.deleted_at IS NULL"`, `"p.namespace_id = sr.namespace_id"`, `"($2::uuid IS NULL AND ($3"`.
  - `TestSearchFactsQuery_Gates`: `mgSearchFactsQuery` contains `"caught_up_at IS NOT NULL"`, `"sr.deleted_at IS NULL"`, `"websearch_to_tsquery('english', $1)"`, `"f.embedding_model = $7"`, `"1 - (f.embedding <=> $6::vector) >= $8"`, `"LIMIT $9"`, `"1.0 / (60 + "`, `"LIMIT $10"`.
  - `TestUpsertFactQuery_ClearsEmbeddingOnNewText`: `mgUpsertFactQuery` contains `"embedding = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding END"` and the same for `embedding_model`.
  - `TestFactsToEmbedQuery_PicksMissingAndStale`: contains `"f.embedding IS NULL OR f.embedding_model <> $1"`, `"sr.deleted_at IS NULL"`, `"ORDER BY f.created_at, f.id"`, `"LIMIT $2"`.
  - `TestSetFactEmbeddingQuery_OnlyUnchangedText`: contains `"WHERE id = $1 AND fact = $2"`.
  - `TestMemoryFactKeywordQuery` (table):
    | in | want |
    |---|---|
    | `how do we run E2E?` | `how or do or we or run or E2E?` |
    | `"dev db" -docker` | `dev or db or docker` |
    | `postgres or mysql` | `postgres or mysql` |
    | `OR or -- ""` | `` |
    | `` | `` |

  In `memory_test.go`, `TestSearchMemoriesQuery_AccessPredicate`: change the expected `"f.source_repository_id = $2::uuid"` to `"sr.id = $2::uuid"` (the predicate now lives in the shared fragment; the other assertions stay).

- [ ] **Step 3: Run them and see them fail**

  Run: `loom job run -d "repository tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`
  Expected: FAIL, undefined `memorySearchAccess`, `mgSearchFactsQuery`, `memoryFactKeywordQuery`…

- [ ] **Step 4: Implement**

  - `api/internal/repository/memory.go`: a const `memorySearchAccess` holding today's predicate from `searchMemoriesQuery` (lines 99–105) over the alias `sr`, with `f.source_repository_id = $2::uuid` written as `sr.id = $2::uuid`; `searchMemoriesQuery` uses it (string concatenation) and is otherwise unchanged.
  - `memoryFactKeywordQuery(q string) string` in `memory_graph.go`: `strings.Fields`, remove every `"` and leading `-`, drop empties and words equal to `or` (case-insensitive), join with `" or "`. `websearch_to_tsquery` never raises on its input, so the result is safe to pass as `$1`.
  - `mgUpsertFactQuery`: add to the `DO UPDATE SET` list
    `embedding = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding END, embedding_model = CASE WHEN memory_facts.fact = EXCLUDED.fact THEN memory_facts.embedding_model END`.
  - `mgSearchFactsQuery`, with params `$1` keyword query, `$2`–`$5` the scope (as in `searchMemoriesQuery`), `$6` vector literal or NULL, `$7` model, `$8` min similarity, `$9` pool, `$10` limit:
    ```sql
    WITH scope AS (
        SELECT sr.id, sr.name, ns.slug
        FROM source_repositories sr
        JOIN namespaces ns ON ns.id = sr.namespace_id
        JOIN memory_graph_repos g ON g.source_repository_id = sr.id AND g.caught_up_at IS NOT NULL
        WHERE sr.deleted_at IS NULL AND <memorySearchAccess>
    ),
    kw AS (
        SELECT f.id, row_number() OVER (ORDER BY ts_rank(f.search_vector, q.tsq) DESC, f.id) AS r
        FROM (SELECT websearch_to_tsquery('english', $1) AS tsq) q
        JOIN memory_facts f ON f.search_vector @@ q.tsq
        JOIN scope s ON s.id = f.source_repository_id
        ORDER BY r LIMIT $9
    ),
    vec AS (
        SELECT f.id, row_number() OVER (ORDER BY f.embedding <=> $6::vector, f.id) AS r
        FROM memory_facts f
        JOIN scope s ON s.id = f.source_repository_id
        WHERE $6::vector IS NOT NULL AND f.embedding IS NOT NULL AND f.embedding_model = $7
          AND 1 - (f.embedding <=> $6::vector) >= $8
        ORDER BY r LIMIT $9
    ),
    fused AS (
        SELECT id, SUM(1.0 / (60 + r)) AS score
        FROM (SELECT id, r FROM kw UNION ALL SELECT id, r FROM vec) u
        GROUP BY id
    )
    SELECT f.id, f.source_repository_id, s.name, s.slug, fused.score
    FROM fused
    JOIN memory_facts f ON f.id = fused.id
    JOIN scope s ON s.id = f.source_repository_id
    ORDER BY fused.score DESC, f.updated_at DESC, f.id DESC
    LIMIT $10
    ```
    `SearchFacts` passes `memoryFactKeywordQuery(s.Query)`, the scope args exactly as `MemoryRepository.Search` builds them (empty arrays, not nil), `vectorToString(s.Vector)` or `nil` when `s.Vector == nil`, `s.Model`, `s.MinSimilarity`, `s.Pool`, `s.Limit`. Returns a non-nil slice.
  - `mgFactsToEmbedQuery`: `SELECT f.id, f.fact FROM memory_facts f JOIN source_repositories sr ON sr.id = f.source_repository_id AND sr.deleted_at IS NULL WHERE f.embedding IS NULL OR f.embedding_model <> $1 ORDER BY f.created_at, f.id LIMIT $2`.
  - `mgSetFactEmbeddingQuery`: `UPDATE memory_facts SET embedding = $3::vector, embedding_model = $4 WHERE id = $1 AND fact = $2` (no `updated_at` bump: the text did not change). `SetFactEmbedding` returns `RowsAffected() == 1`.

- [ ] **Step 5: Run the repository tests**

  Run: `loom job run -d "repository tests" -- nix develop -c sh -c 'cd api && go test ./internal/repository/ -race'`
  Expected: PASS.

- [ ] **Step 6: Commit**

  ```bash
  git add api/internal/database/migrations/000082_memory_fact_search.up.sql api/internal/database/migrations/000082_memory_fact_search.down.sql api/internal/model/memory_graph.go api/internal/repository/memory.go api/internal/repository/memory_graph.go api/internal/repository/memory_graph_test.go api/internal/repository/memory_test.go
  git commit -m "[ADEVT-90] Fact search columns, fused search query and shared access predicate" -- <same paths>
  ```

---

### Task 3: Fact search in `MemoryService.Search`

**Files:**
- Create: `api/internal/service/memory_fact_search.go`
- Modify: `api/internal/service/memory.go` (`MemoryDeps`, `MemoryService`, `NewMemoryService`, `MemorySearchResult`, `Search` at lines 380–441)
- Modify: `api/internal/service/memory_facts.go` (`MemoryFactStore` gains `SearchFacts`)
- Modify: `api/cmd/server/main.go` (memory wiring, lines 398–418)
- Test: create `api/internal/service/memory_fact_search_test.go`; modify `api/internal/service/memory_facts_test.go` (`memFacts`)

**Interfaces:**
- Consumes: Task 1 `MemoryFactStatus`, `(*memoryFactView).status`; Task 2 `model.MemoryFactSearch`, `model.MemoryFactSearchHit`, `model.MemoryEmbeddingDim`.
- Produces (used by Task 5):
  ```go
  // MemoryQueryEmbedder embeds a search query (*EmbeddingService).
  type MemoryQueryEmbedder interface {
      Embed(ctx context.Context, text string) ([]float32, error)
  }

  // MemoryDeps gains:
  Embedder       MemoryQueryEmbedder // nil: rank facts by keyword alone
  EmbeddingModel string              // OLLAMA_MODEL

  const (
      MemoryFactModeOff        = "off"
      MemoryFactModeCatchingUp = "catching_up"
      MemoryFactModeHybrid     = "hybrid"
      MemoryFactModeKeyword    = "keyword"
      MemoryFactKindMemory     = "memory"
      MemoryFactMinSimilarity  = 0.5
  )

  // MemoryFactHit is a fact search result.
  type MemoryFactHit struct {
      MemoryFactStatus
      RepoID                  uuid.UUID
      RepoName, NamespaceSlug string
  }

  // MemoryFactResults is the facts section of a memory search.
  type MemoryFactResults struct {
      Mode      string
      Hits      []MemoryFactHit // never nil
      Truncated bool
  }

  // MemorySearchResult gains:
  Facts MemoryFactResults
  ```
- `MemoryFactStore` gains `SearchFacts(ctx context.Context, s model.MemoryFactSearch) ([]model.MemoryFactSearchHit, error)`.

Behaviour of the facts half, run by `Search` after the file search on the same authorized `model.MemorySearch` (in a helper such as `searchFacts(ctx, q model.MemorySearch, limit int) (MemoryFactResults, error)` in `memory_fact_search.go`):

1. `s.facts == nil` → `{Mode: off}`.
2. Empty scope (a system key that is not an admin, or no namespaces and no projects): `Search`'s two existing early returns set `Facts` to `{Mode: off}` when `s.facts == nil`, else `{Mode: hybrid}`, with no store or embedder call: nothing was searched, so the mode only says how a search would rank.
3. `q.RepoID != nil`: `RepoStatus`; `!st.CaughtUp && st.Total > 0` → `{Mode: catching_up}`, no search. (`Total == 0`: nothing to extract; carry on, the SQL gate returns nothing.)
4. Query vector: `s.embedder == nil` → keyword. Else `Embed` under `context.WithTimeout(ctx, 2*time.Second)`; an error, or a vector whose length is not `model.MemoryEmbeddingDim`, → keyword, logged at warn with the error or the length. Otherwise hybrid.
5. `SearchFacts` with `Limit: limit+1`, `Pool: MemorySearchMaxLimit + 1`, `MinSimilarity: MemoryFactMinSimilarity`, `Model: s.embeddingModel`, `Vector` nil when keyword.
6. `Truncated = len(hits) > limit`. Walk the hits in order; load `FactGraph` once per repository (lazily) and `computeFactView` it; append `status(hit.FactID)` when found, skip it when not; stop at `limit`.
7. Store errors wrap as `searching memory facts: %w` (and `reading memory fact status: %w` for `RepoStatus`).

In `api/cmd/server/main.go`, inside the block that sets `memoryDeps.Facts`, set `memoryDeps.Embedder = embeddingService` and `memoryDeps.EmbeddingModel = cfg.OllamaModel`.

- [ ] **Step 1: Extend the fake**

  `memFacts` in `memory_facts_test.go` gains `graphs map[uuid.UUID]*model.MemoryFactGraph` (`FactGraph` returns `graphs[repoID]` when set, else `graph`), `searchHits []model.MemoryFactSearchHit`, `searchErr error`, `lastSearch model.MemoryFactSearch`, `searchCalls int`, and a `SearchFacts` method recording them. Add a fake embedder in `memory_fact_search_test.go` that records its calls and the context's deadline and returns a canned vector or error. Build envs with `newFactsEnv` plus a helper that sets `Embedder` and `EmbeddingModel: "nomic-embed-text"`.

- [ ] **Step 2: Write the failing tests** (in `memory_fact_search_test.go`; `vec768` is a 768-long vector)

  - `TestMemoryFactSearch_OffWithoutGraphiti`: `newMemEnv` (no facts) → `res.Facts.Mode == "off"`, `Hits` non-nil and empty.
  - `TestMemoryFactSearch_CatchingUpForOneRepo`: status `{CaughtUp: false, Total: 3}`, `repoID` set → `catching_up`, `searchCalls == 0`, no embed call.
  - `TestMemoryFactSearch_EmptyRepoIsNotCatchingUp`: status `{CaughtUp: false, Total: 0}` → mode `hybrid`, `searchCalls == 1`.
  - `TestMemoryFactSearch_HybridPassesVectorAndScope`: scoped search with projects `p1, p2` and namespace `n1`, limit 7 → `lastSearch.Vector == vec768`, `Model == "nomic-embed-text"`, `Pool == 51`, `MinSimilarity == 0.5`, `Limit == 8`, `Query`, `ProjectIDs`, `NamespaceIDs` equal to the file search's; mode `hybrid`.
  - `TestMemoryFactSearch_KeywordWhenEmbedFails`: embedder error → mode `keyword`, `lastSearch.Vector == nil`.
  - `TestMemoryFactSearch_KeywordWithoutEmbedder`: `Embedder` nil → `keyword`.
  - `TestMemoryFactSearch_WrongDimensionIsKeyword`: embedder returns a 1024-long vector → `keyword`, `lastSearch.Vector == nil`.
  - `TestMemoryFactSearch_EmbedHasTimeout`: the recorded deadline exists and is no later than 2 s after the call started.
  - `TestMemoryFactSearch_StatusFromGraph`: graph with an invalid fact replaced by another (fixture as in Task 1) and a valid one; hits name both with repo name `weaver`, slug `aidan` → `Hits[0]` carries `Fact.Valid == false`, its replacement text, `RepoName == "weaver"`, `NamespaceSlug == "aidan"`; order as the store returned.
  - `TestMemoryFactSearch_DropsFactMissingFromGraph`: hits `[unknown, known]`, limit 10 → one hit, the known one; `Truncated == false`.
  - `TestMemoryFactSearch_TruncatedAtLimit`: limit 2, three known hits → two hits, `Truncated == true`.
  - `TestMemoryFactSearch_OneGraphReadPerRepo`: three hits across two repos (`graphs` keyed by repo) → `graphCalls == 2`.
  - `TestMemoryFactSearch_EmptyScopeSearchesNothing`: system key that is not an admin → mode `hybrid`, `searchCalls == 0`, no embed call.
  - `TestMemoryFactSearch_ErrorsWrapped`: `searchErr`, `graphErr`, `statusErr` (with `repoID`) each → `errors.Is(err, boom)` and `err != boom`.

- [ ] **Step 3: Run them and see them fail**

  Run: `loom job run -d "fact search service tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestMemoryFactSearch -race'`
  Expected: FAIL to compile (`Facts` field, `SearchFacts`, `Embedder` undefined).

- [ ] **Step 4: Implement** the types, constants, the `MemoryFactStore` addition, the facts half of `Search`, and the server wiring.

- [ ] **Step 5: Run the service package and build the server**

  Run: `loom job run -d "service tests and build" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -race && go build ./...'`
  Expected: PASS (every existing `TestMemorySearch_*` unchanged), build OK.

- [ ] **Step 6: Commit**

  ```bash
  git add api/internal/service/memory_fact_search.go api/internal/service/memory_fact_search_test.go api/internal/service/memory.go api/internal/service/memory_facts.go api/internal/service/memory_facts_test.go api/cmd/server/main.go
  git commit -m "[ADEVT-90] Rank facts in memory search, with status from the facts copy" -- <same paths>
  ```

---

### Task 4: `memory.embed` worker task

**Files:**
- Create: `api/internal/service/memory_fact_embed.go`, `api/internal/service/memory_fact_embed_test.go`
- Modify: `api/cmd/worker/main.go` (the Graphiti block, lines 437–466)

**Interfaces:**
- Consumes: Task 2 `model.MemoryFactText`, `model.MemoryEmbeddingDim`, and the repository methods `FactsToEmbed`, `SetFactEmbedding`.
- Produces:
  ```go
  // MemoryFactEmbedStore reads and writes fact vectors (*repository.MemoryGraphRepository).
  type MemoryFactEmbedStore interface {
      FactsToEmbed(ctx context.Context, embedModel string, limit int) ([]model.MemoryFactText, error)
      SetFactEmbedding(ctx context.Context, id uuid.UUID, fact string, vec []float32, embedModel string) (bool, error)
  }

  // MemoryBatchEmbedder embeds texts in one call (*EmbeddingService).
  type MemoryBatchEmbedder interface {
      EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
  }

  const MemoryFactEmbedBatch = 64

  type MemoryFactEmbedDeps struct {
      Store    MemoryFactEmbedStore
      Embedder MemoryBatchEmbedder
      Model    string // OLLAMA_MODEL
      Batch    int    // 0: MemoryFactEmbedBatch
  }

  func NewMemoryFactEmbedService(d MemoryFactEmbedDeps) *MemoryFactEmbedService

  // Embed embeds one batch of facts that have no vector, or one from another
  // model. Ollama trouble is logged and returns nil; the next tick retries.
  func (s *MemoryFactEmbedService) Embed(ctx context.Context) error
  ```

Behaviour: `FactsToEmbed(ctx, Model, Batch)`; none → return nil without embedding. `EmbedBatch` of the fact texts; error → warn, nil. A count mismatch, or any vector whose length is not `model.MemoryEmbeddingDim` → error log naming the model and the length, nil, nothing written. Otherwise `SetFactEmbedding` per fact; `false` (text changed or fact gone) is skipped silently. Store errors are returned wrapped.

In `api/cmd/worker/main.go`, inside `if graphitiCfg != nil`: when `cfg.OllamaURL != ""`, `scheduler.Add(workers.PeriodicTask{Name: "memory.embed", Interval: graphitiCfg.IngestInterval, Fn: factEmbed.Embed})` with `factEmbed := service.NewMemoryFactEmbedService(service.MemoryFactEmbedDeps{Store: memoryGraphRepo, Embedder: embeddingService, Model: cfg.OllamaModel})`; otherwise log at info that fact embedding is off because `OLLAMA_URL` is unset.

- [ ] **Step 1: Write the failing tests** (fakes for the store and embedder in the test file)

  - `TestMemoryFactEmbed_WritesEachVector`: two facts → `EmbedBatch` got `[f1.Fact, f2.Fact]`; `SetFactEmbedding` called with `(f1.ID, f1.Fact, v1, "nomic-embed-text")` and the same for f2.
  - `TestMemoryFactEmbed_AsksForModelAndDefaultBatch`: `FactsToEmbed` got `("nomic-embed-text", 64)`.
  - `TestMemoryFactEmbed_NothingToDo`: no facts → no embed call, nil.
  - `TestMemoryFactEmbed_OllamaErrorWritesNothing`: embed error → nil, no writes.
  - `TestMemoryFactEmbed_WrongDimensionWritesNothing`: second vector 1024 long → nil, no writes at all.
  - `TestMemoryFactEmbed_CountMismatchWritesNothing`: two facts, one vector → nil, no writes.
  - `TestMemoryFactEmbed_SkipsChangedText`: `SetFactEmbedding` returns false for f1 → f2 still written, nil.
  - `TestMemoryFactEmbed_StoreErrorsWrapped`: `FactsToEmbed` error and `SetFactEmbedding` error each → `errors.Is(err, boom)`, `err != boom`.

- [ ] **Step 2: Run them and see them fail**

  Run: `loom job run -d "fact embed tests" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestMemoryFactEmbed -race'`
  Expected: FAIL to compile.

- [ ] **Step 3: Implement** the service and the worker registration.

- [ ] **Step 4: Run the tests and build the worker**

  Run: `loom job run -d "fact embed tests and build" -- nix develop -c sh -c 'cd api && go test ./internal/service/ -run TestMemoryFactEmbed -race && go build ./...'`
  Expected: PASS, build OK.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/service/memory_fact_embed.go api/internal/service/memory_fact_embed_test.go api/cmd/worker/main.go
  git commit -m "[ADEVT-90] Embed memory facts in the worker (memory.embed)" -- <same paths>
  ```

---

### Task 5: `facts` in the search response

**Files:**
- Modify: `api/internal/handler/memory.go` (`memorySearchResponse` at line 144, `Search` at lines 410–471)
- Test: `api/internal/handler/memory_test.go`

**Interfaces:**
- Consumes: Task 3 `service.MemorySearchResult.Facts`, `service.MemoryFactHit`, `service.MemoryFactKindMemory`; the existing `memoryFactSourceJSON`, `memoryFactRefJSON`, `toMemoryFactSourceJSON` (`api/internal/handler/memory_graph.go`) and `memorySearchRepoJSON`.
- Produces (the wire shape Task 6 and Task 7 rely on):
  ```go
  type memoryFactHitJSON struct {
      ID            string                 `json:"id"`
      Kind          string                 `json:"kind"`
      Fact          string                 `json:"fact"`
      Valid         bool                   `json:"valid"`
      CurrentIn     []string               `json:"current_in"`
      Repository    memorySearchRepoJSON   `json:"repository"`
      InvalidatedBy *memoryFactSourceJSON  `json:"invalidated_by"`
      ReplacedBy    []memoryFactRefJSON    `json:"replaced_by"`
      Sources       []memoryFactSourceJSON `json:"sources"`
  }
  type memoryFactSearchJSON struct {
      Mode      string              `json:"mode"`
      Results   []memoryFactHitJSON `json:"results"`
      Truncated bool                `json:"truncated"`
  }
  // memorySearchResponse gains: Facts memoryFactSearchJSON `json:"facts"`
  ```

- [ ] **Step 1: Write the failing tests**

  - `TestMemoryHandler_SearchFacts`: the fake service returns `Facts{Mode: "hybrid", Truncated: true, Hits: [one invalid hit: CurrentIn [], InvalidatedBy {db-setup.md 1 vB}, ReplacedBy [{rID "tests: run on a worktree DB"}], Sources [{feedback-db.md 1 vA}], repo {id, "weaver", "aidan"}]}`. Send `GET /api/v1/memories/search?q=dev+db`; decode `data.facts` and assert `mode == "hybrid"`, `truncated == true`, `results[0]` has `kind == "memory"`, `valid == false`, `current_in == []`, `repository`, `invalidated_by.path == "db-setup.md"`, `replaced_by[0].fact`, `sources[0].version_id == vA`.
  - `TestMemoryHandler_SearchFactsEmptyArrays`: `Facts{Mode: "off"}` (nil `Hits`) → raw body contains `"facts":{"mode":"off","results":[],"truncated":false}`; and a hit whose `CurrentIn`, `Sources`, `ReplacedBy` are nil serializes them as `[]` and `invalidated_by` as `null`.
  - Existing `TestMemoryHandler_Search*` tests stay unchanged.

- [ ] **Step 2: Run them and see them fail**

  Run: `loom job run -d "handler tests" -- nix develop -c sh -c 'cd api && go test ./internal/handler/ -run TestMemoryHandler_Search -race'`
  Expected: FAIL (`facts` missing from the body).

- [ ] **Step 3: Implement** the JSON types and the mapping in `Search`.

- [ ] **Step 4: Run the full API test suite**

  Run: `loom job run -d "test-api" -- nix develop -c make test-api`
  Expected: PASS; coverage of `internal/service`, `internal/handler`, `internal/repository` not below its current level.

- [ ] **Step 5: Commit**

  ```bash
  git add api/internal/handler/memory.go api/internal/handler/memory_test.go
  git commit -m "[ADEVT-90] Return the facts section from GET /memories/search" -- <same paths>
  ```

---

### Task 6: Facts in the `search_memories` tool

**Files:**
- Modify: `mcp/memories.go`
- Test: `mcp/memories_test.go`

**Interfaces:**
- Consumes: Task 5's wire shape.
- Produces:
  ```go
  type MemoryFactSource struct { Path string `json:"path"`; Version int `json:"version"`; VersionID string `json:"version_id"` }
  type MemoryFactRef struct { ID string `json:"id"`; Fact string `json:"fact"` }
  type MemoryFactHit struct {
      ID            string             `json:"id"`
      Kind          string             `json:"kind"`
      Fact          string             `json:"fact"`
      Valid         bool               `json:"valid"`
      CurrentIn     []string           `json:"current_in"`
      Repository    MemoryRepoRef      `json:"repository"`
      InvalidatedBy *MemoryFactSource  `json:"invalidated_by"`
      ReplacedBy    []MemoryFactRef    `json:"replaced_by"`
      Sources       []MemoryFactSource `json:"sources"`
  }
  type MemoryFactSearch struct {
      Mode      string          `json:"mode"`
      Results   []MemoryFactHit `json:"results"`
      Truncated bool            `json:"truncated"`
  }
  // MemorySearch gains: Facts *MemoryFactSearch `json:"facts"` (nil from an older API)
  ```

Exact copy:
- Tool description: `Search repository memories (Claude's memory topic files) across every repository you can read, beyond the MEMORY.md loaded at session start. Returns facts extracted from the memories, ranked by meaning and keywords, each marked valid or no longer valid with what replaced it and the versions that state it; then the matching files, including older versions and deleted files. A short question or a few distinctive keywords both work. For committed docs and CLAUDE.md, use search_repository_code. Read a fact's source version or a file hit in full with read_memory.`
- `query` param: `A short question or a few distinctive keywords`.
- `limit` param: `Most facts and most files to return, each (default 10, max 50)`.

Output (only when `Facts != nil` and `Facts.Results` is non-empty; otherwise the file output is exactly today's):
```
Facts (2) for "<query>":
1. ✗ no longer valid · <fact>
   replaced by: <ReplacedBy facts joined "; "> (<InvalidatedBy.Path> v<InvalidatedBy.Version>)
   <ns>/<repo> · historical · repository_id: <repo id>
   stated in: <path> v<n> (version_id: <id>), …
2. ✓ valid · <fact>
   <ns>/<repo> · current in <CurrentIn joined ", "> · repository_id: <repo id>
   stated in: <path> v<n> (version_id: <id>)
```
- An invalid fact with no `replaced_by` prints `   contradicted by <InvalidatedBy.Path> v<InvalidatedBy.Version>` instead of the `replaced by` line.
- `stated in` lists the last 3 sources in API order, then ` · and K more` when there are more.
- `mode == "keyword"` adds, right under the heading: `   (matched by keyword only: meaning search is unavailable right now)`.
- `Facts.Truncated` adds after the list: `More facts exist; narrow the query or raise limit (max 50).`
- With facts present, the file section follows after a blank line under `Files (N) for "<query>":` with today's per-hit lines and truncation line; it is omitted when there are no file hits.
- `mode == "catching_up"` prints first: `Facts for this repository are still being extracted; showing file matches only.` then a blank line, then today's output (including today's "No memories match" text when there are no files).
- No facts and no files (any other mode): today's "No memories match" text.

- [ ] **Step 1: Write the failing tests** (`codeAPIServer`, `useServerURL`, `callTool` as in `TestSearchMemories`)

  - `TestSearchMemories_FactsSection`: `facts.mode` hybrid with an invalid historical fact (replacement, two sources) and a valid current fact, plus one file hit → output contains each line of the block above with the concrete values, and `Files (1) for "…":`.
  - `TestSearchMemories_FactsKeywordNote`: mode keyword → contains the keyword note line.
  - `TestSearchMemories_FactsCatchingUp`: mode catching_up, one file hit → starts with the catching-up line and contains `Found 1 memory for`.
  - `TestSearchMemories_FactsOffIsTodaysOutput`: mode off, the `TestSearchMemories` file hits → output identical to that test's output (`Found 3 memories…`), no `Facts`.
  - `TestSearchMemories_NoFactsFieldIsTodaysOutput`: body without `facts` → same as above.
  - `TestSearchMemories_FactsOnlyNoFiles`: fact hits, `results: []` → facts section, no `No memories match`, no `Files (`.
  - `TestSearchMemories_ContradictedWithoutReplacement`: invalid fact, empty `replaced_by` → `contradicted by db-setup.md v1`.
  - `TestSearchMemories_FactSourcesCapped`: five sources → the last three listed and ` · and 2 more`.
  - `TestSearchMemories_FactsTruncated`: `facts.truncated` → `More facts exist; narrow the query or raise limit (max 50).`
  - Existing `TestSearchMemories*` stay unchanged.

- [ ] **Step 2: Run them and see them fail**

  Run: `loom job run -d "mcp memory tests" -- nix develop -c sh -c 'cd mcp && go test ./... -run TestSearchMemories -race'`
  Expected: FAIL.

- [ ] **Step 3: Implement** the types, the descriptions and the output.

- [ ] **Step 4: Run the MCP suite**

  Run: `loom job run -d "test-mcp" -- nix develop -c make test-mcp`
  Expected: PASS.

- [ ] **Step 5: Commit**

  ```bash
  git add mcp/memories.go mcp/memories_test.go
  git commit -m "[ADEVT-90] search_memories prints the facts section" -- <same paths>
  ```

---

### Task 7: E2E proof, Ollama stub and docs

**Files:**
- Create: `test/e2e/stubs/ollama/server.mjs`
- Create: `test/e2e/tests/projects/memory-fact-search.spec.ts`
- Modify: `docker-compose.e2e.yml` (new `ollama-stub` service; `api` and `worker` env and `depends_on`)
- Modify: `test/e2e/tests/projects/memories.spec.ts` (the stop-word test, line 331)
- Modify: `docs/ARCHITECTURE.md` (memory graph section, around lines 205–270; the memory search mention near line 179)
- Modify: `MANUAL_INSTALL.md` (section 11)
- Modify: `docs/claude/e2e-one-spec-docker.md` (add `ollama-stub` to the `up -d --wait` list)

**Interfaces:**
- Consumes: the full API from Tasks 2–5 and the worker task from Task 4.

The stub (dependency-free Node, like `test/e2e/stubs/graphiti/server.mjs`, with a header comment saying why it has no `/api/tags`):
- `GET /` → 200 `Ollama is running` (healthcheck).
- `POST /api/embed` `{model, input}` (`input` a string or an array of strings) → `{"embeddings": [[768 floats], …]}`, one per input.
- Everything else, `/api/tags` included, → 404. The server's probe then keeps `ollama_available` false, so the work-item semantic search switch stays disabled and `test/e2e/tests/admin/semantic-search.spec.ts` passes unchanged.
- Vector of a text: lowercase it, split on `/[^a-z0-9]+/`, drop empties. Concept groups `[['docker','containers','container','podman'], ['postgres','database','databases','db']]` map a token to dimension = its group index, with weight 4; any other token maps to `16 + (first 4 bytes of sha256(token), big-endian) % 752`, weight 1. Sum, then L2-normalize. A text with no tokens gets a unit vector on dimension 767 (a zero vector makes cosine undefined).

Compose: `ollama-stub` mirrors `graphiti-stub` (`node:22-alpine`, `command: ["node", "/stub/server.mjs"]`, `PORT: "11434"`, volume `./test/e2e/stubs/ollama:/stub:ro`, healthcheck `wget -q --spider http://localhost:11434/`). `api` and `worker` get `OLLAMA_URL: "http://ollama-stub:11434"` and `depends_on: ollama-stub: condition: service_healthy`.

- [ ] **Step 1: Write the spec** `memory-fact-search.spec.ts` (API-level, `chromium` project; `test.skip(!IN_DOCKER_STACK, …)` exactly as `memory-facts.spec.ts` does; the `repo` fixture copied from it; `createLoggedInUser` from `../../lib/loom`)

  One test, `finds facts by meaning and keyword, with replacements and sources, only for readers` (`test.setTimeout(120_000)`):
  - Write `ci.md`: `---\nname: CI\n---\n- ci: run the suite inside docker\n`; then `feedback-db.md`: `---\nname: Tests\n---\n- tests: use the dev DB\n`; then `db-setup.md`: `---\nname: DB\n---\n- tests: run on a worktree DB\n` (order matters: the stub invalidates the older same-subject fact).
  - Poll (`expect(async () => …).toPass({ timeout: 60_000, intervals: [1000, 2000] })`) `GET /api/v1/memories/search?q=containers&repository_id=<repo>` until `data.facts.results` contains a fact `ci: run the suite inside docker`. Then assert on that response: `data.facts.mode == "hybrid"` and `data.results` is empty (no keyword match on files: the fact was found by meaning).
  - `GET …?q=dev%20DB&repository_id=<repo>`: the result with fact `tests: use the dev DB` has `valid == false`, `kind == "memory"`, `replaced_by[*].fact` containing `tests: run on a worktree DB`, `invalidated_by.path == "db-setup.md"`, `current_in == ["feedback-db.md"]`, `sources[0].path == "feedback-db.md"`, `sources[0].version == 1`. Then `GET /api/v1/repositories/<repo>/memories/versions/<sources[0].version_id>` → 200 and its `content` contains `use the dev DB`.
  - An outsider (`createLoggedInUser`) searching `q=containers` with no `repository_id` gets no fact whose `repository.id` is the repo; with `repository_id` gets 404.

  In `memories.spec.ts`, the test `stop words and stray syntax return 200, and a missing q is 400`: for each 200 response also assert `Array.isArray(body.data.facts.results)`.

  (Not in E2E: `catching_up`. The ingest tick runs every second, so a "not yet caught up" state can't be held deterministically; service tests pin the mode and `TestSearchFactsQuery_Gates` pins the SQL gate.)

- [ ] **Step 2: Write the stub and the compose wiring**

- [ ] **Step 3: Write the per-spec run script** at `/tmp/adevt90-e2e.sh` (outside the worktree; the procedure of `docs/claude/e2e-one-spec-docker.md`):

  ```sh
  #!/bin/sh
  set -e
  C="docker compose -f docker-compose.e2e.yml -p weaver-e2e-adevt90"
  trap '$C down -v --rmi local --remove-orphans' EXIT
  $C build
  $C up -d --wait api web worker mailpit loom-stub assistant-stub github-stub graphiti-stub ollama-stub
  mkdir -p /tmp/e2e-auth-adevt90 && chmod 777 /tmp/e2e-auth-adevt90
  R="$C run --rm --no-deps -v /tmp/e2e-auth-adevt90:/e2e/.auth playwright"
  $R --project=setup
  $R --project=admin --no-deps tests/admin/semantic-search.spec.ts
  $R --project=chromium-setup --no-deps
  $R --project=chromium --no-deps tests/projects/memory-fact-search.spec.ts tests/projects/memories.spec.ts
  ```

- [ ] **Step 4: Run it**

  Run (from the worktree root): `loom job run -d "e2e fact search specs" --mem 4 -- sh /tmp/adevt90-e2e.sh`
  Expected: `semantic-search.spec.ts` PASS unchanged (the switch is still disabled); `memory-fact-search.spec.ts` and `memories.spec.ts` PASS.

- [ ] **Step 5: Docs**

  - `docs/ARCHITECTURE.md`, memory graph section: a **Fact search** bullet: `GET /api/v1/memories/search` and `search_memories` add a facts section from the copy only (never Graphiti); `memory_facts.search_vector` and `embedding`/`embedding_model` (migration `api/internal/database/migrations/000082_memory_fact_search.up.sql`); `memory.embed` (`api/internal/service/memory_fact_embed.go`) fills vectors with `OLLAMA_MODEL` and re-embeds on text or model change; the caught-up gate; keyword (any word) and cosine (≥ 0.5) lists fused by RRF in one query; status from `computeFactView`; the four modes; search tries the embedding with a 2 s timeout and never reads the Ollama probe. Add `memory.embed` to the scheduler list (line 49).
  - `MANUAL_INSTALL.md` section 11: meaning search over facts uses Ollama, which the `graphiti` profile already runs; without it facts are ranked by keyword.
  - `docs/claude/e2e-one-spec-docker.md`: add `ollama-stub` to the `up -d --wait` services.

- [ ] **Step 6: Docs lint**

  Run: `loom job run -d "lint-docs" -- nix develop -c make lint-docs`
  Expected: PASS.

- [ ] **Step 7: Commit**

  ```bash
  git add test/e2e/stubs/ollama/server.mjs test/e2e/tests/projects/memory-fact-search.spec.ts test/e2e/tests/projects/memories.spec.ts docker-compose.e2e.yml docs/ARCHITECTURE.md MANUAL_INSTALL.md docs/claude/e2e-one-spec-docker.md
  git commit -m "[ADEVT-90] E2E: fact search by meaning and keyword, with an Ollama embed stub; docs" -- <same paths>
  ```

---

### Final gates

- [ ] `loom job run -d "test-api test-mcp lint-docs" -- nix develop -c make test-api test-mcp lint-docs` → PASS.
- [ ] `loom job run -d "full e2e" --lock weaver-e2e --mem 4 -- nix develop -c make test-e2e` → PASS (or only failures shown to exist on `main` too).
