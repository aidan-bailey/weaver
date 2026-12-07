# Graphiti memory curation (ADEVT-88) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Extract each repository memory version into a Graphiti knowledge graph. Copy
the facts into Postgres, and use them for a facts panel, a ranked `MEMORY.md`, and
curation proposals that a person accepts or rejects.

**Architecture:**
- **Python service:** a Weaver-owned FastAPI service (`graphiti/`) wraps `graphiti-core`
  0.32.1 over FalkorDB.
- **Worker:** two periodic tasks. `memory.ingest` discovers new versions in Postgres,
  sends each one to the service, and copies the facts back. `memory.curate` drafts
  proposals.
- **Rules in Go:** every rule about facts (current, invalid, flagged, resolved,
  duplicate) is a pure Go function over one read of the copy. The panel, the ranking and
  curation therefore agree.
- **Accepting** a proposal writes `curation` versions in one transaction.

**Tech Stack:**
- Go: `database/sql`, chi, zerolog.
- Python 3.12: FastAPI, uv, pytest, graphiti-core 0.32.1 with extras `anthropic,falkordb`.
- FalkorDB v6.2.0 or later.
- React and TanStack Query, i18next.
- Playwright, Docker Compose.

**Spec:** `docs/superpowers/specs/2026-12-07-graphiti-memory-curation-design.md`
(approved 2026-12-07). Read it alongside this plan. Section numbers below (§7.3) are the
spec's.

## Global Constraints

**Commits and staging**
- Every commit message starts `[ADEVT-88]`. Never add a `Co-Authored-By` trailer
  (`.githooks/commit-msg` rejects it).
- Stage and commit by path (`git add <paths>`, `git commit -- <paths>`). Never use
  `git add -A`, `git add .` or `git commit -a`.

**Running things**
- Run Go and Node through `nix develop -c make <target>` or `nix develop -c <cmd>`. mise
  is not installed on this machine.
- Run every build, test or compose run through
  `loom job run -d "<what>" -- <cmd>`, in the foreground. Give E2E jobs `--mem 4`.

**Versions and Python**
- `graphiti-core` is pinned to exactly `0.32.1`, with a lockfile.
- FalkorDB is pinned by tag and digest at `v6.2.0` or later.
- Python exists only in Docker images. Don't touch `mise.toml`, `flake.nix` or
  `scripts/check-toolchain.sh`.
- `GRAPHITI_TELEMETRY_ENABLED=false` is always set in the service image.

**What reaches the service**
- Never send a `curation` version to the service. `MEMORY.md` is never stored, so it can't
  be sent either.

**API and errors**
- Change `GET /api/v1/repositories/{repoId}/memories` by adding fields only. Every
  existing field keeps its name and meaning (Loom's launch fetch reads them).
- New error keys are stable snake_case and need `errors.<key>` in
  `web/src/i18n/en.json` and all nine other locale files: `ar de es fr ja ko pt zh`, plus
  `en`.
- Every new UI string goes in all ten locale files (`i18n completeness` suite).
- Wrap errors with `fmt.Errorf("…: %w", err)`. Return user-facing errors as
  `model.NewKeyedError`.
- Times are stored and sent in UTC.

**Database**
- Take the migration number only from `make migrate-new name=memory_graph`. The next
  number is `000076`.
- Filter `source_repositories` with `deleted_at IS NULL`. Repositories are soft-deleted,
  so their rows and foreign keys never cascade. This corrects spec §7.5, which assumed a
  delete cascades.

**Go structure and tests**
- Dependencies point `handler → service → repository`. Each interface is declared in the
  package that consumes it. Dependencies come in through constructors; no globals.
- Go tests use in-package mocks of the consumer's interfaces, and `httptest` with a chi
  router for handlers. Repository tests pin query text, as
  `api/internal/repository/memory_test.go` does. Hold 80% coverage per package.

**Values from the spec**

| Value | Setting |
|---|---|
| Ingest interval, budget | 10 s, 2 min |
| Curate interval, budget | 60 s, 2 min |
| Curation debounce | 2 min |
| Lease | 15 min |
| Ingest HTTP timeout | 10 min |
| Draft HTTP timeout | 5 min |
| Other calls' timeout | 15 s |
| Retry backoff | 1 min, 5 min, 30 min, 2 h, then `failed` on the 5th failure |
| Drafts | 5 per repository per run |
| Orphan sweep | hourly |
| Episode cap | 32,768 bytes (anthropic), 12,288 bytes (openai) |
| Index caps | 200 lines, 25,000 bytes (unchanged) |
| Embedder | `nomic-embed-text`, 768 dimensions |
| Default LLM | `claude-haiku-5-5`, `max_tokens` 16384 |
| Local LLM | `qwen3:8b`, `reasoning_effort: "none"`, temperature 0.7, top_p 0.8, presence_penalty 1.5 |

**Two refinements of the spec, both narrower and safer:**
- An invalidation is ignored when the invalidating version is **one of** the fact's
  sources. The spec's "only source" case is included. An episode that states a fact
  doesn't contradict it.
- A deleted invalidator is excluded **at read time**: the invalidating version's file must
  be live, and the version must come after that file's latest tombstone. Nothing clears a
  column at delete time. The result is the same, with one less write.

## Review Focus

1. **Frontmatter variants.** A file with no frontmatter, an unclosed block, `type:` at the
   top level, an uppercase `Feedback`, or an unknown type is still listed, ranked as
   untyped. Test: `TestMemoryType_Variants` in Task 11.
2. **Nested paths** (`notes/2026/a.md`). They work through the facts route, the
   proposals and accept. Test: `TestMemoryHandler_FactsNestedPath` in Task 10.
3. **An ingest result with no usable edges.** No edges, or edges whose episodes are all
   unknown, still marks the version `ingested` and writes no facts. Test:
   `TestFactsFromIngest_UnknownEpisodesDropped` in Task 8.
4. **A proposal's file deleted after drafting.** The proposal reads as stale, and accept
   answers 409 `memory_proposal_stale`, not 500. Test:
   `TestAcceptProposal_FileDeletedIsStale` in Task 14.
5. **A worker that died holding a lease.** The next run can claim the repository once
   `lease_until` passes. Repeated `400` answers end in `failed` with the error shown.
   Tests: `TestMemoryGraphQueries_ClaimHonoursExpiredLease` in Task 7 and
   `TestIngest_RejectedRetriesThenFails` in Task 8.

---

## File Structure

**Python service: `graphiti/`**

| File | Holds |
|---|---|
| `graphiti/pyproject.toml`, `graphiti/uv.lock` | Pinned dependencies. |
| `graphiti/app/settings.py` | `Settings` and `load_settings`. |
| `graphiti/app/clients.py` | The LLM, embedder and cross-encoder builders. |
| `graphiti/app/instructions.py` | Extraction instructions and the draft prompt. |
| `graphiti/app/graph.py` | `GraphStore`: ingest, remove, groups, health, over graphiti-core. |
| `graphiti/app/drafts.py` | `draft_proposal`. |
| `graphiti/app/main.py` | `create_app` and the routes. |
| `graphiti/tests/` | pytest suites. |
| `graphiti/docker-compose.test.yml` | The test runner beside FalkorDB. |
| `graphiti/CLAUDE.md` | The service's rules. |

**Repository root**

| File | Change |
|---|---|
| `docker/Dockerfile.graphiti` | New: `base`, `test` and `runtime` stages. |
| `Makefile` | New target `test-graphiti`; `test` depends on it. |
| `.github/workflows/ci.yml` | `make test-graphiti` in `test-api`; `graphiti` in the image lists. |

**Go: `api/`**

| File | Holds |
|---|---|
| `api/internal/database/migrations/000076_memory_graph.{up,down}.sql` | All new tables. |
| `api/internal/model/memory_graph.go` | Constants and structs shared by repository and service. |
| `api/internal/model/system_setting.go` | `SettingGraphitiAvailable`. |
| `api/internal/config/graphiti.go` | `Graphiti` and `LoadGraphiti`. |
| `api/internal/graphiti/client.go` | HTTP client for the service. |
| `api/internal/repository/memory_graph.go` | `MemoryGraphRepository`: queue, facts copy, proposals. |
| `api/internal/repository/memory.go` | Adds `PutCuration`. |
| `api/internal/service/memory_graph.go` | `MemoryGraphService.Ingest`: discovery, picking, ingesting, applying. |
| `api/internal/service/memory_graph_maintenance.go` | Tombstones, rebuilds, the orphan sweep. |
| `api/internal/service/memory_facts.go` | `computeFactView`, and MemoryService's facts reads and status. |
| `api/internal/service/memory_rank.go` | `memoryType`, `buildRankedMemoryIndex`. |
| `api/internal/service/memory_curation.go` | `MemoryCurationService.Curate`: issues, drafts, validation. |
| `api/internal/service/memory_proposals.go` | MemoryService's proposal list, accept, reject, regenerate. |
| `api/internal/handler/memory_graph.go` | Facts, retry, rebuild and proposal routes. |
| `api/cmd/server/main.go`, `api/cmd/worker/main.go` | Wiring. |

**Web: `web/src/`**

| File | Change |
|---|---|
| `utils/memoryTypes.ts` | New types. |
| `utils/memoryFacts.ts` (+ `.test.ts`) | Pure helpers. |
| `api/memories.ts`, `hooks/useMemories.ts` | Calls and hooks. |
| `components/repositories/memories/MemoryFactsPanel.tsx` | New. |
| `components/repositories/memories/MemoryProposals.tsx` | New. |
| `MemorySidebar.tsx`, `MemoryIndexPanel.tsx`, `pages/RepositoryMemoriesPage.tsx` | Changes. |
| `i18n/*.json` | New strings. |

**E2E and production**

| File | Change |
|---|---|
| `test/e2e/stubs/graphiti/server.mjs` | New stub. |
| `docker-compose.e2e.yml` | Stub and env. |
| `test/e2e/tests/projects/memory-facts.spec.ts` | New spec. |
| `docker-compose.yml` | Production services. |
| `.env.template`, `MANUAL_INSTALL.md`, `docs/ARCHITECTURE.md`, `README_DEV.md` | Docs. |

---

## Stage 1: The Graphiti service

### Task 1: Service skeleton, settings, auth, health, groups

**Files:**
- Create: `graphiti/pyproject.toml`, `graphiti/uv.lock`, `graphiti/app/__init__.py`,
  `graphiti/app/settings.py`, `graphiti/app/main.py`, `graphiti/app/graph.py` (health and
  groups only), `graphiti/tests/conftest.py`, `graphiti/tests/test_settings.py`,
  `graphiti/tests/test_routes.py`, `graphiti/tests/test_graph_store.py`,
  `graphiti/docker-compose.test.yml`,
  `docker/Dockerfile.graphiti`, `graphiti/CLAUDE.md`
- Modify: `Makefile` (target `test-graphiti`, added to `test:`),
  `.github/workflows/ci.yml` (a step `make test-graphiti` in job `test-api`, after the MCP
  step)

**Interfaces:**
- Produces:
  - `load_settings(env: Mapping[str, str]) -> Settings`.
  - `Settings` fields:
    - `token: str`
    - `llm_provider: Literal['anthropic','openai']`
    - `llm_model: str`
    - `llm_api_key: str`
    - `llm_base_url: str`
    - `ollama_url: str`
    - `ollama_model: str`
    - `falkordb_host: str`
    - `falkordb_port: int`
    - `max_episode_bytes: int`
  - `create_app(settings: Settings, store: GraphStore, llm: LLMClient | None) -> FastAPI`.
  - `GraphStore` methods: `async health() -> dict[str,bool]`,
    `async list_groups() -> list[str]`, `async drop_group(group: str) -> None`.
  - Routes: `GET /health` (no auth), `GET /groups` → `{"groups": [...]}`,
    `DELETE /groups/{group}` → `204`.
  - Errors are JSON `{"error": "<key>"}`. A missing or wrong token is `401 unauthorized`.
    A group not matching `^repo_[0-9a-f]{32}$` is `400 invalid_group`.

`load_settings` reads these variables:

| Variable | Default | Error |
|---|---|---|
| `GRAPHITI_TOKEN` | none | `ValueError` when empty |
| `LLM_PROVIDER` | `anthropic` | `ValueError` unless `anthropic` or `openai` |
| `LLM_MODEL` | `claude-haiku-5-5` (anthropic), `qwen3:8b` (openai) | |
| `LLM_API_KEY` | empty | `ValueError` when empty for anthropic |
| `LLM_BASE_URL` | `http://ollama:11434/v1` (openai) | |
| `OLLAMA_URL` | `http://ollama:11434` | |
| `OLLAMA_MODEL` | `nomic-embed-text` | |
| `FALKORDB_HOST` | `falkordb` | |
| `FALKORDB_PORT` | `6379` | |
| `GRAPHITI_MAX_EPISODE_BYTES` | 32768 (anthropic), 12288 (openai) | |

- [ ] **Step 1: Write the failing tests**

```python
# test_settings.py
def test_defaults_anthropic():
    s = load_settings({'GRAPHITI_TOKEN': 't', 'LLM_API_KEY': 'k'})
    assert (s.llm_provider, s.llm_model, s.max_episode_bytes) == ('anthropic', 'claude-haiku-5-5', 32768)

def test_defaults_openai():
    s = load_settings({'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'openai'})
    assert (s.llm_model, s.llm_base_url, s.max_episode_bytes) == ('qwen3:8b', 'http://ollama:11434/v1', 12288)

@pytest.mark.parametrize('env', [{}, {'GRAPHITI_TOKEN': 't'},  # anthropic without a key
                                 {'GRAPHITI_TOKEN': 't', 'LLM_PROVIDER': 'gemini'}])
def test_rejects(env):
    with pytest.raises(ValueError):
        load_settings(env)
```

`test_routes.py` uses `httpx.AsyncClient(transport=ASGITransport(app))` with a
`FakeStore`:

- `test_health_needs_no_token`: `GET /health` with no header gives 200 and the store's
  dict.
- `test_routes_need_token`: `GET /groups` without the token gives 401 with
  `{"error":"unauthorized"}`. With `Authorization: Bearer t` it gives 200.
- `test_drop_group_rejects_bad_name`: `DELETE /groups/evil` gives 400 `invalid_group`.

`test_graph_store.py` runs against the compose `falkordb` service:

- `test_list_and_drop_groups`: create graph `repo_<32 hex>` and graph `other`.
  `list_groups()` returns only the `repo_` one. After `drop_group`, it returns neither.

- [ ] **Step 2: Run to verify they fail**

Run: `loom job run -d "graphiti tests" -- make test-graphiti`
Expected: FAIL (module not found).

- [ ] **Step 3: Implement**

- **`settings.py` and `main.py`:** per the Interfaces block.
- **`GraphStore.list_groups` and `drop_group`:** use FalkorDB's `GRAPH.LIST` (filtered by
  `^repo_[0-9a-f]{32}$`) and `GRAPH.DELETE`.
