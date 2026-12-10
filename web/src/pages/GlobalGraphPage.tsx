import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useGlobalItemsFilters } from '@/hooks/useGlobalItemsFilters'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useRefreshInterval } from '@/hooks/useRefreshInterval'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { RefreshButton } from '@/components/ui/RefreshButton'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { GRAPH_PAGE_CLASS, WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { DEFAULT_ORDER, DEFAULT_SORT, OPEN_CATEGORIES } from '@/utils/globalItemsParams'
import { itemPath } from '@/utils/globalView'
import { openInNewWindow } from '@/utils/middleClick'

/**
 * The work item graph of a namespace, or of all namespaces, on a page of its own, with the global
 * Items page's filter bar. A first visit starts on the open categories.
 */
export function GlobalGraphPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { isGlobal, activeSlug, scope, scopeLabel, namespaces } = useGlobalScope()
  const filters = useGlobalItemsFilters({ defaultStatus: OPEN_CATEGORIES })
  const { params, updateParams } = filters
  const [showCreate, setShowCreate] = useState(false)

  const { refreshInterval, setRefreshInterval } = useRefreshInterval()
  const setPreferenceMutation = useSetPreference()
  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true

  const graphSource = useMemo<GraphSource>(() => ({ kind: 'global', scope, filter: filters.itemFilter }), [scope, filters.itemFilter])
  // Waits until the URL carries the first visit's default status.
  const graphQuery = useWorkItemGraph(graphSource, { enabled: filters.ready, refetchInterval: refreshInterval })

  const namespaceFilter = isGlobal ? (
    <MultiSelect
      options={namespaces.map((ns) => ({ value: ns.slug, label: ns.display_name }))}
      selected={params.namespace}
      onChange={(slugs) => updateParams((p) => ({ ...p, namespace: slugs }))}
      placeholder={t('global.namespaceFilter')}
    />
  ) : undefined

  const refreshButton = (
    <RefreshButton
      interval={refreshInterval}
      onIntervalChange={setRefreshInterval}
      onRefresh={() => void graphQuery.refetch()}
      isRefreshing={graphQuery.isFetching}
    />
  )

  return (
    <div className={GRAPH_PAGE_CLASS}>
      <ItemsPageHeader
        title={
          <>
            {t('sidebar.graph')}
            <span className="ml-2 text-sm font-normal text-gray-500 dark:text-gray-400">{scopeLabel}</span>
          </>
        }
        headingLevel={1}
        search={filters.search}
        onSearchChange={filters.setSearch}
        onNew={() => setShowCreate(true)}
      />

      <WorkItemFilters
        filter={filters.filter}
        onFilterChange={filters.setFilter}
        statuses={filters.categoryStatuses}
        milestones={filters.milestones}
        repositories={filters.repositories}
        search={filters.search}
        onSearchChange={filters.setSearch}
        sort={params.sort || DEFAULT_SORT}
        order={params.order || DEFAULT_ORDER}
        onSort={filters.toggleSort}
        onOrderChange={(order) => updateParams((p) => ({ ...p, order }))}
        onClearFilters={filters.clear}
        leadingContent={namespaceFilter}
        leadingContentMobileButton={namespaceFilter && <div className="w-36">{namespaceFilter}</div>}
        showDates={showDates}
        onShowDatesChange={(v) => setPreferenceMutation.mutate({ key: 'showDates', value: v })}
        trailingContent={refreshButton}
        trailingContentMobileButton={refreshButton}
      />

      <WorkItemGraphView
        fill
        query={graphQuery}
        layoutKey={graphLayoutKey(graphSource)}
        namespaceSlug={activeSlug ?? 'default'}
        onOpen={(node, newTab) => {
          const href = itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
          if (newTab) openInNewWindow(href)
          else navigate(href)
        }}
      />

      <CreateWorkItemModal
        open={showCreate}
        onClose={() => setShowCreate(false)}
        namespaceSlug={isGlobal ? undefined : activeSlug}
      />
    </div>
  )
}
