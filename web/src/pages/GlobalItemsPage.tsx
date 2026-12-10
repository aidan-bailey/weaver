import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useAuth } from '@/contexts/AuthContext'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { useGlobalAgentSessions, useGlobalItems, useGlobalMilestones, useGlobalRepositories } from '@/hooks/useGlobal'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { useColumnWidths } from '@/hooks/useColumnWidths'
import { useInboxItems } from '@/hooks/useInbox'
import { useListKeyboardNav } from '@/hooks/useListKeyboardNav'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useWatchedItemIDs } from '@/hooks/useWorkItems'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Button } from '@/components/ui/Button'
import { DataTable } from '@/components/ui/DataTable'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { RefreshButton, type RefreshInterval } from '@/components/ui/RefreshButton'
import { Spinner } from '@/components/ui/Spinner'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { BOARD_PAGE_CLASS, WorkItemBoard } from '@/components/workitems/WorkItemBoard'
import { WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { WorkItemMobileCard } from '@/components/workitems/WorkItemMobileCard'
import { useWorkItemColumns } from '@/components/workitems/useWorkItemColumns'
import type { GlobalWorkItem } from '@/api/global'
import type { WorkItemFilter } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { sessionsByItem } from '@/utils/agentSession'
import { getLocalizedError } from '@/utils/apiError'
import {
  DEFAULT_ORDER,
  DEFAULT_SORT,
  buildGlobalItemsParams,
  categoryStatus,
  parseGlobalItemsParams,
  toGlobalItemFilter,
  type GlobalItemsParams,
  type ItemsViewMode,
} from '@/utils/globalItemsParams'
import { STATUS_CATEGORIES, itemPath } from '@/utils/globalView'
import { openInNewWindow } from '@/utils/middleClick'
import { categoryBoardColumns, categoryColumnOf, isClosedCategory } from '@/utils/workItemBoard'

const SEARCH_DEBOUNCE_MS = 300
// Sorts that read best ascending when first picked; the rest start newest or highest first.
const ASCENDING_FIRST = ['title', 'type', 'status', 'sla_target_at']

export function GlobalItemsPage() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const navigate = useNavigate()
  const { isGlobal, activeSlug, scope, scopeLabel, namespaces } = useGlobalScope()
  const [searchParams, setSearchParams] = useSearchParams()
  const [showCreate, setShowCreate] = useState(false)

  const params = useMemo(() => parseGlobalItemsParams(searchParams), [searchParams])

  function updateParams(change: (current: GlobalItemsParams) => GlobalItemsParams) {
    setSearchParams((prev) => buildGlobalItemsParams(change(parseGlobalItemsParams(prev))), { replace: true })
  }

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

  const { data: refreshIntervalPref } = usePreference<number>('workitems_refresh_interval')
  const [refreshInterval, setRefreshInterval] = useState<RefreshInterval>(0)
  useEffect(() => {
    if (refreshIntervalPref != null) setRefreshInterval(refreshIntervalPref as RefreshInterval)
  }, [refreshIntervalPref])
  const setPreferenceMutation = useSetPreference()
  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true
  const { data: strikethroughPref } = usePreference<boolean>('strikethrough_completed')
  const strikethrough = strikethroughPref ?? true
  const { columnWidths, onColumnResize, resetColumnWidth } = useColumnWidths('globalItems')

  const itemFilter = useMemo(() => toGlobalItemFilter(params), [params])
  const isGraph = params.view === 'graph'
  const itemsQuery = useGlobalItems(scope, itemFilter, { refetchInterval: refreshInterval, enabled: !isGraph })
  const graphSource = useMemo<GraphSource>(() => ({ kind: 'global', scope, filter: itemFilter }), [scope, itemFilter])
  const graphQuery = useWorkItemGraph(graphSource, { enabled: isGraph, refetchInterval: refreshInterval })
  const activeQuery = isGraph ? graphQuery : itemsQuery
  const items = useMemo(() => itemsQuery.data?.pages.flatMap((page) => page.data) ?? [], [itemsQuery.data])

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
    assignee: params.assignee.length ? params.assignee : undefined,
    milestone: params.milestone.length ? params.milestone : undefined,
    repositories: params.repositories.length ? params.repositories : undefined,
    // No control here (labels differ per project), but a link may carry them and the summary count must show.
    labels_all: params.labels_all.length ? params.labels_all : undefined,
    labels_any: params.labels_any.length ? params.labels_any : undefined,
    labels_none: params.labels_none.length ? params.labels_none : undefined,
  }

  function handleFilterChange(next: WorkItemFilter) {
    updateParams((p) => ({
      ...p,
      type: next.type ?? [],
      status: next.status ?? [],
      priority: next.priority ?? [],
      assignee: next.assignee ?? [],
      milestone: next.milestone ?? [],
      repositories: next.repositories ?? [],
      labels_all: next.labels_all ?? [],
      labels_any: next.labels_any ?? [],
      labels_none: next.labels_none ?? [],
    }))
  }

  function handleClearFilters() {
    clearTimeout(searchTimer.current)
    writtenQ.current = ''
    setSearch('')
    updateParams((p) => ({ ...p, namespace: [], status: [], type: [], priority: [], assignee: [], milestone: [], repositories: [], labels_all: [], labels_any: [], labels_none: [], q: '' }))
  }

  function handleSort(sortKey: string) {
    updateParams((p) => ({
      ...p,
      sort: sortKey,
      order: p.sort === sortKey ? (p.order === 'asc' ? 'desc' : 'asc') : ASCENDING_FIRST.includes(sortKey) ? 'asc' : 'desc',
    }))
  }

  function handleViewChange(view: ItemsViewMode) {
    updateParams((p) => ({ ...p, view }))
    setActiveRow(-1)
  }

  const namespaceFilter = isGlobal ? (
    <MultiSelect
      options={namespaces.map((ns) => ({ value: ns.slug, label: ns.display_name }))}
      selected={params.namespace}
      onChange={(slugs) => updateParams((p) => ({ ...p, namespace: slugs }))}
      placeholder={t('global.namespaceFilter')}
    />
  ) : undefined

  function itemHref(item: GlobalWorkItem): string {
    return itemPath(item.namespace_slug, item.project_key, item.item_number)
  }

  function openItem(item: GlobalWorkItem) {
    navigate(itemHref(item))
  }

  function assigneeLabel(item: GlobalWorkItem): string {
    if (!item.assignee_id) return t('userPicker.unassigned')
    return item.assignee_id === user?.id ? t('global.items.assigneeMe') : t('global.items.assigneeOther')
  }

  // Agent sessions span every page of the scope, so read them all.
  const { enabled: loomEnabled } = useLoomSettings()
  const agentSessionsQuery = useGlobalAgentSessions(scope, loomEnabled)
  const { hasNextPage: moreSessions, isFetchingNextPage: fetchingSessions, fetchNextPage: fetchSessions } = agentSessionsQuery
  useEffect(() => {
    if (moreSessions && !fetchingSessions) void fetchSessions()
  }, [moreSessions, fetchingSessions, fetchSessions])
  const agentSessions = useMemo(
    () => sessionsByItem(agentSessionsQuery.data?.pages.flatMap((page) => page.data)),
    [agentSessionsQuery.data],
  )

  const { data: inboxData } = useInboxItems()
  const inboxByWorkItemId = useMemo(() => {
    const map = new Map<string, string>()
    for (const item of inboxData?.items ?? []) map.set(item.work_item_id, item.id)
    return map
  }, [inboxData])

  const { data: watchedIds } = useWatchedItemIDs()
  const watchedItemIdSet = useMemo(() => new Set(watchedIds ?? []), [watchedIds])

  const statusesFor = (row: GlobalWorkItem) => categoryStatus(row.status, row.status_category)
  const isCompleted = (row: GlobalWorkItem) => strikethrough && isClosedCategory(row.status_category)
  const namespaceOf = (row: GlobalWorkItem) => row.namespace_slug
  // Dims with the rest of a completed row, as the project's mono ID does.
  const namespaceBadge = (row: GlobalWorkItem) => (
    <span className={`inline-flex min-w-0 max-w-full ${isCompleted(row) ? 'opacity-40' : ''}`}>
      <NamespaceBadge slug={row.namespace_slug} name={row.namespace_name} icon={row.namespace_icon} color={row.namespace_color} displayId={row.display_id} />
    </span>
  )

  const columns = useWorkItemColumns<GlobalWorkItem>({
    idBadge: namespaceBadge,
    idColumnClassName: 'w-44',
    statusesFor,
    isCompleted,
    hrefFor: itemHref,
    onOpen: openItem,
    agentSessions,
    watchedIds: watchedItemIdSet,
    inboxByWorkItemId,
    namespaceOf,
    assigneeLabel,
  })

  const [activeRow, setActiveRow] = useListKeyboardNav({
    count: items.length,
    enabled: params.view === 'list',
    onOpen: (index) => openItem(items[index]),
  })

  // A different query shows different rows, so the highlighted row no longer points at anything.
  const queryKey = JSON.stringify([scope, itemFilter])
  const [prevQueryKey, setPrevQueryKey] = useState(queryKey)
  if (queryKey !== prevQueryKey) {
    setPrevQueryKey(queryKey)
    setActiveRow(-1)
  }

  const refreshButton = (
    <RefreshButton
      interval={refreshInterval}
      onIntervalChange={(val) => {
        setRefreshInterval(val)
        setPreferenceMutation.mutate({ key: 'workitems_refresh_interval', value: val })
      }}
      onRefresh={() => void activeQuery.refetch()}
      isRefreshing={activeQuery.isFetching}
    />
  )

  return (
    <div className={params.view === 'board' ? BOARD_PAGE_CLASS : 'space-y-4'}>
      <ItemsPageHeader
        title={
          <>
            {t('global.items.title')}
            <span className="ml-2 text-sm font-normal text-gray-500 dark:text-gray-400">{scopeLabel}</span>
          </>
        }
        headingLevel={1}
        viewMode={params.view}
        onViewChange={handleViewChange}
        search={search}
        onSearchChange={handleSearchChange}
        onNew={() => setShowCreate(true)}
      />

      <WorkItemFilters
        filter={filter}
        onFilterChange={handleFilterChange}
        statuses={categoryStatuses}
        milestones={milestones}
        repositories={repositories}
        search={search}
        onSearchChange={handleSearchChange}
        sort={params.sort || DEFAULT_SORT}
        order={params.order || DEFAULT_ORDER}
        onSort={handleSort}
        onOrderChange={(order) => updateParams((p) => ({ ...p, order }))}
        onClearFilters={handleClearFilters}
        leadingContent={namespaceFilter}
        leadingContentMobileButton={namespaceFilter && <div className="w-36">{namespaceFilter}</div>}
        showDates={showDates}
        onShowDatesChange={(v) => setPreferenceMutation.mutate({ key: 'showDates', value: v })}
        trailingContent={refreshButton}
        trailingContentMobileButton={refreshButton}
      />

      {isGraph ? (
        <WorkItemGraphView
          query={graphQuery}
          layoutKey={graphLayoutKey(graphSource)}
          namespaceSlug={activeSlug ?? 'default'}
          onOpen={(node, newTab) => {
            const href = itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
            if (newTab) openInNewWindow(href)
            else navigate(href)
          }}
        />
      ) : itemsQuery.isLoading ? (
        <div className="flex justify-center py-12">
          <Spinner size="lg" />
        </div>
      ) : itemsQuery.isError ? (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(itemsQuery.error, t, 'global.items.loadError')}
        </p>
      ) : (
        <>
          {params.view === 'list' ? (
            <>
              {/* Desktop: table view */}
              <div className="hidden lg:block border dark:border-gray-700 rounded-lg overflow-hidden">
                <DataTable
                  columns={columns}
                  data={items}
                  onRowClick={openItem}
                  onRowMiddleClick={(row) => openInNewWindow(itemHref(row))}
                  emptyMessage={t('workitems.empty')}
                  sortBy={params.sort}
                  sortOrder={params.order}
                  onSort={handleSort}
                  alwaysShowHeader
                  activeRowIndex={activeRow}
                  resizable
                  columnWidths={columnWidths}
                  onColumnResize={onColumnResize}
                  onColumnResetWidth={resetColumnWidth}
                />
              </div>

              {/* Mobile: card view */}
              <div className="lg:hidden space-y-2">
                {items.length === 0 ? (
                  <p className="text-center text-sm text-gray-500 dark:text-gray-400 py-12">{t('workitems.empty')}</p>
                ) : (
                  items.map((item) => (
                    <WorkItemMobileCard
                      key={item.id}
                      item={item}
                      namespaceSlug={item.namespace_slug}
                      idBadge={namespaceBadge(item)}
                      statuses={statusesFor(item)}
                      showDates={showDates}
                      assigneeName={assigneeLabel(item)}
                      inboxItemId={inboxByWorkItemId.get(item.id)}
                      isWatching={watchedItemIdSet.has(item.id)}
                      agentSession={agentSessions.get(item.id)}
                      isCompleted={isCompleted(item)}
                      onClick={() => openItem(item)}
                      onMiddleClick={() => openInNewWindow(itemHref(item))}
                    />
                  ))
                )}
              </div>
            </>
          ) : (
            <WorkItemBoard<GlobalWorkItem>
              items={items}
              columns={categoryBoardColumns((c) => t(`global.categories.${c}`))}
              columnOf={categoryColumnOf}
              hrefFor={itemHref}
              onOpen={openItem}
              idBadge={namespaceBadge}
              namespaceOf={namespaceOf}
              statusesFor={statusesFor}
              strikethroughCompleted={strikethrough}
              agentSessions={agentSessions}
            />
          )}
          {itemsQuery.hasNextPage && (
            <div className="flex justify-center pt-2">
              <Button variant="secondary" disabled={itemsQuery.isFetchingNextPage} onClick={() => void itemsQuery.fetchNextPage()}>
                {t('common.loadMore')}
              </Button>
            </div>
          )}
        </>
      )}

      <CreateWorkItemModal
        open={showCreate}
        onClose={() => setShowCreate(false)}
        namespaceSlug={isGlobal ? undefined : activeSlug}
      />
    </div>
  )
}
