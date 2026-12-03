/**
 * Pure helpers for the global (cross-namespace) Items, Milestones, Repositories
 * and Agents pages. Client-free (no `@/api/client`) so Vitest can import it.
 */
import { toUrlSegment } from './namespaceUrl'

export type StatusCategory = 'todo' | 'in_progress' | 'done' | 'cancelled'

/** The workflow categories, in the order the global views show them. */
export const STATUS_CATEGORIES: StatusCategory[] = ['todo', 'in_progress', 'done', 'cancelled']

const DEFAULT_NAMESPACE = 'default'

/** The scope query for a namespace pick: none, or the default namespace, means every namespace. */
export function scopeForNamespace(slug: string | null): { namespace?: string[] } {
  return slug === null || slug === DEFAULT_NAMESPACE ? {} : { namespace: [slug] }
}

/**
 * The scope of a global page: in the default namespace the `namespace` filter
 * (`selected` slugs) narrows it; in any other namespace the route fixes it and
 * the filter is ignored.
 */
export function scopeForRoute(activeSlug: string, selected: string[]): { namespace?: string[] } {
  return activeSlug === DEFAULT_NAMESPACE ? (selected.length ? { namespace: selected } : {}) : scopeForNamespace(activeSlug)
}

export function projectPath(namespaceSlug: string, projectKey: string): string {
  return `/${toUrlSegment(namespaceSlug)}/projects/${projectKey}`
}

export function itemPath(namespaceSlug: string, projectKey: string, itemNumber: number): string {
  return `${projectPath(namespaceSlug, projectKey)}/items/${itemNumber}`
}

/** Group rows by namespace slug: the default namespace first, the rest by slug; a row with no slug counts as default. */
export function groupByNamespace<T extends { namespace_slug?: string }>(rows: T[]): { slug: string; rows: T[] }[] {
  const bySlug = new Map<string, T[]>()
  for (const row of rows) {
    const slug = row.namespace_slug || DEFAULT_NAMESPACE
    const group = bySlug.get(slug)
    if (group) group.push(row)
    else bySlug.set(slug, [row])
  }
  const rank = (slug: string) => (slug === DEFAULT_NAMESPACE ? 0 : 1)
  return [...bySlug.entries()]
    .sort(([a], [b]) => rank(a) - rank(b) || (a < b ? -1 : a > b ? 1 : 0))
    .map(([slug, grouped]) => ({ slug, rows: grouped }))
}

/** Bucket items by workflow category; an empty or unknown category goes to `todo`. */
export function groupByCategory<T extends { status_category?: string }>(items: T[]): Record<StatusCategory, T[]> {
  const out: Record<StatusCategory, T[]> = { todo: [], in_progress: [], done: [], cancelled: [] }
  for (const item of items) {
    const category = STATUS_CATEGORIES.find((c) => c === item.status_category) ?? 'todo'
    out[category].push(item)
  }
  return out
}
