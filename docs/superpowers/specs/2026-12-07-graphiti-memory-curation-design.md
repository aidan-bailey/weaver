---
status: approved
item: ADEVT-88
parent: ADEVT-18
builds_on: docs/superpowers/specs/2026-12-03-memory-store-design.md (ADEVT-85), docs/superpowers/specs/2026-12-04-memory-audit-page-design.md (ADEVT-87)
feeds: ADEVT-89 (repo knowledge), ADEVT-90 (MCP memory search)
---

# Graphiti behind Weaver: extraction and curation (ADEVT-88)

## 1. Intent

Claude writes memory topic files for each repository into Weaver's store (ADEVT-85). Loom
loads them, plus a generated `MEMORY.md` index, into every session it launches. People can
read and correct them on the audit page (ADEVT-87). Nobody can yet see the problems that
build up as these files grow:

- a file still states something a newer file contradicts;
- two files say the same thing;
- the index gives equal weight to a file of hard rules and a stale project log.

This work extracts the facts each file states into a temporal knowledge graph
([Graphiti](https://github.com/getzep/graphiti)). Weaver then:

- shows those facts beside the raw file, flagging the ones that are no longer true;
- ranks the index so rules come first and contradicted files sink;
- proposes edits to the topic files that fix contradictions and duplicates, for a person
  to accept or reject.

It is step 4 of ADEVT-18's build order.

The principles come from the item and are not negotiable:

- **Weaver is the source of truth.** Graphiti holds derived data only. It can be dropped
  and rebuilt from `memory_file_versions` at any time.
- **Agents never call Graphiti directly.** Every read goes through Weaver.
- **No self-ingestion.** `MEMORY.md` is output only (it is never stored), and `curation`
  versions are never fed back as episodes.

## 2. Goals

1. Graphiti and FalkorDB run as optional Compose services. With Graphiti unconfigured,
   memories behave exactly as they do today.
2. Every `claude` and `human` version is extracted as one whole-file episode, in a worker
   queue outside the write request. Each version is tracked as pending, ingested or
   failed. Failures are retried. An outage never fails a write, and ingestion catches up
   once the outage ends.
3. A tombstone removes the file's episodes and the facts only they supported.
4. A system admin can rebuild a repository's facts from Weaver's data alone. Turning
   Graphiti on for the first time backfills the same way.
5. The audit page shows each file's facts with valid or invalid status, their source
   versions, and what replaced an invalid fact. The file list flags files with invalid
   facts.
6. `GET /memories` returns an index ranked deterministically (§9), within today's limits.
   It falls back to today's frontmatter index when Graphiti is off or hasn't caught up.
7. Curation drafts proposals that fix invalid and duplicated facts. A person accepts one,
   which writes a `curation` version, or rejects it. A proposal whose base version is no
   longer current is stale and can't be accepted.

## 3. Non-goals

- Repo knowledge from the mirror, and the "nothing `CLAUDE.md` already covers" rule for
  the index (ADEVT-89).
- MCP memory search and any read of Graphiti beyond ingestion (ADEVT-90).
- Comparing the loaded index with retrieval-only recall (ADEVT-91).
- Curation that edits topic files without review.
- A spend cap or usage dashboard for the LLM provider. Unsetting `GRAPHITI_URL` is the off
  switch.
- Running extraction through a Claude subscription (headless Claude Code). The spike
  showed it works, but the terms are a gray area for a shared server, and it costs ~1,500
  tokens of overhead per call.

## 4. Anti-goals

These would make the work a failure even if it technically ran:

- A memory write that is slowed down, or fails, because of Graphiti, Ollama or the LLM
  provider.
- Memory content leaving the machine without the operator choosing it. The default
  provider is a hosted API, so it must be visibly opt-in and documented as such (§11).
- A live graph whose facts a rebuild couldn't reproduce: facts surviving their file's
  delete, or facts from `curation` versions.
- Proposals that pile up, repeat themselves after a rejection, or overwrite an edit made
  since they were drafted.
- A facts panel that cries wolf: an "invalid" flag on a fact only because Graphiti
  resolved two near-duplicates from the same file against each other (§8.2).

## 5. What the spike settled

Three runs of `graphiti-core` 0.32.1 with FalkorDB on 12 real topic files, recorded in the
item's comments (2026-12-06 and 2026-12-07):

| Finding | Consequence here |
|---|---|
| The stock `zepai/graphiti` REST server never applies the embedder setting and can't set the small model. Its `/messages` returns before processing, and it has no "facts for this episode" read. | Weaver owns a small Python service on `graphiti-core` (§6.1). |
| `add_episode(uuid=…)` means re-process an existing episode. | Weaver stores the episode ID Graphiti assigns to each version. |
| The FalkorDB driver keeps each `group_id` as its own graph. | Wiping a repository means dropping its graph. |
| `remove_episode` takes the episode out of every fact's source list and deletes only the facts left with none (graphiti-core `graphiti.py:2697-2706`). | Deletes mirror cleanly into Postgres (§7.4). |
| Local `qwen3:8b` on an RTX 3070: 20–80 s per small file, 7 min for a 9.8 KB one, runaway generations at temperature 0, and an 8K context silently truncated prompts. Invalidation was unreliable: real contradictions were missed, and identical content still invalidated facts. | Local extraction stays available but is not the default (§6.2). |
| Claude Haiku 5.5 (via Claude Code, effort low): 271 calls, 0 failures, 11.6 min for the 12 files. It invalidated exactly the "not pushed" → "pushed" fact, invalidated nothing on an identical re-ingest, and made no cross-file false invalidations. 3 facts were invalidated by the same episode that created them. | The default provider is Haiku through the API. A same-version filter drops self-invalidations (§8.2). |
| Graphiti's default puts the last 3 episodes in the prompt, which here means three unrelated whole files. | Each episode gets only its own file's previous version as context. |
| Project-log files yield 25–50 facts each; rule files yield a handful. | The facts panel must stay readable with 50 facts (§10.1). |
| Memory frontmatter puts the type under `metadata:` → `  type: feedback` (95 of the loom repo's files). The server parser reads only top-level `name` and `description` (memory_rules.go:104). | The ranking reads `metadata.type` and also accepts a top-level `type:` (§9). |

graphiti-core 0.32.1's `AnthropicClient` defaults to `claude-haiku-5-5` and gets structured
output through a forced tool call (anthropic_client.py:56, 184). The spike never ran that
client: it went through Claude Code instead. Proving it works is the build's first step
(§13).

**The §13 check, run 2026-12-07.** The service replayed the same 12 episodes through its
ingest route with `LLM_PROVIDER=anthropic` and Haiku 5.5's default effort, and passed the
bar:
- all 12 episodes returned 200, over 217 calls with no failures and no `max_tokens` stops;
- v2 of `loom-job-locks.md` invalidated v1's "not pushed" fact;
- the identical v3 invalidated nothing;
- 659,840 input and 52,734 output tokens, about $0.09, in 199 s (run 6: 11.6 min).

The API accepts `effort: low` with a forced tool call, but forced calls skip thinking, so it
saved nothing ($0.094), and in its one run it missed the v2 invalidation and invalidated 3
facts on the identical v3. The service therefore sends no effort setting. Same-episode
self-invalidations appeared again, and the "one of the sources" filter (§8.2, as refined
in the plan) drops them.

## 6. Approaches

### 6.1 Where Graphiti runs

| Approach | Trade-off |
|---|---|
| The stock `zepai/graphiti` REST server | Nothing to maintain, but every gap in the first row of §5 blocks a goal. |
| **A Weaver-owned Python service on `graphiti-core`** (chosen) | A small new service: a Dockerfile, pinned dependencies, pytest. It exposes exactly the calls Weaver needs, synchronously. |
| Reimplement extraction in Go | No Python, but it rebuilds Graphiti's extraction, dedupe and invalidation pipeline from scratch. |

### 6.2 The extraction LLM (the owner's decision: API key by default)

| Approach | Trade-off |
|---|---|
| **Claude Haiku 5.5 through the Anthropic API** (default) | Fast and reliable, and it gets invalidation right (§5). It costs money: run 6's tokens come to ~$0.26 at API prices for 12 episodes, of which ~35% was Claude Code overhead that the API avoids. It also sends memory content to Anthropic. |
| Any OpenAI-compatible endpoint, defaulting to local Ollama `qwen3:8b` | Fully local and free, but slow on an 8 GB GPU, with unreliable invalidation. It needs the tuned settings in §11.3. Kept as the private route. |
| A Claude subscription through headless Claude Code | Works, but rejected for production (§3). |

### 6.3 How Weaver reads facts (the owner's decision: option 1)

| Approach | Trade-off |
|---|---|
| **Copy each ingest's facts into Postgres** (chosen) | The audit page, flags, ranking and proposals are plain SQL. They keep working while Graphiti is down, and they can apply Weaver's own filters (§8). The cost is a copy to keep in step with the graph. |
| Read facts live from Graphiti on each request | No copy, but every page view and index fetch depends on the service. Filters would run in Python, and the "replaced by" and flag logic would need graph queries per request. |

### 6.4 The queue

NATS was rejected. The worker's dispatcher acks within 30 s and delivers at most 3 times
(api/internal/workers/dispatcher.go:74-75), but one episode can take minutes. Ingestion state lives in Postgres,
and a periodic worker task drains it under a time budget, as `loom.close` does
(agent_session_close.go:139-184, budget at agent_session.go:37-40).

### 6.5 The graph backend

With the Postgres copy (§6.3), Weaver reads nothing from the graph. The graph is
Graphiti's working store for deduping and invalidating facts, so switching backends later
costs a rebuild (§7.5), not a migration. graphiti-core 0.32.1 supports:

| Backend | Trade-off |
|---|---|
| **FalkorDB** (chosen) | The only backend the spike exercised. One small Valkey-based container, and one graph per group, so a wipe is one drop. Licensed SSPLv1 or AGPLv3 at the user's option from v6.2.0; SSPL only before that. |
| Relate (Neo4j's embedded database, Apache 2.0) | No container: it runs inside the Python service. But it launched in November 2026, and its Graphiti driver is just as new. Worth revisiting once it has matured. |
| FalkorDBLite | The same engine embedded in the Python process. It runs a Redis subprocess inside the service, which is harder to operate than a container. |
| Neo4j | Graphiti's most-tested backend, but a JVM with around 1 GB of RAM to hold a few thousand facts. |
| Postgres (AGE or pgvector) | Would drop the service entirely, but graphiti-core has no such driver. Upstream requests are open, and existing drivers run to 3,000–3,500 lines each. |

## 7. Ingestion

### 7.1 The Python service (`graphiti/`)

A FastAPI app (my call) on `graphiti-core` 0.32.1, exact version pinned with a lockfile.
It is the only code that imports graphiti-core and the only thing that talks to FalkorDB
or the LLM provider. It runs synchronously: each call returns once Graphiti has finished.

- **Auth:** every route except `/health` requires `Authorization: Bearer $GRAPHITI_TOKEN`.
- **Groups:** one FalkorDB graph per source repository, with `group_id` derived from the
  repository ID (for example `repo_<uuid hex>`). Facts never cross repositories.
- **Telemetry off:** `GRAPHITI_TELEMETRY_ENABLED=false`, always.
- **Clients:**
  - The LLM client follows `LLM_PROVIDER` (§11). The same model serves as Graphiti's main
    and small model.
  - The embedder is Graphiti's OpenAI embedder pointed at `$OLLAMA_URL/v1` with
    `$OLLAMA_MODEL` (default `nomic-embed-text`) and `EMBEDDING_DIM=768`.
  - Ingestion never calls the cross-encoder, so wire one that ADEVT-90 can replace.
- **Extraction instructions:** every episode carries memory-file instructions, refined
  from the spike's (spike.py:40-47):
  - the text is one Claude Code memory topic file;
  - refer to the person as the entity "User";
  - extract every rule, correction, preference and decision as a fact;
  - extract project state as facts about the feature;
  - ignore frontmatter keys other than `name` and `description`, and ignore `[[wiki-links]]`.
- **Context:** `previous_episode_uuids` is the same file's previously ingested episode, or
  empty. It is never Graphiti's default of the group's last 3 episodes.

| Route | Does |
|---|---|
| `GET /health` | `{ok, falkordb, embedder, llm}`. `ok` is true only when FalkorDB and the embedder answer and the provider is configured. It never spends LLM tokens. |
| `POST /groups/{group}/episodes` | Ingest one version (body below). Returns `{episode_id, edges}` once done. |
| `DELETE /groups/{group}/episodes/{episode_id}` | `remove_episode`. Returns `{deleted_edges: [uuid], updated_edges: [{uuid, episodes}]}`. An unknown episode is `404`, which Weaver treats as already removed. |
| `GET /groups` | The group IDs that have a graph, so Weaver can drop orphans (§7.5). |
| `DELETE /groups/{group}` | Drop the repository's graph and rebuild its indices. |
| `POST /proposals/draft` | Draft one curation edit (§10.2). |

The ingest body is `{version_id, path, content, author, agent, loom_session, reference_time,
previous_episode_id}`:

- The episode's name is the `version_id`.
- `source_description` carries the path, author, agent and Loom session.
- `reference_time` is the version's `created_at`.

Each returned edge carries `uuid`, `fact`, `name` (the relation), `source` and `target`
(`{uuid, name}` each), `valid_at`, `invalid_at`, `expired_at` and `episodes` (episode UUIDs).
`edges` is `AddEpisodeResults.edges`, which holds both the resolved edges and the ones this
episode invalidated.

- **Idempotent by version:** if the group already has an episode named `version_id` (a
  retry after a lost response), the service removes it first and ingests again. This keeps
  orphan episodes out of the graph.
- **Size cap:** content over `GRAPHITI_MAX_EPISODE_BYTES` returns `413 episode_too_large`.
  The default is 32,768 for `anthropic` and 12,288 for `openai`, which keeps a version plus
  its previous version inside a 16K context (my call).
- **Errors:** an upstream failure (LLM, embedder, FalkorDB) returns `502` or `503`, which
  Weaver retries. A malformed request returns `400`.

### 7.2 Postgres state

New tables, through one migration made with `make migrate-new`. The names are
suggestions; the columns and constraints are the design.

**Per-version ingestion state:** one row per version the worker has looked at.

- `version_id` (PK, FK `memory_file_versions`, cascade)
- `source_repository_id`
- `state`: one of `pending`, `ingested`, `failed`, `skipped`
- `skip_reason`: `superseded_by_delete`, `too_large` or `curation`
- `episode_id` (Graphiti's UUID; unique per repository)
- `attempts`, `next_attempt_at`, `last_error`
- `ingested_at`

`failed` is terminal. A version waiting to retry stays `pending` with `next_attempt_at`
set.

**Per-repository graph state:**

- `source_repository_id` (PK)
- `generation` (bumped by each rebuild)
- `rebuild_requested_at`
- `caught_up_at`: set the first time the repository has no versions left to ingest;
  cleared by a rebuild
- `curation_due_at`
- `lease_until`: so two worker replicas never process one repository at once (my call: a
  lease column claimed with a conditional `UPDATE … RETURNING`)

**Facts:** the Postgres copy.

- `id` (Graphiti's edge UUID), `source_repository_id`
- `fact`, `relation`
- `source_entity_id`, `source_entity`, `target_entity_id`, `target_entity`
- `valid_at`, `invalid_at` (Graphiti's)
- `invalidated_by_version_id` (nullable; set by Weaver, §8.2)
- `created_at`, `updated_at`

**Fact sources:** `(fact_id, version_id)`, the versions whose episodes support the fact.
These are many-to-many, because one fact can be stated by several files.

**Proposals:** §10.2.

### 7.3 The worker loop

Two periodic tasks in the worker are registered only when Graphiti is configured. Each
task's run is sequential (scheduler.go:44-59):

- **`memory.ingest`** runs every 10 s with a 2-minute budget. A run that takes longer than
  the interval simply delays the next tick. Each run:
  1. Calls the service's `/health`. If it isn't `ok`, the run returns without touching
     any row, so an outage burns no attempts.
  2. Handles any repository with `rebuild_requested_at` set (§7.5).
  3. **Discovers** new work. Every version without a state row gets one:
     - `curation` → `skipped` (curation).
     - A version of a file that is now deleted, or any version before the file's latest
       tombstone → `skipped` (superseded by delete).
     - A tombstone → `pending`. Processing it removes episodes (§7.4).
     - Anything else → `pending`.

     Discovery needs no change to the write path. Turning Graphiti on for the first time
     finds every existing version and backfills (goal 4). Old versions of deleted files
     are never ingested only to be removed again.
  4. **Ingests** pending versions, taking repositories round-robin, one version per
     repository per turn. A backfill of 95 files therefore never starves another
     repository's new writes (my call). Within a repository, versions go oldest first
     (by version ID, a UUIDv7).
     - **The lease:** each version is claimed under the repository's lease. The lease is
       15 minutes, longer than the 10-minute ingest timeout (my call).
     - **Per-file order:** a file's version waits while an earlier version of the same
       file is still `pending`, retries included.
     - **Context:** `previous_episode_id` is the episode of the file's latest `ingested`
       version.
     - **Applying the result:** in one transaction, which first checks that the
       repository's `generation` hasn't changed since the call began, the worker:
       - upserts the returned edges into the facts copy;
       - maps each edge's episode UUIDs to version IDs (UUIDs Weaver doesn't know are
         ignored) and replaces the edge's source rows;
       - records invalidations (§8.2);
       - marks the version `ingested` with its `episode_id`;
       - sets `curation_due_at` when the result warrants it (§10.2).

       If the generation changed, the result is dropped.
     - **Failures:** a `413` becomes `skipped` (too large). A `5xx` or timeout schedules a
       retry with backoff (1 min, 5 min, 30 min, 2 h, then `failed` after the fifth
       attempt; my call). Health can't see an LLM provider outage without spending
       tokens, so a long provider outage can exhaust the retries.
       `POST /api/v1/repositories/{repoId}/memories/facts/retry` sets every `failed`
       version back to `pending` with its attempts reset. It needs memory write access
       (`canWrite`), and the facts panel shows it beside a failure (my call).
  5. Stops when the budget is spent, leaving the rest for the next tick. When a repository
     has nothing left to ingest and `caught_up_at` is unset, it sets `caught_up_at`.
- **`memory.curate`** runs every 60 s with its own budget, so a slow draft never holds up
  ingestion (as `loom.close` is separate from `loom.sync`, api/cmd/worker/main.go:388-390). See §10.2.

The HTTP client's timeout for an ingest is 10 minutes; a 9.8 KB file took 7 minutes
locally.

### 7.4 Deletes

Processing a tombstone:

1. Calls `DELETE …/episodes/{id}` for every `ingested` version of that file, oldest first.
2. Mirrors each response into the copy:
   - drops those versions' source rows;
   - deletes facts left with no source;
   - clears `invalidated_by_version_id` on facts this file's versions had invalidated (§8.2).
3. Marks the tombstone `ingested`.

Writing the path again later starts it fresh: its earlier versions all sit before the
tombstone.

### 7.5 Rebuild

`POST /api/v1/admin/repositories/{repoId}/memories/rebuild`:

- Lives in the `/admin` group behind `middleware.RequireAdmin` (api/cmd/server/main.go:940-941). A system
  admin only (my call: a rebuild spends API money).
- Sets `rebuild_requested_at`, bumps `generation`, and returns `202`.

The worker then:

1. Calls `DELETE /groups/{group}`.
2. Deletes the repository's facts and state rows, and clears `caught_up_at`.
3. Marks its open proposals `superseded` (their facts no longer exist).
4. Clears `rebuild_requested_at`.

The next discovery pass re-creates every row (§7.3). The result is that every non-curation
version of every live file since its last tombstone is replayed in order, and nothing
outside Weaver is needed.

**Deleted repositories.** Deleting a source repository cascades its Postgres rows away,
leaving a graph nobody owns. Once an hour, `memory.ingest` calls `GET /groups` and drops
every group whose repository no longer exists (my call). The sweep needs no hook in the
delete path, and it catches up after an outage on its own.

## 8. Fact semantics

These rules are Weaver's, applied in SQL over the copy. They are what the panel, the flags,
the ranking and curation all agree on.

### 8.1 A file's current facts

- A file's **latest ingested version** is its newest non-curation version in state
  `ingested`.
- Its **current facts** are the facts with a source row for that version. Each version
  restates the whole file, so a fact the file still states is matched to the new version.
  A fact it dropped is no longer current, though Graphiti keeps it as history.
- Files with no ingested version yet have no current facts. That is shown as
  "not extracted yet", not as "no facts".

### 8.2 Invalid facts

- When an ingest result contains an edge with `expired_at` set that the copy doesn't
  already hold as invalidated, the worker records `invalidated_by_version_id` = the
  version being ingested.
- **The same-version filter:** that invalidation is ignored when the edge's only source
  is the invalidating version itself. Graphiti resolving near-duplicates within one file
  against each other is not a contradiction. The spike's run 6 had three of these and
  would otherwise have shown three false flags.
- **Deleted invalidators:** when a file is deleted, facts its versions had invalidated
  become valid again in the copy (§7.4). A rebuild wouldn't replay the deleted file, so
  this keeps the live copy equal to what a rebuild produces. Graphiti's own `invalid_at`
  stays as it is: the copy is what Weaver shows.
- A fact is **invalid** when `invalidated_by_version_id` is set and not resolved (§10.3).
- **Invalidations are sticky** (the owner's decision, 2026-12-07). An invalid fact stays
  invalid even when the statement that replaced it later disappears. Say `db-setup.md` v2
  drops the line that invalidated `feedback-tests.md`'s fact. The fact stays invalid, the
  file stays flagged, and curation may still propose an edit.
  - A person settles these in an audit: editing the file so it no longer states the fact,
    or rejecting the proposal.
  - The only automatic exits are deleting the invalidating file (above) and accepting a
    curation edit (§10.3).
  - A rebuild reproduces this, since it replays the invalidating version of a live file
    too.
- **Replaced by:** an invalid fact's replacements are the facts sourced by the
  invalidating version that share an entity with it. If none share one, the panel names
  the invalidating file and version instead. Graphiti doesn't link the two edges, so
  this is a heuristic (my call).

### 8.3 Flags

A file is **flagged** when at least one of its current facts is invalid. The flag counts
them. "Contradicted by another file" and "outdated" are one flag; the panel shows which
file and version did the invalidating.

## 9. The ranked `MEMORY.md`

The order and the fallback below were replaced on 2026-12-30 by
`docs/superpowers/specs/2026-12-30-balanced-memory-index-design.md`.

The format stays one pointer line per live file, built from frontmatter exactly as
`buildMemoryIndex` builds it today (memory_rules.go:150-175): `- [name](path) — description`.
No facts are inlined. Only the order changes, and which files are left out:

1. **Type**, read from the frontmatter's `metadata.type`, or a top-level `type:`:
   `feedback`, then `user`, `project`, `reference`, then files with no recognized type.
2. **Within a type**, files that aren't flagged come before flagged ones.
3. **Recency**: most recently updated first.
4. **Path**, ascending, so the order is fully deterministic.

A file is **left out** when it has at least one current fact and all its current facts are
invalid. A file with no facts, or not extracted yet, stays in. The 200-line and
25,000-byte caps and `index_truncated` stay as they are (memory_rules.go:21-22, 171-173).

**When the ranked index is used:** Graphiti is configured, and the repository's
`caught_up_at` is set (its first backfill or last rebuild has finished). Otherwise
`GET /memories` returns today's path-sorted frontmatter index. A version written since
then just uses its file's last ingested facts, so the index doesn't flip back to the
fallback after every write (my call). The ranked index needs only Postgres, so it keeps
working while the service is down.

**Computed per request, not cached** (my call; the item asked for a cache table recording
the versions it was built from). With facts in Postgres, building the index is one
aggregate query over the live files plus the existing frontmatter parse. That is cheap at
the 500-file cap, and it can never be stale, so there is nothing to debounce. The response
gains `index_source`: `"ranked"` or `"frontmatter"`, a non-breaking addition the audit
page's MEMORY.md panel shows.

## 10. The audit page, proposals and curation

### 10.1 Facts panel and flags

The facts UI appears whenever `GRAPHITI_URL` is set. If the service is unreachable (the
API probes `/health` every 60 s, like the Ollama probe at api/cmd/server/main.go:452-473), the panel still
shows the facts it has, with a "Fact extraction paused" note (my call; the item said to
hide the UI). Facts and proposals follow the memory read rule (`canRead`, memory.go:97);
accept, reject and regenerate follow `canWrite`.

The panel sits in the Content tab's flex row (RepositoryMemoriesPage.tsx:169-171), beside
the file. On narrow screens it goes below.

```
┌ feedback-tests.md ─────────────── [Content] [History] ┐
│ ┌ file ─────────────────────────┐ ┌ Facts ───────────┐ │
│ │ ---                           │ │ Extracted from v4│ │
│ │ name: Feedback on tests       │ │ ⚠ 1 invalid · 6  │ │
│ │ ...                           │ │                  │ │
│ │                               │ │ ⚠ Integration    │ │
│ │                               │ │   tests use the  │ │
│ │                               │ │   dev DB         │ │
│ │                               │ │   Replaced by:   │ │
│ │                               │ │   "tests run on a│ │
│ │                               │ │   worktree DB"   │ │
│ │                               │ │   db-setup.md v2 │ │
│ │                               │ │ ✓ User PREFERS   │ │
│ │                               │ │   tests before … │ │
│ │                               │ │   v1, v4         │ │
│ │                               │ │ 1 proposal → │   │ │
│ └───────────────────────────────┘ └──────────────────┘ │
└────────────────────────────────────────────────────────┘
```

- **Header:** the version the facts come from, and the file's state:
  - "Extracting…" while a version is pending;
  - "Couldn't extract v5", with the error, for `failed`;
  - "Too large to extract" for `skipped`;
  - "Not extracted yet";
  - "Paused".
- **Facts:** invalid facts first, then valid ones. Each shows its source versions as links
  (this file's as `v4`, another file's as `other.md v2`). An invalid fact shows what
  replaced it (§8.2). The list scrolls, since a project log can have 50 facts.
- **Proposals:** a link to any open proposals that touch this file.
- **File list:** `MemorySidebar`'s file rows (MemorySidebar.tsx:131) get a warning icon
  with the invalid count in its tooltip.
- **During a backfill:** the sidebar shows "Extracting facts: 12 of 95 versions".
- **System admins:** a "Rebuild facts" action, with a confirm that says it re-extracts
  every version and costs API usage.

**The API contract** (my call). Every change is an addition: Loom's launch fetch and other
existing callers see the same fields as before.

- **`GET /memories`** gains:
  - a top-level `facts` object, or `null` when Graphiti is unconfigured:
    `{available, caught_up, versions_total, versions_done, failed}`.
    - `available` is the API's last health probe.
    - The two counts drive "12 of 95". `versions_done` counts ingested, failed and skipped
      versions.
  - `invalid_facts` on each file (0 when off), for the sidebar flags;
  - `open_proposals`, a count, for the sidebar's Proposals row;
  - `index_source` (§9).

  The web shows the facts UI when `facts` isn't null. It reads the user's global role, as
  it does today, to show Rebuild.
- **`GET /memories/facts?path=`** returns:
  - `{state, error, from_version_id, from_version, facts}`.
  - `state` is the file's ingestion state: `extracting`, `failed`, `too_large`,
    `not_extracted` or `current`.
  - Each fact is `{id, fact, valid, resolved, sources: [{path, version, version_id}],
    invalidated_by: {path, version, version_id} | null, replaced_by: [{id, fact}]}`.

### 10.2 Proposals

**When drafting is due.** After an ingest, `curation_due_at` is set to two minutes ahead
(a per-repository debounce) when either:

- the result's filtered invalidations hit a fact that is current in some live file; or
- the result matched a fact that is current in another live file; or
- the ingested file has an open proposal, which the new version has made stale.

**Each `memory.curate` run** works on repositories whose `curation_due_at` has passed and
that have nothing pending:

1. **Find issues deterministically** in SQL, with no LLM call:
   - **Invalid:** a fact that is current in file A and invalid. The fix edits A. The
     issue key is (fact, invalidating version).
   - **Duplicate:** a fact that is current in two or more live files. The fix edits those
     files. The issue key is (fact, the sorted set of current versions stating it).
2. **Drop** issues already covered by an open, non-stale proposal, or whose key is
   recorded on a rejected one. A rejection sticks until something changes the key.
3. **Group** the remaining issues by the set of files they touch, and draft at most 5
   proposals per repository per run (my call). Each draft sends the service:
   - the files' current content (which may be a curation version);
   - the facts behind it, with what replaced each invalid one;
   - instructions to make the smallest edit that fixes them while keeping the frontmatter
     and the file's voice.

   The service uses the configured LLM client with a structured response:
   `{files: [{path, content}], reason}`, or an empty `files` meaning nothing should change.
4. **Validate** each draft:
   - only paths in the request, and existing live files only (proposals never create or
     delete files; my call);
   - content within `MemoryMaxContentBytes`;
   - a frontmatter block that keeps its `name`;
   - content that differs from the base.

   A draft that fails is dropped and logged.
5. **Store** each valid draft as a proposal:
   - repository, status `open`, reason, `created_at`;
   - per file: path, base version ID, proposed content;
   - the issue keys and fact IDs behind it.

   Open proposals the new one replaces are marked `superseded`.
6. **Clear** `curation_due_at`.

**On the page.** A "Proposals" row with a count sits in the sidebar beside the generated
MEMORY.md row. It opens a list in the main pane:

```
┌ Proposals (2) ──────────────────────────────────────────┐
│ Remove the outdated dev-database rule                   │
│ feedback-tests.md v4 · because "Integration tests use…" │
│ was replaced by db-setup.md v2                          │
│ ┌ diff ─────────────────────────────────────────────┐   │
│ │ - Integration tests run against the dev database. │   │
│ └───────────────────────────────────────────────────┘   │
│                                  [Reject]  [Accept]     │
├─────────────────────────────────────────────────────────┤
│ Merge the duplicated commit rule            Stale       │
│ feedback-commits.md, workflow.md · base changed         │
│                                  [Reject] [Regenerate]  │
└─────────────────────────────────────────────────────────┘
```

- **Diffs** use the existing `MemoryDiffView`, comparing the proposal's base version with
  its proposed content.
- **Stale** is derived at read time: any file's base version is no longer its current
  version. A stale proposal shows Regenerate instead of Accept.

### 10.3 Accept, reject, regenerate

All three are under `/api/v1/repositories/{repoId}/memories/proposals/{id}`, plus
`GET /memories/proposals` for the list.

- **Accept** (`POST …/accept`), in one transaction:
  - Checks each file's `current_version_id` still equals its base. Otherwise it returns
    `409 memory_proposal_stale` and writes nothing.
  - Writes a new version of every file with author `curation` and `user_id` = the
    accepting user.
  - Marks the proposal `accepted` with the new version IDs.

  This is the first code path that writes `curation`. It is a service method no client
  can reach with an author claim, so the store's rule that clients never claim curation
  stays intact. It needs a multi-file repository method, since `Put` is one transaction
  per file (repository/memory.go:249-296).

  **Resolved facts** (my call). Each (fact, file) pair behind an accepted proposal counts
  as resolved while the file's latest ingested version is older than the proposal's
  curation version of that file. This covers both kinds of issue: the invalid fact
  removed from A, and the duplicate removed from one of two files.
  - A resolved pair stops flagging the file and no longer counts as current for issue
    detection. A merged duplicate is therefore current in one file only, and the same
    proposal can't come back.
  - It is left out of a later draft's input, which sends the curated content.
  - It shows as "Removed by curation".

  Once Claude or a person writes a newer version, that version is ingested and its own
  facts take over. If it states the duplicate again, that is a new issue with a new key.
- **Reject** (`POST …/reject`): marks it `rejected`. Its issue keys stop the same
  proposal coming back.
- **Regenerate** (`POST …/regenerate`): marks a stale proposal `superseded` and sets the
  repository's `curation_due_at` to now.

Accepted edits reach machines on the next session, like any other edit.

## 11. Configuration and Compose

### 11.1 Variables

| Variable | Read by | Default | Meaning |
|---|---|---|---|
| `GRAPHITI_URL` | api, worker | unset | Turns the feature on (`http://graphiti:8000` in Compose). |
| `GRAPHITI_TOKEN` | api, worker, graphiti | unset | Shared bearer token. Required when `GRAPHITI_URL` is set; a partial set is a startup error, as in `config.LoadLoom` (config/loom.go:28-56). |
| `LLM_PROVIDER` | graphiti | `anthropic` | `anthropic` or `openai` (any OpenAI-compatible endpoint). |
| `LLM_MODEL` | graphiti | `claude-haiku-5-5` for anthropic, `qwen3:8b` for openai | Main and small model. |
| `LLM_API_KEY` | graphiti | empty | Required for `anthropic`. Empty is fine for Ollama. |
| `LLM_BASE_URL` | graphiti | `http://ollama:11434/v1` for openai | Unused for anthropic. |
| `GRAPHITI_MAX_EPISODE_BYTES` | graphiti | per provider (§7.1) | Episode size cap. |
| `OLLAMA_URL`, `OLLAMA_MODEL` | graphiti (and api/worker as today) | as today | `OLLAMA_MODEL` keeps meaning the embedding model. |

The Go side gets a `config.LoadGraphiti(getenv) (*Graphiti, error)` beside `LoadLoom`. It is
called by the server (for the health probe and to show the UI) and by the worker (for the
tasks).

### 11.2 Compose

- **New services** in `docker-compose.yml`, both under profile `graphiti`:
  - `falkordb`: pinned by tag and digest at v6.2.0 or later (dual SSPLv1/AGPLv3), with a
    volume and no published port.
  - `graphiti`: built from `docker/Dockerfile.graphiti`, image
    `ghcr.io/aidan-bailey/weaver/graphiti:${IMAGE_TAG:-latest}`.
- **`ollama` and `ollama-init`** get profiles `[semantic-search, graphiti]`, so turning
  Graphiti on brings the embedder up.
- **Reachability:** only api and worker reach `graphiti`; it has no published port.
- **Environment:** like `assistant`, `graphiti` takes an explicit `environment:` list and
  no `env_file`, so it never sees the rest of `.env`.
- **`ollama-init`** pulls `nomic-embed-text`, and pulls `LLM_MODEL` too when
  `LLM_PROVIDER=openai`. It can't pull a Claude model, so the item's "pulls `LLM_MODEL`"
  becomes conditional.
- **CI:** `.github/workflows/ci.yml` adds `graphiti` to the image build and push lists and
  to the versioned tag loop (ci.yml:100-119).

### 11.3 The local route

`LLM_PROVIDER=openai` with Ollama needs the spike's settings:

- **Ollama service:** `OLLAMA_FLASH_ATTENTION=1`, `OLLAMA_KV_CACHE_TYPE=q8_0`,
  `OLLAMA_CONTEXT_LENGTH=16384`, `OLLAMA_NUM_PARALLEL=1`. The `ollama` service passes
  these through from `.env`, with empty defaults that keep today's behavior.
- **Requests:** `reasoning_effort: "none"` (thinking off), temperature 0.7, top_p 0.8,
  presence_penalty 1.5. Never temperature 0.
- **GPU reservation and memory:** the GPU reservation and the `ollama` service's 2 GB
  memory cap are host-specific. MANUAL_INSTALL documents an override rather than the base
  file changing.

16K, not the item's 8K: at 8K, prompts were silently cut to ~4K tokens.

### 11.4 Data leaving the machine

With the default provider, every ingested topic file's content, and every proposal's
files, go to the Anthropic API. `.env.template` and MANUAL_INSTALL say so next to
`LLM_PROVIDER`. Turning the feature on takes both `GRAPHITI_URL` and `LLM_API_KEY`, so it
can't happen by accident.

## 12. Tests

Following the root CLAUDE.md: test at the entry point the real client hits, with 80%+
coverage per package.

- **Go service tests** (in-package mocks, with the Graphiti client as an interface):
  - discovery's classification: curation skipped, versions before a tombstone skipped,
    tombstones pending;
  - per-file order, and waiting behind a retry;
  - round-robin across repositories;
  - backoff, then `failed`, and "retry failed" resetting them;
  - the orphan-graph sweep;
  - resolved pairs for both kinds of issue, so an accepted merge isn't proposed again;
  - a `413` becoming `skipped`;
  - health down leaving rows untouched;
  - the generation check dropping a stale result;
  - the same-version filter;
  - deleted invalidators restoring validity;
  - current facts and flags;
  - the ranking (golden cases for each rule), the left-out rule, the caps, and the
    fallback on `caught_up_at`;
  - issue detection, rejected keys, and the 5-per-run cap;
  - accept's compare-and-swap and its curation author;
  - resolved facts.
- **No self-ingestion:** accept a proposal, run discovery, and assert the curation version
  is `skipped` and the stub received no episode for it. `MEMORY.md` can't be stored at all
  (the existing test).
- **Go handler tests** (`httptest`): facts, proposals list, accept (`200`, `409` stale,
  `403` for a viewer), reject, regenerate, rebuild (`403` for a non-admin), and
  `GET /memories` returning `index_source`.
- **Repository tests:** the multi-file curation write's atomicity, and the delete mirror.
- **Python** (pytest, in Docker, §13):
  - routes with a fake LLM client and embedder against a real FalkorDB container;
  - an ingest returning edges with episodes;
  - the idempotent retry;
  - remove's response;
  - group wipe;
  - the size cap;
  - auth;
  - draft output validation.
- **E2E** (`docker-compose.e2e.yml`):
  - **The stub:** a `graphiti-stub` like `assistant-stub` (node, no dependencies,
    `/health`, `/__stub/reset`). It answers the service contract deterministically: each
    `- ` line becomes a fact, a line `- NOT: <text>` invalidates the matching fact from
    other files, and a draft removes the invalid fact's line (the builder settles the
    exact rules).
  - **One spec:**
    1. write two files through the API so that one invalidates the other;
    2. open the audit page and see the fact flagged in the panel and the sidebar;
    3. open Proposals, accept, and see a `curation` version in History and the flag
       cleared.

    The existing semantic-search spec still relies on no Ollama in E2E, which this
    doesn't change.
  - **Shared compose** (my call): the stub and `GRAPHITI_URL` go in the shared E2E
    compose, as `assistant-stub` does, so every spec runs with the feature on, as
    production would.
    - That turns on the ranked index and the facts panel for the existing memory specs.
      The plan re-runs the whole memory E2E set and fixes any assertion that depended on
      the path-sorted index.
    - The stub's `/__stub/reset` lets a spec start from an empty graph.

## 13. Repo work beyond the feature

- **`graphiti/`:**
  - the service, with `pyproject.toml` and a lockfile;
  - `docker/Dockerfile.graphiti`, with a `test` stage that runs pytest;
  - a `graphiti/CLAUDE.md` in the package-file shape. Coverage doesn't require one
    (lint.go:479-500 counts only Go and npm dirs), but the lint checks any it finds.
- **The Python toolchain lives only in the image** (my call). `make test-graphiti` runs
  the test stage through a small compose file beside a `falkordb` service, since a
  Dockerfile stage can't start a sibling container. The FalkorDB tests are required, not
  an optional marker. It joins `make test` and the CI `test-api` job; the runner already
  has Docker for E2E.
  - `mise.toml`, `flake.nix` and `scripts/check-toolchain.sh` don't change, so no host
    needs Python.
  - The Python version is pinned by the Dockerfile's base image.
- **The build's first step, before anything else depends on it:** run the real service
  against the spike's 12 files with `LLM_PROVIDER=anthropic`. This proves graphiti-core's
  `AnthropicClient` works with `claude-haiku-5-5`:
  - the forced tool call;
  - an explicit `max_tokens`, since the client otherwise asks for the model's full
    128,000 (anthropic_client.py:59-60, 225);
  - no temperature (the client already drops it, :107-111).

  It also records the cost and time against run 6.
  - **Effort:** the spike ran Haiku at effort low through Claude Code. If the API accepts
    an effort setting for `claude-haiku-5-5` alongside a forced tool call, the service
    sets `low` through a thin `AnthropicClient` subclass, matching what the spike
    measured (my call). Checked 2026-12-07: the API accepts it, but `low` failed the bar
    and saved nothing, so the service sends no effort setting (§5).
  - **The bar** (my call): the 12-file run passes when:
    - every episode ingests, with no failed calls;
    - v2 of `loom-job-locks.md` invalidates v1's "not pushed" fact;
    - the identical re-ingest invalidates nothing;
    - it costs under $0.50, about twice run 6's API-price estimate without Claude Code's
      overhead.
  - **On a miss:** the build stops and reports to the owner with the numbers. The design
    doesn't pre-pick a fallback model or client.
- **Docs:**
  - `.env.template`: a commented `# --- Memory facts (Graphiti, optional) ---` block with
    `@manual` annotations.
  - MANUAL_INSTALL.md: a new section with the variable table, the data-leaving note and
    the local route.
  - docs/ARCHITECTURE.md: the service, the queue, the facts copy, the ranking and the
    ports.
  - README_DEV.md: running the `graphiti` profile.
- **Strings:** every new string in every locale.

## 14. Left to the builder

- Table and column names, and how the copy indexes for the queries in §8 to §10.
- The FastAPI layout and the exact graphiti-core wiring, including the cross-encoder
  placeholder.
- The extraction and drafting prompts' wording, within §7.1 and §10.2.
- The exact backoff numbers, the lease length and the budgets, within §7.3.
- Visual details of the panel, the flags and the proposals list, within the sketches and
  the existing memory components' style.
- The E2E stub's rules.
- Whether the local route's `OLLAMA_CONTEXT_LENGTH` changes `nomic-embed-text`'s
  behavior. If it does, use a Modelfile-derived model for `LLM_MODEL` instead.

## 15. Changes from the item, and who decided

| Item says | Design does | Decided by |
|---|---|---|
| Ollama `qwen3:8b` for extraction, all local | Anthropic Haiku 5.5 by API key by default; Ollama stays as `LLM_PROVIDER=openai` | Owner (2026-12-07) |
| `num_ctx` 8192 | 16384, plus flash attention and a q8_0 KV cache, on the local route | Spike |
| `ollama-init` pulls `LLM_MODEL` | Only when `LLM_PROVIDER=openai` | Follows from the owner's decision |
| Facts read from Graphiti (implied) | Copied into Postgres at ingest | Owner (option 1) |
| Index cached in its own table, rebuilt after ingestion, debounced | Computed per request from the facts copy | Mine |
| UI hidden when Graphiti or Ollama is down | Shown with a "paused" note; the index keeps ranking | Mine |
| "Hasn't caught up" falls back | Falls back until the first backfill or rebuild finishes | Mine |
| Rebuild is an admin action | System admin, in the `/admin` group | Mine |
| Episodes carry the whole file | Unchanged, with a size cap per provider | Mine (the cap) |
| (not covered) | Invalidations are sticky; a person clears stale ones in an audit | Owner (2026-12-07) |
| Failed versions are retried | Backoff, then `failed`; a "retry failed" action for memory writers | Mine |
| (not covered) | Hourly sweep drops graphs of deleted repositories | Mine |
| FalkorDB | Kept after comparing the other backends (§6.5); pinned at v6.2.0 or later | Mine, pending the owner's word |
