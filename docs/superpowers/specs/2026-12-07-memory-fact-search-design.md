---
status: approved
item: ADEVT-90
builds_on:
  - docs/superpowers/specs/2026-12-06-memory-search-design.md
  - docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md
---

# Memory fact search (ADEVT-90)

## Intent

Loom loads a session's curated `MEMORY.md` and topic files at launch. Beyond that, an agent
has `search_memories` (ADEVT-231): keyword search over every stored version of the memory
files it can read. ADEVT-88 added a fact layer: Graphiti extracts facts from each version, and
Weaver keeps a copy (`memory_facts`, `memory_fact_sources`) with each fact's validity, the fact
that replaced it, and the versions it came from.

This item lets an agent search at the level of facts and meaning, so it finds older history and
past decisions that the loaded index doesn't hold, even when its words differ from the
memory's. Each hit is a fact, showing whether it still holds, what replaced it if not, and the
versions that state it (readable with `read_memory`). ADEVT-91 builds on this to compare the
loaded index with retrieval-only recall.

## Goals

- `search_memories` (MCP) and `GET /api/v1/memories/search` return a **facts section** above
  today's file hits. A plain question works as well as keywords.
- Facts are ranked by a hybrid of keyword match and meaning (vector similarity), merged with
  reciprocal rank fusion.
- Each fact result carries: its text, whether it is valid, the facts that replaced it if not,
  where it is current (or that it is historical), its repository, and its source versions with
  the IDs `read_memory` takes.
- Access is exactly today's memory search access. A repository the caller cannot read never
  shows up, not even as a count.
- Fallback: with Graphiti off (not configured), the endpoint and the tool behave exactly as
  today. A repository whose facts haven't caught up contributes no facts; its memories are
  still found by the file section. When the query can't be embedded, facts are ranked by
  keyword alone and the result says so.

## Non-goals

- Repo knowledge (instruction files and docs from the mirror). It depends on ADEVT-89, which is
  in the backlog. Fact results carry a `kind` (always `memory` here) so repo knowledge can join
  later without reshaping the response.
- Changing the file section: its query, ranking, `websearch_to_tsquery` syntax and JSON stay as
  they are.
- Calling Graphiti at search time, or changing the Graphiti service. The cross-encoder
  placeholder in `graphiti/app/clients.py` stays as it is.
- A web UI for search. The audit page is untouched.
- Re-embedding work items, or any change to work-item semantic search.

## Anti-goals

- A search that leaks a repository's facts, name or existence to someone who cannot read it.
- A memory write or an ingest that fails, or slows, because embedding is down. Embedding is
  best-effort and never blocks the ingest pipeline.
- A search that hangs while Ollama is down.
- Facts ranked by vectors from a different model than the query's, silently.
- A second, drifting definition of "valid", "replaced by" or "current". Status comes from the
  rules `computeFactView` (`api/internal/service/memory_facts.go`) already applies.
- A breaking change to `GET /api/v1/memories/search` or to `search_memories`' parameters.

## Constraints

- Layering: handler → service → repository. Access is decided in `service`.
- Cross-repository access follows the existing memory search: one repository via
  `canRead` (`resolveRepoAccess`), otherwise `ProjectService.ResolveScope` plus the caller's
  namespace memberships, filtered with `= ANY(...)` in one query (rule in `api/CLAUDE.md`).
- Additive API change only (root `CLAUDE.md`): new fields, no renamed or removed ones, no new
  required parameters.
- `mcp/` is a client of the API: build the tool against the endpoint as the API serves it, and
  test it with `useServer` (`mcp/tools_test.go`).
- No Go test reaches Postgres. SQL is pinned by clause tests in `api/internal/repository`; real
  behaviour is proven by an API-level E2E spec.
- E2E has a Graphiti stub (`test/e2e/stubs/graphiti/server.mjs`) and no Ollama.
- Embeddings are 768-dimensional (`nomic-embed-text`), like `embeddings.embedding`
  (migration `000033_create_embeddings.up.sql`). pgvector is installed.
- The facts copy is rebuilt from scratch by a rebuild (`ResetRepo`), and a fact's text can
  change when Graphiti re-extracts it (`mgUpsertFactQuery` updates `fact` on conflict).
- Migrations are numbered; the next is `000082` on this branch, but another branch may claim it
  first. Use `make migrate-new` and renumber at merge if needed.

## Approaches

Where search runs, as the owner chose it:

