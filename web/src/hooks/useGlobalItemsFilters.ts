import { useEffect, useMemo, useRef, useState } from 'react'
import { useLocation, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { useGlobalMilestones, useGlobalRepositories } from '@/hooks/useGlobal'
import type { GlobalItemFilter, GlobalMilestone, GlobalRepo } from '@/api/global'
import type { WorkItemFilter } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import {
  buildGlobalItemsParams,
  categoryStatus,
  filterVisit,
  filterWriteState,
  parseGlobalItemsParams,
  toGlobalItemFilter,
  urlHasGlobalItemsParams,
  type GlobalItemsParams,
} from '@/utils/globalItemsParams'
import { STATUS_CATEGORIES, type StatusCategory } from '@/utils/globalView'

const SEARCH_DEBOUNCE_MS = 300
// Sorts that read best ascending when first picked; the rest start newest or highest first.
const ASCENDING_FIRST = ['title', 'type', 'status', 'sla_target_at']

export interface GlobalItemsFilters {
  params: GlobalItemsParams
  updateParams: (change: (current: GlobalItemsParams) => GlobalItemsParams) => void
  /** False only while a visit's default status is being written to the URL. */
  ready: boolean
  /** The search box's text; `setSearch` writes it to the URL once typing pauses. */
  search: string
  setSearch: (q: string) => void
  /** The filter bar's value, and the API's. */
  filter: WorkItemFilter
  setFilter: (f: WorkItemFilter) => void
  itemFilter: GlobalItemFilter
  clear: () => void
  toggleSort: (sortKey: string) => void
  /** One pseudo-status per category, for the status filter. */
  categoryStatuses: WorkflowStatus[]
  /** Every milestone and repository in scope, each named with where it lives. */
  milestones: GlobalMilestone[]
  repositories: GlobalRepo[]
}

/**
 * The All-level Items pages' filter state, kept in the URL, with the options the
 * filter bar offers. With `defaultStatus`, a visit whose URL has no search params,
 * or only a `view`, starts on that status filter, and `clear` returns to it; a visit
 * begins with every navigation the hook did not make itself, so a link or a scope
 * switch to the bare URL starts on the default again.
 */
export function useGlobalItemsFilters(opts?: { defaultStatus?: readonly StatusCategory[] }): GlobalItemsFilters {
  const { t } = useTranslation()
  const { isGlobal, scope } = useGlobalScope()
  const [searchParams, setSearchParams] = useSearchParams()
  const defaultStatus = opts?.defaultStatus

  const needsDefault = !!defaultStatus?.length
  // A page with a default status shows one view: its params always hold the default view, so the
  // URL never carries `view` (the URL leaves out the default view, `list`).
  const pinView = (p: GlobalItemsParams): GlobalItemsParams => (needsDefault ? { ...p, view: 'list' } : p)
  const params = useMemo(() => {
    const parsed = parseGlobalItemsParams(searchParams)
    return needsDefault ? { ...parsed, view: 'list' as const } : parsed
  }, [searchParams, needsDefault])

  // With a default status, every write says which visit it belongs to (`filterWriteState`), and any
  // other navigation (a link, a scope switch, back or forward) begins a new visit.
  const location = useLocation()
  const visit = filterVisit(location)
  const writeOptions = needsDefault ? { replace: true, state: filterWriteState(visit) } : { replace: true }

  function updateParams(change: (current: GlobalItemsParams) => GlobalItemsParams) {
    setSearchParams((prev) => buildGlobalItemsParams(pinView(change(pinView(parseGlobalItemsParams(prev))))), writeOptions)
  }

  // A visit that arrives on a URL with no params starts on the default status: write it to the URL,
  // and report `ready` only when the URL carries it, so a page never queries before the filter is in
  // place. The router applies a navigation in a transition, so state set beside one could commit
  // first: `ready` reads the location (its params, and the visit it belongs to) and a visit's
  // `settled` mark, which is set only once that visit's URL has params, so emptying the filter
  // later in the same visit leaves it empty. A stray `view` counts as no param, and is dropped.
  const hasParams = urlHasGlobalItemsParams(searchParams, !needsDefault)
  const strayView = needsDefault && searchParams.has('view')
  const [settledVisit, setSettledVisit] = useState<string | null>(() => (!needsDefault || hasParams ? visit : null))
  const ready = !needsDefault || hasParams || settledVisit === visit
  useEffect(() => {
    if (!needsDefault) return
    const options = { replace: true, state: filterWriteState(visit) }
    if (settledVisit !== visit) {
      if (!hasParams) {
        setSearchParams((prev) => buildGlobalItemsParams({ ...parseGlobalItemsParams(prev), status: [...(defaultStatus ?? [])], view: 'list' }), options)
        return
      }
      setSettledVisit(visit)
    }
    if (strayView) setSearchParams((prev) => buildGlobalItemsParams({ ...parseGlobalItemsParams(prev), view: 'list' }), options)
  }, [needsDefault, visit, settledVisit, hasParams, strayView, defaultStatus, setSearchParams])

  // The search box keeps its own text and writes it to the URL once typing pauses.
  // A `q` that changes any other way (a namespace switch, back or forward, Clear)
  // replaces the text and drops a pending write; a `q` this box wrote is left alone.
  const [search, setSearch] = useState(params.q)
  const searchTimer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const writtenQ = useRef(params.q)
  useEffect(() => () => clearTimeout(searchTimer.current), [])
  useEffect(() => {
    if (params.q === writtenQ.current) return
    writtenQ.current = params.q
    clearTimeout(searchTimer.current)
    setSearch(params.q)
  }, [params.q])
  function handleSearchChange(value: string) {
    setSearch(value)
    clearTimeout(searchTimer.current)
    searchTimer.current = setTimeout(() => {
      writtenQ.current = value
      updateParams((p) => ({ ...p, q: value }))
    }, SEARCH_DEBOUNCE_MS)
  }

  const itemFilter = useMemo(() => toGlobalItemFilter(params), [params])

  // The filter dropdowns list every milestone and repository in scope, so read all their pages.
  const milestonesQuery = useGlobalMilestones(scope)
  const repositoriesQuery = useGlobalRepositories(scope)
  const { hasNextPage: moreMilestones, isFetchingNextPage: fetchingMilestones, fetchNextPage: fetchMilestones } = milestonesQuery
  const { hasNextPage: moreRepositories, isFetchingNextPage: fetchingRepositories, fetchNextPage: fetchRepositories } = repositoriesQuery
  useEffect(() => {
    if (moreMilestones && !fetchingMilestones) void fetchMilestones()
  }, [moreMilestones, fetchingMilestones, fetchMilestones])
  useEffect(() => {
    if (moreRepositories && !fetchingRepositories) void fetchRepositories()
  }, [moreRepositories, fetchingRepositories, fetchRepositories])

  // Names repeat across projects and namespaces, so each option says where it lives.
  const milestones = useMemo(
    () => (milestonesQuery.data?.pages.flatMap((page) => page.data) ?? []).map((m) => ({ ...m, name: `${m.name} · ${m.project_name}` })),
    [milestonesQuery.data],
  )
  const repositories = useMemo(
    () => (repositoriesQuery.data?.pages.flatMap((page) => page.data) ?? []).map((r) => (isGlobal ? { ...r, name: `${r.name} · ${r.namespace_name}` } : r)),
    [repositoriesQuery.data, isGlobal],
  )

  // Status filtering across projects is by category: one pseudo-status per category.
  const categoryStatuses: WorkflowStatus[] = STATUS_CATEGORIES.flatMap((category, position) =>
    categoryStatus(category, category, t(`global.categories.${category}`)).map((s) => ({ ...s, position })),
  )

  const filter: WorkItemFilter = {
    type: params.type.length ? params.type : undefined,
    status: params.status.length ? params.status : undefined,
    priority: params.priority.length ? params.priority : undefined,
    complexity: params.complexity.length ? params.complexity : undefined,
    assignee: params.assignee.length ? params.assignee : undefined,
    milestone: params.milestone.length ? params.milestone : undefined,
    repositories: params.repositories.length ? params.repositories : undefined,
    // No control here (labels differ per project), but a link may carry them and the summary count must show.
    labels_all: params.labels_all.length ? params.labels_all : undefined,
    labels_any: params.labels_any.length ? params.labels_any : undefined,
    labels_none: params.labels_none.length ? params.labels_none : undefined,
    has_problems: params.has_problems || undefined,
  }

  function setFilter(next: WorkItemFilter) {
    updateParams((p) => ({
      ...p,
      type: next.type ?? [],
      status: next.status ?? [],
      priority: next.priority ?? [],
      complexity: next.complexity ?? [],
      assignee: next.assignee ?? [],
      milestone: next.milestone ?? [],
      repositories: next.repositories ?? [],
      labels_all: next.labels_all ?? [],
      labels_any: next.labels_any ?? [],
      labels_none: next.labels_none ?? [],
      has_problems: next.has_problems ?? false,
    }))
  }

  function clear() {
    clearTimeout(searchTimer.current)
    writtenQ.current = ''
    setSearch('')
    updateParams((p) => ({ ...p, namespace: [], status: [...(defaultStatus ?? [])], type: [], priority: [], complexity: [], assignee: [], milestone: [], repositories: [], labels_all: [], labels_any: [], labels_none: [], has_problems: false, q: '' }))
  }

  function toggleSort(sortKey: string) {
    updateParams((p) => ({
      ...p,
      sort: sortKey,
      order: p.sort === sortKey ? (p.order === 'asc' ? 'desc' : 'asc') : ASCENDING_FIRST.includes(sortKey) ? 'asc' : 'desc',
    }))
  }

  return {
    params,
    updateParams,
    ready,
    search,
    setSearch: handleSearchChange,
    filter,
    setFilter,
    itemFilter,
    clear,
    toggleSort,
    categoryStatuses,
    milestones,
    repositories,
  }
}
