# Dev Server Mock Data Generator — Design

## Intent and Why
Running `make dev` starts Weaver with only the bare minimum startup seed (`admin` user, `default` namespace, default workflows, limits, and deny lists in `api/cmd/server/main.go`). Developers testing UI flows, multi-namespace switching, repository linking, and project boards have to create namespaces, repositories, projects, and tasks manually. We want a lightweight, extensible dev-only mock data generator that populates realistic sample data on demand and is structured so new entity types can be added cleanly later.

## Goals, Non-Goals, Anti-Goals
- **Goals:**
  - Seed sample namespaces, namespace repositories, projects (with assigned repositories), and work items (with varied types, priorities, statuses, labels, and repository links).
  - Keep the generator generic and modular so future stages (users, teams, milestones, comments, relations, time entries, etc.) plug in without rewriting existing ones.
  - Run idempotently by default so repeated runs don't fail on duplicate slugs or project keys.
- **Non-Goals:**
  - Not a high-volume load/benchmark generator, and not run automatically in production or `make test-e2e`.
  - Not seeding attachments/binary objects in Silo or triggering live external GitHub API calls.
- **Anti-Goals:**
  - Don't bake dev fixture data into the production `api/cmd/server` binary.
  - Don't resurrect mock items during `air` hot-reloads when a developer intentionally deletes them while testing.
  - Don't leave seeded GitHub repositories in a broken `error` sync state when developing offline.

## Constraints
- Follow `api/CLAUDE.md`: inject dependencies via constructors (no global state or `init()`), wrap errors with context, keep timestamps in UTC, and hold any new Go package (`api/internal/devseed`) to 80%+ test coverage with in-package mocks.
- `NamespaceService.CreateNamespace` rejects requests unless `model.SettingNamespacesEnabled` (`namespaces_enabled`) is `true` in `system_settings`.
- `ProjectService.Create` requires a namespace ID on the `context.Context` (`model.NamespaceIDFromContext`) and enforces 2–5 character uppercase project keys.
- `WorkItemService.Create` creates items in an open workflow status; moving items to `in_progress` or `done` statuses requires a transition via `WorkItemService.Update` so `resolved_at` and events stay consistent.
- `SourceRepoService.CreateNamespaceRepo` publishes `repository.sync` for GitHub URLs, which causes the worker to query `GITHUB_API_URL`.

## Approaches Considered
1. **Standalone Go CLI (`api/cmd/seed` + `make dev-seed`) — Selected**
   - Wires the existing `service` and `repository` constructors in a separate binary invoked via `make dev-seed` (reading `.env`).
   - *Tradeoffs:* Keeps the production server binary clean and avoids re-seeding on `air` restarts; requires running `make dev-seed` explicitly.
2. **Startup flag in `api/cmd/server` (`DEV_SEED=true`)**
   - Hooks into `api/cmd/server/main.go` after `SeedDefaultNamespace`.
   - *Tradeoffs:* Zero-command startup on a fresh DB, but mixes dev fixtures into the server binary and risks re-creating deleted items across `air` hot-reloads.
3. **HTTP client script (`scripts/dev-seed`) against `:8080`**
   - Logs in as the seeded admin and calls the REST API.
   - *Tradeoffs:* Exercises HTTP handlers, but requires the API server running first, hits auth rate limits (`DefaultAuthRateLimit`), and triggers live GitHub sync attempts on GitHub URLs.

**Why Approach 1:** Keeps production code untouched, runs independently of `air` restarts, respects service-layer invariants, and scales naturally via CLI flags and composable stages.

## Architecture & Extensibility
- **Package layout:**
  - `api/internal/devseed`: reusable seeding engine with zero CLI/flag coupling.
  - `api/cmd/seed`: CLI entrypoint reading `.env` / `config.Load()`, wiring DB + NATS (optional fallback to `workers.NoopPublisher`) + repositories/services, and invoking `devseed.Runner`.
  - `Makefile`: `dev-seed` target (`set -a && . ./.env && set +a && cd api && go run ./cmd/seed`).
- **Composable stage pipeline:**
  - `Stage` interface: `Name() string` and `Run(ctx context.Context, state *State) error`.
  - `State` struct: holds `Options` (counts, deterministic PRNG `*rand.Rand` from `--seed`, `--only` stage filter), `AuthInfo` for the seeded admin actor, and accumulated maps/slices of created entities (`Namespaces`, `ReposByNamespace`, `Projects`, `WorkItems`) so downstream stages can link to upstream records.
  - Initial ordered stages: `namespaces` → `repositories` → `projects` → `tasks`. Future stages (e.g., `users`, `teams`, `milestones`, `comments`) register into the same slice.
- **Data generation & idempotency:**
  - Deterministic word/template pools driven by `--seed` (default fixed seed) and count flags (`--namespaces`, `--repos`, `--projects`, `--tasks`).
  - `namespaces` ensures `SettingNamespacesEnabled` is `true`, then creates/reuses namespaces by deterministic slug (applying valid icons/colors from `model.ValidNamespaceIcons` / `model.ValidNamespaceColors`).
  - `repositories` registers namespace repositories via `SourceRepoService` using offline-safe `generic` URLs (or seeds GitHub metadata directly via `SourceRepoRepository` if GitHub-provider entries are included) so repos stay healthy without network access.
  - `projects` creates projects in each seeded namespace (skips existing keys), assigns namespace repositories to each project via `SourceRepoService.AssignProjectRepo`.
  - `tasks` ensures each seeded project reaches the requested task count via `WorkItemService.Create` (varied types, priorities, labels, and linked project repos) and transitions a subset via `WorkItemService.Update` so boards show `todo`, `in_progress`, and `done` items.

## Left to the Builder
- Exact default counts (e.g., 2–3 namespaces, 2–3 repos per namespace, 2 projects per namespace, 8–12 tasks per project) and realistic template strings.
- Exact flag names and `devseed.Runner` helper ergonomics.
- Whether `SourceRepo` entries use `generic` URLs only or also pre-populate synced `github` metadata directly through `SourceRepoRepository`.
- Updating `README_DEV.md` to document `make dev-seed`.
