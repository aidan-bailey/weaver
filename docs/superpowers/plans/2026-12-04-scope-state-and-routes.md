# Scope State and Route Mapping Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One scope value, (Global or a namespace) × (All or a project), read from the URL, remembered across pages and reloads, and changed by client-side navigation.

**Architecture:** A pure module maps paths ⇄ scope + page. A `useSyncExternalStore` store keeps the last scope in localStorage, written by `NamespaceGuard` whenever a scoped URL renders. `useScope()` prefers the URL and falls back to the store; `DefaultRedirect` lands `/` in the remembered scope after checking the project still exists.

**Tech Stack:** React 19, React Router (`react-router-dom`), TanStack Query, Vitest (no DOM), Playwright.

**Spec:** `docs/superpowers/specs/2026-12-04-scope-state-and-routes-design.md`

## Global Constraints

- `default` is the Global namespace; its URL segment is `d`. Convert only with `toUrlSegment`/`fromUrlSegment` (`web/src/utils/namespaceUrl.ts`).
- `web/src/utils/scope.ts` stays free of `@/api/client`, directly or through its imports: Vitest imports it.
- No visible change to the sidebar, the top bar's namespace switcher, the project switcher, or `weaver_last_project_key`/`weaver_namespace` semantics.
- No new UI strings. (If one turns out to be needed: `en.json` plus every locale in `web/src/i18n/`.)
- `npm run lint` in `web/` passes with no scattered `eslint-disable`.
- Commit messages start with `[ADEVT-134]`; no `Co-Authored-By` trailer (rejected by `.githooks/commit-msg`). Stage and commit by path.
- Run Node through `nix develop -c` (mise is not installed here), and anything that builds or tests through `loom job run`/`loom job submit`.

## Review Focus

1. A namespace whose slug is also a page name (`projects`, `items`): `/projects/projects/KEY/items` must read as namespace `projects`, project `KEY`. → Task 1 test `reads a namespace named like a page by position`.
2. The same project key in two namespaces: `/` must reopen the remembered namespace's project, not the other one. → Task 2 E2E `reopens the remembered namespace when two share a key`.
3. A hand-edited or old-format `weaver_scope` (not JSON, wrong types, a `/` or `..` in a value): ignored, never thrown, never routed. → Task 1 test `rejects garbled stored scopes`.
4. Deep detail URLs (`repositories/<id>/blob/main/src/a.ts`, `queues/<id>/items`) and a customer's `support`: detail collapses to its list; `support` and `teams` give no page, so a switch lands on Items. → Task 1 test `collapses detail routes and drops project-only oddities`.
5. Signing out and in as someone else on the same browser: the previous user's scope is gone. → Task 2 E2E `signing out forgets the scope`.

---

### Task 1: Pure scope mapping

**Files:**
- Create: `web/src/utils/scope.ts`
- Test: `web/src/utils/scope.test.ts`

**Interfaces:**
- Consumes: `toUrlSegment`, `fromUrlSegment` (`web/src/utils/namespaceUrl.ts`); `projectPath(namespaceSlug, projectKey)` (`web/src/utils/globalView.ts`) for the overview path.
- Produces:
  - `interface Scope { namespace: string; projectKey: string | null }`
  - `type ScopePage = 'projects' | 'overview' | 'items' | 'milestones' | 'repositories' | 'agents' | 'queues' | 'workflows' | 'settings'`
  - `const GLOBAL_SCOPE: Scope` = `{ namespace: 'default', projectKey: null }`
  - `scopeFromPath(pathname: string): Scope | null`
  - `pageFromPath(pathname: string): ScopePage | null`
  - `scopePath(scope: Scope, page: ScopePage): string | null`
  - `scopeTarget(scope: Scope, page: ScopePage | null): string`
  - `scopeHome(scope: Scope): string`
  - `sameScope(a: Scope, b: Scope): boolean`
  - `parseStoredScope(raw: string | null): Scope | null`
  - `serializeScope(scope: Scope): string`
  - `landingPath(remembered: Scope, projects: { key: string; namespace_slug?: string }[] | null): string`

Pages by level (from the spec):