- **`health()`:** returns
  `{'ok': falkordb and embedder and llm, 'falkordb': <PING ok>, 'embedder': <one embed call to Ollama ok>, 'llm': <provider configured>}`.
  It never calls the LLM.
- **`Dockerfile.graphiti`:**
  - a `base` stage from a pinned `python:3.12-slim` tag;
  - uv installs from `uv.lock`;
  - a `test` stage that runs `pytest -q`;
  - a `runtime` stage running uvicorn on port 8000;
  - env `GRAPHITI_TELEMETRY_ENABLED=false` and `EMBEDDING_DIM=768`.
- **`graphiti/docker-compose.test.yml`:** `falkordb` (the pinned image) plus `tests`
  (build target `test`, `depends_on` falkordb healthy, `FALKORDB_HOST=falkordb`).
- **`make test-graphiti`:** runs
  `docker compose -f graphiti/docker-compose.test.yml run --rm --build tests`, then
  `… down -v` whether or not the tests passed.
- **`graphiti/CLAUDE.md`:** the package-file shape:
  - first line `# graphiti`;
  - a fact line;
  - `## Rules when modifying this package`, with rules for: the graphiti-core pin;
    telemetry off; curation and `MEMORY.md` never being ingested (enforced on the Go
    side); deps changing only through `uv lock`; tests running only through
    `make test-graphiti`.
  - Check it with `loom job run -d "docs lint" -- nix develop -c make lint-docs`.

- [ ] **Step 4: Run to verify they pass**

Run: `loom job run -d "graphiti tests" -- make test-graphiti` → PASS.
Run: `loom job run -d "docs lint" -- nix develop -c make lint-docs` → PASS.

- [ ] **Step 5: Commit**

```bash
git add graphiti docker/Dockerfile.graphiti Makefile .github/workflows/ci.yml
git commit -m "[ADEVT-88] Graphiti service skeleton: settings, auth, health, groups" -- graphiti docker/Dockerfile.graphiti Makefile .github/workflows/ci.yml
```

### Task 2: Ingest and remove routes

**Files:**
- Create: `graphiti/app/clients.py`, `graphiti/app/instructions.py`,
  `graphiti/tests/fakes.py`
- Modify: `graphiti/app/graph.py`, `graphiti/app/main.py`, `graphiti/tests/test_routes.py`,
  `graphiti/tests/test_graph_store.py`

**Interfaces:**
- Consumes: `Settings`, `GraphStore`, `create_app` (Task 1).
- Produces:
  - `build_llm(s: Settings) -> LLMClient`, `build_embedder(s: Settings) -> EmbedderClient`.
  - `GraphStore.ingest(group: str, body: IngestBody) -> IngestOut` and
    `GraphStore.remove(group: str, episode_id: str) -> RemoveOut`.
  - Routes:
    - `POST /groups/{group}/episodes` → `200 IngestOut`, `413 episode_too_large`,
      `400 invalid_request`, `502 upstream_failed`;
    - `DELETE /groups/{group}/episodes/{episode_id}` → `200 RemoveOut`,
      `404 episode_not_found`.
  - Pydantic models, whose JSON the Go client (Task 6) mirrors exactly:
    - `IngestBody{version_id, path, content, author, agent: str|None, loom_session: str|None, reference_time: datetime, previous_episode_id: str|None}`
    - `EntityOut{uuid, name}`
    - `EdgeOut{uuid, fact, name, source: EntityOut, target: EntityOut, valid_at, invalid_at, expired_at, episodes: list[str]}`
    - `IngestOut{episode_id, edges: list[EdgeOut]}`
    - `RemoveOut{deleted_edges: list[str], updated_edges: list[{uuid, episodes}]}`

**What `ingest` does:**
1. Byte length of `content` over `max_episode_bytes` → raise `TooLarge`, which becomes 413.
2. If the group has an `Episodic` node named `version_id`, call `remove_episode` on it
   first, so a retry never leaves an orphan episode.
3. Call `add_episode` with:
   - `group_id=group`, `name=version_id`, `episode_body=content`,
     `source=EpisodeType.text`;
   - `source_description` = `"Claude Code memory topic file {path} (author {author}, agent {agent}, loom session {loom_session})"`;
   - `reference_time`;
   - `custom_extraction_instructions=EXTRACTION_INSTRUCTIONS`;
   - `previous_episode_uuids=[previous_episode_id] if previous_episode_id else []`.

     Never leave it at None, which would mean Graphiti's default of the group's last
     three episodes.
4. Return `res.episode.uuid` and `res.edges`.
5. Build the group's indices once per process, on its first ingest.

**What `remove` does:** graphiti-core's `remove_episode` returns nothing, so read the
episode's `entity_edges` first. Partition them the way graphiti.py:2697-2706 does:
- the episode in `edge.episodes` and nothing left → deleted;
- the episode in `edge.episodes` with others left → updated, with the remaining list.

Then call `remove_episode(episode_id, group_id=group)` and return the partition.
`NodeNotFoundError` becomes 404.

**`build_llm`:**
- **anthropic:** `AnthropicClient(config=LLMConfig(api_key, model, small_model=model, max_tokens=16384))`.
  `max_tokens` must go through `LLMConfig`: the constructor ignores its own `max_tokens`
  argument when given a config.
- **openai:** `OpenAIGenericClient(config=LLMConfig(api_key or 'ollama', base_url, model, small_model=model), client=<AsyncOpenAI wrapped>, max_tokens=8192)`.
  The wrapper adds `reasoning_effort='none'`, `temperature=0.7`, `top_p=0.8` and
  `presence_penalty=1.5` to every completion. That is the spike's `NoThinkCompletions`,
  spike.py:53-63, without the recording.

**`build_embedder`:**
`OpenAIEmbedder(OpenAIEmbedderConfig(api_key='ollama', base_url=f'{ollama_url}/v1', embedding_model=ollama_model, embedding_dim=768))`.

**Cross-encoder:** `OpenAIRerankerClient` pointed at `{ollama_url}/v1`. Ingestion never
calls it.

**`EXTRACTION_INSTRUCTIONS`:** the spike's text (spike.py:40-47), changed to ignore
frontmatter keys other than `name` and `description` (spec §7.1).

- [ ] **Step 1: Write the failing tests**

The fakes in `fakes.py`:
- `FakeEmbedder` returns a deterministic 768-float vector from the text's sha256.
- `FakeLLM(LLMClient)` answers each call by `response_model.__name__` from a per-test
  dict of canned dicts. The models used by `add_episode` in 0.32.1 are:
  `ExtractedEntities`, `NodeResolutions`, `ExtractedEdges`, `EdgeDuplicate`,
  `EdgeTimestamps`, `BatchEdgeTimestamps`, `SummarizedEntities`, `Summary`,
  `SummaryDescription` and `CombinedExtraction`. Grep `response_model=` under
  `graphiti_core/utils/maintenance/` for the full set.

`test_graph_store.py` (real FalkorDB, fake LLM and embedder):

```python
async def test_ingest_returns_episode_and_edges(store):
    out = await store.ingest(G, body(version_id='v1', content='- User prefers small commits'))
    assert out.episode_id and out.edges
    assert all(out.episode_id in e.episodes for e in out.edges)

async def test_retry_with_same_version_replaces_episode(store):
    a = await store.ingest(G, body(version_id='v1'))
    b = await store.ingest(G, body(version_id='v1'))
    assert await episode_names(G) == ['v1']          # one episode, not two
    assert a.episode_id != b.episode_id

async def test_previous_episode_is_only_context(store, spy_add_episode):
    await store.ingest(G, body(version_id='v2', previous_episode_id='E1'))
    assert spy_add_episode.kwargs['previous_episode_uuids'] == ['E1']
    await store.ingest(G, body(version_id='v3', previous_episode_id=None))
    assert spy_add_episode.kwargs['previous_episode_uuids'] == []

async def test_remove_partitions_edges(store):
    a = await store.ingest(G, body(version_id='a1'))   # canned so a1 and b1 share one edge
    b = await store.ingest(G, body(version_id='b1'))
    out = await store.remove(G, a.episode_id)
    assert shared_edge in [u.uuid for u in out.updated_edges]
    assert only_a_edge in out.deleted_edges
```

`test_routes.py` (fake store):
- `test_ingest_too_large`: content of `max_episode_bytes + 1` bytes gives 413
  `episode_too_large`.
- `test_ingest_upstream_failure`: the store raises a non-validation exception → 502
  `upstream_failed`.
- `test_remove_unknown`: the store raises `NodeNotFoundError` → 404 `episode_not_found`.

- [ ] **Step 2: Run to verify they fail**

Run: `loom job run -d "graphiti tests" -- make test-graphiti` → FAIL.

- [ ] **Step 3: Implement** per the Interfaces block.

- [ ] **Step 4: Run to verify they pass**

Run: `loom job run -d "graphiti tests" -- make test-graphiti` → PASS.

- [ ] **Step 5: Commit**

```bash
git commit -m "[ADEVT-88] Graphiti service: ingest and remove episodes" -- graphiti
```

(Stage the new files with `git add graphiti/app graphiti/tests` first.)

### Task 3: The Anthropic route check (run by the session, not an implementer)

This gate needs the owner's Anthropic API key and the spike's private memory files, so the
controlling session runs it. Nothing from it is committed except a short results note.

- [ ] **Step 1:** Ask the owner to put an Anthropic API key in
  `/tmp/adevt88-spike/.anthropic-key` with mode `600`. Never print it.
- [ ] **Step 2:** Build the service image's `runtime` stage, and run it with
  `FalkorDB` and the spike's Ollama container (`adevt88-spike-ollama`, which has
  `nomic-embed-text`). Settings: `LLM_PROVIDER=anthropic`, and `LLM_API_KEY` read from
  the file into the container's environment.
- [ ] **Step 3:** Adapt `/tmp/adevt88-spike/scripts/spike.py` to call
  `POST /groups/{group}/episodes` in place of graphiti-core. Replay the same 12 episodes
  in the same order. Use a fresh group.
- [ ] **Step 4:** Record the results. The bar (spec §13):
  - all 12 episodes return 200;
  - `loom-job-locks.md` v2 returns an edge with `expired_at` set whose fact is v1's
    "not pushed";
  - v3 (identical content) returns no edge with `expired_at` set;
  - the cost (from the Anthropic console, or from usage the service logs) is under $0.50.
- [ ] **Step 5: Effort.** If the Messages API accepts an effort setting for
  `claude-haiku-5-5` together with a forced tool call (check with one direct call),
  add a thin `AnthropicClient` subclass in `graphiti/app/clients.py` that sends `low`.
  Re-run steps 3-4 with it, and keep it only if the bar still passes. That change goes
  through Task 2's tests and a commit.
- [ ] **Step 6: On a miss, stop.** Report the numbers to the owner and wait. Don't start
  Stage 2.
