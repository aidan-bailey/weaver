# Scope state and route mapping (ADEVT-134)

Status: approved by the owner · 2026-12-04 · parent ADEVT-133 (UX navigation restructure)

## Intent

ADEVT-133 replaces the sidebar's duplicated namespace and project sections with
one nav list scoped by two dropdowns: Namespace (Global or one namespace) and
Project (All or one project). This item is the layer under those dropdowns: one
**scope** value that the URL encodes, that is remembered across pages and
reloads, and that changes by client-side navigation with refetched data and no
full reload. The dropdowns (ADEVT-135), the merged nav (ADEVT-136) and keeping
the page and view on a switch (ADEVT-137) build on it.

| Namespace | Project | Route |
|---|---|---|
| Global | All | `/d/<page>` |
| `personal` | All | `/personal/<page>` |
| `personal` | `ADEVT` | `/personal/projects/ADEVT/<page>` |

## Goals

- A pure, unit-tested mapping between a path and a scope plus page, both ways.
- `useScope()`: the scope from the URL on scoped routes; on unscoped pages
  (`/user/*`, `/preferences/*`, `/admin/*`) the remembered scope.
- `setScope(next)`: client-side navigation to the same page in the new scope,
  or to Items when that page does not exist there; on an unscoped page it only
  updates the remembered scope.
- The remembered scope survives reloads, and opening `/` lands in it.

## Non-goals

- No dropdowns, no sidebar change, no change to today's namespace switcher or
  project switcher: they move onto `useScope` in ADEVT-135/136.
- No carry-over of query-string filters or list/board mode, and no work to stop
  a page remounting when its scope level changes: ADEVT-137.
- No new routes and no API change.

## Anti-goals

- A full page load on a scope change.
- A second source of truth: the URL wins whenever it carries a scope.
- Landing on "Project not found" from `/` because the remembered project was
  deleted or the user lost access.
- Opening the wrong project because two namespaces share a key: the remembered
  scope always stores the namespace with the key.

## Facts this rests on

- `/d` is the global view and also the default namespace's segment
  (`web/src/utils/namespaceUrl.ts`); ADEVT-14 decided there is no "default
  namespace only" view. So Global is `d`, and a default-namespace project lives
  at `/d/projects/KEY` with Namespace shown as Global.
- Project keys are unique per namespace only (migration `000040`).
- Requests take the namespace from a module-level slug in `web/src/api/client.ts`;
  `NamespaceGuard` sets it during render and `syncFromUrl` resets the
  `['projects', …]` queries when the namespace changes. Project-scoped queries
  are keyed by project key under `['projects', key, …]`, and the global pages'
  queries carry the scope in their keys (`web/src/hooks/useGlobal.ts`). So a
  route change alone refetches the right data; nothing in today's switching
  reloads the page.
- Static top-level routes (`/user`, `/preferences`, `/admin`, `/portal`, the
  auth pages) outrank `/:namespace` in React Router, so a path parser must skip
  them too (`/admin/repositories` would otherwise read as namespace `admin`).
- Today's memory is two keys: `weaver_namespace` (also read by
  `api/client.ts` at import) and `weaver_last_project_key` (a key without its
  namespace, used by the sidebar and top bar).

## Approaches

1. **Derive the scope from the URL each render; store a copy only for pages
   with no scope in their URL.** (chosen) One source of truth, back/forward and
   shared links just work, and the store is a fallback, never a rival.
2. Hold the scope in React state and sync the URL from it. Two sources of
   truth that drift on back/forward and on links opened from elsewhere.
3. Restructure the route tree so each nav entry is one page component at every
   scope level. That is the "layout doesn't remount" work of ADEVT-136/137 and
   far bigger than this item needs.

## Design

### Pages and levels (`web/src/utils/scope.ts`, pure, client-free)

`Scope = { namespace: string; projectKey: string | null }`, with namespace the
backend slug (`default` is Global). Pages, by where they exist:

| Page | Global (`d`) | Namespace | Project |
|---|---|---|---|
| `projects` (list) | ✓ | ✓ | |
| `overview` | | | ✓ (project root) |
| `items`, `milestones`, `repositories`, `agents` | ✓ | ✓ | ✓ |
| `queues`, `workflows` | | | ✓ |
| `settings` | | ✓ (namespace settings) | ✓ (project settings) |

- `scopeFromPath(pathname)`: the scope a path encodes, or null for an unscoped
  path (reserved first segment).
- `pageFromPath(pathname)`: the page, collapsing detail routes to their list
  (`items/5` → `items`, as `projectSwitchSuffix` does); null for anything else,
  including a customer's `support`, which no other project routes.
- `scopePath(scope, page)`: the path, or null when the page does not exist at
  that level; `scopeTarget(scope, page)` falls back to `items`.
- `scopeHome(scope)`: the project's overview, or the Projects list.
- Parsing and serialising the stored scope, tolerant of missing or garbled
  values.

### State (`web/src/hooks/useScope.ts`)

- The remembered scope lives in localStorage under `weaver_scope` behind a
  `useSyncExternalStore` store (the pattern of `useLastProjectKey`), so every
  reader re-renders when it changes. With no `weaver_scope` yet, it starts from
  `weaver_namespace` with Project All.
- `NamespaceGuard` (which wraps every `/:namespace/*` route) records the URL's
  scope whenever it changes.
- `useScope()` returns `{ scope, setScope }`: the URL's scope when the path has
  one, otherwise the remembered one.
- `setScope(next)` on a scoped page navigates with `guardedNavigate` (so the
  unsaved-changes guard still applies) to `scopeTarget(next, currentPage)`,
  without the query string. On an unscoped page it stores `next` and syncs the
  active namespace through `NamespaceContext.syncFromUrl` (API slug, query
  reset), staying on the page.

### Opening `/`

`DefaultRedirect` goes to `scopeHome(remembered)`. A remembered project is used
only if it appears in the user's project list across namespaces
(`useAllProjects`, matched on key and namespace); otherwise it falls back to
that namespace's Projects list. Logged out, it behaves as today (`/d/projects`,
then the login redirect). The `autoRedirect` state that sends a customer with a
single project straight to Support is kept on the Projects-list landing.

### Tests

- Vitest for `scope.ts`: every row of the table both ways, detail-route
  collapse, reserved segments, `d` ⇄ `default`, the Items fallback, stored-value
  parsing.
- E2E: after visiting a project page, `/` lands on that project; after a
  namespace page, on its Projects list; a remembered project that no longer
  exists falls back to its namespace. `setScope`'s navigation gets its E2E
  coverage with the first UI that calls it (ADEVT-135).

## Left to the builder

- Exact names of the helpers and how `DefaultRedirect` waits for the project
  list (it sits outside `ProtectedRoute` today).
- Where the reserved-segment list lives, provided it matches `web/src/App.tsx`.
