# graphiti

A Python service, built only through `docker/Dockerfile.graphiti`, that wraps graphiti-core over FalkorDB behind a FastAPI app (`graphiti/app/main.py`): `graphiti/app/graph.py` is the only module that talks to FalkorDB or the embedder, and `graphiti/app/settings.py` reads every environment variable. Weaver's Go API is its only client, over a bearer token.

## Rules when modifying this package

- **Keep `graphiti-core` pinned to one exact version in `graphiti/pyproject.toml`, and bump it only after re-running the service against real memory files.** Extraction, dedup and `remove_episode` behaviour changes between releases, so an unpinned bump changes what facts the graph holds. **Convention** — facts that drift or vanish after a rebuild, with no error.
- **Keep telemetry off: `GRAPHITI_TELEMETRY_ENABLED=false` stays set in `docker/Dockerfile.graphiti`.** Graphiti reports usage to PostHog unless told not to, and the episodes are users' private notes. **Convention** — repository memory leaving the installation silently.
- **Never ingest curation output or a MEMORY.md index as an episode.** The service ingests whatever the Go API sends, so the guard lives in the Go API's ingestion code, not here; curation writes would re-enter the graph and feed on themselves. **Enforced** on the Go side by the API's ingest tests, not by this package.
- **Change dependencies only by editing `graphiti/pyproject.toml` and running `uv lock`, and commit `graphiti/uv.lock` with it.** The image installs with `uv sync --frozen`, which fails on a lockfile that disagrees with `pyproject.toml`, so a hand-edited lock or an unlocked add never reaches a build. **Enforced** by the image build in `make test-graphiti`.
- **Run the tests only through `make test-graphiti`.** Python exists only in the image (`mise.toml` pins none, and no host needs it), and the FalkorDB tests need the compose `falkordb` service, which the make target starts and removes. **Convention** — a bare `pytest` on a host Python tests against other versions, or skips the graph tests.
- **Keep the FalkorDB image in `graphiti/docker-compose.test.yml` pinned by tag and digest together, at 6.2.0 or later.** A digest wins over its tag, so a half-bump runs a version the tag doesn't name, and before 6.2.0 the licence is SSPLv1 only. **Convention** — tests run on a different engine than the tag says.
