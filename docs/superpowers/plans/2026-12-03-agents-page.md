# Agents Page Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A project-level Agents page, between Repositories and Queues, listing the project's active agent sessions with item, repository, status and start time, each linking to the item's Agent tab.

**Architecture:** A new read-only endpoint `GET /{ns}/projects/{key}/agent-sessions/active` returns active `loom_sessions` rows joined with their work item and repository, newest first, from the rows the worker's `loom.sync` keeps fresh. The web app adds a nav entry gated on `loom_enabled` and a page that polls the endpoint every 30 s.

**Tech Stack:** Go (chi, database/sql), React + TanStack Query + i18next, Playwright.

**Spec:** `docs/superpowers/specs/2026-12-03-agents-page-design.md`

## Global Constraints

- Commit messages start with `[ADEVT-44]`; no `Co-Authored-By` trailer (the commit hook rejects it).
- Run Go through `nix develop -c` (mise is absent on this machine), e.g. `nix develop -c sh -c 'cd api && go test ./internal/handler/ -run X -race'`; heavy runs go through `loom job run`.
- Viewer access and up (`agentReadRoles`); a non-member gets 404, anonymous 401 — same as `ListProject`.
- The existing `GET …/agent-sessions` response stays unchanged.
- Times leave the API in UTC; the page converts to local time.
- Every new UI string goes in `web/src/i18n/en.json` (flat dotted keys) and every other locale file (`ar de es fr ja ko pt zh`), translated.
- The nav entry and page are hidden/inert while `loom_enabled` is false, like the Agent tab.

## Review Focus

- A session whose repository was deleted (`source_repository_id` NULL): row still listed, repository shown as "—" (repository test pins LEFT JOIN; page renders `—`).
- A session on a deleted work item: never listed (query filters `deleted_at IS NULL`).
- A session still `starting` (no `session_group` yet) or with a `sync_error`: listed with the Starting / Can't reach loom badge, not dropped.
- Loom turned off while the page is open or bookmarked: no request fires, the page shows a "not enabled" note instead of an error.
- Ended sessions (including one ended by deleting its item) drop off without a reload, within the 30 s poll.

---

### Task 1: API — active sessions endpoint

**Files:**
- Modify: `api/internal/model/loom_session.go` (add type)
- Modify: `api/internal/repository/loom_session.go` (query + method)
- Modify: `api/internal/repository/loom_session_test.go`
- Modify: `api/internal/service/agent_session.go` (interface method + service method)
- Modify: `api/internal/service/agent_session_test.go` (fake + test)
- Modify: `api/internal/handler/agent_session.go` (DTO + handler)
- Modify: `api/internal/handler/agent_session_test.go` (route in test router + test)
- Modify: `api/cmd/server/main.go:740` (route)
- Modify: `docs/ARCHITECTURE.md` (one line beside the ADEVT-41 `agent-sessions` entry)

**Interfaces:**
- Produces (Go):
  - `model.ActiveLoomSession struct { LoomSession; ItemNumber int; ItemTitle string; RepoName *string; RepoFullName *string }`
  - `(*LoomSessionRepository).ActiveForProject(ctx context.Context, projectID uuid.UUID) ([]model.ActiveLoomSession, error)`, added to the service's `AgentSessionRepository` interface
  - `(*AgentSessionService).ListActiveForProject(ctx, info *model.AuthInfo, projectKey string) ([]model.ActiveLoomSession, error)`
  - `(*AgentSessionHandler).ListActive(w, r)` on `GET /{namespace}/projects/{projectKey}/agent-sessions/active`
- Produces (JSON): an array of every `agentSessionResponse` field plus `"item_number": int`, `"item_title": string`, `"repository_name": string|null` (full name when set, else name; null when the repository is gone). Empty list is `[]`, never `null`.

- [ ] **Step 1: Write the failing tests**

Repository (shape test, like `TestLatestForProjectQuery_Shape`): `TestActiveForProjectQuery_Shape` asserts `activeForProjectQuery` contains `ls.ended_at IS NULL`, `w.project_id = $1`, `w.deleted_at IS NULL`, `LEFT JOIN source_repositories`, `ORDER BY ls.created_at DESC`.

Service: `TestAgentSessionService_ListActiveForProject` — the fake's `ActiveForProject` returns the fake's rows with `EndedAt == nil` wrapped in `ActiveLoomSession`; a viewer gets them; a non-member gets the same not-found error `ListForProject` returns.

Handler: `TestAgentSessionHandler_ListActive` against `"/acme/projects/PROJ/" + PathAgentSessions + "/active"` (register the route in the test router beside `ListProject`):
- viewer, nothing active → 200 and `[]` (non-nil, length 0);
- after a member starts a session on item 23 → one row with `item_number == 23`, `item_title` the fake item's title, `status`, `created_at`;
- a row whose `RepoFullName` is nil and `RepoName` set → `repository_name` equals the name; both nil → `repository_name` is JSON null;
- non-member → 404; anonymous → 401.