- **A. Search the Postgres copy (picked).** Add a keyword index and a vector column to
  `memory_facts`; embed facts and queries in Go with the existing Ollama client. One SQL query
  covers every readable repository, statuses come straight from the copy, and search keeps
  working while Graphiti is down. Cost: a migration, a backfill of vectors for facts already
  copied, and vectors held twice (FalkorDB and Postgres). Graph-aware ranking (graph distance,
  cross-encoder) is out of reach.
- **B. Graphiti's hybrid search.** A `/search` endpoint on the service, called by Go once per
  readable repository (one graph per repository), merged in Go, then decorated from the copy.
  Rejected: one call per repository on every search, rankings that don't merge cleanly across
  graphs, and search drops to keyword-only whenever Graphiti is down.

How the tool is shaped, as the owner chose it:

- **1. Extend `search_memories` (picked).** One call, two sections: facts, then files. The
  fallback needs nothing extra, agents have one place to look, and ADEVT-91 measures one tool.
  Cost: one query feeds both engines, and the file section's strict keyword match finds little
  for a long question. The facts keyword half therefore matches any word, ranked.
- **2. A separate `search_memory_facts` tool.** Rejected: agents must choose between two
  searches, and every session's context carries one more tool description.

How E2E proves meaning search without disturbing the work-item semantic search spec, as the
owner chose it:

- **Don't gate search on the Ollama probe (picked).** Search always tries the query embedding
  with a ~2 s timeout and falls back to keyword ranking. The E2E stub serves embeddings only,
  never passes the probe, and the existing spec is untouched. Cost: a hung (not down) Ollama
  adds up to ~2 s per search.
- **Ollama available suite-wide.** Rejected: rewrites an unrelated spec and loses E2E coverage
  of the "Ollama unavailable" admin state.
- **A second API and worker with the stub, for this spec only.** Rejected: two more compose
  services with duplicated config, a second base URL and a project-order decision.

## Design

### Index (migration)

On `memory_facts`:

- `search_vector tsvector GENERATED ALWAYS AS (to_tsvector('english', fact)) STORED`, with a
  GIN index. Fact sentences are short, so no length cap is needed (unlike memory versions).
- `embedding vector(768)` and `embedding_model TEXT`, both nullable, set together. No HNSW
  index: a search filters by repository first, fact counts per installation are in the
  thousands, and an exact scan over the filtered rows returns correct nearest neighbours where
  an HNSW scan with a filter can return too few. (My call; add an index if ADEVT-91 or real use
  shows it is slow.)
- A partial index that finds facts needing embedding cheaply is the builder's call.

`mgUpsertFactQuery` clears `embedding` and `embedding_model` when the fact's text changes on
conflict, and keeps them when it doesn't. A rebuild deletes the facts, so their replacements
start without vectors.

### Embedding facts (worker)

A new periodic task, `memory.embed`, registered in `api/cmd/worker/main.go` in the same block
as `memory.ingest` (only when Graphiti is configured) and only when `OLLAMA_URL` is set. Each
tick:

- Picks a batch of facts whose `embedding` is null or whose `embedding_model` differs from
  `OLLAMA_MODEL`, oldest first, from repositories that still exist.
- Embeds the fact text alone (the same text Graphiti embeds for an edge) with
  `EmbeddingService.EmbedBatch`, the client the API uses for queries, so documents and queries
  share one model and one endpoint.
- Writes each vector and the model name only if the fact's text is still the text it embedded.
- On an Ollama error, logs it and returns without error; the next tick tries again. It never
  touches the ingest queue, attempts or leases.
- Checks each vector's length before writing. A vector that isn't 768 long means `OLLAMA_MODEL`
  names a model of another size, which every fact would hit, so the task logs an error naming
  the model and the length and stops the tick without writing. It retries every tick, which is
  what a misconfiguration should do: keep saying so until it is fixed. (My call.)

Running on two worker replicas at once must be harmless: the writes are idempotent, so at worst
a fact is embedded twice. This one path covers new facts, the backfill of facts copied before
this change, facts whose text changed, and a change of `OLLAMA_MODEL`. Batch size and interval
are the builder's call (reusing `GRAPHITI_INGEST_INTERVAL` is fine).

### Which facts are searched

Facts of repositories that:

