/**
 * Who counts as being in a project's namespace. Client-free (no `@/api/client`) so Vitest can import it.
 */

const DEFAULT_NAMESPACE = 'default'

/**
 * Whether a person is outside the namespace of a project, so that they are invited to it by email instead of being
 * added. `userSlugs` are the namespaces the user search names for the person: the ones they are a member of or work on a
 * project in. Nobody is outside the default namespace: it is open to every user, though only the first admin is listed
 * as its member. A project whose namespace isn't known has no outside.
 */
export function isOutsideNamespace(userSlugs: string[] | undefined, projectSlug: string | undefined): boolean {
  if (!projectSlug || projectSlug === DEFAULT_NAMESPACE) return false
  return !(userSlugs ?? []).includes(projectSlug)
}