- [ ] **Step 7:** Post the numbers as a comment on ADEVT-88. Comment only; change no
  other field of the item.

### Task 4: Draft route

**Files:**
- Create: `graphiti/app/drafts.py`, `graphiti/tests/test_drafts.py`
- Modify: `graphiti/app/instructions.py` (`DRAFT_SYSTEM_PROMPT`), `graphiti/app/main.py`,
  `graphiti/tests/test_routes.py`

**Interfaces:**
- Consumes: `build_llm` (Task 2).
- Produces:
  - `POST /proposals/draft` with body
    `DraftBody{files: list[{path, content}], issues: list[{kind: 'invalid'|'duplicate', facts: list[{fact, replaced_by: list[str]}]}]}`.
  - It answers `200 DraftOut{files: list[{path, content}], reason: str}`, or `502` on an
    LLM failure.
  - `async draft_proposal(llm: LLMClient, body: DraftBody) -> DraftOut`.

**The call:** `llm.generate_response(messages, response_model=DraftOut)` with:
- `DRAFT_SYSTEM_PROMPT`: make the smallest edit that removes or corrects each listed
  fact, keep the YAML frontmatter and its `name`, keep the file's voice, and return
  `files` empty when nothing should change;
- a user message listing each file (path and full content) and each issue (kind, fact,
  replaced by).

The service does no Weaver-side validation; Go validates (Task 13).

- [ ] **Step 1: Write the failing tests**

- `test_draft_passes_files_and_issues`: a `FakeLLM` returning
  `{'files': [{'path': 'a.md', 'content': 'x'}], 'reason': 'r'}`. Assert the route
  returns it, and the user message contains `a.md`, the fact text and the replaced-by
  text.
- `test_draft_empty_files_allowed`: the LLM returns `files: []` → 200 with `files: []`.
- `test_draft_llm_failure`: the LLM raises → 502 `upstream_failed`.

- [ ] **Step 2: Run** `make test-graphiti` (through loom) → FAIL.
- [ ] **Step 3: Implement** per the Interfaces block.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit**

```bash
git commit -m "[ADEVT-88] Graphiti service: draft curation proposals" -- graphiti
```

---

## Stage 2: Ingestion in Go

### Task 5: Migration, model types and config

**Files:**
- Create: `api/internal/database/migrations/000076_memory_graph.up.sql` and
  `.down.sql` (from `nix develop -c make migrate-new name=memory_graph`),
  `api/internal/model/memory_graph.go`, `api/internal/config/graphiti.go`,
  `api/internal/config/graphiti_test.go`
- Modify: `api/internal/model/system_setting.go` (add
  `SettingGraphitiAvailable = "graphiti_available"` beside `SettingOllamaAvailable`)

**Interfaces:**
- Produces, in package `config`:

```go
type Graphiti struct {
    URL, Token       string        // URL without trailing slash
    IngestInterval   time.Duration // GRAPHITI_INGEST_INTERVAL, default 10s
    CurateInterval   time.Duration // GRAPHITI_CURATE_INTERVAL, default 60s
    CurationDebounce time.Duration // GRAPHITI_CURATION_DEBOUNCE, default 2m
}
func LoadGraphiti(getenv func(string) string) (*Graphiti, error)
// nil, nil when GRAPHITI_URL and GRAPHITI_TOKEN are both unset; an error for a partial set or an unparsable duration
```

- Produces, in package `model`: all of the following.

```go
const (
    MemoryGraphPending, MemoryGraphIngested, MemoryGraphFailed, MemoryGraphSkipped = "pending", "ingested", "failed", "skipped"
    MemorySkipSupersededByDelete, MemorySkipTooLarge, MemorySkipCuration = "superseded_by_delete", "too_large", "curation"
    MemoryProposalOpen, MemoryProposalAccepted, MemoryProposalRejected, MemoryProposalSuperseded = "open", "accepted", "rejected", "superseded"
)
var ErrMemoryGraphGenerationChanged = errors.New("memory graph generation changed")

type MemoryGraphCandidate struct { VersionID, RepoID, FileID uuid.UUID; Version int; Author string; Deleted, FileDeleted bool; LatestTombstone int } // LatestTombstone 0 when none
type MemoryGraphStateInsert struct { VersionID, RepoID, FileID uuid.UUID; State, SkipReason string }
type MemoryGraphPending struct { VersionID, FileID uuid.UUID; Version int; Deleted bool; Attempts int; NextAttemptAt *time.Time }
type MemoryGraphIngestInput struct { VersionID, RepoID, FileID uuid.UUID; Path, Content, Author string; Agent, LoomSession *string; CreatedAt time.Time; PreviousEpisodeID *string }
type MemoryEpisodeRef struct { EpisodeID string; VersionID, FileID uuid.UUID }
type MemoryFactUpsert struct { ID uuid.UUID; Fact, Relation string; SourceEntityID, TargetEntityID uuid.UUID; SourceEntity, TargetEntity string; ValidAt, InvalidAt *time.Time; InvalidatedBy *uuid.UUID; Sources []uuid.UUID }
type MemoryGraphIngestApply struct { RepoID uuid.UUID; Generation int64; VersionID uuid.UUID; EpisodeID string; Facts []MemoryFactUpsert; CurationDueAt *time.Time }
type MemoryGraphRemovalApply struct { RepoID uuid.UUID; Generation int64; TombstoneID uuid.UUID; RemovedVersionIDs []uuid.UUID }
type MemoryGraphRepoStatus struct { CaughtUp bool; Total, Done, Failed, OpenProposals int }
type MemoryFactVersion struct { ID, FileID uuid.UUID; Path string; Version int; Live bool } // Live: file live and Version > its latest tombstone
type MemoryFactFileState struct { VersionID uuid.UUID; Version int; State, SkipReason string; LastError *string }
type MemoryFactFile struct { FileID uuid.UUID; Path string; CurrentVersionID uuid.UUID; LatestIngested *MemoryFactVersion; Newest *MemoryFactFileState }
type MemoryFactRow struct { ID uuid.UUID; Fact string; SourceEntityID, TargetEntityID uuid.UUID; InvalidatedBy *uuid.UUID; Sources []uuid.UUID }
type MemoryResolvedPair struct { FactID, FileID uuid.UUID; CurationVersion int }
type MemoryFactGraph struct { Files []MemoryFactFile; Facts []MemoryFactRow; Versions map[uuid.UUID]MemoryFactVersion; Resolved []MemoryResolvedPair }
type MemoryProposalFile struct { Path string; FileID, BaseVersionID uuid.UUID; BaseVersion int; ProposedContent string; ResultVersionID *uuid.UUID }
type MemoryProposal struct { ID, RepoID uuid.UUID; Status, Reason string; IssueKeys []string; FactIDs []uuid.UUID; CreatedAt time.Time; Files []MemoryProposalFile }
type MemoryCurationFile struct { Path string; BaseVersionID uuid.UUID; Content, ContentHash string }
type MemoryCurationWrite struct { RepoID, ProposalID, UserID uuid.UUID; Files []MemoryCurationFile }
```

**The up migration:**

`memory_graph_repos`:
- `source_repository_id UUID PRIMARY KEY REFERENCES source_repositories(id) ON DELETE CASCADE`
- `generation BIGINT NOT NULL DEFAULT 0`
- `rebuild_requested_at`, `caught_up_at`, `curation_due_at`, `lease_until` (each
  `TIMESTAMPTZ`)
- `updated_at TIMESTAMPTZ NOT NULL DEFAULT now()`

`memory_graph_versions`:
- `version_id UUID PRIMARY KEY REFERENCES memory_file_versions(id) ON DELETE CASCADE`
- `source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE`
- `memory_file_id UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE`
- `state TEXT NOT NULL CHECK (state IN ('pending','ingested','failed','skipped'))`
- `skip_reason TEXT CHECK (skip_reason IN ('superseded_by_delete','too_large','curation'))`
- `episode_id TEXT`
- `attempts INT NOT NULL DEFAULT 0`
- `next_attempt_at TIMESTAMPTZ`, `last_error TEXT`, `ingested_at TIMESTAMPTZ`
- `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`
- `UNIQUE (source_repository_id, episode_id)`
- An index on `(source_repository_id, state)`.

`memory_facts`:
- `id UUID PRIMARY KEY`
- `source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE`
- `fact TEXT NOT NULL`, `relation TEXT NOT NULL`
- `source_entity_id UUID NOT NULL`, `source_entity TEXT NOT NULL`
- `target_entity_id UUID NOT NULL`, `target_entity TEXT NOT NULL`
- `valid_at TIMESTAMPTZ`, `invalid_at TIMESTAMPTZ`
- `invalidated_by_version_id UUID REFERENCES memory_file_versions(id) ON DELETE SET NULL`
- `created_at`, `updated_at` (`TIMESTAMPTZ NOT NULL DEFAULT now()`)
- An index on `source_repository_id`.

`memory_fact_sources`:
- `fact_id UUID REFERENCES memory_facts(id) ON DELETE CASCADE`
- `version_id UUID REFERENCES memory_file_versions(id) ON DELETE CASCADE`
- `PRIMARY KEY (fact_id, version_id)`
- An index on `version_id`.

`memory_proposals`:
- `id UUID PRIMARY KEY` (UUIDv7, set by Go)
- `source_repository_id UUID NOT NULL REFERENCES source_repositories(id) ON DELETE CASCADE`
- `status TEXT NOT NULL CHECK (status IN ('open','accepted','rejected','superseded'))`
- `reason TEXT NOT NULL`
- `issue_keys TEXT[] NOT NULL`, `fact_ids UUID[] NOT NULL`
- `decided_by UUID REFERENCES users(id) ON DELETE SET NULL`, `decided_at TIMESTAMPTZ`
- `created_at TIMESTAMPTZ NOT NULL DEFAULT now()`
- An index on `(source_repository_id, status)`.

`memory_proposal_files`:
- `proposal_id UUID REFERENCES memory_proposals(id) ON DELETE CASCADE`
- `path TEXT NOT NULL`
- `memory_file_id UUID NOT NULL REFERENCES memory_files(id) ON DELETE CASCADE`
- `base_version_id UUID NOT NULL REFERENCES memory_file_versions(id)`
- `proposed_content TEXT NOT NULL`
- `result_version_id UUID REFERENCES memory_file_versions(id)`
- `PRIMARY KEY (proposal_id, path)`

The down migration drops them in reverse order.

- [ ] **Step 1: Write the failing tests**

```go
func TestLoadGraphiti_Unset(t *testing.T)        { g, err := LoadGraphiti(env(nil)); require.NoError(t, err); assert.Nil(t, g) }
func TestLoadGraphiti_Defaults(t *testing.T) {
    g, err := LoadGraphiti(env(map[string]string{"GRAPHITI_URL": "http://graphiti:8000/", "GRAPHITI_TOKEN": "t"}))
    require.NoError(t, err)
    assert.Equal(t, Graphiti{URL: "http://graphiti:8000", Token: "t", IngestInterval: 10 * time.Second,
        CurateInterval: 60 * time.Second, CurationDebounce: 2 * time.Minute}, *g)
}
func TestLoadGraphiti_PartialSet(t *testing.T)   { /* URL without token, and token without URL: both error */ }
func TestLoadGraphiti_BadDuration(t *testing.T)  { /* GRAPHITI_INGEST_INTERVAL=soon: error */ }
```

Use whatever assertion style `api/internal/config/loom_test.go` uses. If it uses no
testify, use plain `if` checks.

- [ ] **Step 2: Run** `nix develop -c bash -c 'cd api && go test ./internal/config/ -run TestLoadGraphiti -race'` (through loom) → FAIL.
- [ ] **Step 3: Implement** `LoadGraphiti` and the model file, run `make migrate-new`, and
  write both SQL files.
- [ ] **Step 4: Run** the config tests → PASS. Then run
  `loom job run -d "api tests" -- nix develop -c make test-api` → PASS. This also checks
  that the migration embeds and the package builds.
- [ ] **Step 5: Commit**

```bash
git add api/internal/database/migrations/000076_memory_graph.*.sql api/internal/model/memory_graph.go api/internal/config/graphiti*.go
git commit -m "[ADEVT-88] Memory graph tables, model types and GRAPHITI_* config" -- api/internal/database/migrations api/internal/model api/internal/config
```

### Task 6: Go client for the service

**Files:**
- Create: `api/internal/graphiti/client.go`, `api/internal/graphiti/client_test.go`

**Interfaces:**
- Consumes: the service JSON from Tasks 1, 2 and 4.
- Produces, in package `graphiti` (model the file on `api/internal/loom/client.go`):

