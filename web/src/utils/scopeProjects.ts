/**
 * The Project dropdown's list: every project the user can scope to, grouped by
 * namespace and filtered by the dropdown's search box.
 *
 * Client-free (no `@/api/client`, directly or through imports) so Vitest can
 * import it.
 */
import { fromUrlSegment } from './namespaceUrl'
import type { Scope } from './scope'

const DEFAULT_NAMESPACE = 'default'

export interface ScopeProjectOption {
  key: string
  name: string
  /** Backend namespace slug; `default` is Global. */
  namespace: string
  /** True for a project the user reaches only through the customer portal. */
  customer: boolean
}

export interface ScopeProjectGroup {
  namespace: string
  /** Null when at most one group is listed, so the dropdown shows no heading. */
  heading: string | null
  projects: ScopeProjectOption[]
}

/**
 * Member projects first, then portal projects the user is not already a member
 * of (matched on key and namespace). A customer-only user gets the portal
 * projects alone.
 */
export function scopeProjectOptions(
  projects: { key: string; name: string; namespace_slug?: string }[],
  /** `namespace` is a URL segment (`d` for default), as `portal_projects` carries it. */
  portalProjects: { project_key: string; project_name: string; namespace?: string }[],
  customerOnly: boolean,
): ScopeProjectOption[] {
  const options: ScopeProjectOption[] = customerOnly
    ? []
    : projects.map((p) => ({
        key: p.key,
        name: p.name,
        namespace: p.namespace_slug || DEFAULT_NAMESPACE,
        customer: false,
      }))
  for (const p of portalProjects) {
    // The API sends the URL segment (`d` for the default namespace), not the slug.
    const namespace = fromUrlSegment(p.namespace || 'd')
    if (options.some((o) => o.key === p.project_key && o.namespace === namespace)) continue
    options.push({ key: p.project_key, name: p.project_name, namespace, customer: true })
  }
  return options
}

/**
 * The scope to list projects under. A customer-only user has no Namespace
 * dropdown, so their list spans every namespace's portal projects, as under
 * Global, whatever namespace the URL names.
 */
export function projectListScope(scope: Scope, customerOnly: boolean): Scope {
  return customerOnly ? { ...scope, namespace: DEFAULT_NAMESPACE } : scope
}

/**
 * The options to list under `scope` that match `query`, grouped by namespace:
 * `default` first, then by heading A-Z, projects by key. Global lists every
 * namespace; a namespace lists its own projects.
 */
export function scopeProjectGroups(
  options: ScopeProjectOption[],
  scope: Scope,
  query: string,
  namespaceNames: Record<string, string>,
): ScopeProjectGroup[] {
  const needle = query.trim().toLowerCase()
  const byNamespace = new Map<string, ScopeProjectOption[]>()
  for (const o of options) {
    if (scope.namespace !== DEFAULT_NAMESPACE && o.namespace !== scope.namespace) continue
    if (needle && !o.key.toLowerCase().includes(needle) && !o.name.toLowerCase().includes(needle)) continue
    const group = byNamespace.get(o.namespace)
    if (group) group.push(o)
    else byNamespace.set(o.namespace, [o])
  }

  const groups = [...byNamespace].map(([namespace, projects]) => ({
    namespace,
    heading: namespaceNames[namespace] ?? namespace,
    projects: projects.sort((a, b) => a.key.localeCompare(b.key)),
  }))
  groups.sort((a, b) => {
    if (a.namespace === DEFAULT_NAMESPACE) return b.namespace === DEFAULT_NAMESPACE ? 0 : -1
    if (b.namespace === DEFAULT_NAMESPACE) return 1
    return a.heading.localeCompare(b.heading)
  })

  return groups.map((g) => ({ ...g, heading: groups.length > 1 ? g.heading : null }))
}

/** The scope's project as the dropdown's trigger shows it, or null under All. */
export function scopeProjectLabel(
  options: ScopeProjectOption[],
  scope: Scope,
): { key: string; name: string | null } | null {
  if (scope.projectKey === null) return null
  const match = options.find((o) => o.key === scope.projectKey && o.namespace === scope.namespace)
  return { key: scope.projectKey, name: match ? match.name : null }
}
