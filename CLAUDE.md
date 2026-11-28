# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project

Weaver — a self-hosted task and ticket management system, forked from Taskwondo (see
`NOTICE.md`). Monorepo with a Go REST API (`api/`), React frontend (`web/`), MCP server
(`mcp/`), Claude Desktop MCP bundle (`mcpb/`), and Playwright E2E tests (`test/e2e/`).

## Commands

The toolchain comes from `mise.toml` at the root — Go, Node, npm and `air`, all pinned.
[mise](https://mise.jdx.dev) is the only thing `make setup` asks you to install (Docker
and `openssl` aside, which it warns about), the Makefile puts the pinned tools on `PATH`
for every target, and `make check-toolchain` — a prerequisite of every build and test
target — fails when a `go.mod`, a Dockerfile, the CI workflow or `mise.lock` declares a
version the pin disagrees with. `mise.lock` is committed and holds a checksum per tool
per platform; run `mise lock` after changing any pin, and change every file
`scripts/check-toolchain.sh` checks in the same commit. See
[README_DEV.md](README_DEV.md#toolchain-pins).

Only `make` targets get the pinned tools automatically. A bare `cd api && go test ./...`
uses whatever is on `PATH` unless the shell has mise activated (`make setup-shell`); use
`mise exec -- <cmd>` when it isn't.

Run `make help` for the full list of Make targets (setup, dev, test, build, migrate, release, etc.).
Requires `.env` — copy from `.env.template` (`make setup` generates it via `install.sh`).

`make test` runs `test-api` (`go test ./... -v -race -cover`) + `test-mcp` + `test-web`
(`npm ci`, Vitest, `tsc -b && vite build`) + `lint-ci`. New migrations come from
`make migrate-new name=<snake_case>`, which creates the next numbered up/down pair.

Commands not covered by `make help`:

```bash
# Go tests — single package / single test
cd api && go test ./internal/handler/... -v -race
cd api && go test ./internal/service/... -v -run TestName

# Frontend — lint / typecheck only (no Make target)
cd web && npm run lint
cd web && npm run typecheck

# Migrations also run automatically on API startup.
# `-migrate-only` runs them and exits (useful for init containers / CI):
cd api && go run ./cmd/server -migrate-only   # what `make migrate` runs, with .env sourced
/bin/weaver -migrate-only                     # the same flag on the built API image
```

## Architecture

### Go API (`api/`)

Module `github.com/aidan-bailey/weaver` builds two binaries: `cmd/server` (HTTP API) and
`cmd/worker` (async jobs, see below). Internal packages follow `handler → service → repository`
dependency direction (never reversed). Interfaces are defined by the consumer.

```
api/internal/
  config/       — Env-based configuration
  database/     — DB connection + migration runner
    migrations/ — Numbered SQL files (000001_*.up.sql / *.down.sql), append-only
  handler/      — HTTP handlers (chi router), DTOs, request/response parsing
  middleware/   — Auth (JWT + API key), CORS, logging, rate limit, etc.
  model/        — Domain structs + error sentinels (ErrNotFound, ErrForbidden, ErrConflict, ErrValidation, ErrInvalidTransition)
  repository/   — SQL queries implementing service interfaces
  service/      — Business logic, RBAC authorization
  storage/      — Storage interface + S3 implementation (MinIO client; the stack runs Silo)
  workers/      — NATS JetStream dispatcher, scheduler and task handlers for cmd/worker
```

### Async events: API → NATS JetStream → worker

- Services take a `service.EventPublisher` via `SetPublisher` (wired in `cmd/server/main.go`)
  and publish to the JetStream stream `WEAVER` on subject `weaver.<name>`.
- If `NATS_URL` is unset, the server falls back to `workers.NoopPublisher`. Every API call
  still succeeds, but no notifications, emails or search indexing happen. When those "don't
  fire" in dev, check NATS and the worker first.
- The worker's `Dispatcher` (`api/internal/workers/dispatcher.go`) queue-subscribes each
  registered `Task` to `weaver.<Task.Name()>`: manual ack, 30s ack wait, at most 3 deliveries.
  The `Scheduler` runs `PeriodicTask`s on intervals (`stats.summarize`, `sla.monitor`,
  `oncall.rotation`, `token.cleanup`).
- Adding an event takes three edits: the `Publish("<name>", evt)` call in the service, a
  `Task` in `api/internal/workers/` whose `Name()` returns the same string, and
  `dispatcher.Register(...)` in `cmd/worker/main.go`. Nothing at compile time links the
  publisher's string to `Name()`, so a typo just drops the event.

### Semantic search

Embeddings are stored in Postgres with pgvector (`pgvector/pgvector:pg16`) and computed with
Ollama. Ollama only runs under the compose profile `semantic-search`; `make dev-services`
enables that profile. Indexing goes through the `embed.index` / `embed.delete` events
(`api/internal/service/embed_publish.go`) and is gated by the semantic-search system setting
(`FeatureFlagCache`, 60s TTL). The server probes Ollama in the background, and search falls
back to full-text search when Ollama is unavailable.

### React Frontend (`web/src/`)

```
api/          — Axios client functions (one file per domain)
components/ui/— Reusable primitives (Button, Input, Modal, Badge, DataTable, etc.)
components/workitems/ — Domain components (BoardView, CommentList, WorkItemForm, etc.)
contexts/     — Auth, Theme, Language, Notification contexts
hooks/        — TanStack Query hooks (useWorkItems, useProjects, useWorkflows, etc.)
i18n/         — en.json (all UI strings), init config
pages/        — Page components
```

Path alias: `@/` → `src/`. Vite proxies `/api` to `:8080` in dev.

### MCP server (`mcp/`)

Separate module `github.com/aidan-bailey/weaver/mcp`: a stdio MCP server that calls a running
Weaver instance over HTTP, configured by `WEAVER_URL` and `WEAVER_API_KEY`.

### Key Patterns

- **Routing**: chi router. URL identifiers are project keys (not UUIDs): `/projects/:projectKey/items/:itemNumber`
- **Work item numbers**: Per-project sequential integers, incremented atomically during insert
- **IDs**: UUIDv7 for time-ordered entities (work items, events), UUIDv4 elsewhere
- **Auth**: JWT + API key (`wvk_<hex>`) middleware. Passwords bcrypt-hashed, API keys SHA-256 hashed.
- **Pagination**: Cursor-based (last item ID), not page numbers
- **Soft deletes**: All queries filter `WHERE deleted_at IS NULL`
- **Workflow statuses**: Categories (todo, in_progress, done, cancelled) drive resolved_at and board column logic

## Conventions

### Go
- **Logging**: zerolog only. Use `log.Ctx(ctx)` for contextual logging.
- **Context**: `context.Context` as first param everywhere (`_ context.Context` if unused)
- **Interfaces**: Define in the consumer package, not the provider. `service` defines repo interfaces; `repository` implements them.
- **Errors**: Wrap with context: `fmt.Errorf("creating work item: %w", err)`. For user-facing validation errors that need localization, use `model.NewKeyedError(sentinel, "error_key", "english message", params)` — the handler layer automatically extracts the key via `writeErrorFromService`.
- **Error keys**: Stable, snake_case identifiers (e.g. `namespace_slug_reserved`, `project_key_in_use`). Never rename once released. Add the corresponding `errors.<key>` i18n entry to all language files.
- **No global state.** Dependency injection via constructors. No `init()` except in `main`.
- **All times UTC** in the database. Convert to user timezone only in the frontend.

### Commits
- Prefix the message with `[DISPLAY_ID]` (e.g. `[TF-141]`, `[PROJ-23]`) when a work item display ID is provided. The display ID format is `<PROJECT_KEY>-<NUMBER>`.
- Never add a `Co-Authored-By` trailer. `.githooks/commit-msg` rejects any message containing it (case-insensitive); `make setup` turns the hook on with `git config core.hooksPath .githooks`.

### React/TypeScript
- **i18n**: All UI strings in `web/src/i18n/en.json`. Use `const { t } = useTranslation()` in every component. `<Trans>` for JSX with embedded HTML. Module-level arrays with display strings must be inside component body. Interpolation: `{{var}}`. Pluralization: `_one`/`_other` suffixes. Any key added to `en.json` must also be added to all other language files.
- **Adding a new locale**: four places must stay in sync — (1) create `web/src/i18n/<code>.json` with a full translation of `en.json`, (2) import it in `web/src/i18n/index.ts` and add it to the `resources` map, (3) add the code to the `Language` type union in `web/src/contexts/LanguageContext.tsx`, (4) add an entry to the `SUPPORTED_LANGUAGES` array in the same file. The i18n Vitest suite will fail if keys drift between locales.
- **API errors**: Use `getLocalizedError(err, t, 'fallback.key')` from `@/utils/apiError` to display API errors. Never extract `error.message` manually. The helper resolves `error_key` → i18n translation with params, falling back to the raw message then the fallback key.
- **Destructive actions**: Always `<Modal>` with cancel/confirm. Never `window.confirm()`.
- **Success feedback**: Inline green checkmark (`<Check>` from lucide-react), never layout-shifting toasts. Pattern: `savedId` state + `setTimeout(~2s)`.
- **Settings pages**: Danger Zone is always the last section.
- **Shared inputs**: Never derive a visible label decoration from `required` in `Input`/`Select` — it changes the accessible name of every required field in the app and breaks `getByLabel(..., { exact: true })` in E2E. Opt in per field (`requiredMarker`) and mark the decoration `aria-hidden`.
- **Navigation catalog**: every navigable page and sidebar section must be reachable from the Cmd/Ctrl+K command palette (`web/src/components/CommandPalette.tsx`). `AppSidebar`, `PreferencesSidebar`, `SystemSettingsSidebar` and the palette's catalog (`web/src/utils/navigationCatalog.ts`) all render from the shared builders in `web/src/utils/sidebarNav.ts` — adding the page to the right builder there is the whole edit, and the palette picks it up for free. Only a page with no sidebar entry needs a hand-written entry in `buildNavigationCatalog`, and a whole new sidebar section needs its new builder wired into `buildNavigationCatalog` too (`navigationCatalog.test.ts` fails until it is).
- **Gating navigation entries**: labels come from `t(...)`, so a new page needs its i18n key in `en.json` **and every other locale**. A gated page must carry in the catalog the same gate it has in the sidebar and the route guard — use the predicates `isSystemAdmin` / `isCustomerOnly` / `isCustomerProject` from `web/src/utils/sidebarNav.ts` (there is no `isSystemAdmin` field on the user; the gate is `global_role === 'admin'`). A palette row that 403s on click is a bug, not a cosmetic issue.
- **Tooltips**: Never use the native HTML `title` attribute for tooltips. Use the stylized Tailwind pattern: wrap the trigger with `relative group/<name>` and render an absolutely-positioned `<span>` child with `pointer-events-none absolute ... px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/<name>:opacity-100 transition-opacity`. See `WorkItemDetailPage.tsx` (pencil edit button) and `AppSidebar.tsx` for canonical examples.

### API Compatibility
Always ask before making breaking API changes. Deprecation pattern: keep old param working, log warning, reject requests using both old and new params (400).

## Services & Ports

| Service    | Dev Port | Prod Port |
|------------|----------|-----------|
| Web (Vite) | 5173     | 3000 (nginx) |
| API        | 8080 (local only) | internal (via nginx `/api` proxy) |
| PostgreSQL | 5432     | -         |
| Silo object storage (compose service `minio`) | 9000/9001 | - |
| NATS       | 4222 (monitor 8222) | - |
| Mailpit (dev only; all dev email lands here) | 8025 UI / 1025 SMTP | - |
| Ollama (`semantic-search` profile) | 11434 | - |

The API is not exposed directly in Docker — all API traffic goes through the nginx container's `/api` reverse proxy. Port 8080 is only used when running the API locally with `make dev-api`.

`make dev` runs the API (`air`, `api/.air.toml`), Vite and the worker (`air -c .air-worker.toml`)
in one terminal, after `dev-services` starts Postgres, Silo, NATS, Mailpit and Ollama.
`make dev-stop` also stops the `semantic-search` profile.

Health: `GET /healthz` (liveness), `GET /readyz` (readiness + DB ping)

### Object storage is Silo, under MinIO names

The image is Silo (`pgsty/silo`, a MinIO fork), but the compose services are still `minio` /
`minio-init`, the env vars `MINIO_*`, and the Go type `storage.NewMinIOStorage`. Don't rename
them, because existing installs' volumes and `.env` files depend on them. `pgsty/silo` and
`pgsty/mc` are pinned by tag **and** digest in both `docker-compose.yml` and
`docker-compose.e2e.yml`. Bump all four together, then run `make test-storage-migration`
(needs `docker login ghcr.io` for the private MinIO mirrors). Operator runbook:
`docs/minio-to-silo-migration.md`.

## Test Patterns

**Coverage target:** 80%+ per package. Skip only when the remaining paths would require disproportionate complexity (mocking transactional boundaries, platform-specific code, etc.) — document the reason in the test file if so.

**Test at the same entry point the real client hits.** A service-level test is not a substitute for a handler-level test: handlers contain their own input validation, auth checks, and response shaping that service tests will silently skip. If a bug can be triggered by an HTTP request, there must be a test that sends the same HTTP request. The same rule applies in the frontend: if a bug is visible in the UI, an E2E test should exercise the UI flow — not just the hook or API wrapper underneath.

### Go (`api/`)
In-package mocks (mock structs implementing repository interfaces) and `httptest` for handler tests. Chi router is wired up in tests when URL params are needed. Tests live alongside source files.

### MCP server (`mcp/`)
`make test-mcp` (also part of `make test`). Tool handlers are tested at their own entry point: an `httptest` server standing in for the API, `WEAVER_URL`/`WEAVER_API_KEY` set with `t.Setenv`, and `activeNamespace` pinned so `getClientForDisplayID` resolves without a search round trip. See `mcp/tools_test.go`.

### Frontend (`web/`)
Vitest for unit tests. Tests use `*.test.ts` naming and live alongside source files. Covers i18n validation (missing keys, extra keys, placeholder consistency, untranslated values) and the pure helpers under `web/src/utils/` (navigation catalog, palette matching, key sequences). No component tests — functional coverage comes from E2E.

Vitest runs with **no DOM environment**, so a module a unit test imports must not reach `@/api/client` — it touches `localStorage` at import time and the import blows up. Either `vi.mock` it, or extract the pure part into a client-free module: that is why `toUrlSegment` / `fromUrlSegment` live in `web/src/utils/namespaceUrl.ts` rather than in `useNamespacePath.ts`. `sidebarNav.ts` and `navigationCatalog.ts` must stay client-free for the same reason.

### E2E (`test/e2e/`)
Playwright with `*.spec.ts` naming. Tests organized by domain under `test/e2e/tests/` (admin, auth, milestones, navigation, preferences, projects, queues, teams, workitems).

Key infrastructure:
- **Fixtures** (`test/e2e/lib/fixtures.ts`): extends Playwright's base test with `testUser` and `testProject` fixtures that auto-create isolated users and projects per test
- **API helpers** (`test/e2e/lib/api.ts`): 100+ typed functions for setting up test data via API (work items, comments, relations, milestones, etc.)
- **Multi-project setup**: auth.setup.ts → admin tests → chromium.setup.ts → main suite → cleanup.teardown.ts
- **Fully containerized**: `make test-e2e` runs the entire stack in Docker (Postgres, Silo, NATS, Mailpit, API, worker, Web, Playwright)

**Use `make test-e2e` for the full suite.** There the frontend is served by the API, so root-level routes like `/metrics` resolve. `make test-e2e-dev` targets Vite (`:5173`), which only proxies `/api` — admin/metrics specs get the SPA shell and fail. Use the dev server for targeted specs only, passing `BASE_URL=http://localhost:5173` (`playwright.config.ts` loads dotenv from `test/.env`, which does not exist, and `.env` points `BASE_URL` at `:3000`). `/auth/login` is rate-limited to 10 req/min per IP and each `testUser` spends 3, so more than ~3 dev-server tests in a minute hit 429s.

## Design specs

`docs/specs/oauth.md` (an OAuth authorization server) and `docs/specs/remote_mcp.md` (a remote
MCP server) are `status: draft` designs that haven't been built. The OAuth *login* that exists
today (Discord, Google, GitHub, Microsoft) is a different feature.
