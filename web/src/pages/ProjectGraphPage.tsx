import { useMemo, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useProjectAgentSessions } from '@/hooks/useAgentSession'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { useMembers } from '@/hooks/useProjects'
import { useProjectWorkflow, useAvailableStatuses } from '@/hooks/useWorkflows'
import { useMilestones } from '@/hooks/useMilestones'
import { useProjectRepos } from '@/hooks/useRepositories'
import { useProjectLabels } from '@/hooks/useLabels'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { useDebounce } from '@/hooks/useDebounce'
import { useProjectItemsView } from '@/hooks/useProjectItemsView'
import { useItemChecksOn } from '@/hooks/useItemChecks'
import { useProjectRole } from '@/hooks/useProjectRole'
import { useRefreshInterval } from '@/hooks/useRefreshInterval'
import { useAssistantPageExtras } from '@/hooks/useDock'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { RefreshButton } from '@/components/ui/RefreshButton'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { SavedSearchSelector } from '@/components/workitems/SavedSearchSelector'
import { SaveSearchModal } from '@/components/workitems/SaveSearchModal'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { GRAPH_PAGE_CLASS, WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { itemPath } from '@/utils/globalView'
import { openInNewWindow } from '@/utils/middleClick'
import type { Label } from '@/api/labelTypes'
import type { GraphNode } from '@/utils/workItemGraph'

const NO_LABELS: Label[] = []

/**
 * A project's work item graph on a page of its own, with the Items page's filter bar and saved
 * searches. Its filter is remembered apart from the Items page's, under `graph_view_state`.
 */
export function ProjectGraphPage() {
  const { t } = useTranslation()
  const { projectKey = '' } = useParams<{ projectKey: string }>()
  const navigate = useNavigate()
  const { p } = useNamespacePath()
  const { activeNamespace } = useNamespaceContext()

  /** A node's item page: this project's under the URL's namespace, any other through its own. */
  function nodeHref(node: GraphNode): string {
    return !node.standIn && node.projectKey === projectKey
      ? p(`/projects/${projectKey}/items/${node.itemNumber}`)
      : itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
  }

  const { statuses } = useProjectWorkflow(projectKey)
  const { data: allStatuses } = useAvailableStatuses(projectKey)
  const { data: members } = useMembers(projectKey)
  const { data: milestones } = useMilestones(projectKey)
  const { data: projectRepos } = useProjectRepos(projectKey)
  const { data: projectLabels } = useProjectLabels(projectKey)
  const { canEdit, canManageShared } = useProjectRole(projectKey)

  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true
  const setPreferenceMutation = useSetPreference()

  const view = useProjectItemsView({ projectKey, settingsKey: 'graph_view_state', fixedView: 'graph' })
  const { filter, search, sort, order } = view
  const itemChecksOn = useItemChecksOn()
  useAssistantPageExtras({ savedSearchId: view.activeSearchId })

  const [showCreate, setShowCreate] = useState(false)
  useKeyboardShortcut({ key: 'c' }, () => setShowCreate(true), canEdit)

  const debouncedSearch = useDebounce(search, 300)
  const { refreshInterval, setRefreshInterval } = useRefreshInterval()

  const graphSource = useMemo<GraphSource>(
    () => ({ kind: 'project', projectKey, filter: { ...filter, q: debouncedSearch || undefined, sort, order } }),
    [projectKey, filter, debouncedSearch, sort, order],
  )
  // Waits for the filter: the URL's, the remembered one or the first visit's open statuses.
  const graphQuery = useWorkItemGraph(graphSource, { enabled: view.initialized, refetchInterval: refreshInterval })
  // Each item's latest session, polled at the worker's sync interval; empty, with no request, while loom is off.
  const agentSessions = useProjectAgentSessions(projectKey)

  const savedSearchSelector = (variant?: 'mobile') => (
    <SavedSearchSelector
      searches={view.savedSearches}
      activeSearchId={view.activeSearchId}
      hasUnsavedChanges={view.hasUnsavedChanges}
      onSelect={view.selectSearch}
      onRename={view.renameSearch}
      onDelete={view.deleteSearch}
      onReorder={view.reorderSearch}
      canManageShared={canManageShared}
      variant={variant}
    />
  )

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
        title={t('sidebar.graph')}
        headingLevel={2}
        search={search}
        onSearchChange={view.setSearch}
        onNew={canEdit ? () => setShowCreate(true) : undefined}
      />

      <WorkItemFilters
        filter={filter}
        onFilterChange={view.setFilter}
        statuses={allStatuses ?? statuses}
        milestones={milestones ?? []}
        repositories={projectRepos ?? []}
        labels={projectLabels ?? NO_LABELS}
        members={members ?? []}
        showHierarchyFilter
        showDependencyFilter
        showProblemsFilter={itemChecksOn || !!filter.has_problems}
        showComplexityFilter
        search={search}
        onSearchChange={view.setSearch}
        sort={sort}
        order={order}
        onSort={view.toggleSort}
        onOrderChange={view.setOrder}
        showDates={showDates}
        onShowDatesChange={(v) => setPreferenceMutation.mutate({ key: 'showDates', value: v })}
        onSave={() => view.setSaveModalOpen(true)}
        onClearFilters={view.clear}
        hasUnsavedChanges={view.hasUnsavedChanges}
        hasActiveSearch={!!view.activeSearchId}
        savedSearchSelector={savedSearchSelector()}
        savedSearchMobileButton={savedSearchSelector('mobile')}
        trailingContent={refreshButton}
        trailingContentMobileButton={refreshButton}
      />

      <SaveSearchModal
        open={view.saveModalOpen}
        onClose={() => view.setSaveModalOpen(false)}
        onSaveNew={view.saveNew}
        onUpdateExisting={view.updateExisting}
        activeSearch={view.activeSearch}
        hasUnsavedChanges={view.hasUnsavedChanges}
        canManageShared={canManageShared}
      />

      <WorkItemGraphView
        fill
        query={graphQuery}
        layoutKey={graphLayoutKey(graphSource)}
        namespaceSlug={activeNamespace?.slug ?? 'default'}
        agentSessions={agentSessions}
        statuses={allStatuses ?? statuses}
        hrefFor={nodeHref}
        onOpen={(node, newTab) => {
          const href = nodeHref(node)
          if (newTab) openInNewWindow(href)
          else navigate(href)
        }}
      />

      <CreateWorkItemModal open={showCreate} onClose={() => setShowCreate(false)} lockedProjectKey={projectKey} />
    </div>
  )
}