```go
const (DefaultTimeout = 15 * time.Second; IngestTimeout = 10 * time.Minute; DraftTimeout = 5 * time.Minute)
var (ErrUnavailable = errors.New("graphiti is unavailable")       // dial failure, timeout, 5xx
     ErrTooLarge = errors.New("episode too large")                // 413
     ErrEpisodeNotFound = errors.New("graphiti has no such episode")) // 404 on remove
type RejectedError struct{ Status int; Key string }               // other 4xx; Error() includes both
type Health struct{ OK, FalkorDB, Embedder, LLM bool }            // json: ok, falkordb, embedder, llm
type Entity struct{ UUID, Name string }
type Edge struct{ UUID, Fact, Name string; Source, Target Entity; ValidAt, InvalidAt, ExpiredAt *time.Time; Episodes []string }
type IngestRequest struct{ VersionID, Path, Content, Author string; Agent, LoomSession *string; ReferenceTime time.Time; PreviousEpisodeID *string }
type IngestResult struct{ EpisodeID string; Edges []Edge }
type UpdatedEdge struct{ UUID string; Episodes []string }
type RemoveResult struct{ DeletedEdges []string; UpdatedEdges []UpdatedEdge }
type DraftFile struct{ Path, Content string }
type DraftFact struct{ Fact string; ReplacedBy []string }
type DraftIssue struct{ Kind string; Facts []DraftFact }
type DraftRequest struct{ Files []DraftFile; Issues []DraftIssue }
type DraftResult struct{ Files []DraftFile; Reason string }
func New(baseURL, token string) *Client
func (c *Client) Health(ctx context.Context) (Health, error)
func (c *Client) Ingest(ctx context.Context, group string, req IngestRequest) (*IngestResult, error)
func (c *Client) RemoveEpisode(ctx context.Context, group, episodeID string) (*RemoveResult, error)
func (c *Client) ListGroups(ctx context.Context) ([]string, error)
func (c *Client) DropGroup(ctx context.Context, group string) error
func (c *Client) Draft(ctx context.Context, req DraftRequest) (*DraftResult, error)
func GroupID(repoID uuid.UUID) string                 // "repo_" + 32 lowercase hex, no dashes
func RepoIDFromGroup(group string) (uuid.UUID, bool)  // inverse; false for anything else
```

JSON tags are snake_case and match the Python models exactly (for example
`previous_episode_id`, `expired_at`, `deleted_edges`). Every call sends
`Authorization: Bearer <token>`.

- [ ] **Step 1: Write the failing tests** (`httptest.Server`)

- `TestGroupID_RoundTrip`: `GroupID(id)` matches `^repo_[0-9a-f]{32}$`, and
  `RepoIDFromGroup` returns `id, true`. `RepoIDFromGroup("other")` returns false.
- `TestIngest_SendsBodyAndToken`: assert the method, the path
  `/groups/repo_…/episodes`, the bearer header and the JSON keys. Decode a canned
  response with one edge that has `expired_at`.
- `TestIngest_StatusMapping`: 413 → `ErrTooLarge`; 502 and 503 → `ErrUnavailable`; 400
  `{"error":"invalid_request"}` → `*RejectedError{Status:400, Key:"invalid_request"}`; a
  closed server → `ErrUnavailable`.
- `TestRemoveEpisode_NotFound`: 404 → `ErrEpisodeNotFound`.
- `TestDraft_RoundTrip`, `TestListGroups`, `TestDropGroup_204`, and
  `TestHealth_ParsesFlags`.

- [ ] **Step 2: Run** `cd api && go test ./internal/graphiti/ -race` (through loom and nix) → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS, with coverage at 80% or more.
- [ ] **Step 5: Commit**

```bash
git add api/internal/graphiti
git commit -m "[ADEVT-88] Go client for the Graphiti service" -- api/internal/graphiti
```

### Task 7: The queue repository

**Files:**
- Create: `api/internal/repository/memory_graph.go`,
  `api/internal/repository/memory_graph_test.go`

**Interfaces:**
- Consumes: the model types (Task 5).
- Produces: `NewMemoryGraphRepository(db *sql.DB) *MemoryGraphRepository`, with these
  methods. Service interfaces in later tasks name subsets of them.

```go
ListUndiscovered(ctx context.Context, limit int) ([]model.MemoryGraphCandidate, error)
InsertStates(ctx context.Context, states []model.MemoryGraphStateInsert) error
ReposWithPending(ctx context.Context) ([]uuid.UUID, error)
ClaimRepo(ctx context.Context, repoID uuid.UUID, until time.Time) (generation int64, ok bool, err error)
ReleaseRepo(ctx context.Context, repoID uuid.UUID) error
ListPending(ctx context.Context, repoID uuid.UUID) ([]model.MemoryGraphPending, error)
IngestInput(ctx context.Context, versionID uuid.UUID) (*model.MemoryGraphIngestInput, error)
EpisodeVersions(ctx context.Context, repoID uuid.UUID, episodeIDs []string) ([]model.MemoryEpisodeRef, error)
FileHasOpenProposal(ctx context.Context, repoID, fileID uuid.UUID) (bool, error)
ApplyIngest(ctx context.Context, a model.MemoryGraphIngestApply) error
MarkRetry(ctx context.Context, versionID uuid.UUID, attempts int, next time.Time, lastErr string) error
MarkFailed(ctx context.Context, versionID uuid.UUID, attempts int, lastErr string) error
MarkSkipped(ctx context.Context, versionID uuid.UUID, reason string) error
IngestedEpisodesBefore(ctx context.Context, fileID uuid.UUID, version int) ([]model.MemoryEpisodeRef, error)
ApplyRemoval(ctx context.Context, a model.MemoryGraphRemovalApply) error
MarkCaughtUp(ctx context.Context, now time.Time) error
RebuildRequests(ctx context.Context) ([]uuid.UUID, error)
ResetRepo(ctx context.Context, repoID uuid.UUID) error
LiveRepoIDs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error)
ForgetRepo(ctx context.Context, repoID uuid.UUID) error
```

**Each method's SQL**, by what it must guarantee:

| Method | Guarantee |
|---|---|
| `ListUndiscovered` | Versions with no `memory_graph_versions` row, joined to `memory_files` and `source_repositories` with `sr.deleted_at IS NULL`, ordered by `v.id`. `FileDeleted` = `f.deleted_at IS NOT NULL`. `LatestTombstone` = the file's highest `version` with `deleted`, or 0. |
| `InsertStates` | Uses `ON CONFLICT (version_id) DO NOTHING`. Also inserts `memory_graph_repos` rows for the repositories involved, `ON CONFLICT DO NOTHING`. |
| `ReposWithPending` | Distinct repositories with a `pending` row and a live repository, ordered by ID. |
| `ClaimRepo` | One `UPDATE memory_graph_repos SET lease_until = $2 WHERE source_repository_id = $1 AND (lease_until IS NULL OR lease_until < now()) RETURNING generation`. No row means `ok=false`. |
| `ReleaseRepo` | Sets `lease_until = NULL`. |
| `ListPending` | `state='pending'` rows of the repository, ordered by `version_id`, with the version's `deleted` and `version`. |
| `IngestInput` | `PreviousEpisodeID` is the `episode_id` of the same file's highest `version` below this one with `state='ingested'` and `episode_id IS NOT NULL`. |
| `ApplyIngest` | One transaction, below. |
| `MarkRetry`, `MarkFailed`, `MarkSkipped` | Set `attempts`, `next_attempt_at`, `last_error`, `state` and `skip_reason` as named. |
| `IngestedEpisodesBefore` | Rows of the file with `version < $2`, `state='ingested'` and `episode_id IS NOT NULL`, ordered by version. |
| `ApplyRemoval` | One transaction, below. |
| `MarkCaughtUp` | Sets `caught_up_at = $1` where `caught_up_at IS NULL AND rebuild_requested_at IS NULL` and the repository has no `pending` row. |
| `RebuildRequests` | Repositories with `rebuild_requested_at IS NOT NULL`. |
| `ResetRepo` | One transaction: delete the repository's `memory_facts` (sources cascade); delete its `memory_graph_versions`; set its `open` proposals to `superseded`; set `caught_up_at`, `rebuild_requested_at` and `curation_due_at` to NULL. `generation` is untouched (`RequestRebuild` already bumped it). |
| `LiveRepoIDs` | `id = ANY($1) AND deleted_at IS NULL`. |
| `ForgetRepo` | `ResetRepo`'s deletes, then deletes the `memory_graph_repos` row. Proposals stay as history; open ones become `superseded`. |

**`ApplyIngest`:** one transaction.
1. `SELECT generation … FOR UPDATE`. If it differs from `a.Generation`, return
   `model.ErrMemoryGraphGenerationChanged`.
2. Upsert each fact with
   `ON CONFLICT (id) DO UPDATE SET fact, relation, entities, valid_at, invalid_at, updated_at = now(), invalidated_by_version_id = COALESCE(memory_facts.invalidated_by_version_id, EXCLUDED.invalidated_by_version_id)`.
3. For each fact: `DELETE FROM memory_fact_sources WHERE fact_id = $1`, then insert its
   sources.
4. Set the version to `state='ingested'`, with `episode_id`, `ingested_at = now()`,
   `last_error = NULL` and `next_attempt_at = NULL`.
5. If `CurationDueAt` isn't nil, set `curation_due_at` to it.

**`ApplyRemoval`:** one transaction.
1. The same generation check.
2. `DELETE FROM memory_fact_sources WHERE version_id = ANY($removed)`.
3. Delete the repository's facts left with no source row.
4. Set `episode_id = NULL` on the removed versions.
5. Set the tombstone to `state='ingested'`.

- [ ] **Step 1: Write the failing tests** (query-text pins, as `memory_test.go` does)

- `TestMemoryGraphQueries_DiscoveryFiltersDeletedRepos`: the discovery query contains
  `deleted_at IS NULL` on `source_repositories`, and `NOT EXISTS` against
  `memory_graph_versions`.
- `TestMemoryGraphQueries_ClaimHonoursExpiredLease`: the claim query contains
  `lease_until IS NULL OR lease_until < now()` and `RETURNING generation`.
- `TestMemoryGraphQueries_ApplyChecksGenerationForUpdate`: the generation query ends in
  `FOR UPDATE`.
- `TestMemoryGraphQueries_UpsertKeepsFirstInvalidator`: the upsert contains
  `COALESCE(memory_facts.invalidated_by_version_id, EXCLUDED.invalidated_by_version_id)`.
- `TestMemoryGraphQueries_PreviousEpisodeSkipsRemoved`: the previous-episode query has
  `episode_id IS NOT NULL` and `state = 'ingested'`.
- `TestMemoryGraphQueries_RemovalDeletesOrphanFacts`: the orphan delete uses
  `NOT EXISTS (SELECT 1 FROM memory_fact_sources`.
- `TestMemoryGraphQueries_CaughtUpNeedsNoPending`: the caught-up update excludes
  repositories with a pending row.

- [ ] **Step 2: Run** `cd api && go test ./internal/repository/ -run TestMemoryGraph -race` → FAIL.
- [ ] **Step 3: Implement**, with the queries as package-level `var`s or `const`s the
  tests can read.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/repository/memory_graph*.go
