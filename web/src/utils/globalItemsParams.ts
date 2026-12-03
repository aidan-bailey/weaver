/**
 * Pure helpers for the global Items page: its URL filter state, and how that
 * state becomes an API scope and filter. Client-free (type-only imports of
 * `@/api/*`) so Vitest can import it.
 */
import type { GlobalItemFilter, GlobalScope } from '@/api/global'
import type { WorkflowStatus } from '@/api/workflows'
import { STATUS_CATEGORIES, scopeForNamespace, type StatusCategory } from './globalView'

export type ItemsViewMode = 'list' | 'board'
export type SortOrder = 'asc' | 'desc'

/** The page's filter state, as held in the URL. `status` holds workflow categories. */
export interface GlobalItemsParams {
  namespace: string[]
  status: string[]
  type: string[]
  priority: string[]
  assignee: string[]
  milestone: string[]
  repositories: string[]
  label: string
  q: string
  sort: string
  order: SortOrder
  view: ItemsViewMode
}

export const DEFAULT_SORT = 'created_at'
export const DEFAULT_ORDER: SortOrder = 'desc'

// URL parameter for each list-valued field. The names match the API's, so a
// copied URL reads like the request it makes.
const LIST_PARAMS = {
  namespace: 'namespace',
  status: 'status_category',
  type: 'type',
  priority: 'priority',
  assignee: 'assignees',
  milestone: 'milestones',
  repositories: 'repositories',
} as const

type ListField = keyof typeof LIST_PARAMS

const LIST_FIELDS = Object.keys(LIST_PARAMS) as ListField[]

function splitList(value: string | null): string[] {
  return value ? value.split(',').filter(Boolean) : []
}

export function parseGlobalItemsParams(sp: URLSearchParams): GlobalItemsParams {
  const params: GlobalItemsParams = {
    namespace: [], status: [], type: [], priority: [], assignee: [], milestone: [], repositories: [],
    label: sp.get('label') ?? '',
    q: sp.get('q') ?? '',
    sort: sp.get('sort') || DEFAULT_SORT,
    order: sp.get('order') === 'asc' ? 'asc' : sp.get('order') === 'desc' ? 'desc' : DEFAULT_ORDER,
    view: sp.get('view') === 'board' ? 'board' : 'list',
  }
  for (const field of LIST_FIELDS) params[field] = splitList(sp.get(LIST_PARAMS[field]))
  return params
}

/** The URL for `params`, leaving out whatever is at its default. */
export function buildGlobalItemsParams(params: GlobalItemsParams): URLSearchParams {
  const sp = new URLSearchParams()
  for (const field of LIST_FIELDS) {
    if (params[field].length) sp.set(LIST_PARAMS[field], params[field].join(','))
  }
  if (params.label) sp.set('label', params.label)
  if (params.q) sp.set('q', params.q)
  if (params.view !== 'list') sp.set('view', params.view)
  if (params.sort !== DEFAULT_SORT || params.order !== DEFAULT_ORDER) {
    sp.set('sort', params.sort)
    sp.set('order', params.order)
  }
  return sp
}

/**
 * The API scope: in the default namespace (`activeSlug` 'default') the
 * namespace filter narrows it; in any other namespace the route fixes it and
 * the filter is ignored.
 */
export function scopeForItems(activeSlug: string, params: GlobalItemsParams): GlobalScope {
  return activeSlug === 'default'
    ? (params.namespace.length ? { namespace: params.namespace } : {})
    : scopeForNamespace(activeSlug)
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
    assignee: list(params.assignee),
    milestone: list(params.milestone),
    repositories: list(params.repositories),
    label: params.label || undefined,
    status_category: categories.length ? categories : undefined,
    sort: params.sort,
    order: params.order,
  }
}

/** A one-entry workflow whose status is named for its category, to label a status by category. */
export function categoryStatus(name: string, category: string, displayName = name): WorkflowStatus[] {
  return [{
    id: name, name, display_name: displayName, position: 0, color: null,
    category: isCategory(category) ? category : 'todo',
  }]
}
