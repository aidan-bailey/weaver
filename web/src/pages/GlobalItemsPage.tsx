import { useEffect, useMemo, useRef, useState, type MouseEvent } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { LayoutGrid, LayoutList } from 'lucide-react'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useGlobalItems, useGlobalMilestones, useGlobalRepositories } from '@/hooks/useGlobal'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { Button } from '@/components/ui/Button'
import { DataTable, type Column } from '@/components/ui/DataTable'
import { Input } from '@/components/ui/Input'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { Spinner } from '@/components/ui/Spinner'
import { CategoryBoardView } from '@/components/workitems/CategoryBoardView'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { PriorityBadge } from '@/components/workitems/PriorityBadge'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import type { GlobalWorkItem } from '@/api/global'
import type { WorkItemFilter } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { getLocalizedError } from '@/utils/apiError'
import {
  DEFAULT_ORDER,
  DEFAULT_SORT,
  buildGlobalItemsParams,
  categoryStatus,
  parseGlobalItemsParams,
  scopeForItems,
  toGlobalItemFilter,
  type GlobalItemsParams,
  type ItemsViewMode,
} from '@/utils/globalItemsParams'
import { STATUS_CATEGORIES, itemPath } from '@/utils/globalView'
import { isPlainLeftClick, openInNewWindow } from '@/utils/middleClick'
import { fromUrlSegment } from '@/utils/namespaceUrl'
import { namespaceSectionLabel } from '@/utils/sidebarNav'

const SEARCH_DEBOUNCE_MS = 300
// Sorts that read best ascending when first picked; the rest start newest or highest first.
const ASCENDING_FIRST = ['title', 'type', 'status', 'sla_target_at']