git commit -m "[ADEVT-88] Memory graph queue and facts-copy repository" -- api/internal/repository
```

### Task 8: `MemoryGraphService.Ingest`: discovery, picking, ingesting

**Files:**
- Create: `api/internal/service/memory_graph.go`,
  `api/internal/service/memory_graph_test.go`

**Interfaces:**
- Consumes: `graphiti.*` (Task 6), and the repository methods (Task 7) through the
  interface below.
- Produces:

```go
type GraphitiClient interface {
    Health(ctx context.Context) (graphiti.Health, error)
    Ingest(ctx context.Context, group string, req graphiti.IngestRequest) (*graphiti.IngestResult, error)
    RemoveEpisode(ctx context.Context, group, episodeID string) (*graphiti.RemoveResult, error)
    ListGroups(ctx context.Context) ([]string, error)
    DropGroup(ctx context.Context, group string) error
    Draft(ctx context.Context, req graphiti.DraftRequest) (*graphiti.DraftResult, error)
}
type MemoryGraphStore interface { /* Task 7's methods from ListUndiscovered through ForgetRepo */ }
type MemoryGraphDeps struct { Store MemoryGraphStore; Graph GraphitiClient; CurationDebounce time.Duration; Now func() time.Time }
func NewMemoryGraphService(d MemoryGraphDeps) *MemoryGraphService // Now defaults to time.Now().UTC
func (s *MemoryGraphService) Ingest(ctx context.Context) error   // the memory.ingest Fn
const (memoryIngestBudget = 2 * time.Minute; memoryGraphLease = 15 * time.Minute; memoryDiscoverBatch = 500)
// pure helpers, tested directly:
func classifyCandidate(c model.MemoryGraphCandidate) (state, skipReason string)
func pickNext(pending []model.MemoryGraphPending, now time.Time) *model.MemoryGraphPending
func retryDelay(attempts int) (delay time.Duration, giveUp bool) // 1→1m 2→5m 3→30m 4→2h 5→giveUp
func factsFromIngest(versionID uuid.UUID, edges []graphiti.Edge, eps map[string]model.MemoryEpisodeRef) []model.MemoryFactUpsert
func ingestTriggersCuration(fileID uuid.UUID, facts []model.MemoryFactUpsert, versionFile map[uuid.UUID]uuid.UUID, hasOpenProposal bool) bool
```

**`Ingest` runs in this order:**
1. `Graph.Health`. On an error or `!OK`, return nil and touch nothing.
2. `handleRebuilds` and `sweepOrphansIfDue`, both from Task 9. Leave them as no-op stubs
   in this task.
3. **Discovery:** loop `ListUndiscovered(memoryDiscoverBatch)` →
   `classifyCandidate` → `InsertStates`, until a batch is short or the budget is spent.
4. **Round-robin:** each round, take `ReposWithPending`. For each repository:
   1. `ClaimRepo(now + memoryGraphLease)`. Skip the repository when `!ok`.
   2. `ListPending`, then `pickNext`.
   3. For a tombstone, call `processTombstone` (Task 9; a stub here). Otherwise call
      `ingestOne`.
   4. `ReleaseRepo`.

   Repeat rounds until the budget is spent or a round makes no progress.
5. `MarkCaughtUp(now)`.

**`ingestOne`:**
1. `IngestInput` → `Graph.Ingest(GroupID(repo), …)`.
2. On an error:
   - `ErrTooLarge` → `MarkSkipped(too_large)`;
   - anything else (`ErrUnavailable`, `*RejectedError`, other) → `attempts+1`, then
     `retryDelay`. `giveUp` → `MarkFailed`; otherwise
     `MarkRetry(now + delay, err.Error())`.
3. On success:
   - `EpisodeVersions(repo, every episode UUID in the edges)`, plus
     `res.EpisodeID → this version`;
   - `factsFromIngest`;
   - `FileHasOpenProposal`;
   - `ingestTriggersCuration`;
   - `ApplyIngest`, with `CurationDueAt = now + CurationDebounce` when triggered.

   `ErrMemoryGraphGenerationChanged` is logged at info and dropped.

**The rules of the pure helpers:**

- **`classifyCandidate`**, first match wins:
  1. `Deleted` → `pending`.
  2. `FileDeleted` or `Version < LatestTombstone` → `skipped`/`superseded_by_delete`.
  3. `Author == curation` → `skipped`/`curation`.
  4. Otherwise `pending`.
- **`pickNext`:** in `VersionID` order, only each file's lowest-`Version` pending row is
  a candidate. It's eligible when `NextAttemptAt` is nil or not after `now`. Return the
  first eligible one, or nil.
- **`factsFromIngest`**, for each edge:
  - Sources are its episodes mapped through `eps`, deduplicated. Unknown episodes are
    dropped, and an edge with no known source is skipped.
  - Edge and entity UUIDs that don't parse are skipped.
  - `InvalidatedBy = &versionID` only when `ExpiredAt != nil` and `versionID` is not
    among the sources (the Global Constraints refinement).
- **`ingestTriggersCuration`** is true when any of these holds:
  - some fact has `InvalidatedBy` set;
  - some fact's sources span two or more files (`versionFile` maps version →
    file);
  - `hasOpenProposal`.

- [ ] **Step 1: Write the failing tests**

```go
func TestClassifyCandidate(t *testing.T) { // table
    // tombstone (any author) → pending; file now deleted → skipped/superseded_by_delete;
    // Version 2 < LatestTombstone 3 → skipped/superseded_by_delete; curation → skipped/curation;
    // claude and human after the last tombstone → pending
}
func TestPickNext_PerFileOrderAndBackoff(t *testing.T) {
    // file A: v1 pending with NextAttemptAt in the future, v2 pending → A yields nothing;
    // file B: v1 pending, due → returns B v1; once A v1's backoff has passed → A v1 comes first by ID order
}
func TestRetryDelay(t *testing.T) { /* 1→1m, 2→5m, 3→30m, 4→2h, 5→giveUp */ }
func TestFactsFromIngest_SameVersionInvalidationIgnored(t *testing.T) {
    // ExpiredAt set, episodes [thisEp] → InvalidatedBy nil
    // ExpiredAt set, episodes [otherEp(v0), thisEp] → InvalidatedBy nil (this version supports it)
    // ExpiredAt set, episodes [otherEp(v0)] → InvalidatedBy == this version
}
func TestFactsFromIngest_UnknownEpisodesDropped(t *testing.T) { /* episodes all unknown → no facts; mixed → known only */ }
func TestIngestTriggersCuration(t *testing.T) { /* invalidation → true; sources in two files → true; open proposal → true; else false */ }
func TestIngest_HealthDownTouchesNothing(t *testing.T)    { /* mock store records zero calls */ }
func TestIngest_DiscoversThenIngestsWithPreviousEpisode(t *testing.T) {
    // assert IngestRequest.PreviousEpisodeID is IngestInput's, ReferenceTime == CreatedAt (UTC), and that ApplyIngest got the episode ID
}
func TestIngest_TooLargeSkipped(t *testing.T)
func TestIngest_RejectedRetriesThenFails(t *testing.T) { /* attempts 4 → MarkFailed on the 5th; 1 → MarkRetry at now+1m */ }
func TestIngest_GenerationChangedDropped(t *testing.T)  { /* ApplyIngest returns the sentinel → Ingest returns nil */ }
func TestIngest_RoundRobin(t *testing.T) { /* repos R1 (3 pending) and R2 (1 pending): order of Ingest calls R1,R2,R1,R1 */ }
func TestIngest_ClaimRefusedSkipsRepo(t *testing.T)
func TestIngest_CurationDueSet(t *testing.T) { /* triggered → CurationDueAt = now + debounce */ }
```

- [ ] **Step 2: Run** `cd api && go test ./internal/service/ -run 'TestClassify|TestPickNext|TestRetryDelay|TestFactsFromIngest|TestIngest' -race` → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit**

```bash
git add api/internal/service/memory_graph*.go
git commit -m "[ADEVT-88] memory.ingest: discover, order and ingest memory versions" -- api/internal/service
```

### Task 9: Tombstones, rebuilds, orphan sweep, and the wiring

**Files:**
- Create: `api/internal/service/memory_graph_maintenance.go`,
  `api/internal/service/memory_graph_maintenance_test.go`
- Modify:
  - `api/cmd/worker/main.go`: after the Loom block, load `config.LoadGraphiti` (fatal
    on error) and register `memory.ingest` at `cfg.IngestInterval`.
  - `api/cmd/server/main.go`: load `config.LoadGraphiti` (fatal on error). When it's
    set, start a probe goroutine beside the Ollama probe (lines 452-473). Every 60 s it
    writes `json.Marshal(health.OK)` under `model.SettingGraphitiAvailable`.

**Interfaces:**
- Consumes: Tasks 6-8.
- Produces, on `MemoryGraphService`:

```go
func (s *MemoryGraphService) handleRebuilds(ctx context.Context) error
func (s *MemoryGraphService) sweepOrphansIfDue(ctx context.Context) error
func (s *MemoryGraphService) processTombstone(ctx context.Context, repoID uuid.UUID, generation int64, p model.MemoryGraphPending) error
const memoryOrphanSweepEvery = time.Hour
```

**`processTombstone`:**
1. `IngestedEpisodesBefore(p.FileID, p.Version)`.
2. `RemoveEpisode` on each, oldest first. `ErrEpisodeNotFound` counts as removed. Any
   other error goes through the retry rules (`MarkRetry`/`MarkFailed`) on the tombstone,
   which stops it here.
3. `ApplyRemoval` with the removed versions' IDs.

**`handleRebuilds`:** for each of `RebuildRequests`:
1. `ClaimRepo`; skip when `!ok`.
2. `DropGroup(GroupID(repo))`. On an error, release and leave the request for the next
   run.
3. `ResetRepo`, then `ReleaseRepo`.

**`sweepOrphansIfDue`:** runs when `lastSweep` is zero, or `memoryOrphanSweepEvery` has
passed since. `lastSweep` is a field on the service; the scheduler runs one task's
`Fn` sequentially, so it needs no lock.
1. `ListGroups` → `RepoIDFromGroup` (skip names that don't parse).
2. `LiveRepoIDs`.
3. For each repository that isn't live: `DropGroup`, then `ForgetRepo`.

- [ ] **Step 1: Write the failing tests**

- `TestProcessTombstone_RemovesOlderEpisodesThenApplies`: removes E1 and E2 in order.
  `ApplyRemoval.RemovedVersionIDs` is `[v1, v2]`, with the tombstone ID.
- `TestProcessTombstone_NotFoundCountsAsRemoved`.
- `TestProcessTombstone_UnavailableRetries`: `MarkRetry` on the tombstone;
  `ApplyRemoval` is not called.
- `TestHandleRebuilds_DropsGroupThenResets`, and
  `TestHandleRebuilds_DropFailureKeepsRequest` (`ResetRepo` not called).
- `TestSweepOrphans_DropsDeletedAndMissingRepos`. Groups for a live repository, a
  soft-deleted one and a missing one: only the latter two are dropped and forgotten. A
  second call within the hour does nothing.

- [ ] **Step 2: Run** the service tests → FAIL.
- [ ] **Step 3: Implement**, and replace Task 8's stubs.
- [ ] **Step 4: Run** `loom job run -d "api tests" -- nix develop -c make test-api` → PASS.
  `cmd/worker` and `cmd/server` must build.
- [ ] **Step 5: Commit**

```bash
git add api/internal/service/memory_graph_maintenance*.go
git commit -m "[ADEVT-88] Tombstones, rebuilds and orphan sweep; wire memory.ingest and the probe" -- api/internal/service api/cmd
```

---

## Stage 3: Facts on the audit page

### Task 10: The fact view, facts routes and status

**Files:**
- Create: `api/internal/service/memory_facts.go`,
  `api/internal/service/memory_facts_test.go`,
  `api/internal/handler/memory_graph.go`, `api/internal/handler/memory_graph_test.go`
- Modify:
  - `api/internal/repository/memory_graph.go`: `RequestRebuild`, `RetryFailed`,
    `RepoStatus`, `FactGraph`, with query pins;
  - `api/internal/service/memory.go`: new deps and `MemorySet` fields;
  - `api/internal/handler/memory.go`: new `MemoryServicer` methods, and the list
    response fields;
  - `api/internal/handler/memory_test.go`: the mock gains the new methods;
  - `api/cmd/server/main.go`: deps and routes;
  - `web/src/i18n/*.json`: `errors.memory_facts_disabled`.

**Interfaces:**
- Consumes: Task 5's types; the repository (Task 7).
- Produces:

```go
// repository (API side)
RequestRebuild(ctx context.Context, repoID uuid.UUID) error            // upsert row; generation+1; rebuild_requested_at = now()
RetryFailed(ctx context.Context, repoID uuid.UUID) (int, error)        // failed → pending, attempts 0, next_attempt_at NULL
RepoStatus(ctx context.Context, repoID uuid.UUID) (*model.MemoryGraphRepoStatus, error) // Done = ingested+failed+skipped; Total includes pending
FactGraph(ctx context.Context, repoID uuid.UUID) (*model.MemoryFactGraph, error)

// service
type MemoryFactStore interface { RequestRebuild; RetryFailed; RepoStatus; FactGraph } // the four above
type MemoryGraphStatus interface { Available(ctx context.Context) bool }
type MemorySettingGetter interface { Get(ctx context.Context, key string) (*model.SystemSetting, error) }
func NewSettingGraphStatus(s MemorySettingGetter) MemoryGraphStatus // reads SettingGraphitiAvailable; false on error or missing
// MemoryDeps gains: Facts MemoryFactStore (nil = Graphiti unconfigured); GraphStatus MemoryGraphStatus
type MemoryFactsStatus struct { Available, CaughtUp bool; VersionsTotal, VersionsDone, Failed int }
type MemoryFactSource struct { Path string; Version int; VersionID uuid.UUID }
type MemoryFactRef struct { ID uuid.UUID; Fact string }
type MemoryFact struct { ID uuid.UUID; Fact string; Valid, Resolved bool; Sources []MemoryFactSource; InvalidatedBy *MemoryFactSource; ReplacedBy []MemoryFactRef }
type MemoryFileFacts struct { State string; Error *string; FromVersionID *uuid.UUID; FromVersion int; Facts []MemoryFact }
// State is one of "current", "extracting", "failed", "too_large", "not_extracted"
// MemorySet gains: Facts *MemoryFactsStatus; InvalidFacts map[string]int; OpenProposals int; IndexSource string
func (s *MemoryService) Facts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID, path string) (*MemoryFileFacts, error)
func (s *MemoryService) RetryFailedFacts(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) (int, error)
func (s *MemoryService) RequestFactsRebuild(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) error
type memoryFactView struct{ /* unexported; built by computeFactView */ }
func computeFactView(g *model.MemoryFactGraph) *memoryFactView
func (v *memoryFactView) fileFacts(path string) *MemoryFileFacts
func (v *memoryFactView) invalidCount(path string) int
func (v *memoryFactView) allInvalid(path string) bool
func (v *memoryFactView) currentPaths(factID uuid.UUID) []string // live files where the fact is current and unresolved
```

**The rules of `computeFactView`** (spec §8, with the owner's sticky decision):

- **Current facts:** a file's current facts are the facts with a source equal to its
  `LatestIngested.ID`.
- **Resolved:** a current fact is resolved for that file when a `Resolved` pair
  `(fact, file)` has `CurationVersion > LatestIngested.Version`. A resolved fact doesn't
  count as current for flags or issues, and shows with `Resolved=true`.
- **Invalid:** a fact is invalid when `InvalidatedBy != nil` and
  `Versions[*InvalidatedBy].Live`. It is sticky otherwise: nothing else makes it valid.
- **Replaced by:** the facts with a source equal to `*InvalidatedBy` that share an entity
  ID (source or target) with the fact, excluding the fact itself, sorted by text.
- **Panel order:** unresolved invalid facts, then valid ones, then resolved ones. Each
  group is sorted by fact text.
- **State,** from `Newest`:
  - nil → `not_extracted`;
  - `pending` → `extracting`;
  - `failed` → `failed`, with `Error` = `LastError`;
  - `skipped`/`too_large` → `too_large`;
  - `ingested` → `current`.

  `FromVersion` and `FromVersionID` come from `LatestIngested`.

**`FactGraph` loads:**
- the live files, each with its current version;
- `LatestIngested`: the newest non-deleted version with `state='ingested'` and
  `episode_id IS NOT NULL`;
- `Newest`: the newest non-curation, non-deleted version after the latest tombstone,
  that has a state row;
- the repository's facts with their sources;
- `Versions`, for every version a fact references;
- `Resolved`: from `accepted` proposals, every `fact_ids` × `memory_proposal_files`,
  with the result version's number.

**`Facts`:**
- `canRead`.
- `s.facts == nil` → `NewKeyedError(ErrNotFound, "memory_facts_disabled", "memory facts are not enabled", nil)`.
- `validateMemoryPath`.
- A file that isn't live → `errMemoryFileNotFound()`.

**`RetryFailedFacts`:** `canWrite`, plus the disabled check.

**`RequestFactsRebuild`:** `info.GlobalRole == model.RoleAdmin`, else
`ErrForbidden`. Then the disabled check, then `canRead` (repository exists), then
`RequestRebuild`.

**`List`,** when `s.facts != nil`:
- `Facts` = `RepoStatus` plus `GraphStatus.Available`;
- `InvalidFacts` per live path;
- `OpenProposals` from `RepoStatus`;
- `IndexSource` = `"frontmatter"` in this task. Task 11 switches it.

When `s.facts == nil`: `Facts` nil, `InvalidFacts` empty, `IndexSource` `"frontmatter"`.

**Handler routes:**
- `GET /memories/facts?path=` → `MemoryHandler.Facts`.
- `POST /memories/facts/retry` → `MemoryHandler.RetryFacts`, returning `200`
  `{"retried": n}`.
- `POST /api/v1/admin/repositories/{repoId}/memories/rebuild` →
  `MemoryHandler.RebuildFacts`, returning `202`. It goes in the `/admin` group.

**The list response adds:**
- `facts`: `null`, or `{available, caught_up, versions_total, versions_done, failed}`;
- `invalid_facts` on each file (0 when absent);
- `open_proposals`;
- `index_source`.

**The facts response:**
```json
{"state","error","from_version_id","from_version","facts":[{"id","fact","valid","resolved","sources":[{"path","version","version_id"}],"invalidated_by":{…}|null,"replaced_by":[{"id","fact"}]}]}
```
`from_version` and `from_version_id` are `null` when there is no ingested version.

- [ ] **Step 1: Write the failing tests**

```go
func TestFactView_CurrentFactsFromLatestIngested(t *testing.T)  // a fact sourced only by v1 is not current once v2 is latest
func TestFactView_InvalidNeedsLiveInvalidator(t *testing.T)    // invalidator in a deleted file, or before its file's tombstone → valid
func TestFactView_InvalidIsSticky(t *testing.T)                // invalidating file's newer version drops the line → still invalid
func TestFactView_ResolvedPairs(t *testing.T)                  // resolved for A only; duplicate then current in B alone; newer ingested A version ends resolution
func TestFactView_ReplacedBySharesEntity(t *testing.T)
func TestFactView_AllInvalidNeedsAFact(t *testing.T)           // zero facts → false
func TestFactView_PanelOrderAndStates(t *testing.T)            // every Newest state maps as listed
func TestMemoryService_FactsDisabled(t *testing.T)             // Facts nil dep → memory_facts_disabled
func TestMemoryService_ListAddsStatusWhenEnabled(t *testing.T) // and leaves Facts nil, IndexSource "frontmatter" when disabled
func TestMemoryService_RebuildNeedsSystemAdmin(t *testing.T)
func TestMemoryService_RetryNeedsWrite(t *testing.T)           // project viewer → memory_write_forbidden
func TestMemoryHandler_Facts(t *testing.T)                      // chi-wired; JSON shape above
func TestMemoryHandler_FactsNestedPath(t *testing.T)            // ?path=notes/2026/a.md reaches the service unchanged
func TestMemoryHandler_ListNewFieldsKeepOldOnes(t *testing.T)   // the old fields are unchanged; the new fields are present
func TestMemoryHandler_RebuildForbiddenForNonAdmin(t *testing.T)
func TestMemoryHandler_RetryFacts(t *testing.T)
func TestMemoryGraphQueries_RebuildBumpsGeneration(t *testing.T) // RequestRebuild query contains "generation = memory_graph_repos.generation + 1"
```

- [ ] **Step 2: Run** the service, handler and repository tests → FAIL.
- [ ] **Step 3: Implement.** In `cmd/server/main.go`, set `memoryDeps.Facts` and
  `memoryDeps.GraphStatus` only when `LoadGraphiti` returns non-nil. Add
  `errors.memory_facts_disabled` to all ten locales.
- [ ] **Step 4: Run** `make test-api`, and `make test-web` for the i18n suite → PASS.
- [ ] **Step 5: Commit** by path, with message
  `[ADEVT-88] Fact view, facts routes and graph status on the memory list`.

### Task 11: The ranked `MEMORY.md`

**Files:**
- Create: `api/internal/service/memory_rank.go`, `api/internal/service/memory_rank_test.go`
- Modify: `api/internal/service/memory.go` (`List`)

**Interfaces:**
- Consumes: `memoryFrontmatter`, `MemoryIndexMaxLines` and `MemoryIndexMaxBytes`
  (memory_rules.go); `computeFactView` (Task 10).
- Produces:

```go
func memoryType(content string) string // "feedback"|"user"|"project"|"reference"|"" — from frontmatter metadata.type or top-level type, lowercased
func buildRankedMemoryIndex(files []model.MemoryVersion, view *memoryFactView) (index string, truncated bool)
```

**The ranking:**
- **Sort:** type rank (`feedback` 0, `user` 1, `project` 2, `reference` 3, other 4), then
  flagged (`invalidCount > 0`) after unflagged, then `CreatedAt` descending, then `Path`
  ascending.
- **Left out:** files where `view.allInvalid(path)`.
- **Lines and caps:** each line is built exactly as `buildMemoryIndex` builds it, with
  the same caps and the same truncation flag. Pull the line builder into a shared helper
  so the two can't drift.

**`memoryType`:** reads only the frontmatter block, in the same block-detection rules as
`memoryFrontmatter`.
- `metadata:` followed by an indented `type:` line counts.
- So does a top-level `type:`, used when no `metadata.type` exists.
- Values are trimmed, unquoted and lowercased.

**In `List`:** when `s.facts != nil` and `RepoStatus.CaughtUp`, load `FactGraph`, build
the view (Task 10 already does both for `InvalidFacts`; reuse that one load), and set
`Index` from `buildRankedMemoryIndex` with `IndexSource="ranked"`. Otherwise keep
`buildMemoryIndex` with `"frontmatter"`.

- [ ] **Step 1: Write the failing tests**

```go
func TestMemoryType_Variants(t *testing.T) // table: metadata.type feedback; top-level type: User → "user"; quoted 'project';
                                           // no frontmatter, unclosed block, unknown type, type inside the body → ""
