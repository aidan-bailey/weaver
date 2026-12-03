# Running the dev stack from a git worktree

**Symptom:** after running a branch's migrations in a worktree, the main checkout's API won't start, or it reports a migration version it has no file for. Or `docker compose up` in the worktree fails with "port is already allocated", or reuses containers you didn't expect.

**Cause:** `docker compose` takes its project name from `COMPOSE_PROJECT_NAME` in `.env` (`weaver`), not from the directory. A worktree that copies the main checkout's `.env` therefore shares the main checkout's containers and its Postgres volume, and its host ports. Migrations from the branch then land in the main checkout's dev database, which golang-migrate refuses to run against once the branch's migration files are gone.

**Rule:** give a worktree's `.env` its own compose project and ports before you start any service.

## Procedure

1. Copy the main checkout's `.env` into the worktree. `.env` is gitignored.
2. In the worktree's `.env`, set `COMPOSE_PROJECT_NAME` to a unique name (e.g. `weaver-<branch>`) and `POSTGRES_PORT` to a free port. Then change the port in `DATABASE_URL` to match.
3. Start only what the task needs. For example, `docker compose up -d postgres` is enough for `make migrate`. Add `minio minio-init nats` to run the API and worker.
4. When you're done, `docker compose down -v` in the worktree removes only that project's containers and volumes.

## Traps

- **Check the host ports first** (`ss -ltn`). A Postgres installed on the host can hold `5432` even when no container is running.
- **`make test-e2e` is isolated from the dev stack, but not from another worktree's run.** It uses its own compose file and publishes no host ports, but its project name is always `weaver-e2e` (`scripts/e2e-docker.sh`) and it starts with `down -v`, so a second run started in another worktree tears the first one's stack down mid-suite (it fails with `container ... dead or marked for removal` and no Playwright logs). Run one at a time; under loom, submit it with `--lock compose:weaver-e2e`.
- **A worktree whose path contains `namespace`** puts every spec in the `namespace` Playwright project when you run the dev-server suite, because `test/e2e/playwright.config.ts` matches the full path. See `e2e-dev-server.md`.

## What the gates won't tell you

Nothing checks which database a worktree's `.env` points at. A shared volume shows up only when the main checkout next starts.
