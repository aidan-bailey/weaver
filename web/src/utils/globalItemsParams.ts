/**
 * Pure helpers for the global Items page: its URL filter state, and how that
 * state becomes an API filter. Client-free (type-only imports of
 * `@/api/*`) so Vitest can import it.
 */
import type { GlobalItemFilter } from '@/api/global'
import type { WorkflowStatus } from '@/api/workflows'
import { parseComplexityFilter } from './complexity'
import { STATUS_CATEGORIES, type StatusCategory } from './globalView'

export type ItemsViewMode = 'list' | 'board' | 'graph'

/** The `view` URL value as a view mode; anything unknown is the list. */
export function parseItemsView(value: string | null): ItemsViewMode {
  return value === 'board' || value === 'graph' ? value : 'list'
}
export type SortOrder = 'asc' | 'desc'

/** The page's filter state, as held in the URL. `status` holds workflow categories. */
export interface GlobalItemsParams {
  namespace: string[]
  status: string[]
  type: string[]
  priority: string[]
  complexity: string[]
  assignee: string[]
  milestone: string[]
  repositories: string[]
  labels_all: string[]
  labels_any: string[]
  labels_none: string[]
  has_problems: boolean
  q: string
  sort: string
  order: SortOrder
  view: ItemsViewMode
}

export const DEFAULT_SORT = 'created_at'
export const DEFAULT_ORDER: SortOrder = 'desc'

/** The categories of work that is not finished: the Graph page's first-visit filter. */
export const OPEN_CATEGORIES: readonly StatusCategory[] = ['todo', 'in_progress']

// URL parameter for each list-valued field. The names match the API's, so a
// copied URL reads like the request it makes.
const LIST_PARAMS = {
  namespace: 'namespace',
  status: 'status_category',
  type: 'type',
  priority: 'priority',
  complexity: 'complexity',
  assignee: 'assignees',
  milestone: 'milestones',
  repositories: 'repositories',
  labels_all: 'labels_all',
  labels_any: 'labels_any',
  labels_none: 'labels_none',
} as const

type ListField = keyof typeof LIST_PARAMS

const LIST_FIELDS = Object.keys(LIST_PARAMS) as ListField[]

function splitList(value: string | null): string[] {
  return value ? value.split(',').filter(Boolean) : []
}

export function parseGlobalItemsParams(sp: URLSearchParams): GlobalItemsParams {
  const params: GlobalItemsParams = {
    namespace: [], status: [], type: [], priority: [], complexity: [], assignee: [], milestone: [], repositories: [],
    labels_all: [], labels_any: [], labels_none: [],
    has_problems: sp.get('has_problems') === 'true',
    q: sp.get('q') ?? '',
    sort: sp.get('sort') || DEFAULT_SORT,
    order: sp.get('order') === 'asc' ? 'asc' : sp.get('order') === 'desc' ? 'desc' : DEFAULT_ORDER,
    view: parseItemsView(sp.get('view')),
  }
  for (const field of LIST_FIELDS) params[field] = splitList(sp.get(LIST_PARAMS[field]))
  // A stale or hand-edited complexity value is dropped, so the API never sees it.
  params.complexity = parseComplexityFilter(params.complexity) ?? []
  // An old link carries `label`; it means labels_all. The API refuses both together, so labels_all wins.
  if (!params.labels_all.length) params.labels_all = splitList(sp.get('label'))
  return params
}

/**
 * Whether the URL holds any param. A page pinned to one view passes `includeView = false`: a link
 * that names only a view is no shared link, so it counts as empty.
 */
export function urlHasGlobalItemsParams(sp: URLSearchParams, includeView = true): boolean {
  for (const key of sp.keys()) {
    if (includeView || key !== 'view') return true
  }
  return false
}

/**
 * Router state a page with a default filter puts on its own URL writes: the visit the write belongs
 * to. A visit begins with every navigation that is not such a write (a link, a scope switch, back
 * or forward), so a bare URL reached that way is a first visit again, while the page's own writes,
 * an emptied filter included, stay in the visit they were made in.
 */
export interface FilterWriteState {
  itemsFilterVisit: string
}

export function filterWriteState(visit: string): FilterWriteState {
  return { itemsFilterVisit: visit }
}

/** The visit a location belongs to: the one its state names when the page wrote it, else its own key. */
export function filterVisit(location: { key: string; state: unknown }): string {
  const state = location.state
  if (typeof state === 'object' && state !== null) {
    const visit = (state as { itemsFilterVisit?: unknown }).itemsFilterVisit
    if (typeof visit === 'string') return visit
  }
  return location.key
}

/** The URL for `params`, leaving out whatever is at its default. */
export function buildGlobalItemsParams(params: GlobalItemsParams): URLSearchParams {
  const sp = new URLSearchParams()
  for (const field of LIST_FIELDS) {
    if (params[field].length) sp.set(LIST_PARAMS[field], params[field].join(','))
  }
  if (params.has_problems) sp.set('has_problems', 'true')
  if (params.q) sp.set('q', params.q)
  if (params.view !== 'list') sp.set('view', params.view)
  if (params.sort !== DEFAULT_SORT || params.order !== DEFAULT_ORDER) {
    sp.set('sort', params.sort)
    sp.set('order', params.order)
  }
  return sp
}

function isCategory(value: string): value is StatusCategory {
  return (STATUS_CATEGORIES as string[]).includes(value)
}

/** The API filter: the status selection is sent as `status_category` (the API rejects `status`), and an unknown category is dropped. */
export function toGlobalItemFilter(params: GlobalItemsParams): GlobalItemFilter {
  const list = (values: string[]) => (values.length ? values : undefined)
  const categories = params.status.filter(isCategory)
  return {
    q: params.q || undefined,
    type: list(params.type),
    priority: list(params.priority),
    complexity: list(params.complexity),
    assignee: list(params.assignee),
    milestone: list(params.milestone),
    repositories: list(params.repositories),
    labels_all: list(params.labels_all),
    labels_any: list(params.labels_any),
    labels_none: list(params.labels_none),
    status_category: categories.length ? categories : undefined,
    has_problems: params.has_problems || undefined,
    sort: params.sort,
    order: params.order,
    // The API clamps limit to 100, as it does for the project board.
    limit: params.view === 'board' ? 200 : 50,
  }
}

/** A one-entry workflow whose status is named for its category, to label a status by category. */
export function categoryStatus(name: string, category: string, displayName = name): WorkflowStatus[] {
  return [{
    id: name, name, display_name: displayName, position: 0, color: null,
    category: isCategory(category) ? category : 'todo',
  }]
}