export function GlobalItemsPage() {
  const { t } = useTranslation()
  const { user } = useAuth()
  const navigate = useNavigate()
  const { namespace: routeSegment } = useParams<{ namespace: string }>()
  const { namespaces } = useNamespaceContext()
  const [searchParams, setSearchParams] = useSearchParams()
  const [showCreate, setShowCreate] = useState(false)

  // `d` is the default namespace: there the namespace filter picks the scope.
  const activeSlug = fromUrlSegment(routeSegment ?? 'd')
  const isGlobal = activeSlug === 'default'
  const params = useMemo(() => parseGlobalItemsParams(searchParams), [searchParams])
  const scope = useMemo(() => scopeForItems(activeSlug, params), [activeSlug, params])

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

  const itemsQuery = useGlobalItems(scope, toGlobalItemFilter(params))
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
    }))
  }

  function handleClearFilters() {
    clearTimeout(searchTimer.current)
    writtenQ.current = ''
    setSearch('')
    updateParams((p) => ({ ...p, namespace: [], status: [], type: [], priority: [], assignee: [], milestone: [], repositories: [], label: '', q: '' }))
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
  }

  const namespaceFilter = isGlobal ? (
    <MultiSelect
      options={namespaces.map((ns) => ({ value: ns.slug, label: ns.display_name }))}
      selected={params.namespace}
      onChange={(slugs) => updateParams((p) => ({ ...p, namespace: slugs }))}
      placeholder={t('global.namespaceFilter')}
    />
  ) : undefined

  const scopeName = namespaceSectionLabel(t, routeSegment ?? 'd', namespaces.find((ns) => ns.slug === activeSlug)?.display_name)

  function openItem(item: GlobalWorkItem) {
    navigate(itemPath(item.namespace_slug, item.project_key, item.item_number))
  }

  function assigneeLabel(item: GlobalWorkItem): string {
    if (!item.assignee_id) return t('userPicker.unassigned')
    return item.assignee_id === user?.id ? t('global.items.assigneeMe') : t('global.items.assigneeOther')
  }

  const columns: Column<GlobalWorkItem>[] = [
    {
      key: 'id',
      header: t('workitems.table.id'),
      className: 'w-56',
      render: (row) => (
        <NamespaceBadge slug={row.namespace_slug} name={row.namespace_name} icon={row.namespace_icon} color={row.namespace_color} displayId={row.display_id} />
      ),
    },
    {
      key: 'title',
      header: t('workitems.table.title'),
      sortKey: 'title',
      render: (row) => {
        const done = row.status_category === 'done' || row.status_category === 'cancelled'
        const href = itemPath(row.namespace_slug, row.project_key, row.item_number)
        return (
          <a
            href={href}
            onClick={(e: MouseEvent<HTMLAnchorElement>) => {
              // The row also handles clicks; this link takes them over so a click navigates once.
              e.stopPropagation()
              if (!isPlainLeftClick(e)) return
              e.preventDefault()
              openItem(row)
            }}
            className={`block truncate hover:underline ${done ? 'line-through text-gray-400 dark:text-gray-500' : 'font-medium text-gray-900 dark:text-gray-100'}`}
          >
            {row.title}
          </a>
        )
      },
    },
    {
      key: 'status',
      header: t('workitems.table.status'),
      className: 'w-32',
      sortKey: 'status',
      render: (row) => <StatusBadge status={row.status} statuses={categoryStatus(row.status, row.status_category)} />,
    },
    {
      key: 'priority',
      header: t('workitems.table.priority'),
      className: 'w-28',
      sortKey: 'priority',
      render: (row) => <PriorityBadge priority={row.priority} />,
    },
    {
      key: 'assignee',
      header: t('global.items.assignee'),
      className: 'w-32',
      hiddenOnMobile: true,
      render: (row) => <span className="text-gray-500 dark:text-gray-400">{assigneeLabel(row)}</span>,
    },
    {
      key: 'updated',
      header: t('workitems.table.updated'),
      className: 'w-[130px]',
      sortKey: 'updated_at',
      hiddenOnMobile: true,
      render: (row) => <span className="text-gray-500 dark:text-gray-400">{new Date(row.updated_at).toLocaleDateString()}</span>,
    },
  ]

  const viewButton = (view: ItemsViewMode, label: string, icon: typeof LayoutList, rounded: string) => {
    const Icon = icon
    const active = params.view === view
    return (
      <button
        type="button"
        aria-pressed={active}
        className={`flex items-center justify-center gap-1.5 px-3 py-2 text-sm font-medium ${rounded} ${
          active ? 'bg-indigo-50 text-indigo-700 border-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:border-indigo-700' : 'bg-white text-gray-700 border-gray-300 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-300 dark:border-gray-600 dark:hover:bg-gray-700'
        }`}
        onClick={() => handleViewChange(view)}
      >
        <Icon className="h-4 w-4" />
        {label}
      </button>
    )
  }

  return (
    <div className="space-y-4 p-6">
      <div className="flex items-center gap-4">
        <h1 className="text-lg font-semibold text-gray-900 dark:text-gray-100 shrink-0">
          {t('global.items.title')}
          <span className="ml-2 text-sm font-normal text-gray-500 dark:text-gray-400">{scopeName}</span>
        </h1>
        <div className="grid grid-cols-2 rounded-md shadow-sm shrink-0">
          {viewButton('list', t('workitems.view.list'), LayoutList, 'rounded-l-md border')}
          {viewButton('board', t('workitems.view.board'), LayoutGrid, 'rounded-r-md border-t border-r border-b')}
        </div>
        <div className="flex items-center gap-2 flex-1 justify-end">
          <div className="hidden lg:block flex-1 min-w-0 max-w-lg">
            <Input
              placeholder={t('workitems.filters.search')}
              aria-label={t('workitems.filters.search')}
              value={search}
              onChange={(e) => handleSearchChange(e.target.value)}
            />
          </div>
          <Button onClick={() => setShowCreate(true)} className="border border-transparent">
            <span className="lg:hidden">{t('workitems.newShort')}</span>
            <span className="hidden lg:inline">{t('workitems.new')}</span>
          </Button>
        </div>
      </div>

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
      />

      {itemsQuery.isLoading ? (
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
            <div className="border dark:border-gray-700 rounded-lg overflow-hidden">
              <DataTable
                columns={columns}
                data={items}
                onRowClick={openItem}
                onRowMiddleClick={(row) => openInNewWindow(itemPath(row.namespace_slug, row.project_key, row.item_number))}
                emptyMessage={t('workitems.empty')}
                sortBy={params.sort}
                sortOrder={params.order}
                onSort={handleSort}
                alwaysShowHeader
              />
            </div>
          ) : (
            <CategoryBoardView items={items} onItemClick={openItem} />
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