| Page | Global (`default`) | Other namespace | Project |
|---|---|---|---|
| `projects` | `/d/projects` | `/<ns>/projects` | — |
| `overview` | — | — | `/<seg>/projects/<KEY>` |
| `items`, `milestones`, `repositories`, `agents` | `/d/<page>` | `/<ns>/<page>` | `/<seg>/projects/<KEY>/<page>` |
| `queues`, `workflows` | — | — | `/<seg>/projects/<KEY>/<page>` |
| `settings` | — | `/<ns>/settings` | `/<seg>/projects/<KEY>/settings` |

Unscoped first segments (match the static routes in `web/src/App.tsx`): `user`, `preferences`, `admin`, `portal`, `login`, `auth`, `change-password`, `invite`, `register`, `verify-email`, `forgot-password`, `reset-password`.

- [ ] **Step 1: Write the failing tests** in `web/src/utils/scope.test.ts` (style of `projectSection.test.ts`):

```ts
describe('scopeFromPath', () => {
  it('reads the three levels', () => {
    expect(scopeFromPath('/d/items')).toEqual({ namespace: 'default', projectKey: null })
    expect(scopeFromPath('/personal/items')).toEqual({ namespace: 'personal', projectKey: null })
    expect(scopeFromPath('/personal/projects/ADEVT/items')).toEqual({ namespace: 'personal', projectKey: 'ADEVT' })
    expect(scopeFromPath('/d/projects/TF')).toEqual({ namespace: 'default', projectKey: 'TF' })
    expect(scopeFromPath('/personal/projects')).toEqual({ namespace: 'personal', projectKey: null })
    expect(scopeFromPath('/personal')).toEqual({ namespace: 'personal', projectKey: null })
  })
  it('returns null for unscoped paths', () => {
    for (const p of ['/', '', '/user/inbox', '/preferences/appearance', '/admin/repositories', '/portal/d/projects/TF', '/login'])
      expect(scopeFromPath(p)).toBeNull()
  })
  it('reads a namespace named like a page by position', () => {
    expect(scopeFromPath('/projects/projects/KEY/items')).toEqual({ namespace: 'projects', projectKey: 'KEY' })
    expect(scopeFromPath('/items/items')).toEqual({ namespace: 'items', projectKey: null })
  })
})

describe('pageFromPath', () => {
  it('reads list pages at each level', () => {
    expect(pageFromPath('/d/projects')).toBe('projects')
    expect(pageFromPath('/personal/settings')).toBe('settings')
    expect(pageFromPath('/personal/projects/ADEVT')).toBe('overview')
    expect(pageFromPath('/personal/projects/ADEVT/')).toBe('overview')
    expect(pageFromPath('/personal/projects/ADEVT/workflows')).toBe('workflows')
  })
  it('collapses detail routes and drops project-only oddities', () => {
    expect(pageFromPath('/d/projects/TF/items/42')).toBe('items')
    expect(pageFromPath('/d/projects/TF/queues/abc/items')).toBe('queues')
    expect(pageFromPath('/d/projects/TF/repositories/abc/blob/main/src/a.ts')).toBe('repositories')
    expect(pageFromPath('/d/projects/TF/support')).toBeNull()
    expect(pageFromPath('/d/projects/TF/teams/abc')).toBeNull()
    expect(pageFromPath('/personal')).toBeNull()
    expect(pageFromPath('/d/nonsense')).toBeNull()
    expect(pageFromPath('/user/inbox')).toBeNull()
  })
})

describe('scopePath', () => {
  // One case per cell of the table above, including every '—' as null:
  it('maps every page at every level', () => { /* … */ })
  it('round-trips with scopeFromPath and pageFromPath', () => { /* for each non-null scopePath result p: scopeFromPath(p) and pageFromPath(p) give back the inputs */ })
})

describe('scopeTarget', () => {
  it('keeps the page when it exists and falls back to items', () => {
    expect(scopeTarget({ namespace: 'personal', projectKey: null }, 'milestones')).toBe('/personal/milestones')
    expect(scopeTarget({ namespace: 'personal', projectKey: null }, 'workflows')).toBe('/personal/items')
    expect(scopeTarget(GLOBAL_SCOPE, 'settings')).toBe('/d/items')
    expect(scopeTarget({ namespace: 'personal', projectKey: 'ADEVT' }, 'projects')).toBe('/personal/projects/ADEVT/items')
    expect(scopeTarget({ namespace: 'personal', projectKey: 'ADEVT' }, null)).toBe('/personal/projects/ADEVT/items')
  })
})

describe('scopeHome', () => {
  it('opens a project on its overview and anything else on its projects list', () => {
    expect(scopeHome({ namespace: 'personal', projectKey: 'ADEVT' })).toBe('/personal/projects/ADEVT')
    expect(scopeHome({ namespace: 'personal', projectKey: null })).toBe('/personal/projects')
    expect(scopeHome(GLOBAL_SCOPE)).toBe('/d/projects')
  })
})

describe('stored scope', () => {
  it('round-trips', () => {
    const s = { namespace: 'personal', projectKey: 'ADEVT' }
    expect(parseStoredScope(serializeScope(s))).toEqual(s)
    expect(parseStoredScope(serializeScope(GLOBAL_SCOPE))).toEqual(GLOBAL_SCOPE)
  })
  it('rejects garbled stored scopes', () => {
    for (const raw of [null, '', 'personal', '{', '[]', '42', '{}', '{"namespace":""}',
      '{"namespace":5,"projectKey":null}', '{"namespace":"personal","projectKey":7}',
      '{"namespace":"../admin","projectKey":null}', '{"namespace":"a/b","projectKey":null}',
      '{"namespace":"personal","projectKey":"X/Y"}'])
      expect(parseStoredScope(raw)).toBeNull()
  })
})

describe('landingPath', () => {
  const projects = [{ key: 'K', namespace_slug: 'a' }, { key: 'K', namespace_slug: 'b' }, { key: 'D' }]
  it('opens a remembered project that still exists in its own namespace', () => {
    expect(landingPath({ namespace: 'b', projectKey: 'K' }, projects)).toBe('/b/projects/K')
    expect(landingPath({ namespace: 'default', projectKey: 'D' }, projects)).toBe('/d/projects/D')
  })
  it('falls back to the namespace when the project is gone or unknown', () => {
    expect(landingPath({ namespace: 'c', projectKey: 'K' }, projects)).toBe('/c/projects')
    expect(landingPath({ namespace: 'a', projectKey: 'GONE' }, projects)).toBe('/a/projects')
    expect(landingPath({ namespace: 'a', projectKey: 'K' }, null)).toBe('/a/projects')
    expect(landingPath({ namespace: 'a', projectKey: null }, projects)).toBe('/a/projects')
  })
})
```