func TestRankedIndex_TypeOrder(t *testing.T)
func TestRankedIndex_FlaggedSinkWithinType(t *testing.T) // flagged feedback still above unflagged user
func TestRankedIndex_RecencyThenPathTiebreak(t *testing.T)
func TestRankedIndex_LeavesOutAllInvalid(t *testing.T)   // a file with no facts stays
func TestRankedIndex_Caps(t *testing.T)                  // 201 files → 200 lines, truncated; byte cap likewise
func TestMemoryService_ListRankedOnlyWhenCaughtUp(t *testing.T) // CaughtUp false → frontmatter order and "frontmatter"
```

- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make test-api` → PASS. The existing `buildMemoryIndex` tests must
  still pass.
- [ ] **Step 5: Commit** with message `[ADEVT-88] Ranked MEMORY.md from the facts copy`.

### Task 12: Facts panel, flags and status on the audit page

**Files:**
- Create: `web/src/utils/memoryFacts.ts`, `web/src/utils/memoryFacts.test.ts`,
  `web/src/components/repositories/memories/MemoryFactsPanel.tsx`
- Modify: `web/src/utils/memoryTypes.ts`, `web/src/api/memories.ts`,
  `web/src/hooks/useMemories.ts`,
  `web/src/components/repositories/memories/MemorySidebar.tsx`,
  `web/src/components/repositories/memories/MemoryIndexPanel.tsx`,
  `web/src/pages/RepositoryMemoriesPage.tsx`, and all ten `web/src/i18n/*.json`

**Interfaces:**
- Consumes: the JSON from Task 10.
- Produces:

```ts
// memoryTypes.ts
export interface MemoryFactsStatus { available: boolean; caught_up: boolean; versions_total: number; versions_done: number; failed: number }
// MemoryFile gains invalid_facts: number; MemoryList gains facts: MemoryFactsStatus | null; open_proposals: number; index_source: 'ranked' | 'frontmatter'
export type MemoryFactsState = 'current' | 'extracting' | 'failed' | 'too_large' | 'not_extracted'
export interface MemoryFactSource { path: string; version: number; version_id: string }
export interface MemoryFact { id: string; fact: string; valid: boolean; resolved: boolean; sources: MemoryFactSource[]; invalidated_by: MemoryFactSource | null; replaced_by: { id: string; fact: string }[] }
export interface MemoryFileFacts { state: MemoryFactsState; error: string | null; from_version_id: string | null; from_version: number | null; facts: MemoryFact[] }
// memories.ts: getFacts(repoId, path): Promise<MemoryFileFacts>; retryFacts(repoId): Promise<{ retried: number }>; rebuildFacts(repoId): Promise<void>  (POST /admin/repositories/{id}/memories/rebuild)
// useMemories.ts: memoryKeys.facts(repoId, path); useMemoryFacts(repoId, path, enabled); useRetryFacts(repoId); useRebuildFacts(repoId)
//   — the mutations invalidate memoryKeys for the list and every facts query of the repo
// memoryFacts.ts (pure, no imports from @/api)
export type FactsHeader = 'paused' | MemoryFactsState
export function factsHeader(status: MemoryFactsStatus, facts: MemoryFileFacts): FactsHeader // !available → 'paused', else facts.state
export function backfillProgress(status: MemoryFactsStatus | null): { done: number; total: number } | null // null unless facts on and !caught_up
export function sourceLabel(src: MemoryFactSource, currentPath: string): string // "v4" for this file, "other.md v2" otherwise
```

**The UI** (spec §10.1 sketch):

- **`MemoryFactsPanel`** (props `repoId`, `path`, `status`, `canWrite`). It goes in the
  page's flex row at RepositoryMemoriesPage.tsx:169-171, as an `<aside>` with
  `aria-label` = `t('memories.facts.title')`. It sits beside the file at `md:` and up,
  and below it otherwise.
  - **Header:** `factsHeader` text and "Extracted from v{{n}}". `failed` shows the error
    and, when `canWrite`, a Retry button (`useRetryFacts`).
  - **List:** one row per fact, with its status icon, text and source links
    (`sourceLabel`). Each link opens that version through the page's existing `?v=`
    history link. An invalid fact shows "Replaced by" and the fact texts, or
    "Invalidated by {{label}}" when `replaced_by` is empty. A resolved fact shows
    "Removed by curation".
  - **Scrolling:** the list scrolls within `max-h-[70vh]`.
- **The panel only exists when facts are on.** Render it only when `list.facts` isn't
  null. Keep it mounted while its query errors (web/CLAUDE.md, the remount loop).
- **`MemorySidebar` file rows:** when `invalid_facts > 0`, a warning icon with a styled
  tooltip (not `title`): "{{count}} invalid facts", with `_one`/`_other` plurals.
