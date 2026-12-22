import { useState, useMemo, useEffect, useRef } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'
import { useWorkItems, useBulkUpdateWorkItems, useDeleteWorkItem, type BulkUpdateResult } from '@/hooks/useWorkItems'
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
import { DataTable } from '@/components/ui/DataTable'
import { Button } from '@/components/ui/Button'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { Modal } from '@/components/ui/Modal'
import { WorkItemFilters } from '@/components/workitems/WorkItemFilters'
import { RefreshButton } from '@/components/ui/RefreshButton'
import { CreateWorkItemModal } from '@/components/workitems/CreateWorkItemModal'
import { WorkItemGraphView } from '@/components/workitems/graph/WorkItemGraphView'
import { BoardView } from '@/components/workitems/BoardView'
import { BOARD_PAGE_CLASS } from '@/components/workitems/WorkItemBoard'
import { useProjectAgentSessions } from '@/hooks/useAgentSession'
import { formatBulkUpdateErrors } from '@/utils/subItems'
import { WorkItemMobileCard } from '@/components/workitems/WorkItemMobileCard'
import { useColumnWidths } from '@/hooks/useColumnWidths'
import { useInboxItems } from '@/hooks/useInbox'
import { BulkLabelControl } from '@/components/labels/BulkLabelControl'
import { SavedSearchSelector } from '@/components/workitems/SavedSearchSelector'
import { openInNewWindow } from '@/utils/middleClick'
import { SaveSearchModal } from '@/components/workitems/SaveSearchModal'
import { ItemsPageHeader } from '@/components/workitems/ItemsPageHeader'
import { useWorkItemColumns } from '@/components/workitems/useWorkItemColumns'
import { useListKeyboardNav } from '@/hooks/useListKeyboardNav'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { graphLayoutKey, useWorkItemGraph, type GraphSource } from '@/hooks/useWorkItemGraph'
import { itemPath } from '@/utils/globalView'

import type { Label, LabelChange } from '@/api/labelTypes'
import { listWorkItems, type WorkItem } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import type { GraphNode } from '@/utils/workItemGraph'
import { useWatchedItemIDs } from '@/hooks/useWorkItems'
import { useAssistantPageExtras } from '@/hooks/useDock'
import { assigneeName } from '@/utils/assigneeName'
import { countNeedingStartConfirm } from '@/utils/dependencies'
import { useStartBlockedConfirm } from '@/components/workitems/StartBlockedConfirm'
import { TransitionWarningsBanner } from '@/components/workitems/TransitionWarningsBanner'
import { localTimeFormatter } from '@/utils/localTime'
import { formatTransitionWarning } from '@/utils/transitionWarnings'
import { statusText } from '@/utils/workflowStatus'

const NO_LABELS: Label[] = []

function isItemCompleted(status: string, statuses: WorkflowStatus[]): boolean {
  const category = statuses.find((s) => s.name === status)?.category
  return category === 'done' || category === 'cancelled'
}