Fill the two `/* … */` bodies with the table's cases; the rest is as written.

- [ ] **Step 2: Run the tests and see them fail**

Run: `loom job run -d "ADEVT-134 vitest scope" -- nix develop -c sh -c 'cd web && npm ci && npx vitest run src/utils/scope.test.ts'`
Expected: FAIL, cannot resolve `./scope`.

- [ ] **Step 3: Implement `web/src/utils/scope.ts`**

Split the pathname on `/` dropping empty parts; `scopeFromPath` reads by position (first segment = namespace via `fromUrlSegment`, second `projects` + third = key). The stored-scope validators use the charsets `^[a-z0-9][a-z0-9-]*$` (namespace) and `^[A-Za-z0-9]+$` (key), wider than the API's `namespaceSlugRegexp`/`projectKeyRegexp` so legacy values still parse but nothing path-like does. A project in `landingPath`'s list matches on `key` and `(namespace_slug || 'default')`. Doc comment at the top: what the module is, and that it must stay client-free.

- [ ] **Step 4: Run the tests and see them pass**

Same command as Step 2. Expected: PASS, every `scope.test.ts` case green.

- [ ] **Step 5: Commit**

```bash
git add web/src/utils/scope.ts web/src/utils/scope.test.ts
git commit -m "[ADEVT-134] Map paths to scopes and back" -- web/src/utils/scope.ts web/src/utils/scope.test.ts
```

---

### Task 2: Remember the scope, expose it, land in it from `/`