- **`MemorySidebar` backfill line:** when `backfillProgress` isn't null, a line under the
  MEMORY.md row: "Extracting facts: {{done}} of {{total}} versions".
- **Rebuild:** for `isSystemAdmin(user)` with facts on, a "Rebuild facts" button in the
  MEMORY.md view. It opens a `<Modal>` confirm whose body says that it re-extracts every
  version and uses API credit, then calls `useRebuildFacts`.
- **`MemoryIndexPanel`:** gains an `indexSource` prop and shows "Ranked by facts" or
  "Ordered by path".
- **Strings:** all under `memories.facts.*`, in all ten locales.

- [ ] **Step 1: Write the failing tests** (`memoryFacts.test.ts`)

```ts
it('pauses when the service is unavailable', () => expect(factsHeader({ ...st, available: false }, ff('current'))).toBe('paused'))
it('passes the file state through', () => expect(factsHeader(st, ff('too_large'))).toBe('too_large'))
it('shows backfill only before catching up', () => {
  expect(backfillProgress({ ...st, caught_up: false, versions_done: 12, versions_total: 95 })).toEqual({ done: 12, total: 95 })
  expect(backfillProgress({ ...st, caught_up: true })).toBeNull(); expect(backfillProgress(null)).toBeNull()
})
it('labels sources', () => {
  expect(sourceLabel({ path: 'a.md', version: 4, version_id: 'x' }, 'a.md')).toBe('v4')
  expect(sourceLabel({ path: 'notes/b.md', version: 2, version_id: 'y' }, 'a.md')).toBe('notes/b.md v2')
})
```

- [ ] **Step 2: Run** `cd web && npx vitest run src/utils/memoryFacts.test.ts` (through nix and loom) → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `loom job run -d "web tests" -- nix develop -c make test-web` → PASS
  (lint, Vitest, i18n completeness, typecheck, build).
- [ ] **Step 5: Commit** by path, with message
  `[ADEVT-88] Facts panel, invalid-fact flags and backfill status on the audit page`.

---

## Stage 4: Proposals

### Task 13: `memory.curate`: issues, drafts, validation

**Files:**
- Create: `api/internal/service/memory_curation.go`,
  `api/internal/service/memory_curation_test.go`
- Modify:
  - `api/internal/repository/memory_graph.go`: the curation methods, with query pins;
  - `api/cmd/worker/main.go`: register `memory.curate` at `cfg.CurateInterval`.

**Interfaces:**
- Consumes: `computeFactView`, `memoryFactView.currentPaths` and `fileFacts` (Task 10);
  `GraphitiClient.Draft` (Task 8); `memoryFrontmatter`, `MemoryMaxContentBytes`.
- Produces:

```go
// repository
DueCurationRepos(ctx context.Context, now time.Time) ([]uuid.UUID, error) // curation_due_at <= now, no pending rows, live repo
SetCurationDue(ctx context.Context, repoID uuid.UUID, at time.Time) error
ClearCurationDue(ctx context.Context, repoID uuid.UUID) error
OpenProposals(ctx context.Context, repoID uuid.UUID) ([]model.MemoryProposal, error) // with Files
RejectedIssueKeys(ctx context.Context, repoID uuid.UUID) ([]string, error)
CreateProposal(ctx context.Context, p model.MemoryProposal) error // proposal + files in one transaction
SupersedeProposals(ctx context.Context, ids []uuid.UUID) error    // only rows still 'open'
// service
type MemoryCurationStore interface { FactGraph(...); DueCurationRepos; ClearCurationDue; OpenProposals; RejectedIssueKeys; CreateProposal; SupersedeProposals }
type MemoryCurrentFiles interface { ListCurrent(ctx context.Context, repoID uuid.UUID) ([]model.MemoryVersion, error) } // *repository.MemoryRepository
type MemoryCurationDeps struct { Store MemoryCurationStore; Files MemoryCurrentFiles; Graph GraphitiClient; Now func() time.Time }
func NewMemoryCurationService(d MemoryCurationDeps) *MemoryCurationService
func (s *MemoryCurationService) Curate(ctx context.Context) error // the memory.curate Fn
const (memoryCurateBudget = 2 * time.Minute; memoryDraftsPerRepo = 5)
type curationIssue struct { Key, Kind string; FactID uuid.UUID; Paths []string } // Kind "invalid"|"duplicate"
func detectIssues(v *memoryFactView, g *model.MemoryFactGraph) []curationIssue
func groupIssues(issues []curationIssue) [][]curationIssue      // by sorted Paths; groups ordered by first key
func validateDraft(base map[string]model.MemoryVersion, res *graphiti.DraftResult) ([]model.MemoryProposalFile, error)
func proposalStale(p model.MemoryProposal, current map[string]model.MemoryVersion) bool // any file missing or current ID ≠ base
```

**The issue keys:**
- An invalid fact, unresolved and current in file A, gives
  `"invalid:<factID>:<invalidatedBy>"` with `Paths=[A]`.
- A fact current in two or more live files gives
  `"duplicate:<factID>:<sorted LatestIngested IDs of those files, comma-joined>"` with
  those paths.

**`Curate`**, until the budget is spent. For each of `DueCurationRepos(now)`:
1. `ListCurrent` → a map by path.
2. Supersede the open proposals that are `proposalStale`.
3. `FactGraph` → view → `detectIssues`.
4. Drop issues whose key is on a still-open proposal or in `RejectedIssueKeys`.
5. `groupIssues`, capped at `memoryDraftsPerRepo` groups.
6. For each group: build the `DraftRequest` (the files' current content; for each fact,
   its text and its `replaced_by` texts, from `fileFacts`) → `Graph.Draft` →
   `validateDraft`. On an error, log and continue.
   - Store each valid draft with `CreateProposal`:
     - ID is a UUIDv7, status `open`;
     - `IssueKeys` and `FactIDs` from the group;
     - per file: path, file ID, base version ID and number, proposed content.
   - An empty `Files` (nothing to change) stores nothing.
7. `ClearCurationDue`.

A draft or validation error never stops the other groups.

**`validateDraft`** refuses:
- a path not in `base`;
- content over `MemoryMaxContentBytes`;
- content whose `memoryFrontmatter` name differs from the base's, or that has no closed
  frontmatter block when the base had one.

It drops files identical to their base. It returns an empty slice, with no error, when
nothing is left.

- [ ] **Step 1: Write the failing tests**

```go
func TestDetectIssues_InvalidAndDuplicate(t *testing.T)   // the keys exactly as specified; resolved pairs excluded
func TestDetectIssues_StickyInvalidStillIssue(t *testing.T)
func TestGroupIssues_BySortedPaths(t *testing.T)
func TestValidateDraft(t *testing.T) // table: unknown path, too big, name changed, frontmatter dropped → error; identical → dropped; ok → files
func TestProposalStale(t *testing.T) // base current → false; newer version → true; file deleted → true
func TestCurate_SkipsCoveredAndRejectedKeys(t *testing.T)
func TestCurate_SupersedesStaleThenRedrafts(t *testing.T)
func TestCurate_CapsDraftsPerRepo(t *testing.T)           // 7 groups → 5 Draft calls
func TestCurate_DraftErrorDoesNotStopOthers(t *testing.T)
func TestCurate_EmptyDraftStoresNothing(t *testing.T)
func TestCurate_ClearsDue(t *testing.T)
```

- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement**, and register the task in the worker.
- [ ] **Step 4: Run** `make test-api` → PASS.
- [ ] **Step 5: Commit** with message
  `[ADEVT-88] memory.curate: detect issues and draft proposals`.

### Task 14: Proposal routes, and accept as a `curation` write

**Files:**
- Create: `api/internal/service/memory_proposals.go`,
  `api/internal/service/memory_proposals_test.go`
- Modify:
  - `api/internal/repository/memory.go`: `PutCuration`, plus tests in `memory_test.go`;
  - `api/internal/repository/memory_graph.go`: `GetProposal`, `SetProposalStatus`;
  - `api/internal/service/memory.go`: `MemoryStore` gains `PutCuration`.
    `MemoryFactStore` gains `GetProposal`, `SetProposalStatus`, `OpenProposals` and
    `SetCurationDue`, the last two from Task 13's repository. Update the existing
    service-test mocks of both interfaces;
  - `api/internal/handler/memory_graph.go` and its test, `api/internal/handler/memory.go`
    (`MemoryServicer`), `api/internal/handler/memory_test.go` (the mock);
  - `api/cmd/server/main.go`: routes;
  - all ten `web/src/i18n/*.json`: the three error keys.

**Interfaces:**
- Consumes: `proposalStale` (Task 13); `computeFactView` (Task 10).
- Produces:

```go
// repository
func (r *MemoryRepository) PutCuration(ctx context.Context, w model.MemoryCurationWrite) ([]model.MemoryVersion, error)
GetProposal(ctx context.Context, repoID, id uuid.UUID) (*model.MemoryProposal, error) // model.ErrNotFound
SetProposalStatus(ctx context.Context, id uuid.UUID, from, to string, userID uuid.UUID) error // model.ErrConflict when status ≠ from
// service
type MemoryProposalFileView struct { Path string; BaseVersionID uuid.UUID; BaseVersion int; ProposedContent string }
type MemoryProposalFact struct { ID uuid.UUID; Fact, Kind string; ReplacedBy []string }
type MemoryProposalView struct { ID uuid.UUID; Reason string; CreatedAt time.Time; Stale bool; Files []MemoryProposalFileView; Facts []MemoryProposalFact }
func (s *MemoryService) Proposals(ctx context.Context, info *model.AuthInfo, repoID uuid.UUID) ([]MemoryProposalView, error)
func (s *MemoryService) AcceptProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) ([]model.MemoryVersion, error)
func (s *MemoryService) RejectProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error
func (s *MemoryService) RegenerateProposal(ctx context.Context, info *model.AuthInfo, repoID, id uuid.UUID) error
```

**`PutCuration`:** one transaction. For each file, in path order:
1. `lockMemoryFile`.
2. If the file isn't live, or `current` ≠ `BaseVersionID`, return
   `NewKeyedError(ErrConflict, "memory_proposal_stale", "the file changed since the proposal was drafted", nil)`.
3. `insertMemoryVersion` with author `model.MemoryAuthorCuration` and
   `UserID = &w.UserID`, then `setLiveQuery`.

Then, in the same transaction:
- set the proposal to `accepted` (only from `open`, else
  `NewKeyedError(ErrConflict, "memory_proposal_not_open", …)`), with `decided_by` and
  `decided_at`;
- set each file's `result_version_id`.

It returns the new versions.

**The service methods:**

| Method | Access | Behavior |
|---|---|---|
| `Proposals` | `canRead`, plus the disabled check | Open proposals, newest first. `Stale` from `proposalStale` against `ListCurrent`. `Facts` from the view: `Kind` from the key prefix, `ReplacedBy` texts; facts no longer in the copy are omitted. |
| `AcceptProposal` | `canWrite` | `GetProposal` (missing → `NewKeyedError(ErrNotFound, "memory_proposal_not_found", …)`; not open → `memory_proposal_not_open`). Then `PutCuration`, with each file's content hashed with `memoryContentHash`. The content passes `validateMemoryContent` first. |
| `RejectProposal` | `canWrite` | `SetProposalStatus(open → rejected)`. |
| `RegenerateProposal` | `canWrite` | `SetProposalStatus(open → superseded)`, then `SetCurationDue(now)`. |

**Routes**, under `/memories`:
- `GET /proposals` → `{"proposals":[{"id","reason","created_at","stale","files":[{"path","base_version_id","base_version","proposed_content"}],"facts":[{"id","fact","kind","replaced_by"}]}]}`;
- `POST /proposals/{proposalId}/accept` → `200 {"versions":[{"path","version","version_id"}]}`;
- `POST /proposals/{proposalId}/reject` → `204`;
- `POST /proposals/{proposalId}/regenerate` → `202`.

A malformed `proposalId` is a 404 `memory_proposal_not_found`.

- [ ] **Step 1: Write the failing tests**

```go
func TestMemoryCurationQueries_LockThenCheckBase(t *testing.T) // PutCuration uses lockFileQuery and compares current_version_id after the lock
func TestAcceptProposal_WritesCurationAsAcceptingUser(t *testing.T) // the mock store sees Author curation in the write, and UserID = info.UserID
func TestAcceptProposal_FileDeletedIsStale(t *testing.T)            // store returns memory_proposal_stale → passed through (409 in the handler)
func TestAcceptProposal_NotOpen(t *testing.T)
func TestAcceptProposal_ViewerForbidden(t *testing.T)
func TestRegenerateProposal_SetsDueNow(t *testing.T)
func TestProposals_StaleAndFacts(t *testing.T)
func TestNoSelfIngestion_AcceptedCurationIsSkipped(t *testing.T)    // feed the accepted version as a candidate to classifyCandidate → skipped/curation, and Ingest sends the client nothing for it
func TestMemoryHandler_AcceptStale409(t *testing.T)
func TestMemoryHandler_ProposalsJSON(t *testing.T)
func TestMemoryHandler_RejectAndRegenerate(t *testing.T)
func TestMemoryHandler_BadProposalID404(t *testing.T)
```

