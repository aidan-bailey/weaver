// URL and filter helpers for a project's Items views (list, board, graph).
// Client-free on purpose: only type imports from `@/api/*`, so a Vitest suite can
// import this module without `@/api/client`, which throws at import time.
import type { WorkItemFilter } from '@/api/workitems'
import type { SavedSearchFilters } from '@/api/savedSearches'
import type { ItemsViewMode } from '@/utils/globalItemsParams'
import { parseDependency } from '@/utils/dependencies'
import { parseComplexityFilter } from '@/utils/complexity'

/** Filter keys synced to URL and persisted. */
export const FILTER_PARAMS = ['type', 'status', 'priority', 'assignee', 'milestone', 'repositories', 'hierarchy', 'labels_all', 'labels_any', 'labels_none', 'complexity'] as const
export type FilterParam = typeof FILTER_PARAMS[number]

export type SavedFilter = Pick<WorkItemFilter, FilterParam | 'dependency' | 'has_problems'>

/** Full view state persisted to user settings — survives navigation. */
export interface ProjectViewState {
  filter: SavedFilter
  search: string
  viewMode: ItemsViewMode
  sort: string
  order: 'asc' | 'desc'
  activeSearchId: string | null
  activeSearchSnapshot: { filter: SavedFilter; search: string; viewMode: ItemsViewMode } | null
}

export function pickSavedFilter(f: WorkItemFilter): SavedFilter {
  return { type: f.type, status: f.status, priority: f.priority, assignee: f.assignee, milestone: f.milestone, repositories: f.repositories, hierarchy: f.hierarchy, labels_all: f.labels_all, labels_any: f.labels_any, labels_none: f.labels_none, complexity: f.complexity, dependency: f.dependency, has_problems: f.has_problems }
}

/**
 * Check if URL has any filter/search/view params. With `includeView` false a
 * `view` param doesn't count, for a page that is its view.
 */
export function urlHasFilterParams(sp: URLSearchParams, includeView = true): boolean {
  for (const key of FILTER_PARAMS) {
    if (sp.has(key)) return true
  }
  return sp.has('dependency') || sp.has('has_problems') || sp.has('q') || (includeView && sp.has('view')) || sp.has('sort')
}

/** Parse filter state from URL search params. */
export function parseUrlFilter(sp: URLSearchParams): SavedFilter {
  const filter: SavedFilter = {}
  for (const key of FILTER_PARAMS) {
    const val = sp.get(key)
    if (!val) continue
    // A hand-edited or stale complexity value is dropped, so the API never sees it.
    if (key === 'complexity') {
      const complexity = parseComplexityFilter(val.split(','))
      if (complexity) filter.complexity = complexity
    } else {
      filter[key] = val.split(',')
    }
  }
  const dependency = parseDependency(sp.get('dependency'))
  if (dependency) filter.dependency = dependency
  if (sp.get('has_problems') === 'true') filter.has_problems = true
  return filter
}

/**
 * Build URL search params from filter, search, view, and sort. With
 * `includeView` false the result never has `view`, for a page that is its view.
 */
export function buildUrlParams(filter: WorkItemFilter, search: string, view: ItemsViewMode, sort: string, order: string, includeView = true): URLSearchParams {
  const sp = new URLSearchParams()
  for (const key of FILTER_PARAMS) {
    const val = filter[key]
    if (val?.length) sp.set(key, val.join(','))
  }
  if (filter.dependency) sp.set('dependency', filter.dependency)
  if (filter.has_problems) sp.set('has_problems', 'true')
  if (search) sp.set('q', search)
  if (includeView && view !== 'list') sp.set('view', view)
  if (sort !== 'created_at' || order !== 'desc') {
    sp.set('sort', sort)
    sp.set('order', order)
  }
  return sp
}

/**
 * The work item filter a saved search holds: each non-empty list copied (complexity through `parseComplexityFilter`), the
 * dependency through `parseDependency`, `has_problems` only when true, nothing else (not `q`). Pruning stale
 * label ids stays with the caller.
 */
export function savedSearchFilter(filters: SavedSearchFilters): WorkItemFilter {
  const f: WorkItemFilter = {}
  if (filters.type?.length) f.type = filters.type
  if (filters.status?.length) f.status = filters.status
  if (filters.priority?.length) f.priority = filters.priority
  if (filters.assignee?.length) f.assignee = filters.assignee
  if (filters.milestone?.length) f.milestone = filters.milestone
  if (filters.repositories?.length) f.repositories = filters.repositories
  if (filters.hierarchy?.length) f.hierarchy = filters.hierarchy
  if (filters.labels_all?.length) f.labels_all = filters.labels_all
  if (filters.labels_any?.length) f.labels_any = filters.labels_any
  if (filters.labels_none?.length) f.labels_none = filters.labels_none
  const complexity = parseComplexityFilter(filters.complexity)
  if (complexity) f.complexity = complexity
  const dependency = parseDependency(filters.dependency)
  if (dependency) f.dependency = dependency
  if (filters.has_problems === true) f.has_problems = true
  return f
}

const closedCategories = new Set(['done', 'cancelled'])

/**
 * The names of the open statuses (neither done nor cancelled) across all
 * workflows, distinct and in first-seen order; undefined until statuses load.
 */
export function openStatusNames(statuses: { name: string; category: string }[] | undefined): string[] | undefined {
  if (!statuses?.length) return undefined
  const names = new Set(statuses.filter((s) => !closedCategories.has(s.category)).map((s) => s.name))
  return Array.from(names)
}
