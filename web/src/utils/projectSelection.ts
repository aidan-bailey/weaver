/**
 * Pure helpers for the "New item" project picker. Project keys are unique only
 * within a namespace, so the picker selects by project id and these helpers
 * resolve ids from keys. Client-free (no `@/api/client`) so Vitest can import it.
 */

const DEFAULT_NAMESPACE = 'default'

interface PickableProject {
  id: string
  key: string
  name: string
  namespace_slug?: string
  member_role?: string
}

// Roles that are allowed to create work items via the regular POST
// /projects/{key}/items endpoint. Customers and viewers are rejected by the
// API, so they are filtered out of the project picker as well: customers must
// open tickets through the Support page instead.
const CREATABLE_ROLES = new Set(['owner', 'admin', 'member'])

/** The projects the caller may create items in, limited to one namespace when `namespaceSlug` is set. */
export function creatableProjects<T extends PickableProject>(projects: T[], namespaceSlug?: string): T[] {
  return projects.filter(
    (p) =>
      (!p.member_role || CREATABLE_ROLES.has(p.member_role)) &&
      (!namespaceSlug || (p.namespace_slug || DEFAULT_NAMESPACE) === namespaceSlug),
  )
}

/** The remembered project key as a project id: only when exactly one creatable project has that key, else ''. */
export function initialProjectId(creatable: PickableProject[], lastProjectKey: string | null): string {
  if (!lastProjectKey) return ''
  const matches = creatable.filter((p) => p.key === lastProjectKey)
  return matches.length === 1 ? matches[0].id : ''
}

/** The project a locked key names: the one in the active namespace (`default` when none). */
export function lockedProject<T extends PickableProject>(
  projects: T[],
  lockedKey: string,
  activeNamespaceSlug?: string | null,
): T | undefined {
  const slug = activeNamespaceSlug || DEFAULT_NAMESPACE
  return projects.find((p) => p.key === lockedKey && (p.namespace_slug || DEFAULT_NAMESPACE) === slug)
}

/** The picker option's label: `Namespace name / KEY — Project name`. */
export function projectOptionLabel(project: PickableProject, namespaceName: string): string {
  return `${namespaceName} / ${project.key} — ${project.name}`
}
