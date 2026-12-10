import { useState, useMemo, useEffect, useCallback, useRef } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { useWorkItems, useBulkUpdateWorkItems, useDeleteWorkItem, type BulkUpdateResult } from '@/hooks/useWorkItems'
import { useMembers } from '@/hooks/useProjects'
import { useProjectWorkflow, useAvailableStatuses } from '@/hooks/useWorkflows'
import { useMilestones } from '@/hooks/useMilestones'
import { useProjectRepos } from '@/hooks/useRepositories'
import { useProjectLabels } from '@/hooks/useLabels'
import { useUserSetting, useSetUserSetting } from '@/hooks/useUserSettings'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useDebounce } from '@/hooks/useDebounce'
import { DataTable } from '@/components/ui/DataTable'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { Modal } from '@/components/ui/Modal'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { RefreshButton, type RefreshInterval } from '@/components/ui/RefreshButton'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { BoardView } from '@/components/workitems/BoardView'
import { BOARD_PAGE_CLASS } from '@/components/workitems/WorkItemBoard'
import { useProjectAgentSessions } from '@/hooks/useAgentSession'
import { formatBulkUpdateErrors } from '@/utils/subItems'
import { WorkItemMobileCard } from '@/components/workitems/WorkItemMobileCard'
import { useColumnWidths } from '@/hooks/useColumnWidths'
import { useAuth } from '@/contexts/AuthContext'
import { useInboxItems } from '@/hooks/useInbox'
import { useSavedSearches, useCreateSavedSearch, useUpdateSavedSearch, useDeleteSavedSearch } from '@/hooks/useSavedSearches'
import { BulkLabelControl } from '@/components/labels/BulkLabelControl'
import { SavedSearchSelector } from '@/components/workitems/SavedSearchSelector'
import { openInNewWindow } from '@/utils/middleClick'
import { SaveSearchModal } from '@/components/workitems/SaveSearchModal'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { useWorkItemColumns } from '@/components/workitems/useWorkItemColumns'
import { useListKeyboardNav } from '@/hooks/useListKeyboardNav'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { itemPath } from '@/utils/globalView'
import { parseItemsView, type ItemsViewMode } from '@/utils/globalItemsParams'

import type { SavedSearch } from '@/api/savedSearches'
import type { Label, LabelChange } from '@/api/labelTypes'
import { listWorkItems, type WorkItem, type WorkItemFilter } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { useWatchedItemIDs } from '@/hooks/useWorkItems'
import { useAssistantPageExtras } from '@/hooks/useDock'
import { countNeedingStartConfirm, parseDependency } from '@/utils/dependencies'
import { useStartBlockedConfirm } from '@/components/workitems/StartBlockedConfirm'
import { TransitionWarningsBanner } from '@/components/workitems/TransitionWarningsBanner'
import { formatTransitionWarning } from '@/utils/transitionWarnings'
import { labelFilterCount, pruneLabelFilter, setLabelLists } from '@/utils/labelFilter'

type ViewMode = ItemsViewMode

const NO_LABELS: Label[] = []

const SETTINGS_KEY = 'workitem_filters'
const VIEW_STATE_KEY = 'workitem_view_state'
const closedCategories = new Set(['done', 'cancelled'])

function isItemCompleted(status: string, statuses: WorkflowStatus[]): boolean {
  const category = statuses.find((s) => s.name === status)?.category
  return category === 'done' || category === 'cancelled'
}

/** Filter keys synced to URL and persisted. */
const FILTER_PARAMS = ['type', 'status', 'priority', 'assignee', 'milestone', 'repositories', 'hierarchy', 'labels_all', 'labels_any', 'labels_none'] as const
type FilterParam = typeof FILTER_PARAMS[number]

type SavedFilter = Pick<WorkItemFilter, FilterParam | 'dependency'>

/** Full view state persisted to user settings — survives navigation. */
interface ViewState {
  filter: SavedFilter
  search: string
  viewMode: ViewMode
  sort: string
  order: 'asc' | 'desc'
  activeSearchId: string | null
  activeSearchSnapshot: { filter: SavedFilter; search: string; viewMode: ViewMode } | null
}

function pickSavedFilter(f: WorkItemFilter): SavedFilter {
  return { type: f.type, status: f.status, priority: f.priority, assignee: f.assignee, milestone: f.milestone, repositories: f.repositories, hierarchy: f.hierarchy, labels_all: f.labels_all, labels_any: f.labels_any, labels_none: f.labels_none, dependency: f.dependency }
}

/** The filter without the label ids that are not among `knownIds`, so a stale id can't empty the list. Names stay. */
function pruneLabelIds<T extends WorkItemFilter>(f: T, knownIds: ReadonlySet<string>): T {
  return setLabelLists(f, pruneLabelFilter(f, knownIds))
}

/** Check if URL has any filter/search/view params. */
function urlHasFilterParams(sp: URLSearchParams): boolean {
  for (const key of FILTER_PARAMS) {
    if (sp.has(key)) return true
  }
  return sp.has('dependency') || sp.has('q') || sp.has('view') || sp.has('sort')
}