- pass the caller's access (above), and are not deleted (`source_repositories.deleted_at IS
  NULL`);
- have a `memory_graph_repos.caught_up_at`, the same gate the ranked `MEMORY.md` uses. Until a
  repository's first backfill or last rebuild has finished, its facts and their validity are
  incomplete;
- match `repository_id` when one is given.

The access predicate in SQL is shared, as one Go fragment, between the file search query
(`searchMemoriesQuery`) and the new fact query, so the two can't drift, and a clause test pins
it in both.

With Graphiti not configured (`MemoryService.facts == nil`), no fact query runs.

### Ranking

Two candidate lists over the searched facts, each capped at a constant pool of
`MemorySearchMaxLimit + 1` (51), so `truncated` can still be detected at the largest `limit`
(my call):

- **Keyword:** the query's lexemes OR-ed together (any word matches; for example the lexemes
  of `plainto_tsquery` joined with `|`), ranked by `ts_rank` on `search_vector`. A query with
  no lexemes (all stop words) yields an empty list, not an error.
- **Meaning:** facts with an `embedding` from the current model, ordered by cosine distance to
  the query's vector, keeping only those above a minimum cosine similarity. The threshold is a
  named constant (0.5 to start), to be tuned with ADEVT-91's data.

They are merged by reciprocal rank fusion: each fact scores the sum of `1 / (60 + rank)` over
the lists it appears in, and the page is the top `limit` by score, ties broken by newest
`updated_at`, then ID. Whether the fusion runs in SQL or Go is the builder's call. One more
than the page is fetched to set `truncated`.

The query vector:

- is skipped, without a request, when `OLLAMA_URL` is empty (`EmbeddingService.Embed` returns
  `ErrEmbeddingUnavailable` at once);
- otherwise is requested on every search with a short timeout (about 2 seconds), so a hung
  Ollama costs a search at most that long, and a down one fails in milliseconds;
- on any failure, leaves the meaning list empty. The facts section's `mode` is then `keyword`.

Search does **not** read the server's background Ollama probe (`model.SettingOllamaAvailable`).
That probe also requires `/api/tags` to list `OLLAMA_MODEL`, and it drives the work-item
semantic search switch; gating on it would force the E2E Ollama stub to pass it, which enables
that switch and breaks `test/e2e/tests/admin/semantic-search.spec.ts`. The owner chose to try
the embedding with a timeout instead.

### Status of each fact

Status is computed from the same rules as the audit page, by loading `FactGraph` for each
repository that has a hit on the page (at most `limit` repositories, usually one or two) and
running the existing view over it. `computeFactView` today builds a `MemoryFact` only for facts
in a live file's latest ingested version; the builder extracts that logic so it can describe
any fact of the graph, including one only older versions state. Per fact:

- `valid`, `invalidated_by` (the live version that contradicted it) and `replaced_by` (facts of
  that version sharing an entity), exactly as `toFact` computes them today, including the
  deleted-invalidator and sticky rules;
- `current_in`: the live files where it is current and unresolved (`currentPaths`). Empty
  means it is **historical**: no live file's latest ingested version states it, or an accepted
  curation removed it;
- `sources`: every version that states it (path, version, version ID), oldest to newest.

A hit whose fact vanished between the search and the graph read (a rebuild, a deletion) is
dropped from the page rather than shown without status.

### API

`GET /api/v1/memories/search?q=&repository_id=&limit=` keeps its parameters, validation and
the existing `results` and `truncated` fields, and adds a `facts` object:

```json
{
  "results": [ ...unchanged file hits... ],
  "truncated": false,
  "facts": {
    "mode": "hybrid",
    "results": [
      {
        "id": "…",
        "kind": "memory",
        "fact": "E2E loom jobs need --mem 8",
        "valid": false,
        "current_in": [],
        "repository": { "id": "…", "name": "weaver", "namespace_slug": "aidan" },
        "invalidated_by": { "path": "feedback_e2e.md", "version": 3, "version_id": "…" },
        "replaced_by": [ { "id": "…", "fact": "E2E loom jobs need --mem 4" } ],
        "sources": [ { "path": "feedback_e2e.md", "version": 2, "version_id": "…" } ]
      }
    ],
    "truncated": false
  }
}
```

- `facts.mode`: `off` (Graphiti not configured, or the facts layer failed this request, which is logged; `results` empty), `catching_up` (a
  `repository_id` was given and that repository hasn't caught up but has versions to extract;
  `results` empty), `hybrid` (keyword and meaning), or `keyword` (the query could not be
  embedded, or its vector was not 768 long). A repository with no memories at all is not
  catching up: it reads as an ordinary empty search (my call, settled while planning).
- `limit` (default 10, max 50, clamped as today) bounds each section separately.
- Arrays are never `null`.

### MCP

`search_memories` keeps its parameters. Its description says it returns facts, valid or not and
what replaced them, plus the matching files, and that a short question or a few distinctive
keywords both work; the `limit` description says it bounds facts and files each. The text it
returns:

```
Facts (2) for "how much memory do e2e jobs need":
1. ✗ no longer valid · E2E loom jobs need --mem 8
   replaced by: E2E loom jobs need --mem 4 (feedback_e2e.md v3)
   aidan/weaver · historical · repository_id: …
   stated in: feedback_e2e.md v2 (version_id: …)
