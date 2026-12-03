# The default namespace as a global view (ADEVT-14)

Status: draft for owner approval · 2026-12-03

## Intent

The owner works in several namespaces at once (personal, team, client) and is
tired of switching between them to see and act on their work. The default
namespace (web URL `/d`, backend slug `default`) becomes a **global view**
across every project they belong to, in every namespace. Namespaces stay:
switching into one still gives that namespace's context, and each namespace
gains the same cross-project pages limited to itself.

Success: from `/d` the owner sees items (list and board), milestones,
repositories and agent sessions from all their namespaces in one place, each
labelled with its namespace and project, and every link opens the real
namespaced page.

## Goals

- Global pages under `/d`: Items (list and board), Milestones, Repositories,
  Agents, and a Projects list covering every reachable project, grouped by
  namespace.
- The same pages per namespace (`/personal/items`, …), limited to that
  namespace.
- A namespace filter (multi-select) on every global page.
- Every row and card shows its namespace and project; links go to
  `/<ns>/projects/<KEY>/...` (web segment `d` for the default namespace).
- One paginated, indexed query per page: no per-namespace or per-project
  fan-out.
- Creating from the global view always names its target.

## Non-goals

- The feed (still a stub) and the inbox and watchlist (already cross-namespace)
  are unchanged.
- No data migration: the default namespace and its projects stay as they are.
- No change to the namespaces feature flag's behaviour.
- No new board persistence: a board stays a view mode of the item list.

## Anti-goals (a failure even if it works)

- Showing a non-admin anything from a project they are not a member of, or
  from a project where their only role is `customer`.