**Files:**
- Create: `web/src/hooks/useRememberedScope.ts`
- Create: `web/src/hooks/useScope.ts`
- Modify: `web/src/components/NamespaceGuard.tsx` (record the URL's scope)
- Modify: `web/src/contexts/NamespaceContext.tsx` (the logged-out branch of the `user` effect, beside `localStorage.removeItem(NAMESPACE_KEY)`)
- Modify: `web/src/hooks/useProjects.ts` (`useAllProjects`)
- Modify: `web/src/App.tsx` (`DefaultRedirect`)
- Modify: `docs/ARCHITECTURE.md` (end of "Global view across namespaces")
- Test: `test/e2e/tests/navigation/scope-memory-namespace.spec.ts`

**Interfaces:**
- Consumes: everything Task 1 produces; `useNavigationGuard().guardedNavigate(path: string)`; `useNamespaceContext().syncFromUrl(slug: string)`; `useAuth()`'s `user`, `isLoading`; `Spinner`.
- Produces:
  - `useRememberedScope.ts`: `getRememberedScope(): Scope`, `rememberScope(scope: Scope): void`, `clearRememberedScope(): void`, `useRememberedScope(): Scope`. Storage key `weaver_scope`. Imports only React and `@/utils/scope` (so `NamespaceContext` can import it without a cycle).
  - `useScope.ts`: `useScope(): { scope: Scope; fromUrl: boolean; setScope: (next: Scope) => void }`.
  - `useAllProjects(enabled?: boolean)`, default `true`; existing callers unchanged.

- [ ] **Step 1: Write the failing E2E spec** `test/e2e/tests/navigation/scope-memory-namespace.spec.ts`

The file name carries `namespace` so it runs in the `namespace` project (before `namespace-toggle`). `beforeEach`: `api.enableNamespaces(request, getAdminToken())`. Build namespaces and projects as admin with `api.createNamespace`/`api.createProject(…, slug)`, add `testUser` with `api.addMemberInNamespace`, and delete them in `afterEach` with `api.deleteProject(…, key, slug)` then `api.deleteNamespace`, each `.catch(() => {})` (projects first: a namespace with projects refuses deletion). Dismiss the welcome modal with `api.setPreference(request, testUser.token, 'welcome_dismissed', true)`. Before each `page.goto('/')`, wait for the page you left to render (a heading or the desktop sidebar `nav.hidden.sm\\:block`), so the scope is recorded first.

Tests (exact URLs asserted with `toHaveURL(new RegExp(`…$`))`):
- `opening / returns to the last project`: `/d/projects/${testProject.key}/items` → `/` → `/d/projects/${testProject.key}$`.
- `opening / after a namespace page lands on its projects list`: namespace `ns` with a project the user belongs to; `/${ns}/items` → `/` → `/${ns}/projects$`.
- `reopens the remembered namespace when two share a key`: namespaces `a`, `b`, each with project key `K`, user a member of both; `/${b}/projects/${K}/items` → `/` → `/${b}/projects/${K}$`.
- `falls back to the namespace when the remembered project is gone`: visit `/${ns}/projects/${K}/items`, delete that project as admin, `/` → `/${ns}/projects$`.
- `unscoped pages and reloads keep the scope`: `/${ns}/projects/${K}/items` → `/user/inbox` → `page.reload()` → `/` → `/${ns}/projects/${K}$`.
- `signing out forgets the scope`: visit `/${ns}/projects/${K}/items` and assert `localStorage.getItem('weaver_scope')` is non-null (so the test can't pass before anything records); open the user menu (`getByRole('button', { name: testUser.displayName })`), click `Sign out`, wait for `/login`; `expect(await page.evaluate(() => localStorage.getItem('weaver_scope'))).toBeNull()`.

- [ ] **Step 2: Run it and see it fail**

Stack per `docs/claude/e2e-one-spec-docker.md`, under project name `weaver-e2e-adevt134`, the spec run as `$R --project=namespace --no-deps tests/navigation/scope-memory-namespace.spec.ts tests/navigation/namespace-routing.spec.ts`, all through `loom job run`.
Expected: all six tests FAIL (`/` lands on `/d/projects` or `/${ns}/projects`; nothing writes `weaver_scope`); `namespace-routing.spec.ts` PASSES.

- [ ] **Step 3: Implement the store** `web/src/hooks/useRememberedScope.ts`, on the pattern of `useLastProjectKey.ts`: the `useSyncExternalStore` snapshot is the raw `localStorage` string (a stable primitive), parsed in `useMemo`. With no valid `weaver_scope`, the scope is `{ namespace: localStorage weaver_namespace || 'default', projectKey: null }`. `rememberScope` writes and emits only when the value changes.

- [ ] **Step 4: Record and clear it**

- `NamespaceGuard`: `scopeFromPath(useLocation().pathname)`; in an effect keyed on its `namespace` and `projectKey`, `rememberScope` it when non-null.
- `NamespaceContext`: call `clearRememberedScope()` in the logged-out branch beside `localStorage.removeItem(NAMESPACE_KEY)`.

- [ ] **Step 5: Implement `useScope()`** in `web/src/hooks/useScope.ts`

`scope` = the URL's scope when `scopeFromPath(location.pathname)` is non-null (`fromUrl: true`), else `useRememberedScope()`. `setScope(next)`: no-op when `sameScope(next, scope)`; on a scoped URL, `guardedNavigate(scopeTarget(next, pageFromPath(location.pathname)))` (the query string is dropped: carrying it is ADEVT-137's); on an unscoped page, `rememberScope(next)` then `syncFromUrl(next.namespace)`, staying put. Doc comment: the URL is the source of truth; nothing calls `setScope` until ADEVT-135.

- [ ] **Step 6: Land `/` in the remembered scope** (`DefaultRedirect` in `web/src/App.tsx`)

`useAllProjects(!!user && !!remembered.projectKey)`. While auth is loading, or that query is enabled and pending, render the centred `<Spinner size="lg" />` as `ProtectedRoute` does. Then `<Navigate to={landingPath(remembered, projects ?? null)} state={{ autoRedirect: true }} replace />`, where `projects` is `undefined` when logged out, on error, or with no remembered project (all → the namespace's projects list; logged out still ends at the login redirect via `ProtectedRoute`).

- [ ] **Step 7: Document it** in `docs/ARCHITECTURE.md`: a `**Web scope.**` paragraph closing "Global view across namespaces": the scope is (namespace, project) read from the URL (`web/src/utils/scope.ts`); `NamespaceGuard` stores the last one as `weaver_scope`; `useScope()` falls back to it on `/user`, `/preferences` and `/admin`; `/` lands in it after checking the project still exists; sign-out clears it.

- [ ] **Step 8: Run lint, typecheck and the unit tests**

Run: `loom job run -d "ADEVT-134 web checks" -- nix develop -c sh -c 'cd web && npm run lint && npm run typecheck && npx vitest run'`
Expected: exit 0.

- [ ] **Step 9: Run the E2E spec and see it pass**

Same as Step 2. Expected: all six tests in `scope-memory-namespace.spec.ts` PASS, and `namespace-routing.spec.ts` (`root redirects to /d/projects` for a fresh user) still PASSES.

- [ ] **Step 10: Commit**

```bash
git add web/src/hooks/useRememberedScope.ts web/src/hooks/useScope.ts web/src/components/NamespaceGuard.tsx web/src/contexts/NamespaceContext.tsx web/src/hooks/useProjects.ts web/src/App.tsx docs/ARCHITECTURE.md test/e2e/tests/navigation/scope-memory-namespace.spec.ts
git commit -m "[ADEVT-134] Remember the scope and land in it from /" -- <same paths>
```

---

### Final gates

- `make lint-docs` (ARCHITECTURE.md paths and names resolve): `loom job run -d "ADEVT-134 lint-docs" -- nix develop -c make lint-docs`.
- `make test-web`: `loom job run -d "ADEVT-134 test-web" -- nix develop -c make test-web`.
- Full E2E: `loom job submit --lock weaver-e2e -d "ADEVT-134 e2e" -- nix develop -c make test-e2e`; every spec green, in particular `namespace-routing`, `namespace-frontend`, `global-view-namespaces`, `sidebar`, `project-switcher-section`.
