/**
 * The navigation scope: a namespace (or Global) and a project (or All), and
 * the routes that encode it.
 *
 * | Namespace | Project | Route                           |
 * |-----------|---------|---------------------------------|
 * | Global    | All     | `/d/<page>`                     |
 * | `ns`      | All     | `/<ns>/<page>`                  |
 * | `ns`      | `KEY`   | `/<ns>/projects/<KEY>/<page>`   |
 *
 * Global is the `default` namespace (URL segment `d`), which is also the
 * cross-namespace view, so a default-namespace project lives at
 * `/d/projects/<KEY>`. The URL is the source of truth; `useScope` falls back to
 * the remembered scope only on pages whose URL carries none.
 *
 * Also decides which of the Items page's query params survive a scope switch
 * (`carryParams`), and marks a navigation as a scope switch in router state.
 *
 * Client-free (no `@/api/client`, directly or through imports) so Vitest can
 * import it.
 */
import { fromUrlSegment, toUrlSegment } from './namespaceUrl'
import { projectPath } from './globalView'

export interface Scope {
  /** Backend namespace slug; `default` is Global. */
  namespace: string
  /** Project key, or null for All. */
  projectKey: string | null
}

export type ScopePage =
  | 'projects'
  | 'overview'
  | 'graph'
  | 'items'
  | 'milestones'
  | 'issues'
  | 'pull-requests'
  | 'ci'
  | 'repositories'
  | 'agents'
  | 'queues'
  | 'workflows'
  | 'settings'

const DEFAULT_NAMESPACE = 'default'

export const GLOBAL_SCOPE: Scope = { namespace: DEFAULT_NAMESPACE, projectKey: null }

/**
 * First path segments of the static routes in `web/src/App.tsx`. React Router
 * ranks them above `/:namespace`, so they never name a namespace
 * (`/admin/repositories` is not namespace `admin`).
 */
const UNSCOPED_SEGMENTS = new Set([
  'user',
  'preferences',
  'admin',
  'portal',
  'login',
  'auth',
  'change-password',
  'invite',
  'register',
  'verify-email',
  'forgot-password',
  'reset-password',
])

/** Pages under `/<ns>/projects/<KEY>/`, besides the overview at its root. */
const PROJECT_PAGES: ScopePage[] = ['items', 'graph', 'milestones', 'issues', 'pull-requests', 'ci', 'repositories', 'agents', 'queues', 'workflows', 'settings']
/** Pages under `/d/`. */
const GLOBAL_PAGES: ScopePage[] = ['projects', 'items', 'graph', 'milestones', 'ci', 'repositories', 'agents']
/** Pages under `/<ns>/` for any other namespace: the global ones plus namespace settings. */
const NAMESPACE_PAGES: ScopePage[] = [...GLOBAL_PAGES, 'settings']

function segments(pathname: string): string[] {
  return pathname.split('/').filter(Boolean)
}

/** The scope a path encodes, or null for a path outside the namespace routes. */
export function scopeFromPath(pathname: string): Scope | null {
  const [first, second, third] = segments(pathname)
  if (!first || UNSCOPED_SEGMENTS.has(first)) return null
  return {
    namespace: fromUrlSegment(first),
    projectKey: second === 'projects' && third ? third : null,
  }
}

/**
 * The page a scoped path shows. A detail route collapses to its list
 * (`items/42` → `items`); anything with no counterpart in another scope (a
 * customer's `support`, `teams/<id>`, an unknown path) is null.
 */
export function pageFromPath(pathname: string): ScopePage | null {
  const scope = scopeFromPath(pathname)
  if (!scope) return null
  const parts = segments(pathname)
  if (scope.projectKey) {
    const page = parts[3]
    if (page === undefined) return 'overview'
    return PROJECT_PAGES.find((p) => p === page) ?? null
  }
  const pages = scope.namespace === DEFAULT_NAMESPACE ? GLOBAL_PAGES : NAMESPACE_PAGES
  return pages.find((p) => p === parts[1]) ?? null
}

/** The path of a page in a scope, or null when the page doesn't exist at that level. */
export function scopePath(scope: Scope, page: ScopePage): string | null {
  if (scope.projectKey) {
    if (page === 'overview') return projectPath(scope.namespace, scope.projectKey)
    return PROJECT_PAGES.includes(page) ? `${projectPath(scope.namespace, scope.projectKey)}/${page}` : null
  }
  const pages = scope.namespace === DEFAULT_NAMESPACE ? GLOBAL_PAGES : NAMESPACE_PAGES
  return pages.includes(page) ? `/${toUrlSegment(scope.namespace)}/${page}` : null
}

/** Where a scope change lands: the same page in the new scope, or Items, which every level has. */
export function scopeTarget(scope: Scope, page: ScopePage | null): string {
  return (page && scopePath(scope, page)) || (scopePath(scope, 'items') as string)
}

/** Where a scope opens with no page in mind: a project's overview, or the projects list. */
export function scopeHome(scope: Scope): string {
  return scopePath(scope, scope.projectKey ? 'overview' : 'projects') as string
}