- Changing the meaning of any existing endpoint (`/api/v1/{namespace}/...`,
  `GET /api/v1/projects`, MCP tools' current results). The web app, `mcp/`,
  the MCPB bundle and users' scripts call these.
- An item link that lands on the wrong project because two namespaces share a
  project key.

## Today (facts the design rests on)

- Access is by **project** membership (`project_members`); the Namespace
  middleware (`api/internal/middleware/namespace.go`) resolves a slug to an ID
  and checks nothing. Customers are a project role.
- Only `projects` (nullable) and `source_repositories` (NOT NULL) carry
  `namespace_id`; milestones, work items and `loom_sessions` reach a namespace
  through their project (`loom_sessions` via `work_item_id`).
- Project keys are unique per namespace (`000040`), so keys collide across
  namespaces.
- Every workflow status has a `category`: `todo`, `in_progress`, `done`,
  `cancelled` (`000006`); the `work_item_categories` view (`000068`) maps each
  item to its category.
- `GET /api/v1/projects` already spans namespaces. The only work item list is
  per project (`WorkItemService.List`, filter built by
  `buildWorkItemListFilter` in `api/internal/repository/workitem.go`); its
  `SkipProjectFilter` path is used by the watchlist only.
- The web maps `d` ↔ `default` in `web/src/utils/namespaceUrl.ts`; routes are
  in `web/src/App.tsx` (`/:namespace/projects`, `/:namespace/projects/:projectKey/*`,
  `/:namespace/settings`).

## Decisions (made with the owner)

1. **`/d` becomes the global view; the default namespace's projects stay
   put.** Their URLs (`/d/projects/KEY/...`) keep resolving as today. There is
   no "default namespace only" view. On installs with namespaces disabled the
   global view and the only namespace coincide.
2. **Who sees what:** projects where the caller has a `project_members` row
   with a role other than `customer`, checked inside the query on every
   request, so removal takes effect on the next request. **Global admins
   follow the existing `hide_non_member_projects` preference, as
   `ProjectService.List` does:** with it off, their scope is every
   non-deleted project on the instance; with it on, the membership scope
   above. So `/d/projects` and the global pages always agree for an admin.
3. **Statuses across workflows:** in the global and namespace-level views,
   board columns are the four status categories (To do, In progress, Done,
   Cancelled) and the status filter is by category; each card and row still
   shows its real status name. Per-project pages are unchanged.
4. **Labelling:** a namespace badge plus display ID on every row and card
   (e.g. `personal · ADEVT-14`).
5. **Creating:** "New item" in the global view first asks for a project, with
   projects grouped by namespace; in a namespace-level view it offers that
   namespace's projects. "New project" uses the existing namespace picker
   (`ProjectListPage.tsx`), preselecting the namespace in a namespace-level
   view and the default namespace in the global view.
6. **Namespace-level pages too:** `/personal/items` etc. are the same pages
   with the namespace filter fixed to that namespace.
7. **MCP:** `set_namespace("default")` keeps its current behaviour.
   `list_work_items` lists across projects when called without a project,
   through the new items endpoint, filtered to the active namespace unless it
   is `default`. Writes still target a specific project in its real namespace.

## Approaches considered

- **A. New top-level endpoints with a namespace filter (chosen).**
  `GET /api/v1/items`, `/milestones`, `/repositories`, `/agent-sessions`,
  beside `GET /api/v1/projects`, each taking an optional `namespace=a,b`.
  The global view omits the filter; namespace pages pass one slug. No
  existing endpoint changes meaning.
- **B. Namespace-level routes under `/api/v1/{namespace}/...` with `default`
  meaning global.** Mirrors the web URLs, but `default` would mean "global" on
  new routes and "the default namespace" on `/default/projects`; making that
  global too is a breaking change. Rejected.
- **C. Client-side fan-out over per-project endpoints.** Violates the
  no-fan-out requirement and cannot sort or page correctly. Rejected.

## Design

### API

All four endpoints sit in the authenticated group outside `/{namespace}`,
with no Namespace middleware. Common rules:

- **Scope:** the query joins
  `project_members pm ON pm.project_id = p.id AND pm.user_id = $caller AND pm.role <> 'customer'`
  and `projects p ... p.deleted_at IS NULL`. One SQL statement per page.
  For a global admin without `hide_non_member_projects`, the membership join
  is dropped (all non-deleted projects), matching `ProjectService.List`;
  repositories then include every namespace's catalog.
- **`namespace`:** comma-separated slugs. `default` names the default
  namespace. An unknown slug, or one the caller has no member project in,
  contributes nothing (no 404, no leak of existence). Omitted → all.
- **`project`:** optional comma-separated project references, each
  `<namespace>/<KEY>` (keys collide across namespaces, so a bare key is
  rejected with 400 when it matches more than one of the caller's projects
  and accepted when it matches exactly one).
- **Every row carries its source:** `namespace_slug`, `namespace_display_name`,
  `namespace_icon`, `namespace_color`, `project_key`, `project_name`, and for
  items `display_id`. Links are built by the client from these.
- Pagination: items use the existing cursor scheme (cap 100). Milestones,
  repositories and agent sessions use the same cursor shape so the client has
  one pager.

`GET /api/v1/items` reuses `model.WorkItemFilter` and
`buildWorkItemListFilter` with a project-set condition in place of the single
`project_id`, and accepts the per-project list's query params with these
differences:

- `status_category=todo,in_progress,done,cancelled` (new; joins
  `work_item_categories`). `status` (by name) is accepted but only
  meaningful with a single `project`; the web does not send it here.
- `milestones`, `repositories`, `queue` take IDs as today (IDs are global, so
  no collision).
- `assignees=me` resolves as today.
- `labels` as today.
- Sorting as today, plus `project` (namespace slug, then key).

`GET /api/v1/milestones`: milestones of in-scope projects, with progress
(as `ListWithProgress`), filters `namespace`, `project`, `status`
(open/closed as the per-project page uses), sort by due date.

`GET /api/v1/repositories`: the union, deduplicated by repository ID, of
(a) catalog repositories of namespaces where the caller has a
`namespace_members` row, and (b) repositories linked through
`project_source_repositories` to an in-scope project. Each row lists the
in-scope projects it is linked to. Write actions stay on the existing
namespace routes. (Builder's-call note: (a) mirrors who can see a catalog
today via `requireNamespaceMembership`; admins widen per decision 2.)

`GET /api/v1/agent-sessions`: `loom_sessions` joined through `work_items` to
in-scope projects, filters `namespace`, `project`, `active` (ended_at IS NULL),
newest first; each row carries the work item's display ID and title.

Indexes: confirm `project_members (user_id, project_id)` and
`work_items (project_id, …)` cover the plans with `EXPLAIN` on a seeded
database; add a migration only where a plan shows a sequential scan on a
large table.

### Web

- `NamespaceGuard` routes gain `items`, `milestones`, `repositories`,
  `agents` under `/:namespace`. In `d` they call the new endpoints with no
  namespace filter and show the namespace filter; in any other namespace
  they pass that slug and hide the namespace filter.
- `/d/projects` lists every reachable project grouped by namespace (from
  `GET /api/v1/projects`); `/<ns>/projects` is unchanged.
- The sidebar gains namespace-level entries (Items, Milestones, Repositories,
  Agents) shown whenever no project is active, labelled "All namespaces" in
  `d`.
- The items page offers list and board views. The board's columns are the
  four categories; dragging a card between columns is **not** offered in the
  global view (a category maps to several statuses), only opening it.
- Each row/card shows the namespace badge (`NamespaceIcon` + name) and the
  display ID; links use `toUrlSegment(namespace_slug)`.
- Create actions follow decision 5.
- Strings go through the existing i18n files for every locale.

### MCP

- `list_work_items` with no `project`: calls `GET /api/v1/items`, passing
  `namespace=<active>` unless the active namespace is `default`; output
  includes the namespace per row.
- Other tools unchanged.

### Security

- Scope lives in SQL joined to `project_members` (and `namespace_members`
  for catalogs) with the caller's ID from the auth context; no handler takes a
  user ID from the request.
- The `namespace` and `project` params only narrow; they never widen.
- Customer-only callers get empty lists (and the web hides the global pages
  from users who are customers in every project, as it hides the inbox
  today).

## Tests

- Handler tests for each endpoint against a real database fixture: a user in
  projects of namespaces A and B sees both, labelled; after removal from B's
  project the next request omits B; a customer-role project is excluded; a
  project in a namespace the user has no membership in never appears even
  with `namespace=` naming it; colliding keys in two namespaces are both
  returned and distinguished; a bare colliding `project` key gets 400; a
  global admin sees a non-member project with `hide_non_member_projects`
  off and does not with it on.
- `status_category` filter and pagination across projects.
- MCP: `list_work_items` without a project hits the new endpoint with the
  right namespace param.
- E2E: a user in two namespaces opens `/d/items`, sees both namespaces'
  items with badges, filters by namespace, switches to board view, opens an
  item and lands on its real namespaced URL; `/personal/items` shows only that
  namespace.

## Calls settled after the builder check (designer's calls, not the owner's)

- **`/d/projects` and the "New item" picker use `GET /api/v1/projects` as
  it is today.** The projects list is navigation, not aggregated data: a
  customer-role project still appears there and opens its support view, as
  it does in any namespace today. The "New item" picker drops projects whose
  caller role (already in `ListWithSummary`'s response) is `customer`; the
  create endpoint's own membership check stays the backstop.
- **Item response shape:** the existing work item JSON plus flat fields
  `namespace_slug`, `namespace_display_name`, `namespace_icon`,
  `namespace_color`, `project_key`, `project_name` (and `display_id`, which
  already exists). Other endpoints follow the same flat pattern on their
  existing shapes.
- **MCP `list_work_items`:** `project` becomes optional. With a project,
  behaviour is unchanged (the key resolves in the active namespace). Without
  one, it calls `GET /api/v1/items`; a new `status_category` argument is
  accepted; `status` and `parent` are rejected with an error that says they
  need `project` (and suggests `status_category`); `milestone: ['none']`
  works as the endpoint supports it.
- **Hiding global pages from customers:** the sidebar entries reuse the
  existing "customer in all projects" check in `web/src/components/AppSidebar.tsx`
  that hides the inbox; visiting `/d/items` directly as such a user shows an
  empty list (the API returns none), no redirect.
- **Milestones** page by `(due_date NULLS LAST, id)`; **repositories** sort by
  namespace slug, then name, then ID. For repositories only, `namespace=X`
  returns X's catalog when the caller is a `namespace_members` member of X,
  even with no project there.
- **No slug reservation** is needed: the new API routes are top-level and the
  new web routes sit below `/:namespace`.
- **`buildWorkItemListFilter` is table-qualified, not forked,** so the
  per-project list keeps its behaviour and the global list adds its joins;
  the per-project list's existing tests must keep passing unchanged.

## Amendments during planning (2026-12-03)

Planning against the code changed these points; where they conflict with the
text above, these win.

1. **Tests:** the repo's Go tests never reach Postgres. Endpoint behaviour is
   proven by handler and service tests with in-package mocks; SQL by
   query-shape tests (as `api/internal/repository/loom_session_test.go`
   does); behaviour that needs real data (removal, colliding keys, the admin
   preference, customer exclusion) by the E2E spec.
2. **Queries:** each page runs a constant number of queries, never one per
   namespace or project: a scope query
   (`ProjectRepository.ListScope`) returning the caller's in-scope projects
   with their namespaces, then the list query with `project_id = ANY(...)`.
   Namespace labels come from the scope, so the list SQL needs no new joins.
   Items add one lookup of the page's status categories
   (`work_item_categories`), which the category board needs.
3. **Field names:** the work item response already has `namespace_slug` and
   `namespace_name`; the global endpoints use those, plus `namespace_icon`,
   `namespace_color` and `project_name`.
4. **`GET /api/v1/items` rejects `status` and a display-ID `parent` with 400**
   (`status_category` is the cross-project status filter; MCP uses the
   per-project endpoint whenever a project is given). Global rows carry no
   SLA info, and there is no `project` sort.
5. **`GET /api/v1/agent-sessions` lists active sessions only**, as the
   per-project Agents page does.
6. **Sidebar:** the sidebar always remembers a last project, so the namespace
   section (Items, Milestones, Repositories, Agents) is always rendered, above
   the project section, rather than only when no project is active.
7. **"New item"** reuses `CreateWorkItemModal`, which already picks a project
   from any namespace. It selects by project ID instead of key (two
   namespaces' `TF` were indistinguishable) and takes an optional namespace
   that limits the picker on namespace-level pages.

## Left to the builder

- Exact response struct names and file layout, following `api/CLAUDE.md`.
- Whether the four handlers live in one new handler file or beside their
  per-project counterparts.
- Visual design of the badge and the grouped project picker, within the
  existing component library.
