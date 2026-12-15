import type { AssistantPage, AssistantPageContext } from '@/api/assistantTypes'
import { fromUrlSegment } from './namespaceUrl'

/** Query parameters of the work item list that the assistant is told about. */
const LIST_FILTERS = ['type', 'status', 'priority', 'complexity', 'assignee', 'milestone', 'repositories', 'hierarchy'] as const
const SINGLE_FILTERS = ['q', 'sort', 'order', 'view'] as const

/** Top-level app sections that are not namespaces. */
const GLOBAL_SECTIONS = new Set(['user', 'preferences', 'admin', 'portal', 'login', 'register', 'invite', 'auth'])

function readFilters(search: string): Record<string, string[]> | undefined {
  const params = new URLSearchParams(search)
  const out: Record<string, string[]> = {}
  for (const key of LIST_FILTERS) {
    const values = (params.get(key) ?? '').split(',').map((v) => v.trim()).filter(Boolean)
    if (values.length > 0) out[key] = values
  }
  for (const key of SINGLE_FILTERS) {
    const value = params.get(key)?.trim()
    if (value) out[key] = [value]
  }
  return Object.keys(out).length > 0 ? out : undefined
}

function subPage(rest: string[], search: string): Pick<AssistantPageContext, 'page' | 'item_number' | 'milestone_id' | 'queue_id'> {
  const [section, id, tail] = rest
  switch (section) {
    case undefined:
    case '':
      return { page: 'overview' }
    case 'items': {
      if (id === undefined) {
        return { page: new URLSearchParams(search).get('view') === 'board' ? 'board' : 'items' }
      }
      const n = Number(id)
      return Number.isInteger(n) && n > 0 && tail === undefined ? { page: 'item', item_number: n } : { page: 'other' }
    }
    case 'milestones':
      return id === undefined ? { page: 'milestones' } : { page: 'milestone', milestone_id: id }
    case 'queues':
      if (id === undefined) return { page: 'queues' }
      return tail === undefined || tail === 'items' ? { page: 'queue', queue_id: id } : { page: 'other' }
    case 'settings':
      return { page: 'settings' }
    default:
      return { page: 'other' }
  }
}

/**
 * What the user is looking at, from the router location, for the assistant's
 * page-context chip. Matches /:namespace/projects/:projectKey/… (the routes in
 * App.tsx and ProjectDetailPage.tsx); other pages report only their path.
 */
export function pageContextFromLocation(
  pathname: string,
  search: string,
  extras: { savedSearchId?: string | null },
): AssistantPageContext | null {
  const parts = pathname.split('/').filter(Boolean)
  if (parts.length === 0) return { page: 'other', path: pathname }
  // The admin workflow's actions page: /admin/workflows/:id/actions, exactly.
  if (parts.length === 4 && parts[0] === 'admin' && parts[1] === 'workflows' && parts[3] === 'actions') {
    return { page: 'workflow_actions', workflow_id: parts[2], path: pathname }
  }
  if (GLOBAL_SECTIONS.has(parts[0])) return { page: 'other', path: pathname }

  const namespace = fromUrlSegment(parts[0])
  if (parts[1] !== 'projects' || parts.length < 3) {
    return { namespace, page: 'other', path: pathname }
  }
  const pc: AssistantPageContext = { namespace, project_key: parts[2], ...subPage(parts.slice(3), search), path: pathname }
  if (pc.page === 'items' || pc.page === 'board') {
    const filters = readFilters(search)
    if (filters) pc.filters = filters
    if (extras.savedSearchId) pc.saved_search_id = extras.savedSearchId
  }
  return pc
}

const PAGE_LABEL: Partial<Record<AssistantPage, (key: string) => string>> = {
  board: (k) => `${k} board`,
  items: (k) => `${k} items`,
  milestones: (k) => `${k} · milestone`,
  milestone: (k) => `${k} · milestone`,
  queues: (k) => `${k} · queue`,
  queue: (k) => `${k} · queue`,
  settings: (k) => `${k} settings`,
}

/** The chip's short label, or null when there is nothing worth showing. */
export function contextLabel(pc: AssistantPageContext | null): string | null {
  if (!pc?.project_key) return null
  const key = pc.project_key
  if (pc.page === 'item' && pc.item_number) {
    return pc.namespace ? `${key}-${pc.item_number} · ${pc.namespace}` : `${key}-${pc.item_number}`
  }
  const label = pc.page ? PAGE_LABEL[pc.page] : undefined
  return label ? label(key) : key
}