- [ ] **Step 2: Run** → FAIL.
- [ ] **Step 3: Implement**, and add `errors.memory_proposal_not_found`,
  `errors.memory_proposal_not_open` and `errors.memory_proposal_stale` to all ten locales.
- [ ] **Step 4: Run** `make test-api` and `make test-web` → PASS.
- [ ] **Step 5: Commit** with message
  `[ADEVT-88] Proposal routes; accepting writes curation versions`.

### Task 15: Proposals view on the audit page

**Files:**
- Create: `web/src/components/repositories/memories/MemoryProposals.tsx`
- Modify: `web/src/utils/memoryTypes.ts`, `web/src/api/memories.ts`,
  `web/src/hooks/useMemories.ts`, `MemorySidebar.tsx`, `MemoryFactsPanel.tsx`,
  `web/src/pages/RepositoryMemoriesPage.tsx`, `web/src/utils/memoryFacts.ts` (+ test),
  and all ten `i18n/*.json`

**Interfaces:**
- Consumes: Task 14's JSON; `MemoryDiffView` (existing); `useMemoryVersion` (existing).
- Produces:

```ts
export interface MemoryProposalFile { path: string; base_version_id: string; base_version: number; proposed_content: string }
export interface MemoryProposalFact { id: string; fact: string; kind: 'invalid' | 'duplicate'; replaced_by: string[] }
export interface MemoryProposal { id: string; reason: string; created_at: string; stale: boolean; files: MemoryProposalFile[]; facts: MemoryProposalFact[] }
// memories.ts: listProposals(repoId): Promise<MemoryProposal[]>; acceptProposal(repoId, id); rejectProposal(repoId, id); regenerateProposal(repoId, id)
// useMemories.ts: memoryKeys.proposals(repoId); useMemoryProposals(repoId, enabled); useProposalAction(repoId)
//   — the mutation invalidates the list, proposals, facts, the file and its versions
// memoryFacts.ts:
export function proposalsTouching(proposals: MemoryProposal[], path: string): MemoryProposal[]
```

**The UI** (spec §10.2 sketch):
- **Sidebar:** a "Proposals" row with the `open_proposals` count, under the MEMORY.md row,
  when facts are on. It links to the index route with `?proposals=1`.
- **The page:** with `proposals=1`, render `MemoryProposals` in the main pane in place of
  the index panel. Each proposal shows:
  - its reason, and the facts behind it;
  - per file, a `MemoryDiffView` of the base version (fetched with `useMemoryVersion`)
    against `proposed_content`;
  - Reject and Accept, or Reject and Regenerate when `stale`, plus a "Stale" badge. The
    buttons show only when `can_write`.
- **Accept** asks first, with a `<Modal>` confirm. After success, the green check pattern
  (`savedId`), and navigate to the first file's History tab.
- **`MemoryFactsPanel`:** shows a link "{{count}} proposals for this file" when
  `proposalsTouching` isn't empty.
- **Errors:** through `getLocalizedError`.

- [ ] **Step 1: Write the failing test:** `proposalsTouching` returns only the proposals
  with a file at that path, keeping their order.
- [ ] **Step 2: Run** the Vitest file → FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make test-web` → PASS.
- [ ] **Step 5: Commit** with message `[ADEVT-88] Proposals view on the audit page`.

### Task 16: E2E stub and spec

**Files:**
- Create: `test/e2e/stubs/graphiti/server.mjs`,
  `test/e2e/tests/projects/memory-facts.spec.ts`
- Modify: `docker-compose.e2e.yml`

**The stub's contract** (Node with no dependencies, like `test/e2e/stubs/assistant/server.mjs`):
- **Port and token:** `PORT=7441`, bearer `e2e-graphiti-token`.
- **State:** in memory, per group.
- **Ingest:** each line matching `^- ([^:]+): (.+)$` outside the frontmatter is a fact.
  - Its edge UUID is a v4-shaped UUID derived from sha256 of `group|line`. Its entities
    are `{subject}` and `{text}`, each with a v4-shaped UUID from sha256 of
    `group|name`. Go skips IDs that don't parse as UUIDs.
  - Each ingest adds the episode to every edge it states, creating new ones as needed.
  - It sets `expired_at` on existing edges with the same subject and different text that
    this episode doesn't state.
  - It returns every stated edge and every edge it just expired, with their full
    `episodes`.
  - The same `version_id` replaces its earlier episode.
- **Remove:** partitions the edges like graphiti-core does.
- **Groups:** `GET /groups` and `DELETE /groups/{g}`.
- **Draft:** for `invalid` issues, removes the line `- <fact>` from each file. For
  `duplicate` issues, removes it from every file but the first path alphabetically. The
  reason is `Remove: <fact>`.
- **Test hooks:** `GET /health` returns ok. `GET /__stub/ingests?group=` lists the
  ingested version IDs. `POST /__stub/reset` clears everything.

**`docker-compose.e2e.yml`:**
- add `graphiti-stub` (`node:22-alpine`, mounted read-only, with a wget healthcheck on
  `:7441/health`);
- `api` and `worker` get `depends_on` on it being healthy, plus
  `GRAPHITI_URL: "http://graphiti-stub:7441"`, `GRAPHITI_TOKEN: "e2e-graphiti-token"`,
  `GRAPHITI_INGEST_INTERVAL: "1s"`, `GRAPHITI_CURATE_INTERVAL: "1s"` and
  `GRAPHITI_CURATION_DEBOUNCE: "1s"`;
- `playwright` gets `GRAPHITI_STUB_URL: "http://graphiti-stub:7441"`.

**The spec** `memory-facts.spec.ts`, using the same `repo` setup as `repo-memories.spec.ts`:

```ts
test('an invalid fact is flagged, and accepting its proposal writes a curation version', async ({ page, request, testUser, testProject, repo }) => {
  // PUT feedback-tests.md "---\nname: Tests\n---\n- tests: use the dev DB\n- commits: small\n"
  // PUT db-setup.md     "---\nname: DB\n---\n- tests: run on a worktree DB\n"
  // open feedback-tests.md; facts aside (getByRole('complementary', { name: 'Facts' })) polls until it shows
  //   "tests: use the dev DB" as invalid, with "Replaced by" "tests: run on a worktree DB"
  // the sidebar row for feedback-tests.md shows the invalid-facts icon
  // open Proposals; the card's diff removes "- tests: use the dev DB"; Accept → confirm
  // History shows a new version by Curation; the sidebar flag is gone
  // GET GRAPHITI_STUB_URL/__stub/ingests?group=repo_<hex> does not include the curation version_id
})
```

Then re-run every memory spec (`memories.spec.ts`, `repo-memories.spec.ts`), and fix any
assertion that depended on the path-sorted index or on the old layout of the Content tab.

- [ ] **Step 1: Write the spec and the stub.**
- [ ] **Step 2: Run** the new spec and the memory specs in the Docker stack, following
  `docs/claude/e2e-one-spec-docker.md`, through `loom job run --mem 4`. Expected: the new
  spec passes. If anything else fails, read and fix each failure.
- [ ] **Step 3: Run** the full suite:
  `loom job run --mem 4 -d "e2e" -- nix develop -c make test-e2e` → PASS.
- [ ] **Step 4: Commit** with message
  `[ADEVT-88] E2E: Graphiti stub, facts panel and proposal acceptance`.

### Task 17: Production compose, image publishing and docs

**Files:**
- Modify: `docker-compose.yml`, `.github/workflows/ci.yml`, `.env.template`,
  `MANUAL_INSTALL.md`, `docs/ARCHITECTURE.md`, `README_DEV.md`, `RELEASE_NOTES.md`
- Optionally create: `docs/claude/graphiti-service.md` (and list it in
  `docs/claude/INDEX.md`). Write it only if implementing turned up a trap a future session
  should know about.

**`docker-compose.yml`:**
- **`falkordb`:** pinned tag and digest at v6.2.0 or later, volume `falkordb_data`,
  profile `graphiti`, no ports.
- **`graphiti`:**
  - built from `docker/Dockerfile.graphiti`, target `runtime`;
  - `image: ghcr.io/aidan-bailey/weaver/graphiti:${IMAGE_TAG:-latest}`;
  - profile `graphiti`, no `env_file`;
  - an explicit `environment`: `GRAPHITI_TOKEN`, `LLM_PROVIDER`, `LLM_MODEL`,
    `LLM_API_KEY`, `LLM_BASE_URL`, `GRAPHITI_MAX_EPISODE_BYTES`, `OLLAMA_URL`,
    `OLLAMA_MODEL`, each `${VAR:-}`, and `FALKORDB_HOST=falkordb`;
  - `depends_on` falkordb and ollama;
  - a healthcheck on `/health`.
- **`ollama` and `ollama-init`:** `profiles: ["semantic-search", "graphiti"]`.
- **`ollama`:** passes through `OLLAMA_FLASH_ATTENTION`, `OLLAMA_KV_CACHE_TYPE`,
  `OLLAMA_CONTEXT_LENGTH` and `OLLAMA_NUM_PARALLEL` as `${VAR:-}`. First check that empty
  values leave Ollama's defaults alone. If they don't, use a `docker-compose` override
  documented in MANUAL_INSTALL instead.
- **`ollama-init`:** the entrypoint becomes
  `sh -c 'ollama pull nomic-embed-text && if [ "$LLM_PROVIDER" = openai ]; then ollama pull "$LLM_MODEL"; fi'`,
  with `LLM_PROVIDER` and `LLM_MODEL` in its environment.

**`ci.yml`:** add `graphiti` to the `docker compose build` and `push` lists and to the
versioned tag loop (ci.yml:100-119).

**`.env.template`:** a commented `# --- Memory facts (Graphiti, optional) ---` block in
the `# @manual optional` style. It covers `GRAPHITI_URL` (`http://graphiti:8000`),
`GRAPHITI_TOKEN`, the four `LLM_*` variables, `GRAPHITI_MAX_EPISODE_BYTES` and the three
interval knobs. Next to `LLM_PROVIDER`, it says that the default sends memory file content
to the Anthropic API.

**`MANUAL_INSTALL.md`:** a new section 11, "Memory facts (Graphiti)":
- the variable table (spec §11.1, plus the interval knobs);
- `COMPOSE_PROFILES=graphiti`;
- the data-leaving note (§11.4);
- "Running extraction locally" (§11.3): the four `OLLAMA_*` settings, a GPU reservation
  override example, and raising the `ollama` memory cap;
- rebuilding facts, which needs a system admin.

**`docs/ARCHITECTURE.md`:** a "Memory facts" section covering:
- the service and FalkorDB, with one graph per repository;
- the Postgres queue and the two worker tasks;
- the facts copy, and why Weaver reads only the copy;
- sticky invalidation, the same-version filter and deleted invalidators;
- the ranked index and its fallback;
- proposals and `curation` versions.

Also add `graphiti` (8000, internal only) and `falkordb` (6379, internal only) to the
ports table.

**`README_DEV.md`:** starting the `graphiti` profile in dev; `make test-graphiti`.

**`RELEASE_NOTES.md`:** one entry.

- [ ] **Step 1: Make the changes.**
- [ ] **Step 2: Check them:**
  - `docker compose --profile graphiti --profile semantic-search config` exits 0;
  - `loom job run -d "docs lint" -- nix develop -c make lint-docs` passes;
  - `nix develop -c make lint-ci` passes;
  - `loom job run -d "toolchain" -- nix develop -c make check-toolchain` passes.
- [ ] **Step 3: Run the real stack.** Run the Task 3 setup once against the composed
  services: bring up `graphiti`, `falkordb` and `ollama` with the profile, set
  `GRAPHITI_URL` in a worktree `.env` (see `docs/claude/worktree-dev-stack.md`), write two
  memory files, and see facts appear on the audit page. Record the outcome in the
  ADEVT-88 summary comment.
- [ ] **Step 4: Commit** by path, with message
  `[ADEVT-88] Compose services, image publishing and docs for memory facts`.

---

## After the last task

Run the final gates:
- `loom job run -d "api tests" -- nix develop -c make test-api`
- `loom job run -d "web tests" -- nix develop -c make test-web`
- `loom job run -d "graphiti tests" -- make test-graphiti`
- `loom job run --mem 4 -d "e2e" -- nix develop -c make test-e2e`
- `nix develop -c make lint-docs`

Then comment the summary, with the branch `aidanb/adevt-88-graphiti-behind-weav`, on
ADEVT-88. Comment only. Once the owner no longer needs them, remove the spike containers
(`adevt88-spike-ollama`, `adevt88-spike-falkordb`), the volume `adevt88-spike-ollama` and
`/tmp/adevt88-spike`.
