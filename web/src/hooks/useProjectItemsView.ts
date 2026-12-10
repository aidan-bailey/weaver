import { useState, useMemo, useEffect, useCallback, useRef } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useAvailableStatuses } from '@/hooks/useWorkflows'
import { useProjectLabels } from '@/hooks/useLabels'
import { useUserSetting, useSetUserSetting } from '@/hooks/useUserSettings'
import { useSavedSearches, useCreateSavedSearch, useUpdateSavedSearch, useDeleteSavedSearch } from '@/hooks/useSavedSearches'
import { parseItemsView, type ItemsViewMode } from '@/utils/globalItemsParams'
import { buildUrlParams, openStatusNames, parseUrlFilter, pickSavedFilter, savedSearchFilter, urlHasFilterParams, type ProjectViewState, type SavedFilter } from '@/utils/projectItemsParams'
import { labelFilterCount, pruneLabelFilter, setLabelLists } from '@/utils/labelFilter'
import type { SavedSearch } from '@/api/savedSearches'
import type { WorkItemFilter } from '@/api/workitems'

export interface ProjectItemsViewOptions {
  projectKey: string
  /** The per-project user setting the view state is remembered under. */
  settingsKey: string
  /** An older filter-only setting to fall back to. */
  legacySettingsKey?: string
  /**
   * Pins the view: the URL's `view`, the remembered view, a saved search's view
   * and `clear` never change it, `setViewMode` does nothing, the URL never gets
   * `view`, a new saved search stores this view, and updating one leaves its view as it is.
   */
  fixedView?: ItemsViewMode
}

export interface ProjectItemsView {
  filter: WorkItemFilter
  search: string
  viewMode: ItemsViewMode
  sort: string
  order: 'asc' | 'desc'
  /** False until the URL, the remembered state or the default has been applied. */
  initialized: boolean
  setFilter: (f: WorkItemFilter) => void
  setSearch: (q: string) => void
  setViewMode: (v: ItemsViewMode) => void
  toggleSort: (sortKey: string) => void
  setOrder: (o: 'asc' | 'desc') => void
  clear: () => void
  /** The current state as a URL query string. */
  paramsString: () => string
  savedSearches: SavedSearch[]
  activeSearchId: string | null
  activeSearch: SavedSearch | null
  hasUnsavedChanges: boolean
  saveModalOpen: boolean
  setSaveModalOpen: (open: boolean) => void
  selectSearch: (s: SavedSearch) => void
  saveNew: (name: string, shared: boolean) => void
  updateExisting: () => void
  renameSearch: (s: SavedSearch, name: string) => void
  deleteSearch: (s: SavedSearch) => void
  reorderSearch: (s: SavedSearch, direction: 'up' | 'down') => void
}

type SearchSnapshot = { filter: SavedFilter; search: string; viewMode: ItemsViewMode }

const NO_SAVED_SEARCHES: SavedSearch[] = []

/** The filter without the label ids that are not among `knownIds`, so a stale id can't empty the list. Names stay. */
function pruneLabelIds<T extends WorkItemFilter>(f: T, knownIds: ReadonlySet<string>): T {
  return setLabelLists(f, pruneLabelFilter(f, knownIds))
}

/** The view to hold: `fixedView` when set, else `v`. */
function pinView(fixedView: ItemsViewMode | undefined, v: ItemsViewMode): ItemsViewMode {
  return fixedView ?? v
}

/** The snapshot with its view pinned to `fixedView` when set, so a pinned view never counts as a change. */
function pinSnapshot(fixedView: ItemsViewMode | undefined, s: SearchSnapshot): SearchSnapshot {
  return fixedView ? { ...s, viewMode: fixedView } : s
}

/**
 * A project's Items view state (filter, search, view, sort) kept in the URL and
 * remembered under a user setting, with the project's saved searches.
 */
