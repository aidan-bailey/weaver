import { useMemo } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useGlobalAgentSessionsByItem } from '@/hooks/useGlobal'
import { useGlobalItemsFilters } from '@/hooks/useGlobalItemsFilters'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { useItemChecksOn } from '@/hooks/useItemChecks'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useRefreshInterval } from '@/hooks/useRefreshInterval'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { MultiSelect } from '@/components/ui/MultiSelect'
import { RefreshButton } from '@/components/ui/RefreshButton'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { GRAPH_PAGE_CLASS, WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { DEFAULT_ORDER, DEFAULT_SORT, OPEN_CATEGORIES } from '@/utils/globalItemsParams'
import { itemPath } from '@/utils/globalView'
import type { GraphNode } from '@/utils/workItemGraph'
import { openInNewWindow } from '@/utils/middleClick'

/**
 * The work item graph of a namespace, or of all namespaces, on a page of its own, with the global
 * Items page's filter bar, and no New button. A first visit starts on the open categories.
 */
export function GlobalGraphPage() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const { isGlobal, activeSlug, scope, scopeLabel, namespaces } = useGlobalScope()
  const filters = useGlobalItemsFilters({ defaultStatus: OPEN_CATEGORIES })
  const itemChecksOn = useItemChecksOn()
  const { params, updateParams } = filters

  const { refreshInterval, setRefreshInterval } = useRefreshInterval()
  const setPreferenceMutation = useSetPreference()
  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true

  /** A node's item page, through its own namespace. */
  function nodeHref(node: GraphNode): string {
    return itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
  }

  const graphSource = useMemo<GraphSource>(() => ({ kind: 'global', scope, filter: filters.itemFilter }), [scope, filters.itemFilter])
  // Waits until the URL carries the first visit's default status.
  const graphQuery = useWorkItemGraph(graphSource, { enabled: filters.ready, refetchInterval: refreshInterval })
  // Polled at the worker's sync interval; a change restyles the nodes it touches, never the layout.
  const agentSessions = useGlobalAgentSessionsByItem(scope, { includeEnded: true })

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
        showProblemsFilter={itemChecksOn || !!filters.filter.has_problems}
        showComplexityFilter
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
        agentSessions={agentSessions}
        hrefFor={nodeHref}
        onOpen={(node, newTab) => {
          const href = nodeHref(node)
          if (newTab) openInNewWindow(href)
          else navigate(href)
        }}
      />
    </div>
  )
}