/** Parse filter state from URL search params. */
function parseUrlFilter(sp: URLSearchParams): SavedFilter {
  const filter: SavedFilter = {}
  for (const key of FILTER_PARAMS) {
    const val = sp.get(key)
    if (val) filter[key] = val.split(',')
  }
  const dependency = parseDependency(sp.get('dependency'))
  if (dependency) filter.dependency = dependency
  return filter
}

/** Build URL search params from filter, search, view, and sort. */
function buildUrlParams(filter: WorkItemFilter, search: string, view: ViewMode, sort: string, order: string): URLSearchParams {
  const sp = new URLSearchParams()
  for (const key of FILTER_PARAMS) {
    const val = filter[key]
    if (val?.length) sp.set(key, val.join(','))
  }
  if (filter.dependency) sp.set('dependency', filter.dependency)
  if (search) sp.set('q', search)
  if (view !== 'list') sp.set('view', view)
  if (sort !== 'created_at' || order !== 'desc') {
    sp.set('sort', sort)
    sp.set('order', order)
  }
  return sp
}

export function WorkItemListPage() {
  const { t } = useTranslation()
  const { projectKey } = useParams<{ projectKey: string }>()
  const agentSessions = useProjectAgentSessions(projectKey ?? '')
  const navigate = useNavigate()
  const [searchParams, setSearchParams] = useSearchParams()

  const { p } = useNamespacePath()
  const { activeNamespace } = useNamespaceContext()
  const { user } = useAuth()
  const { statuses, transitionsMap } = useProjectWorkflow(projectKey ?? '')
  const { data: allStatuses } = useAvailableStatuses(projectKey ?? '')

  const { data: members } = useMembers(projectKey ?? '')
  const { data: milestones } = useMilestones(projectKey ?? '')
  const { data: projectRepos } = useProjectRepos(projectKey ?? '')
  const labelsQuery = useProjectLabels(projectKey ?? '')
  const projectLabels = labelsQuery.data
  const projectLabelsPending = labelsQuery.isPending

  const currentUserRole = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canEdit = user?.global_role === 'admin' || (currentUserRole != null && currentUserRole !== 'viewer')
  const readOnly = !canEdit

  // Load saved view state from user settings (full state: filter + search + view + sort + active search)
  const { data: savedViewState, isLoading: settingsLoading } = useUserSetting<ViewState>(projectKey ?? '', VIEW_STATE_KEY)
  // Legacy: load old filter-only setting as fallback for migration
  const { data: savedFilterLegacy } = useUserSetting<SavedFilter>(projectKey ?? '', SETTINGS_KEY)
  const saveMutation = useSetUserSetting(projectKey ?? '')

  // Column widths preference (global, persisted)
  const { columnWidths, onColumnResize, resetColumnWidth } = useColumnWidths()

  // Show dates preference (global, persisted)
  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true

  // Strikethrough completed items preference (default: enabled)
  const { data: strikethroughPref } = usePreference<boolean>('strikethrough_completed')
  const strikethroughEnabled = strikethroughPref ?? true
  const setPreferenceMutation = useSetPreference()

  // Compute default open statuses from ALL workflows (exclude done/cancelled)
  const defaultOpenStatuses = useMemo(() => {
    if (!allStatuses?.length) return undefined
    const names = new Set(allStatuses.filter((s) => !closedCategories.has(s.category)).map((s) => s.name))
    return Array.from(names)
  }, [allStatuses])

  // Capture initial URL state once (before any effects run)
  const initialUrlRef = useRef<{ hasParams: boolean; filter: SavedFilter; search: string; view: ViewMode; sort: string; order: 'asc' | 'desc' } | null>(null)
  if (initialUrlRef.current === null) {
    const hasParams = urlHasFilterParams(searchParams)
    initialUrlRef.current = {
      hasParams,
      filter: parseUrlFilter(searchParams),
      search: searchParams.get('q') ?? '',
      view: parseItemsView(searchParams.get('view')),
      sort: searchParams.get('sort') ?? 'created_at',
      order: (searchParams.get('order') === 'asc' ? 'asc' : 'desc'),
    }
  }

  // Track whether the initial load was from a shared URL (don't save on init).
  // If we have URL params AND a saved view state with the same filters, treat it as a reload
  // (not a shared URL) — this lets us restore activeSearchId while still preventing save-on-init.
  const loadedFromUrlRef = useRef(initialUrlRef.current.hasParams)

  const [filter, setFilter] = useState<WorkItemFilter>(
    initialUrlRef.current.hasParams ? initialUrlRef.current.filter : {}
  )
  const [filterInitialized, setFilterInitialized] = useState(initialUrlRef.current.hasParams)
  const [search, setSearch] = useState(initialUrlRef.current.search)
  const [viewMode, setViewMode] = useState<ViewMode>(initialUrlRef.current.view)
  const [sort, setSort] = useState(initialUrlRef.current.sort)
  const [order, setOrder] = useState<'asc' | 'desc'>(initialUrlRef.current.order)
  const [activeSearchId, setActiveSearchId] = useState<string | null>(null)
  useAssistantPageExtras({ savedSearchId: activeSearchId })
  const [activeSearchSnapshot, setActiveSearchSnapshot] = useState<{ filter: SavedFilter; search: string; viewMode: ViewMode } | null>(null)

  // If no URL params, initialize from saved view state or defaults once data loads
  useEffect(() => {
    if (filterInitialized || settingsLoading) return
    if (!allStatuses?.length) return

    const vs = savedViewState
    const legacyFilter = savedFilterLegacy
    // A saved label id may be stale (the label was deleted), and an include filter on it matches
    // nothing, so wait for the project's labels to prune against. A failed fetch prunes nothing.
    if (vs && labelFilterCount(vs.filter) > 0 && projectLabelsPending) return
    const knownLabelIds = projectLabels ? new Set(projectLabels.map((l) => l.id)) : null
    const prune = <T extends WorkItemFilter>(f: T): T => (knownLabelIds ? pruneLabelIds(f, knownLabelIds) : f)

    if (vs) {
      // Restore full view state
      setFilter(prune(vs.filter))
      if (vs.search) setSearch(vs.search)
      if (vs.viewMode) setViewMode(vs.viewMode)
      if (vs.sort) setSort(vs.sort)
      if (vs.order) setOrder(vs.order)
      if (vs.activeSearchId) setActiveSearchId(vs.activeSearchId)
      if (vs.activeSearchSnapshot) setActiveSearchSnapshot({ ...vs.activeSearchSnapshot, filter: prune(vs.activeSearchSnapshot.filter) })
    } else if (legacyFilter) {
      // Migrate from legacy filter-only setting
      setFilter(legacyFilter)
    } else if (defaultOpenStatuses) {
      setFilter({ status: defaultOpenStatuses })
    }
    setFilterInitialized(true)
  }, [savedViewState, savedFilterLegacy, settingsLoading, defaultOpenStatuses, allStatuses, filterInitialized, projectLabels, projectLabelsPending])

  // When page loads with URL params (reload), restore activeSearchId from saved view state.
  // The main init effect above skips when filterInitialized=true (URL case), but we still
  // need the active search context so the selector shows the correct name.
  const searchIdRestoredRef = useRef(false)
  useEffect(() => {
    if (searchIdRestoredRef.current || !savedViewState || settingsLoading) return
    if (initialUrlRef.current?.hasParams && savedViewState.activeSearchId) {
      setActiveSearchId(savedViewState.activeSearchId)
      if (savedViewState.activeSearchSnapshot) setActiveSearchSnapshot(savedViewState.activeSearchSnapshot)
      // This is a reload, not a shared URL — allow saving view state changes
      loadedFromUrlRef.current = false
    }
    searchIdRestoredRef.current = true
  }, [savedViewState, settingsLoading])

  // Sync URL when filter initializes from settings/defaults (non-URL case)
  const urlSyncedRef = useRef(initialUrlRef.current.hasParams)
  useEffect(() => {
    if (!filterInitialized || urlSyncedRef.current) return
    setSearchParams(buildUrlParams(filter, search, viewMode, sort, order), { replace: true })
    urlSyncedRef.current = true
  }, [filterInitialized, filter, search, viewMode, sort, order, setSearchParams])

  // Save full view state (debounced) — only on manual user changes
  const saveTimerRef = useRef<ReturnType<typeof setTimeout>>(undefined)
  const saveMutationRef = useRef(saveMutation)
  saveMutationRef.current = saveMutation
  // Use refs so saveViewState always captures the latest values without re-creating
  const stateRefs = useRef({ search, viewMode, sort, order, activeSearchId, activeSearchSnapshot })
  stateRefs.current = { search, viewMode, sort, order, activeSearchId, activeSearchSnapshot }

  const saveViewState = useCallback((f: WorkItemFilter) => {
    if (!projectKey || !filterInitialized || loadedFromUrlRef.current) return
    clearTimeout(saveTimerRef.current)
    saveTimerRef.current = setTimeout(() => {
      const s = stateRefs.current
      const vs: ViewState = {
        filter: pickSavedFilter(f),
        search: s.search,
        viewMode: s.viewMode,
        sort: s.sort,
        order: s.order as 'asc' | 'desc',
        activeSearchId: s.activeSearchId,
        activeSearchSnapshot: s.activeSearchSnapshot,
      }
      saveMutationRef.current.mutate({ key: VIEW_STATE_KEY, value: vs })
    }, 500)
  }, [projectKey, filterInitialized])

  // Alias for backward compat within this file
  const saveFilter = saveViewState

  function syncUrl(f: WorkItemFilter, q: string, v: ViewMode, s: string = sort, o: 'asc' | 'desc' = order) {
    setSearchParams(buildUrlParams(f, q, v, s, o), { replace: true })
  }

  function handleFilterChange(f: WorkItemFilter) {
    setFilter(f)
    syncUrl(f, search, viewMode)
    saveFilter(f)
  }

  function handleSearchChange(q: string) {
    setSearch(q)
    syncUrl(filter, q, viewMode)
    saveFilter(filter)
  }

  function handleViewChange(v: ViewMode) {
    setViewMode(v)
    syncUrl(filter, search, v)
    saveFilter(filter)
  }

  function handleSort(sortKey: string) {
    let newOrder: 'asc' | 'desc'
    if (sort === sortKey) {
      newOrder = order === 'asc' ? 'desc' : 'asc'
    } else {
      newOrder = ['title', 'type', 'status', 'sla_target_at'].includes(sortKey) ? 'asc' : 'desc'
    }
    setSort(sortKey)
    setOrder(newOrder)
    syncUrl(filter, search, viewMode, sortKey, newOrder)
    saveFilter(filter)
  }

  function handleOrderChange(newOrder: 'asc' | 'desc') {
    setOrder(newOrder)
    syncUrl(filter, search, viewMode, sort, newOrder)
    saveFilter(filter)
  }

  const [showCreate, setShowCreate] = useState(false)
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [bulkError, setBulkError] = useState<string | null>(null)
  const [bulkWarnings, setBulkWarnings] = useState<string[]>([])
  const activeRowStorageKey = `weaver_activeRow_${projectKey}`
  const filterStorageKey = `weaver_listParams_${projectKey}`
  /** Build current params from state (avoids stale searchParams from useSearchParams). */
  const currentParamsString = useCallback(
    () => buildUrlParams(filter, search, viewMode, sort, order).toString(),
    [filter, search, viewMode, sort, order],
  )
  const restoredRef = useRef(false)

  // --- Saved searches ---
  const { data: savedSearchList } = useSavedSearches(projectKey ?? '')
  const createSearchMutation = useCreateSavedSearch(projectKey ?? '')
  const updateSearchMutation = useUpdateSavedSearch(projectKey ?? '')
  const deleteSearchMutation = useDeleteSavedSearch(projectKey ?? '')
  const [showSaveModal, setShowSaveModal] = useState(false)

  const canManageShared = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'

  const activeSearch = useMemo(
    () => savedSearchList?.find((s) => s.id === activeSearchId) ?? null,
    [savedSearchList, activeSearchId],
  )

  const hasUnsavedChanges = useMemo(() => {
    if (!activeSearchId || !activeSearchSnapshot) return false
    return JSON.stringify(pickSavedFilter(filter)) !== JSON.stringify(activeSearchSnapshot.filter)
      || search !== (activeSearchSnapshot.search ?? '')
      || viewMode !== activeSearchSnapshot.viewMode
  }, [activeSearchId, activeSearchSnapshot, filter, search, viewMode])

  function handleSelectSearch(ss: SavedSearch) {
    let f: WorkItemFilter = {}
    if (ss.filters.type?.length) f.type = ss.filters.type
    if (ss.filters.status?.length) f.status = ss.filters.status
    if (ss.filters.priority?.length) f.priority = ss.filters.priority
    if (ss.filters.assignee?.length) f.assignee = ss.filters.assignee
    if (ss.filters.milestone?.length) f.milestone = ss.filters.milestone
    if (ss.filters.repositories?.length) f.repositories = ss.filters.repositories
    if (ss.filters.hierarchy?.length) f.hierarchy = ss.filters.hierarchy
    if (ss.filters.labels_all?.length) f.labels_all = ss.filters.labels_all
    if (ss.filters.labels_any?.length) f.labels_any = ss.filters.labels_any
    if (ss.filters.labels_none?.length) f.labels_none = ss.filters.labels_none
    const dependency = parseDependency(ss.filters.dependency)
    if (dependency) f.dependency = dependency
    if (projectLabels) f = pruneLabelIds(f, new Set(projectLabels.map((l) => l.id)))

    setFilter(f)
    setSearch(ss.filters.q ?? '')
    setViewMode(ss.view_mode as ViewMode)
    syncUrl(f, ss.filters.q ?? '', ss.view_mode as ViewMode)
    setActiveSearchId(ss.id)
    setActiveSearchSnapshot({ filter: pickSavedFilter(f), search: ss.filters.q ?? '', viewMode: ss.view_mode as ViewMode })
    loadedFromUrlRef.current = false
    saveFilter(f)
  }

  function handleSaveNew(name: string, shared: boolean) {
    createSearchMutation.mutate({
      name,
      filters: { ...pickSavedFilter(filter), q: search || undefined },
      view_mode: viewMode,
      shared,
    }, {
      onSuccess: (saved) => {
        setActiveSearchId(saved.id)
        setActiveSearchSnapshot({ filter: pickSavedFilter(filter), search, viewMode })
        setShowSaveModal(false)
        saveFilter(filter)
      },
    })
  }

  function handleUpdateExisting() {
    if (!activeSearchId) return
    updateSearchMutation.mutate({
      searchId: activeSearchId,
      input: {
        filters: { ...pickSavedFilter(filter), q: search || undefined },
        view_mode: viewMode,
      },
    }, {
      onSuccess: () => {
        setActiveSearchSnapshot({ filter: pickSavedFilter(filter), search, viewMode })
        setShowSaveModal(false)
        saveFilter(filter)
      },
    })
  }

  function handleRenameSearch(ss: SavedSearch, newName: string) {
    updateSearchMutation.mutate({ searchId: ss.id, input: { name: newName } })
  }

  function handleDeleteSearch(ss: SavedSearch) {
    deleteSearchMutation.mutate(ss.id, {
      onSuccess: () => {
        if (activeSearchId === ss.id) {
          setActiveSearchId(null)
          setActiveSearchSnapshot(null)
          saveFilter(filter)
        }
      },
    })
  }

  function handleReorderSearch(ss: SavedSearch, direction: 'up' | 'down') {
    const group = (savedSearchList ?? []).filter((s) => s.scope === ss.scope)
    const idx = group.findIndex((s) => s.id === ss.id)
    if (idx < 0) return
    const swapIdx = direction === 'up' ? idx - 1 : idx + 1
    if (swapIdx < 0 || swapIdx >= group.length) return
    const neighbor = group[swapIdx]
    // Assign index-based positions so items with identical positions still swap correctly
    updateSearchMutation.mutate({ searchId: ss.id, input: { position: swapIdx } })
    updateSearchMutation.mutate({ searchId: neighbor.id, input: { position: idx } })
  }

  function handleClearFilters() {
    const f: WorkItemFilter = defaultOpenStatuses ? { status: defaultOpenStatuses } : {}
    setFilter(f)
    setSearch('')
    setViewMode('list')
    setSort('created_at')
    setOrder('desc')
    setActiveSearchId(null)
    setActiveSearchSnapshot(null)
    syncUrl(f, '', 'list', 'created_at', 'desc')
    loadedFromUrlRef.current = false
    // Persist cleared state so it survives navigation
    saveFilter(f)
  }

  useKeyboardShortcut({ key: 'c' }, () => setShowCreate(true), canEdit)

  const debouncedSearch = useDebounce(search, 300)

  const activeFilter = useMemo(() => ({
    ...filter,
    q: debouncedSearch || undefined,
    sort,
    order,
    limit: viewMode === 'board' ? 200 : 50,
  }), [filter, debouncedSearch, viewMode, sort, order])

  const { data: refreshIntervalPref } = usePreference<number>('workitems_refresh_interval')
  const [refreshInterval, setRefreshInterval] = useState<RefreshInterval>(0)
  useEffect(() => {
    if (refreshIntervalPref != null) setRefreshInterval(refreshIntervalPref as RefreshInterval)
  }, [refreshIntervalPref])

  const isGraph = viewMode === 'graph'
  const { data: result, isLoading, refetch, isFetching } = useWorkItems(projectKey ?? '', activeFilter, refreshInterval, !isGraph)
  const graphSource = useMemo<GraphSource>(
    () => ({ kind: 'project', projectKey: projectKey ?? '', filter: activeFilter }),
    [projectKey, activeFilter],
  )
  const graphQuery = useWorkItemGraph(graphSource, { enabled: isGraph, refetchInterval: refreshInterval })

  const deleteMutation = useDeleteWorkItem(projectKey ?? '')
  const bulkMutation = useBulkUpdateWorkItems(projectKey ?? '')
  const { confirm: confirmStartBlocked, dialog: startBlockedDialog } = useStartBlockedConfirm()
  const items = useMemo(() => result?.data ?? [], [result?.data])

  function toggleSelect(itemNumber: number) {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(itemNumber)) next.delete(itemNumber)
      else next.add(itemNumber)
      return next
    })
  }

  function toggleSelectAll() {
    if (selected.size === items.length) {
      setSelected(new Set())
    } else {
      setSelected(new Set(items.map((i) => i.item_number)))
    }
  }

  function handleBulkResult(result: BulkUpdateResult) {
    setBulkWarnings(
      result.warnings.map(({ itemNumber, displayId, warning }) =>
        formatTransitionWarning(warning, t, displayId ?? allItems.find((i) => i.item_number === itemNumber)?.display_id ?? `#${itemNumber}`),
      ),
    )
    if (result.failed.length === 0) {
      setSelected(new Set())
      setBulkError(null)
      return
    }
    // Keep only failed items selected
    setSelected(new Set(result.failed.map((f) => f.itemNumber)))
    setBulkError(
      formatBulkUpdateErrors(
        result.failed,
        (itemNumber) => {
          const item = allItems.find((i) => i.item_number === itemNumber)
          return item?.display_id ?? `#${itemNumber}`
        },
        (key, params) => t(key, params),
      ),
    )
  }

  function resolveSelectedDisplayId(itemNumber: number): string | undefined {
    return allItems.find((i) => i.item_number === itemNumber)?.display_id
  }

  async function handleBulkStatus(status: string) {
    if (!status) return
    // One question for the whole change; Cancel leaves every item as it was.
    const selectedItems = allItems.filter((i) => selected.has(i.item_number))
    const blocked = countNeedingStartConfirm(selectedItems, allStatuses ?? statuses, status)
    if (blocked > 0 && !(await confirmStartBlocked({ projectKey: projectKey ?? '', itemNumber: 0, count: blocked }))) return
    setBulkError(null)
    setBulkWarnings([])
    const updates = Array.from(selected).map((itemNumber) => ({
      itemNumber,
      displayId: resolveSelectedDisplayId(itemNumber),
      input: { status },
    }))
    bulkMutation.mutate(updates, { onSuccess: handleBulkResult })
  }

  function handleBulkAssign(value: string) {
    if (!value) return
    setBulkError(null)
    setBulkWarnings([])
    const input = value === 'unassign' ? { assignee_id: null } : { assignee_id: value }
    const updates = Array.from(selected).map((itemNumber) => ({
      itemNumber,
      displayId: resolveSelectedDisplayId(itemNumber),
      input,
    }))
    bulkMutation.mutate(updates, { onSuccess: handleBulkResult })
  }

  function handleBulkMilestone(value: string) {
    if (!value) return
    setBulkError(null)
    setBulkWarnings([])
    const input = value === 'none' ? { milestone_id: null } : { milestone_id: value }
    const updates = Array.from(selected).map((itemNumber) => ({
      itemNumber,
      displayId: resolveSelectedDisplayId(itemNumber),
      input,
    }))
    bulkMutation.mutate(updates, { onSuccess: handleBulkResult })
  }

  function handleBulkLabels(change: LabelChange) {
    setBulkError(null)
    setBulkWarnings([])
    const updates = Array.from(selected).map((itemNumber) => ({
      itemNumber,
      displayId: resolveSelectedDisplayId(itemNumber),
      labels: change,
    }))
    bulkMutation.mutate(updates, { onSuccess: handleBulkResult })
  }

  const [loadedPages, setLoadedPages] = useState<WorkItem[][]>([])

  const allItems = useMemo(() => {
    if (loadedPages.length === 0) return items
    return [...items, ...loadedPages.flat()]
  }, [items, loadedPages])
  const selectedWorkItems = useMemo(() => allItems.filter((i) => selected.has(i.item_number)), [allItems, selected])

  function itemHref(item: WorkItem): string {
    return p(`/projects/${projectKey}/items/${item.item_number}`)
  }

  /** Remember the row and the filters, then open the item: shared by a row click, the title link and Enter. */
  function openItem(item: WorkItem) {
    sessionStorage.setItem(activeRowStorageKey, String(item.item_number))
    sessionStorage.setItem(filterStorageKey, currentParamsString())
    navigate(itemHref(item))
  }

  const [activeRow, setActiveRow] = useListKeyboardNav({
    count: allItems.length,
    enabled: viewMode === 'list',
    onOpen: (index) => openItem(allItems[index]),
  })

  const filterKey = JSON.stringify(activeFilter)
  const [prevFilterKey, setPrevFilterKey] = useState(filterKey)
  if (filterKey !== prevFilterKey) {
    setPrevFilterKey(filterKey)
    setLoadedPages([])
    setSelected(new Set())
    setActiveRow(-1)
  }

  // Restore active row from sessionStorage after navigating back
  useEffect(() => {
    if (restoredRef.current || allItems.length === 0) return
    const stored = sessionStorage.getItem(activeRowStorageKey)
    if (stored) {
      const itemNumber = parseInt(stored, 10)
      const idx = allItems.findIndex((i) => i.item_number === itemNumber)
      if (idx >= 0) setActiveRow(idx)
      sessionStorage.removeItem(activeRowStorageKey)
    }
    restoredRef.current = true
  }, [allItems, activeRowStorageKey])

  // x selects and # deletes the active row; the hook above owns movement, open and Escape.
  useKeyboardShortcut({ key: 'x' }, () => {
    if (activeRow >= 0 && activeRow < allItems.length) {
      toggleSelect(allItems[activeRow].item_number)
    }
  }, canEdit && viewMode === 'list' && activeRow >= 0)
  useKeyboardShortcut({ key: '#' }, () => setShowDeleteConfirm(true), canEdit && (selected.size > 0 || activeRow >= 0))

  // Inbox: track which work items are already in inbox
  const { data: inboxData } = useInboxItems()
  const inboxByWorkItemId = useMemo(() => {
    const map = new Map<string, string>()
    if (inboxData?.items) {
      for (const item of inboxData.items) map.set(item.work_item_id, item.id)
    }
    return map
  }, [inboxData])

  // Watchers: track which items the current user is watching
  const { data: watchedIds } = useWatchedItemIDs(projectKey ?? '')
  const watchedItemIdSet = useMemo(() => new Set(watchedIds ?? []), [watchedIds])

  // Items targeted for deletion: selected checkboxes take priority, otherwise highlighted row
  const deleteTargets = useMemo(() => {
    if (selected.size > 0) return Array.from(selected)
    if (activeRow >= 0 && activeRow < allItems.length) return [allItems[activeRow].item_number]
    return []
  }, [selected, activeRow, allItems])

  const columns = useWorkItemColumns<WorkItem>({
    statusesFor: () => allStatuses ?? statuses,
    isCompleted: (row) => strikethroughEnabled && isItemCompleted(row.status, allStatuses ?? statuses),
    hrefFor: itemHref,
    onOpen: openItem,
    agentSessions,
    watchedIds: watchedItemIdSet,
    inboxByWorkItemId,
    selection: readOnly ? undefined : { selected, toggle: toggleSelect },
  })

  return (
    <div className={viewMode === 'board' ? BOARD_PAGE_CLASS : 'space-y-4'}>
      {startBlockedDialog}
      <ItemsPageHeader
        title={
          <>
            <span className="lg:hidden">{t('workitems.titleShort')}</span>
            <span className="hidden lg:inline">{t('workitems.title')}</span>
          </>
        }
        headingLevel={2}
        viewMode={viewMode}
        onViewChange={handleViewChange}
        search={search}
        onSearchChange={handleSearchChange}
        onNew={readOnly ? undefined : () => setShowCreate(true)}
      />

      <WorkItemFilters
        filter={filter}
        onFilterChange={handleFilterChange}
        statuses={allStatuses ?? statuses}
        milestones={milestones ?? []}
        repositories={projectRepos ?? []}
        labels={projectLabels ?? NO_LABELS}
        members={members ?? []}
        showHierarchyFilter
        showDependencyFilter
        search={search}
        onSearchChange={handleSearchChange}
        sort={sort}
        order={order}
        onSort={handleSort}
        onOrderChange={handleOrderChange}
        showDates={showDates}
        onShowDatesChange={(v) => setPreferenceMutation.mutate({ key: 'showDates', value: v })}
        onSave={() => setShowSaveModal(true)}
        onClearFilters={handleClearFilters}
        hasUnsavedChanges={hasUnsavedChanges}
        hasActiveSearch={!!activeSearchId}
        savedSearchSelector={
          <SavedSearchSelector
            searches={savedSearchList ?? []}
            activeSearchId={activeSearchId}
            hasUnsavedChanges={hasUnsavedChanges}
            onSelect={handleSelectSearch}
            onRename={handleRenameSearch}
            onDelete={handleDeleteSearch}
            onReorder={handleReorderSearch}
            canManageShared={canManageShared}
          />
        }
        savedSearchMobileButton={
          <SavedSearchSelector
            searches={savedSearchList ?? []}
            activeSearchId={activeSearchId}
            hasUnsavedChanges={hasUnsavedChanges}
            onSelect={handleSelectSearch}
            onRename={handleRenameSearch}
            onDelete={handleDeleteSearch}
            onReorder={handleReorderSearch}
            canManageShared={canManageShared}
            variant="mobile"
          />
        }
        trailingContent={
          <RefreshButton
            interval={refreshInterval}
            onIntervalChange={(val) => {
              setRefreshInterval(val)
              setPreferenceMutation.mutate({ key: 'workitems_refresh_interval', value: val })
            }}
            onRefresh={() => (isGraph ? graphQuery.refetch() : refetch())}
            isRefreshing={isGraph ? graphQuery.isFetching : isFetching}
          />
        }
        trailingContentMobileButton={
          <RefreshButton
            interval={refreshInterval}
            onIntervalChange={(val) => {
              setRefreshInterval(val)
              setPreferenceMutation.mutate({ key: 'workitems_refresh_interval', value: val })
            }}
            onRefresh={() => (isGraph ? graphQuery.refetch() : refetch())}
            isRefreshing={isGraph ? graphQuery.isFetching : isFetching}
          />
        }
      />

      <SaveSearchModal
        open={showSaveModal}
        onClose={() => setShowSaveModal(false)}
        onSaveNew={handleSaveNew}
        onUpdateExisting={handleUpdateExisting}
        activeSearch={activeSearch}
        hasUnsavedChanges={hasUnsavedChanges}
        canManageShared={canManageShared}
      />

      {/* Failed transition actions of the last bulk change; stays after the selection clears */}
      <TransitionWarningsBanner messages={bulkWarnings} onDismiss={() => setBulkWarnings([])} />

      {/* Bulk action toolbar */}
      {!readOnly && !isGraph && selected.size > 0 && (
        <div className="flex items-center gap-3 rounded-md bg-indigo-50 dark:bg-indigo-900/30 px-4 py-2">
          <span className="text-sm font-medium text-indigo-700 dark:text-indigo-300">{t('workitems.selected', { count: selected.size })}</span>
          <div className="w-40">
            <Select onChange={(e) => handleBulkStatus(e.target.value)} value="" disabled={bulkMutation.isPending}>
              <option value="">{t('workitems.bulk.changeStatus')}</option>
              {(allStatuses ?? statuses).map((s) => (
                <option key={s.name} value={s.name}>{t(`workitems.statuses.${s.name}`, { defaultValue: s.display_name })}</option>
              ))}
            </Select>
          </div>
          <div className="w-44">
            <Select onChange={(e) => handleBulkAssign(e.target.value)} value="" disabled={bulkMutation.isPending}>
              <option value="">{t('workitems.bulk.assign')}</option>
              <option value="unassign">{t('workitems.bulk.unassign')}</option>
              {(members ?? []).map((m) => (
                <option key={m.user_id} value={m.user_id}>{m.display_name}</option>
              ))}
            </Select>
          </div>
          {milestones && milestones.length > 0 && (
            <div className="w-44">
              <Select onChange={(e) => handleBulkMilestone(e.target.value)} value="" disabled={bulkMutation.isPending}>
                <option value="">{t('workitems.bulk.milestone')}</option>
                <option value="none">{t('milestones.noMilestone')}</option>
                {milestones.filter((m) => m.status === 'open').map((m) => (
                  <option key={m.id} value={m.id}>{m.name}</option>
                ))}
              </Select>
            </div>
          )}
          <BulkLabelControl
            labels={projectLabels ?? []}
            selectedItems={selectedWorkItems}
            disabled={bulkMutation.isPending}
            onChange={handleBulkLabels}
          />
          <Button variant="ghost" size="sm" onClick={() => { setSelected(new Set()); setBulkError(null); setBulkWarnings([]) }}>{t('common.clear')}</Button>
          {bulkMutation.isPending && <Spinner size="sm" />}
          {bulkError && (
            <span className="text-sm text-red-600 dark:text-red-400">{bulkError}</span>
          )}
        </div>
      )}

      {isGraph ? (
        <WorkItemGraphView
          query={graphQuery}
          layoutKey={graphLayoutKey(graphSource)}
          namespaceSlug={activeNamespace?.slug ?? 'default'}
          onOpen={(node, newTab) => {
            const inThisProject = !node.standIn && node.projectKey === projectKey
            const href = inThisProject
              ? p(`/projects/${projectKey}/items/${node.itemNumber}`)
              : itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
            if (newTab) {
              openInNewWindow(href)
            } else {
              sessionStorage.setItem(filterStorageKey, currentParamsString())
              navigate(href)
            }
          }}
        />
      ) : isLoading ? (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      ) : viewMode === 'list' ? (
        <>
          {/* Desktop: table view */}
          <div className="hidden lg:block border dark:border-gray-700 rounded-lg overflow-hidden">
            {!readOnly && (
              <div className="bg-gray-50 dark:bg-gray-800 px-6 py-2 border-b dark:border-gray-700">
                <label className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <input
                    type="checkbox"
                    checked={items.length > 0 && selected.size === items.length}
                    onChange={toggleSelectAll}
                  />
                  {t('common.selectAll')}
                </label>
              </div>
            )}
            <DataTable
              columns={columns}
              data={allItems}
              onRowClick={openItem}
              onRowMiddleClick={(row) => openInNewWindow(itemHref(row))}
              emptyMessage={t('workitems.empty')}
              sortBy={sort}
              sortOrder={order}
              onSort={handleSort}
              activeRowIndex={activeRow}
              resizable
              columnWidths={columnWidths}
              onColumnResize={onColumnResize}
              onColumnResetWidth={resetColumnWidth}
            />
          </div>

          {/* Mobile: card view */}
          <div className="lg:hidden space-y-2">
            {allItems.length === 0 ? (
              <p className="text-center text-sm text-gray-500 dark:text-gray-400 py-12">{t('workitems.empty')}</p>
            ) : (
              allItems.map((item) => {
                const assigneeName = item.assignee_id
                  ? members?.find(m => m.user_id === item.assignee_id)?.display_name ?? t('userPicker.unassigned')
                  : t('userPicker.unassigned')
                return (
                  <WorkItemMobileCard
                    key={item.id}
                    item={item}
                    statuses={allStatuses ?? statuses}
                    showDates={showDates}
                    assigneeName={assigneeName}
                    inboxItemId={inboxByWorkItemId.get(item.id)}
                    isWatching={watchedItemIdSet.has(item.id)}
                    agentSession={agentSessions.get(item.id)}
                    isCompleted={strikethroughEnabled && isItemCompleted(item.status, allStatuses ?? statuses)}
                    onClick={() => openItem(item)}
                    onMiddleClick={() => openInNewWindow(itemHref(item))}
                  />
                )
              })
            )}
          </div>

          {result?.meta.has_more && (
            <div className="flex justify-center pt-2">
              <Button
                variant="secondary"
                onClick={async () => {
                  const lastItem = allItems[allItems.length - 1]
                  if (!lastItem) return
                  const next = await listWorkItems(projectKey ?? '', { ...activeFilter, cursor: lastItem.id })
                  setLoadedPages((prev) => [...prev, next.data])
                }}
              >
                {t('common.loadMore')}
              </Button>
            </div>
          )}
        </>
      ) : (
        <BoardView
          projectKey={projectKey ?? ''}
          items={allItems}
          statuses={statuses}
          transitionsMap={transitionsMap}
          readOnly={readOnly}
          strikethroughCompleted={strikethroughEnabled}
          agentSessions={agentSessions}
          onItemClick={(item) => {
            sessionStorage.setItem(filterStorageKey, currentParamsString())
            navigate(itemHref(item))
          }}
          hrefFor={itemHref}
        />
      )}

      <CreateWorkItemModal
        open={showCreate}
        onClose={() => setShowCreate(false)}
        lockedProjectKey={projectKey ?? ''}
      />

      <Modal open={showDeleteConfirm} onClose={() => setShowDeleteConfirm(false)} title={t('workitems.deleteSelectedTitle')}>
        <form onSubmit={(e) => {
          e.preventDefault()
          for (const num of deleteTargets) {
            deleteMutation.mutate(num)
          }
          setShowDeleteConfirm(false)
          setSelected(new Set())
          setActiveRow(-1)
        }}>
          <p className="text-sm text-gray-600 dark:text-gray-300 mb-4">
            {t('workitems.deleteSelectedBody', { count: deleteTargets.length })}
          </p>
          <div className="flex justify-end gap-3">
            <Button type="button" variant="secondary" onClick={() => setShowDeleteConfirm(false)}>{t('common.cancel')}</Button>
            <Button
              type="submit"
              variant="danger"
              autoFocus
              disabled={deleteMutation.isPending}
            >
              {deleteMutation.isPending ? t('common.deleting') : t('common.delete')}
            </Button>
          </div>
        </form>
      </Modal>

    </div>
  )
}