export function WorkItemListPage() {
  const { t, i18n } = useTranslation()
  const { user } = useAuth()
  const { projectKey } = useParams<{ projectKey: string }>()
  const agentSessions = useProjectAgentSessions(projectKey ?? '')
  const navigate = useNavigate()

  const { p } = useNamespacePath()
  const { activeNamespace } = useNamespaceContext()
  const { statuses, transitionsMap } = useProjectWorkflow(projectKey ?? '')
  const { data: allStatuses } = useAvailableStatuses(projectKey ?? '')

  const { data: members } = useMembers(projectKey ?? '')
  const { data: milestones } = useMilestones(projectKey ?? '')
  const { data: projectRepos } = useProjectRepos(projectKey ?? '')
  const { data: projectLabels } = useProjectLabels(projectKey ?? '')

  const { canEdit, canManageShared } = useProjectRole(projectKey ?? '')
  const readOnly = !canEdit

  // Column widths preference (global, persisted)
  const { columnWidths, onColumnResize, resetColumnWidth } = useColumnWidths()

  // Show dates preference (global, persisted)
  const { data: showDatesPref } = usePreference<boolean>('showDates')
  const showDates = showDatesPref ?? true

  // Strikethrough completed items preference (default: enabled)
  const { data: strikethroughPref } = usePreference<boolean>('strikethrough_completed')
  const strikethroughEnabled = strikethroughPref ?? true
  const setPreferenceMutation = useSetPreference()

  const view = useProjectItemsView({ projectKey: projectKey ?? '', settingsKey: 'workitem_view_state', legacySettingsKey: 'workitem_filters' })
  const { filter, search, viewMode, sort, order } = view
  const itemChecksOn = useItemChecksOn()
  useAssistantPageExtras({ savedSearchId: view.activeSearchId })

  const [showCreate, setShowCreate] = useState(false)
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [bulkError, setBulkError] = useState<string | null>(null)
  const [bulkWarnings, setBulkWarnings] = useState<string[]>([])
  const activeRowStorageKey = `weaver_activeRow_${projectKey}`
  const filterStorageKey = `weaver_listParams_${projectKey}`
  const restoredRef = useRef(false)

  useKeyboardShortcut({ key: 'c' }, () => setShowCreate(true), canEdit)

  const debouncedSearch = useDebounce(search, 300)

  const activeFilter = useMemo(() => ({
    ...filter,
    q: debouncedSearch || undefined,
    sort,
    order,
    limit: viewMode === 'board' ? 200 : 50,
  }), [filter, debouncedSearch, viewMode, sort, order])

  const { refreshInterval, setRefreshInterval } = useRefreshInterval()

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
    if (selected.size === allItems.length) {
      setSelected(new Set())
    } else {
      setSelected(new Set(allItems.map((i) => i.item_number)))
    }
  }

  function handleBulkResult(result: BulkUpdateResult) {
    setBulkWarnings(
      result.warnings.map(({ itemNumber, displayId, warning }) =>
        formatTransitionWarning(warning, t, localTimeFormatter(i18n.language), displayId ?? allItems.find((i) => i.item_number === itemNumber)?.display_id ?? `#${itemNumber}`),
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
  const [loadedHasMore, setLoadedHasMore] = useState(false)
  // Whether the newest page loaded says there is another.
  const hasMore = loadedPages.length > 0 ? loadedHasMore : (result?.meta.has_more ?? false)

  const allItems = useMemo(() => {
    if (loadedPages.length === 0) return items
    return [...items, ...loadedPages.flat()]
  }, [items, loadedPages])
  const selectedWorkItems = useMemo(() => allItems.filter((i) => selected.has(i.item_number)), [allItems, selected])

  function itemHref(item: WorkItem): string {
    return p(`/projects/${projectKey}/items/${item.item_number}`)
  }

  /** A node's item page: this project's under the URL's namespace, any other through its own. */
  function nodeHref(node: GraphNode): string {
    return !node.standIn && node.projectKey === projectKey
      ? p(`/projects/${projectKey}/items/${node.itemNumber}`)
      : itemPath(node.namespaceSlug, node.projectKey, node.itemNumber)
  }

  /** Remember the row and the filters, then open the item: shared by a row click, the title link and Enter. */
  function openItem(item: WorkItem) {
    sessionStorage.setItem(activeRowStorageKey, String(item.item_number))
    sessionStorage.setItem(filterStorageKey, view.paramsString())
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
  }, [allItems, activeRowStorageKey, setActiveRow])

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
        onViewChange={view.setViewMode}
        search={search}
        onSearchChange={view.setSearch}
        onNew={readOnly ? undefined : () => setShowCreate(true)}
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
        savedSearchSelector={
          <SavedSearchSelector
            searches={view.savedSearches}
            activeSearchId={view.activeSearchId}
            hasUnsavedChanges={view.hasUnsavedChanges}
            onSelect={view.selectSearch}
            onRename={view.renameSearch}
            onDelete={view.deleteSearch}
            onReorder={view.reorderSearch}
            canManageShared={canManageShared}
          />
        }
        savedSearchMobileButton={
          <SavedSearchSelector
            searches={view.savedSearches}
            activeSearchId={view.activeSearchId}
            hasUnsavedChanges={view.hasUnsavedChanges}
            onSelect={view.selectSearch}
            onRename={view.renameSearch}
            onDelete={view.deleteSearch}
            onReorder={view.reorderSearch}
            canManageShared={canManageShared}
            variant="mobile"
          />
        }
        trailingContent={
          <RefreshButton
            interval={refreshInterval}
            onIntervalChange={setRefreshInterval}
            onRefresh={() => (isGraph ? graphQuery.refetch() : refetch())}
            isRefreshing={isGraph ? graphQuery.isFetching : isFetching}
          />
        }
        trailingContentMobileButton={
          <RefreshButton
            interval={refreshInterval}
            onIntervalChange={setRefreshInterval}
            onRefresh={() => (isGraph ? graphQuery.refetch() : refetch())}
            isRefreshing={isGraph ? graphQuery.isFetching : isFetching}
          />
        }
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
                <option key={s.name} value={s.name}>{statusText(t, s.name, s.display_name)}</option>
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
          agentSessions={agentSessions}
          statuses={allStatuses ?? statuses}
          hrefFor={nodeHref}
          onOpen={(node, newTab) => {
            const href = nodeHref(node)
            if (newTab) {
              openInNewWindow(href)
            } else {
              sessionStorage.setItem(filterStorageKey, view.paramsString())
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
          <div className="hidden lg:block border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
            {!readOnly && (
              <div className="bg-gray-50 dark:bg-gray-800 px-6 py-2 border-b border-gray-200 dark:border-gray-700">
                <label className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <input
                    type="checkbox"
                    checked={allItems.length > 0 && selected.size === allItems.length}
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
              onSort={view.toggleSort}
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
              allItems.map((item) => (
                <WorkItemMobileCard
                  key={item.id}
                  item={item}
                  statuses={allStatuses ?? statuses}
                  showDates={showDates}
                  assigneeName={assigneeName(item.assignee_id, members, user, t)}
                  inboxItemId={inboxByWorkItemId.get(item.id)}
                  isWatching={watchedItemIdSet.has(item.id)}
                  agentSession={agentSessions.get(item.id)}
                  isCompleted={strikethroughEnabled && isItemCompleted(item.status, allStatuses ?? statuses)}
                  onClick={() => openItem(item)}
                  onMiddleClick={() => openInNewWindow(itemHref(item))}
                />
              ))
            )}
          </div>

          {hasMore && (
            <div className="flex justify-center pt-2">
              <Button
                variant="secondary"
                onClick={async () => {
                  const lastItem = allItems[allItems.length - 1]
                  if (!lastItem) return
                  const next = await listWorkItems(projectKey ?? '', { ...activeFilter, cursor: lastItem.id })
                  setLoadedPages((prev) => [...prev, next.data])
                  setLoadedHasMore(next.meta.has_more)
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
          allStatuses={allStatuses}
          transitionsMap={transitionsMap}
          readOnly={readOnly}
          strikethroughCompleted={strikethroughEnabled}
          agentSessions={agentSessions}
          onItemClick={(item) => {
            sessionStorage.setItem(filterStorageKey, view.paramsString())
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