2. ✓ valid · E2E loom jobs need --mem 4
   aidan/weaver · current in feedback_e2e.md · repository_id: …
   stated in: feedback_e2e.md v3 (version_id: …)

Files (1) for "how much memory do e2e jobs need":
1. aidan/weaver · feedback_e2e.md · v3 (current) · … (as today)
```

- `mode: keyword` adds one line under the facts heading: facts were matched by keyword only,
  because meaning search is unavailable right now.
- `mode: catching_up` replaces the facts section with one line: this repository's facts are
  still being extracted, so only file hits are shown.
- `mode: off`, or no fact hits: no facts section; the output is today's.
- No facts and no files: today's "No memories match" message.
- A fact with many sources lists its newest few (the builder picks how many) and says how many
  more there are.
- Each truncated section keeps a "more matches exist" line.

`read_memory` is unchanged; a source's `version_id` and the hit's `repository_id` are what it
takes.

### Tests

- **Repository clause tests:** the shared access fragment in both search queries; the
  caught-up gate; `sr.deleted_at IS NULL`; the model filter on the meaning list; the
  upsert clearing the vector when `fact` changes.
- **Service tests:** each `mode`; a `repository_id` the caller can't read (the existing error);
  a system key that is not an admin searches nothing; an embedder with no URL is never called
  over the network; an embed failure or timeout gives `keyword`; status for a valid, an invalid-with-replacement and
  a historical fact; a fact missing from the graph read is dropped; RRF ordering if it runs in
  Go; limit clamping.
- **Worker task tests:** picks null and stale-model facts; skips a fact whose text changed
  mid-batch; an Ollama error returns nil and writes nothing.
- **Handler tests:** the `facts` object's shape and its empty arrays, sent as a real request.
- **MCP tests (`useServer`):** output for each mode, a historical invalid fact with its
  replacement, truncation lines, and today's output when `facts.mode` is `off`.
- **E2E (API-level, real Postgres):** an Ollama stub (`test/e2e/stubs/ollama/server.mjs`)
  serving only `/api/embed`, whose vectors put a few chosen synonyms ("docker", "containers")
  close together, wired to the E2E API and worker as `OLLAMA_URL`. It must **not** serve
  `/api/tags`: the server's probe then keeps reporting Ollama unavailable (it returns false on a
  non-200), so the work-item semantic search switch stays disabled and
  `test/e2e/tests/admin/semantic-search.spec.ts` passes unchanged. The spec proves: a query
  sharing no word with a fact finds it by meaning; a keyword query finds a fact; an invalidated
  fact shows its replacement and source versions, and `read_memory`'s route reads a source by
  `version_id`; another user's repository's facts never appear; a query of stop words answers
  200 with a facts list. Facts get vectors only once `memory.embed` has run, so the spec polls
  the meaning-only query until it returns the fact, the way the ADEVT-88 spec waits for facts.
  `catching_up` is not proven in E2E: the ingest ticks every second, so a repository can't be
  held short of caught up deterministically. Service tests pin the mode and a clause test the
  SQL gate (settled while planning).

### Docs

- `docs/ARCHITECTURE.md`, memory graph section: fact search (the columns, `memory.embed`, the
  caught-up gate, the modes, and that search reads only the copy).
- `api/CLAUDE.md` or the package rules: a rule if one emerges (for example, the shared access
  fragment).
- `MANUAL_INSTALL.md` section 11: meaning search needs Ollama, which the `graphiti` profile
  already runs.

## Left to the builder

- Whether RRF runs in SQL or Go, and the exact SQL shape.
- `memory.embed`'s batch size and interval, and a partial index for facts needing vectors.
- How `computeFactView` is refactored to describe any fact, as long as the audit page, the
  ranked index and curation keep their current results (their tests stay green unchanged).
- How many sources the MCP output lists per fact.