export function useProjectItemsView({ projectKey, settingsKey, legacySettingsKey, fixedView }: ProjectItemsViewOptions): ProjectItemsView {
  const [searchParams, setSearchParams] = useSearchParams()
  const statusesQuery = useAvailableStatuses(projectKey)
  const allStatuses = statusesQuery.data
  // A pinned page waits for `initialized` before it loads anything, so statuses that failed to load
  // can't hold it back: it starts without the open-status default. The Items page lists at once and
  // never reads `initialized`, so it keeps waiting here as before.
  const statusesFailed = !!fixedView && statusesQuery.isError
  const labelsQuery = useProjectLabels(projectKey)
  const projectLabels = labelsQuery.data
  const projectLabelsPending = labelsQuery.isPending

  const includeView = !fixedView

  // Load saved view state from user settings (full state: filter + search + view + sort + active search)
  const { data: savedViewState, isLoading: settingsLoading } = useUserSetting<ProjectViewState>(projectKey, settingsKey)
  // Legacy: load old filter-only setting as fallback for migration (an empty key reads nothing)
  const { data: savedFilterLegacy } = useUserSetting<SavedFilter>(projectKey, legacySettingsKey ?? '')
  const saveMutation = useSetUserSetting(projectKey)

  // Compute default open statuses from ALL workflows (exclude done/cancelled)
  const defaultOpenStatuses = useMemo(() => {
    return openStatusNames(allStatuses)
  }, [allStatuses])

  // Capture initial URL state once (before any effects run)
  const initialUrlRef = useRef<{ hasParams: boolean; filter: SavedFilter; search: string; view: ItemsViewMode; sort: string; order: 'asc' | 'desc' } | null>(null)
  if (initialUrlRef.current === null) {
    // A page pinned to one view ignores a stray `view`: a link with nothing else is no shared link,
    // and the init sync below drops it from the URL.
    const hasParams = urlHasFilterParams(searchParams, includeView)
    initialUrlRef.current = {
      hasParams,
      filter: parseUrlFilter(searchParams),
      search: searchParams.get('q') ?? '',
      view: fixedView ?? parseItemsView(searchParams.get('view')),
      sort: searchParams.get('sort') ?? 'created_at',
      order: (searchParams.get('order') === 'asc' ? 'asc' : 'desc'),
    }
  }

  // Track whether the initial load was from a shared URL (don't save on init).
  // If we have URL params AND a saved view state with the same filters, treat it as a reload
  // (not a shared URL) — this lets us restore activeSearchId while still preventing save-on-init.
  const loadedFromUrlRef = useRef(initialUrlRef.current.hasParams)

  const [filter, setFilterState] = useState<WorkItemFilter>(
    initialUrlRef.current.hasParams ? initialUrlRef.current.filter : {}
  )
  const [filterInitialized, setFilterInitialized] = useState(initialUrlRef.current.hasParams)
  const [search, setSearchState] = useState(initialUrlRef.current.search)
  const [viewMode, setViewModeState] = useState<ItemsViewMode>(initialUrlRef.current.view)
  const [sort, setSort] = useState(initialUrlRef.current.sort)
  const [order, setOrderState] = useState<'asc' | 'desc'>(initialUrlRef.current.order)
  const [activeSearchId, setActiveSearchId] = useState<string | null>(null)
  const [activeSearchSnapshot, setActiveSearchSnapshot] = useState<SearchSnapshot | null>(null)

  // If no URL params, initialize from saved view state or defaults once data loads
  useEffect(() => {
    if (filterInitialized || settingsLoading) return
    if (!allStatuses?.length && !statusesFailed) return

    const vs = savedViewState
    const legacyFilter = savedFilterLegacy
    // A saved label id may be stale (the label was deleted), and an include filter on it matches
    // nothing, so wait for the project's labels to prune against. A failed fetch prunes nothing.
    if (vs && labelFilterCount(vs.filter) > 0 && projectLabelsPending) return
    const knownLabelIds = projectLabels ? new Set(projectLabels.map((l) => l.id)) : null
    const prune = <T extends WorkItemFilter>(f: T): T => (knownLabelIds ? pruneLabelIds(f, knownLabelIds) : f)

    if (vs) {
      // Restore full view state
      setFilterState(prune(vs.filter))
      if (vs.search) setSearchState(vs.search)
      if (vs.viewMode) setViewModeState(pinView(fixedView, vs.viewMode))
      if (vs.sort) setSort(vs.sort)
      if (vs.order) setOrderState(vs.order)
      if (vs.activeSearchId) setActiveSearchId(vs.activeSearchId)
      if (vs.activeSearchSnapshot) setActiveSearchSnapshot(pinSnapshot(fixedView, { ...vs.activeSearchSnapshot, filter: prune(vs.activeSearchSnapshot.filter) }))
    } else if (legacyFilter) {
      // Migrate from legacy filter-only setting
      setFilterState(legacyFilter)
    } else if (defaultOpenStatuses) {
      setFilterState({ status: defaultOpenStatuses })
    }
    setFilterInitialized(true)
  }, [savedViewState, savedFilterLegacy, settingsLoading, defaultOpenStatuses, allStatuses, statusesFailed, filterInitialized, projectLabels, projectLabelsPending, fixedView])

  // When page loads with URL params (reload), restore activeSearchId from saved view state.
  // The main init effect above skips when filterInitialized=true (URL case), but we still
  // need the active search context so the selector shows the correct name.
  const searchIdRestoredRef = useRef(false)
  useEffect(() => {
    if (searchIdRestoredRef.current || !savedViewState || settingsLoading) return
    if (initialUrlRef.current?.hasParams && savedViewState.activeSearchId) {
      setActiveSearchId(savedViewState.activeSearchId)
      if (savedViewState.activeSearchSnapshot) setActiveSearchSnapshot(pinSnapshot(fixedView, savedViewState.activeSearchSnapshot))
      // This is a reload, not a shared URL — allow saving view state changes
      loadedFromUrlRef.current = false
    }
    searchIdRestoredRef.current = true
  }, [savedViewState, settingsLoading, fixedView])

  // Sync URL when filter initializes from settings/defaults (non-URL case), and on a pinned page
  // when a shared link carries a stray `view`, which the sync drops (it saves nothing).
  const urlSyncedRef = useRef(initialUrlRef.current.hasParams && !(fixedView && searchParams.has('view')))
  useEffect(() => {
    if (!filterInitialized || urlSyncedRef.current) return
    setSearchParams(buildUrlParams(filter, search, viewMode, sort, order, includeView), { replace: true })
    urlSyncedRef.current = true
  }, [filterInitialized, filter, search, viewMode, sort, order, setSearchParams, includeView])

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
      const vs: ProjectViewState = {
        filter: pickSavedFilter(f),
        search: s.search,
        viewMode: s.viewMode,
        sort: s.sort,
        order: s.order as 'asc' | 'desc',
        activeSearchId: s.activeSearchId,
        activeSearchSnapshot: s.activeSearchSnapshot,
      }
      saveMutationRef.current.mutate({ key: settingsKey, value: vs })
    }, 500)
  }, [projectKey, filterInitialized, settingsKey])

  function syncUrl(f: WorkItemFilter, q: string, v: ItemsViewMode, s: string = sort, o: 'asc' | 'desc' = order) {
    setSearchParams(buildUrlParams(f, q, v, s, o, includeView), { replace: true })
  }

  function setFilter(f: WorkItemFilter) {
    setFilterState(f)
    syncUrl(f, search, viewMode)
    saveViewState(f)
  }

  function setSearch(q: string) {
    setSearchState(q)
    syncUrl(filter, q, viewMode)
    saveViewState(filter)
  }

  function setViewMode(v: ItemsViewMode) {
    if (fixedView) return
    setViewModeState(v)
    syncUrl(filter, search, v)
    saveViewState(filter)
  }

  function toggleSort(sortKey: string) {
    let newOrder: 'asc' | 'desc'
    if (sort === sortKey) {
      newOrder = order === 'asc' ? 'desc' : 'asc'
    } else {
      newOrder = ['title', 'type', 'status', 'sla_target_at'].includes(sortKey) ? 'asc' : 'desc'
    }
    setSort(sortKey)
    setOrderState(newOrder)
    syncUrl(filter, search, viewMode, sortKey, newOrder)
    saveViewState(filter)
  }

  function setOrder(newOrder: 'asc' | 'desc') {
    setOrderState(newOrder)
    syncUrl(filter, search, viewMode, sort, newOrder)
    saveViewState(filter)
  }

  /** Build current params from state (avoids stale searchParams from useSearchParams). */
  const paramsString = useCallback(
    () => buildUrlParams(filter, search, viewMode, sort, order, includeView).toString(),
    [filter, search, viewMode, sort, order, includeView],
  )

  // --- Saved searches ---
  const { data: savedSearchList } = useSavedSearches(projectKey)
  const createSearchMutation = useCreateSavedSearch(projectKey)
  const updateSearchMutation = useUpdateSavedSearch(projectKey)
  const deleteSearchMutation = useDeleteSavedSearch(projectKey)
  const [saveModalOpen, setSaveModalOpen] = useState(false)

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

  function selectSearch(ss: SavedSearch) {
    let f: WorkItemFilter = savedSearchFilter(ss.filters)
    if (projectLabels) f = pruneLabelIds(f, new Set(projectLabels.map((l) => l.id)))
    const v = pinView(fixedView, ss.view_mode as ItemsViewMode)

    setFilterState(f)
    setSearchState(ss.filters.q ?? '')
    setViewModeState(v)
    syncUrl(f, ss.filters.q ?? '', v)
    setActiveSearchId(ss.id)
    setActiveSearchSnapshot({ filter: pickSavedFilter(f), search: ss.filters.q ?? '', viewMode: v })
    loadedFromUrlRef.current = false
    saveViewState(f)
  }

  function saveNew(name: string, shared: boolean) {
    createSearchMutation.mutate({
      name,
      filters: { ...pickSavedFilter(filter), q: search || undefined },
      view_mode: viewMode,
      shared,
    }, {
      onSuccess: (saved) => {
        setActiveSearchId(saved.id)
        setActiveSearchSnapshot({ filter: pickSavedFilter(filter), search, viewMode })
        setSaveModalOpen(false)
        saveViewState(filter)
      },
    })
  }

  function updateExisting() {
    if (!activeSearchId) return
    updateSearchMutation.mutate({
      searchId: activeSearchId,
      input: {
        filters: { ...pickSavedFilter(filter), q: search || undefined },
        // A pinned page leaves the search's own view as it is: a List search updated here stays a List search.
        ...(fixedView ? {} : { view_mode: viewMode }),
      },
    }, {
      onSuccess: () => {
        setActiveSearchSnapshot({ filter: pickSavedFilter(filter), search, viewMode })
        setSaveModalOpen(false)
        saveViewState(filter)
      },
    })
  }

  function renameSearch(ss: SavedSearch, newName: string) {
    updateSearchMutation.mutate({ searchId: ss.id, input: { name: newName } })
  }

  function deleteSearch(ss: SavedSearch) {
    deleteSearchMutation.mutate(ss.id, {
      onSuccess: () => {
        if (activeSearchId === ss.id) {
          setActiveSearchId(null)
          setActiveSearchSnapshot(null)
          saveViewState(filter)
        }
      },
    })
  }

  function reorderSearch(ss: SavedSearch, direction: 'up' | 'down') {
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

  function clear() {
    const f: WorkItemFilter = defaultOpenStatuses ? { status: defaultOpenStatuses } : {}
    const v = pinView(fixedView, 'list')
    setFilterState(f)
    setSearchState('')
    setViewModeState(v)
    setSort('created_at')
    setOrderState('desc')
    setActiveSearchId(null)
    setActiveSearchSnapshot(null)
    syncUrl(f, '', v, 'created_at', 'desc')
    loadedFromUrlRef.current = false
    // Persist cleared state so it survives navigation
    saveViewState(f)
  }

  return {
    filter,
    search,
    viewMode,
    sort,
    order,
    initialized: filterInitialized,
    setFilter,
    setSearch,
    setViewMode,
    toggleSort,
    setOrder,
    clear,
    paramsString,
    savedSearches: savedSearchList ?? NO_SAVED_SEARCHES,
    activeSearchId,
    activeSearch,
    hasUnsavedChanges,
    saveModalOpen,
    setSaveModalOpen,
    selectSearch,
    saveNew,
    updateExisting,
    renameSearch,
    deleteSearch,
    reorderSearch,
  }
}
