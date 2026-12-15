# Running E2E specs against the dev server

**Symptom:** admin or metrics specs fail against `make test-e2e-dev` but pass in `make test-e2e`; tests start failing with 429s after a few runs; Playwright hits `:3000` when you expected Vite.

**Cause:** the dev server is not the stack the suite targets. In `make test-e2e` the frontend is served by the API, so root-level routes like `/metrics` resolve; `make test-e2e-dev` targets Vite (`:5173`), which proxies only `/api`, so those routes get the SPA shell.

**Rule:** run the full suite with `make test-e2e`; use the dev server only for a few targeted specs.

## Procedure

1. Start the stack with `make dev`.
2. Run one spec, pointing Playwright at Vite: `cd test/e2e && BASE_URL=http://localhost:5173 npx playwright test <spec>`. `make test-e2e-dev` takes no spec and runs the whole suite.
3. Before calling the change done, run `make test-e2e`: the containerized stack (Postgres, Silo, NATS, Mailpit, API, worker, web, Playwright) is what CI runs.

## Traps

- **`make test-e2e` in two worktrees at once tears both down.** `scripts/e2e-docker.sh` always uses the Compose project `weaver-e2e` and starts with `docker compose down -v`, so a second run kills the first mid-suite: an empty Playwright log, or a stray failure in whichever spec was running. Queue E2E runs with `loom job run --lock weaver-e2e …`, or run the stack under a project name of your own (`docker compose -f docker-compose.e2e.yml -p weaver-e2e-<branch> …`). The file binds no host ports, so separately named stacks can run side by side.
- **A cancelled `make test-e2e` leaves its stack running.** `loom job cancel` ends `make`, but the containers of `scripts/e2e-docker.sh` stay up, and Playwright keeps running the suite outside the queue with nothing reading its result. The next run's opening `down -v` clears them, but until then they hold memory the queue doesn't count. After cancelling, tear the stack down: `docker compose -f docker-compose.e2e.yml -p weaver-e2e down -v --rmi local --remove-orphans`, but only when no other session's E2E job holds `weaver-e2e` (`loom job list`).
- **A failing `admin` spec skips every later project.** `chromium-setup` depends on `admin`, `admin-assistant`, `admin-assistant-runs`, `admin-assistant-waiting`, `admin-item-checks`, `admin-item-findings`, `admin-assistant-agents-dock`, `admin-assistant-agent-runs` and `admin-assistant-agents`, so one admin failure leaves the main suite as "did not run". To run the rest on your own stack: `up -d --scale playwright=0`, then `run --rm -v <vol>:/e2e/.auth playwright --project setup`, then `--project admin --no-deps tests/admin/system-projects.spec.ts` (it turns namespaces on, which `customer-role` and the namespace specs need), then, in this order, `--project admin-assistant --no-deps`, `--project admin-assistant-runs --no-deps`, `--project admin-assistant-waiting --no-deps`, `--project admin-item-checks --no-deps`, `--project admin-item-findings --no-deps`, `--project admin-assistant-agents-dock --no-deps`, `--project admin-assistant-agent-runs --no-deps` and `--project admin-assistant-agents --no-deps` (the agentic workflow, assistant runs, waiting-chat, item checks, item findings, agents dock, agent runs and agents admin page specs; each project depends on the one before it, and `chromium-setup` waits on all of them), then `--project chromium-setup --no-deps`, then `--project chromium --project namespace --no-deps`. The named volume carries `setup`'s login to the later runs, since each `run --rm` is a fresh container.
- **Pass `BASE_URL` explicitly.** `test/e2e/playwright.config.ts` loads dotenv from `test/.env` (its relative path resolves from `test/e2e/`, though the comment beside it says the repo root), and that file is not committed, so `BASE_URL` comes only from your shell. A shell that sourced the root `.env` has `BASE_URL` pointing at `:3000` (nginx), not Vite.
- **Login is rate-limited.** `/auth/login` allows 10 requests a minute per IP and each `testUser` spends 3, so more than about 3 dev-server tests in a minute hit 429s. Wait a minute or run fewer specs.
- **The `admin` project mutates global settings.** It runs before `chromium-setup` (`test/e2e/tests/chromium.setup.ts`), which configures SMTP (Mailpit) and auth providers. Running a main-suite spec alone against a dev database that never ran those setup projects tests a different configuration.
- **Project matching uses the full path.** The `namespace` project's `testMatch: /namespace/` (and `chromium`'s matching `testIgnore`) test the absolute file path. So in a checkout or worktree whose directory name contains `namespace`, every spec moves into the serial `namespace` project and `chromium` runs nothing. The Docker runner's `/e2e/tests/...` paths are unaffected. Check with `npx playwright test --list`.

## What the gates won't tell you

A spec that passes on the dev server can still fail in `make test-e2e` (served by the API, `workers` and `retries` set for Docker), and the reverse for any root-level route.