export function sameScope(a: Scope, b: Scope): boolean {
  return a.namespace === b.namespace && a.projectKey === b.projectKey
}

// Wider than the API's own patterns (`namespaceSlugRegexp`, `projectKeyRegexp`),
// so older values still parse, but nothing that could change a path's shape.
const STORED_NAMESPACE = /^[a-z0-9][a-z0-9-]*$/
const STORED_PROJECT_KEY = /^[A-Za-z0-9]+$/

/** A stored scope, or null when it is missing, garbled or not path-safe. Never throws. */
export function parseStoredScope(raw: string | null): Scope | null {
  if (!raw) return null
  let value: unknown
  try {
    value = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof value !== 'object' || value === null || Array.isArray(value)) return null
  const { namespace, projectKey } = value as Record<string, unknown>
  if (typeof namespace !== 'string' || !STORED_NAMESPACE.test(namespace)) return null
  if (projectKey === null || projectKey === undefined) return { namespace, projectKey: null }
  if (typeof projectKey !== 'string' || !STORED_PROJECT_KEY.test(projectKey)) return null
  return { namespace, projectKey }
}

export function serializeScope(scope: Scope): string {
  return JSON.stringify({ namespace: scope.namespace, projectKey: scope.projectKey })
}

/**
 * Where `/` opens for a remembered scope.
 *
 * - A namespace other than Global opens only if it is in `namespaces`, the
 *   slugs the user can open (empty while namespaces are disabled); otherwise
 *   Global's projects list. `null` means unknown (logged out) and isn't judged.
 *   A deleted, renamed or mistyped namespace (`/inbox` matches `/:namespace`)
 *   would otherwise open an error page.
 * - A remembered project opens only if it is in `projects` under the same
 *   namespace (keys repeat across namespaces); otherwise, or with no list
 *   (`null`: logged out, or it failed to load), the namespace's projects list.
 */
export function landingPath(
  remembered: Scope,
  projects: { key: string; namespace_slug?: string }[] | null,
  namespaces: string[] | null = null,
): string {
  const { namespace, projectKey } = remembered
  if (namespace !== DEFAULT_NAMESPACE && namespaces !== null && !namespaces.includes(namespace)) {
    return scopeHome(GLOBAL_SCOPE)
  }
  const exists =
    projectKey !== null &&
    (projects ?? []).some((p) => p.key === projectKey && (p.namespace_slug || DEFAULT_NAMESPACE) === namespace)
  return scopeHome(exists ? remembered : { namespace, projectKey: null })
}

/** Params both Items pages read with the same name and meaning at every level. */
const ALWAYS_CARRIED = ['q', 'view', 'type', 'priority', 'complexity', 'sort', 'order', 'has_problems']
/** The only assignee values both Items pages offer; user IDs don't carry. */
const CARRIED_ASSIGNEES = new Set(['me', 'unassigned'])

/**
 * The query string for the Items page in `to`, built from the one in `from`
 * (`search`, with or without the leading `?`), without the leading `?`; `''`
 * when nothing carries. Only the Items page carries: a filter means something
 * only where the target page offers the same one with the same values.
 */
export function carryParams(from: Scope, to: Scope, page: ScopePage | null, search: string): string {
  if (page !== 'items') return ''
  const source = new URLSearchParams(search)
  const out = new URLSearchParams()
  const fromProject = from.projectKey !== null
  const toProject = to.projectKey !== null
  const bothNamespaceLevel = !fromProject && !toProject
  const bothProjects = fromProject && toProject
  // IDs of a milestone or repository are valid in a namespace-level page only
  // when it lists everything the project page did.
  const toContainsFrom =
    !toProject && (to.namespace === DEFAULT_NAMESPACE || to.namespace === from.namespace)

  const copy = (fromName: string, toName = fromName) => {
    const value = source.get(fromName)
    if (value) out.set(toName, value)
  }

  for (const name of ALWAYS_CARRIED) copy(name)

  const assignees = (source.get(fromProject ? 'assignee' : 'assignees') ?? '')
    .split(',')
    .filter((a) => CARRIED_ASSIGNEES.has(a))
  if (assignees.length > 0) out.set(toProject ? 'assignee' : 'assignees', assignees.join(','))

  if (bothNamespaceLevel) {
    copy('status_category')
    copy('label')
    if (to.namespace === DEFAULT_NAMESPACE) copy('namespace')
  }
  if (toContainsFrom) {
    copy(fromProject ? 'milestone' : 'milestones', 'milestones')
    copy('repositories')
  }
  if (bothProjects) {
    copy('hierarchy')
    copy('dependency')
  }
  return out.toString()
}

/** Router state that marks a navigation as a scope switch rather than a click on a link. */
export const SCOPE_SWITCH_STATE = { scopeSwitch: true } as const

export function isScopeSwitch(state: unknown): boolean {
  return typeof state === 'object' && state !== null && (state as { scopeSwitch?: unknown }).scopeSwitch === true
}