- [ ] **Step 2: Run them to see them fail**

Run: `nix develop -c sh -c 'cd api && go test ./internal/repository/ ./internal/service/ ./internal/handler/ -run "ActiveForProject|ListActive" -race'`
Expected: compile failure (undefined `ActiveForProject`, `ListActive`, `activeForProjectQuery`).

- [ ] **Step 3: Implement**

- `activeForProjectQuery` selects `loomSessionColumns` qualified with `ls.` plus `w.item_number, w.title, sr.name, sr.full_name` from `loom_sessions ls JOIN work_items w ON w.id = ls.work_item_id LEFT JOIN source_repositories sr ON sr.id = ls.source_repository_id`, filtered and ordered as the shape test pins. If `loomSessionColumns` is unqualified, build the qualified list from it (e.g. split and prefix) rather than duplicating the column list by hand, so `scanLoomSession` stays the one scanner; scan the four extra columns after it (extend the scanner call with a small wrapper — don't fork `scanLoomSession`).
- Service method mirrors `ListForProject`: `projectFor(..., agentReadRoles)`, then the repository call, errors wrapped `"listing the project's active agent sessions: %w"`.
- Handler mirrors `ListProject`; DTO `activeAgentSessionResponse` embeds `agentSessionResponse` (anonymous embed so fields flatten) plus the three fields; `repository_name` computed in the mapper.
- Route: `r.Get("/"+handler.PathAgentSessions+"/active", agentSessions.ListActive)` beside the existing one.

- [ ] **Step 4: Run tests to see them pass**

Same command as Step 2. Expected: PASS. Then `loom job run -d "api tests" -- nix develop -c sh -c 'cd api && go test ./internal/... -race -cover'` — PASS, handler/service/repository coverage not lower than before.

- [ ] **Step 5: Commit**

```bash
git add api/internal/model/loom_session.go api/internal/repository/loom_session.go api/internal/repository/loom_session_test.go api/internal/service/agent_session.go api/internal/service/agent_session_test.go api/internal/handler/agent_session.go api/internal/handler/agent_session_test.go api/cmd/server/main.go docs/ARCHITECTURE.md
git commit -m "[ADEVT-44] List a project's active agent sessions with their item and repository"
```

### Task 2: Web — nav entry, page, and E2E

**Files:**
- Modify: `web/src/api/agentSessions.ts` (type + fetcher)
- Modify: `web/src/hooks/useAgentSession.ts` (hook; invalidate on start)
- Modify: `web/src/utils/sidebarNav.ts` (`projectNavItems` flag)
- Modify: `web/src/utils/navigationCatalog.ts` (+ input field), `web/src/utils/navigationCatalog.test.ts`
- Modify: `web/src/components/AppSidebar.tsx`, `web/src/hooks/useNavigationCatalog.ts` (pass `loom_enabled`)
- Modify: `web/src/utils/projectSection.ts` + `web/src/utils/projectSection.test.ts` (`agents` switchable)
- Create: `web/src/pages/ProjectAgentsPage.tsx`
- Modify: `web/src/pages/ProjectDetailPage.tsx` (route `agents`)
- Modify: `web/src/i18n/{en,ar,de,es,fr,ja,ko,pt,zh}.json`
- The `projectNavItems` tests go in `web/src/utils/navigationCatalog.test.ts`, which already covers it
- Create: `test/e2e/tests/workitems/agents-page.spec.ts`

**Interfaces:**
- Consumes: the JSON from Task 1.
- Produces (TS):
  - `interface ActiveAgentSession extends AgentSession { item_number: number; item_title: string; repository_name: string | null }`
  - `listActiveAgentSessions(projectKey: string): Promise<ActiveAgentSession[]>` → `GET ${nsPrefix()}/projects/${projectKey}/agent-sessions/active`
  - `useActiveAgentSessions(projectKey: string)` — `useQuery` keyed `['projects', projectKey, 'agent-sessions', 'active']`, `enabled: loom enabled && !!projectKey`, `refetchInterval: AGENT_POLL_IDLE_MS`. Because the key is under `['projects', projectKey, 'agent-sessions']`, `useStartAgentSession`'s existing invalidation already refreshes it — keep it that way.
  - `projectNavItems(t, base, customerProject, agentsEnabled = false)`; when true, inserts `{ to: \`${base}/agents\`, label: t('sidebar.agents'), icon: Bot, end: false }` right after Repositories.
  - `NavigationCatalogInput.agentsEnabled?: boolean`, passed through to `projectNavItems`.

- [ ] **Step 1: Write the failing unit tests**

- `projectNavItems(keyEcho, '/d/projects/TF', false, true)` labels equal `[overview, items, milestones, repositories, agents, queues, workflows, settings]` keys in order and the agents item's `to` is `/d/projects/TF/agents`; with `agentsEnabled` false/omitted no `/agents` item; with `customerProject` true only Support regardless of the flag.
- `navigationCatalog.test.ts`: with `agentsEnabled: true` and an active project the catalog has an entry whose path ends `/projects/TF/agents`; without it, none.
- `projectSwitchSuffix('agents')` → `'/agents'`.

- [ ] **Step 2: Run them to see them fail**

Run: `cd web && nix develop -c npx vitest run src/utils/`
Expected: FAIL on the new assertions.

- [ ] **Step 3: Implement nav, API, hook, page, route, i18n**

Page `ProjectAgentsPage` (layout like `ProjectRepositoriesPage`: `max-w-3xl` header with `t('agents.title')` and `t('agents.pageDescription')`):
- loom off → a muted note `t('agents.loomOff')`, no query.
- loading → `<Spinner />`; error → `getLocalizedError(error, t, 'agents.loadFailed')`.
- empty → `t('agents.empty')`.
- otherwise a table, header cells `agents.column.item`, `agents.column.repository`, `agents.column.status`, `agents.column.started`. Item cell: a `<Link>` to `p(\`/projects/${projectKey}/items/${row.item_number}?tab=agent\`)` showing `${projectKey}-${row.item_number}` then the title (truncated). Repository: `row.repository_name ?? '—'`. Status: `<AgentStatusBadge session={row} />`, plus `row.wait_reason` in muted text when set. Started: `formatRelativeTime(row.created_at)` with the project's tooltip pattern (group-hover span, never `title=`) showing `new Date(row.created_at).toLocaleString(i18n.language)`. Each `<tr>` gets `data-testid="agent-row"`. On narrow screens the table scrolls horizontally (`overflow-x-auto`).

English copy:
- `sidebar.agents`: "Agents"
- `agents.title`: "Agents"
- `agents.pageDescription`: "Agents working on this project's items right now."
- `agents.empty`: "No agents are running in this project."
- `agents.loomOff`: "Agents aren't enabled on this Weaver instance."
- `agents.loadFailed`: "Couldn't load the agents."
- `agents.column.item`: "Work item", `agents.column.repository`: "Repository", `agents.column.status`: "Status", `agents.column.started`: "Started"

`AppSidebar` and `useNavigationCatalog` read `useLoomSettings().enabled` and pass it as `agentsEnabled`.

- [ ] **Step 4: Run unit tests, typecheck, lint**

Run: `loom job run -d "web checks" -- nix develop -c sh -c 'cd web && npx vitest run && npm run typecheck && npm run lint'`
Expected: all pass, including the `i18n completeness` suite.

- [ ] **Step 5: Write the E2E spec**

`test/e2e/tests/workitems/agents-page.spec.ts`, reusing the `setUp` shape from `agent-session.spec.ts` (copy the helper; it's file-local there):
- `'the Agents page lists running sessions, links to the Agent tab, and drops ended ones'`:
  1. Open `/d/projects/${key}/agents` via the sidebar link `getByRole('link', { name: 'Agents', exact: true })` from the project overview; expect `No agents are running in this project.`.
  2. Start a session through the API (as `agent-session.spec.ts` does) and poll the item's session until `session_group` is `needs_you`.
  3. Without reloading, expect one `agent-row` (timeout 45000) containing `${key}-${n}`, `Fix login redirect`, the repo name, and `Needs you`.
  4. Click the item link; expect URL to end `/items/${n}?tab=agent` and the Agent tab content visible.
  5. Go back to the Agents page; delete the item via `api.deleteWorkItem`; expect `agent-row` count 0 (timeout 45000) and the empty text.
  6. `finally`: delete the namespace repository.

- [ ] **Step 6: Run the E2E spec**

Follow `docs/claude/e2e-one-spec-docker.md` (or the dev-server guide with `BASE_URL=http://localhost:5173`) through `loom job run`, with this spec and `tests/workitems/agent-session.spec.ts`.
Expected: both specs pass.

- [ ] **Step 7: Commit**

```bash
git add web/src/api/agentSessions.ts web/src/hooks/useAgentSession.ts web/src/utils/sidebarNav.ts web/src/utils/navigationCatalog.ts web/src/utils/navigationCatalog.test.ts web/src/components/AppSidebar.tsx web/src/hooks/useNavigationCatalog.ts web/src/utils/projectSection.ts web/src/utils/projectSection.test.ts web/src/pages/ProjectAgentsPage.tsx web/src/pages/ProjectDetailPage.tsx web/src/i18n/*.json test/e2e/tests/workitems/agents-page.spec.ts
git commit -m "[ADEVT-44] Add the project Agents page"
```
