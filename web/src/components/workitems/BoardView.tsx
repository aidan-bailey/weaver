import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronLeft, ChevronRight, X } from 'lucide-react'
import { useUpdateWorkItem } from '@/hooks/useWorkItems'
import { PriorityBadge } from './PriorityBadge'
import { RepoTags } from './RepoTags'
import { ParentChip, SubItemRollup } from './SubItemBadges'
import { BlockedBadge } from './BlockedBadge'
import { AgentIndicator } from '@/components/agent/AgentIndicator'
import type { AgentSession } from '@/api/agentSessions'
import { isBlocked, needsStartConfirm, statusCategory } from '@/utils/dependencies'
import { useStartBlockedConfirm } from './StartBlockedConfirm'
import { TypeBadge } from './TypeBadge'
import { SLAIndicator } from '@/components/SLAIndicator'
import { Tooltip } from '@/components/ui/Tooltip'
import { getLocalizedError } from '@/utils/apiError'
import { middleClickProps } from '@/utils/middleClick'
import { hasIncompleteSubItems, remainingSubItems } from '@/utils/subItems'
import type { WorkItem } from '@/api/workitems'
import type { WorkflowStatus, WorkflowTransition } from '@/api/workflows'

const COLUMN_WIDTH = 304 // 288px (w-72) + 16px gap (gap-4 = 1rem)

interface DraggedItem {
  itemNumber: number
  fromStatus: string
  hasIncompleteSubItems: boolean
  blockerSummary: WorkItem['blocker_summary']
}

interface BoardViewProps {
  projectKey: string
  items: WorkItem[]
  statuses: WorkflowStatus[]
  transitionsMap?: Record<string, WorkflowTransition[]>
  onItemClick: (item: WorkItem) => void
  onItemMiddleClick?: (item: WorkItem) => void
  readOnly?: boolean
  strikethroughCompleted?: boolean
  /** Agent sessions by work item ID; an item with one shows its status. */
  agentSessions?: ReadonlyMap<string, AgentSession>
}

export function BoardView({ projectKey, items, statuses, transitionsMap, onItemClick, onItemMiddleClick, readOnly = false, strikethroughCompleted = true, agentSessions }: BoardViewProps) {
  const { t } = useTranslation()
  const updateMutation = useUpdateWorkItem(projectKey)
  const [draggedItem, setDraggedItem] = useState<DraggedItem | null>(null)
  const [hoveredColumn, setHoveredColumn] = useState<string | null>(null)
  const { confirm: confirmStartBlocked, dialog: startBlockedDialog } = useStartBlockedConfirm()

  /** Moves an item to `toStatus`, asking first when that starts a blocked item. */
  const moveItem = useCallback(
    async (itemNumber: number, fromStatus: string, blockerSummary: WorkItem['blocker_summary'], toStatus: string) => {
      const from = statusCategory(statuses, fromStatus)
      const to = statusCategory(statuses, toStatus)
      if (needsStartConfirm({ blocker_summary: blockerSummary }, from, to) && !(await confirmStartBlocked({ projectKey, itemNumber }))) {
        return
      }
      updateMutation.mutate({ itemNumber, input: { status: toStatus } })
    },
    [statuses, confirmStartBlocked, projectKey, updateMutation],
  )
  const dragCounterRef = useRef(new Map<string, number>())

  const sortedStatuses = [...statuses].sort((a, b) => a.position - b.position)

  const itemsByStatus = new Map<string, WorkItem[]>()
  for (const status of sortedStatuses) {
    itemsByStatus.set(status.name, [])
  }
  for (const item of items) {
    const list = itemsByStatus.get(item.status)
    if (list) list.push(item)
  }

  const categoryDot: Record<string, string> = {
    todo: 'bg-gray-400',
    in_progress: 'bg-blue-400',
    done: 'bg-green-400',
    cancelled: 'bg-red-400',
  }

  const canDropOnStatus = useCallback((targetStatus: string) => {
    if (!draggedItem || !transitionsMap) return false
    if (draggedItem.fromStatus === targetStatus) return false
    const allowed = transitionsMap[draggedItem.fromStatus]?.map((tr) => tr.to_status) ?? []
    if (!allowed.includes(targetStatus)) return false
    if (draggedItem.hasIncompleteSubItems) {
      const targetCategory = statuses.find((s) => s.name === targetStatus)?.category
      if (targetCategory === 'done') return false
    }
    return true
  }, [draggedItem, transitionsMap, statuses])

  const handleColumnDragOver = useCallback((e: React.DragEvent, statusName: string) => {
    if (canDropOnStatus(statusName)) {
      e.preventDefault()
      e.dataTransfer.dropEffect = 'move'
    }
  }, [canDropOnStatus])

  const handleColumnDragEnter = useCallback((e: React.DragEvent, statusName: string) => {
    e.preventDefault()
    const counters = dragCounterRef.current
    counters.set(statusName, (counters.get(statusName) ?? 0) + 1)
    if (canDropOnStatus(statusName)) {
      setHoveredColumn(statusName)
    }
  }, [canDropOnStatus])

  const handleColumnDragLeave = useCallback((_e: React.DragEvent, statusName: string) => {
    const counters = dragCounterRef.current
    const next = (counters.get(statusName) ?? 1) - 1
    counters.set(statusName, next)
    if (next <= 0) {
      counters.delete(statusName)
      if (hoveredColumn === statusName) setHoveredColumn(null)
    }
  }, [hoveredColumn])

  const handleColumnDrop = useCallback((e: React.DragEvent, statusName: string) => {
    e.preventDefault()
    dragCounterRef.current.clear()
    setHoveredColumn(null)
    if (!draggedItem || !canDropOnStatus(statusName)) return
    setDraggedItem(null)
    // Cancelling the confirm leaves the card where it was: nothing moved yet.
    void moveItem(draggedItem.itemNumber, draggedItem.fromStatus, draggedItem.blockerSummary, statusName)
  }, [draggedItem, canDropOnStatus, moveItem])

  const scrollContainerRef = useRef<HTMLDivElement>(null)
  const [canScrollLeft, setCanScrollLeft] = useState(false)
  const [canScrollRight, setCanScrollRight] = useState(false)

  const updateScrollIndicators = useCallback(() => {
    const el = scrollContainerRef.current
    if (!el) return
    setCanScrollLeft(el.scrollLeft > 0)
    setCanScrollRight(el.scrollLeft + el.clientWidth < el.scrollWidth - 1)
  }, [])

  useEffect(() => {
    const el = scrollContainerRef.current
    if (!el) return
    updateScrollIndicators()
    el.addEventListener('scroll', updateScrollIndicators, { passive: true })
    const ro = new ResizeObserver(updateScrollIndicators)
    ro.observe(el)
    return () => {
      el.removeEventListener('scroll', updateScrollIndicators)
      ro.disconnect()
    }
  }, [updateScrollIndicators, sortedStatuses.length])

  const scrollBy = useCallback((direction: 'left' | 'right') => {
    const el = scrollContainerRef.current
    if (!el) return
    const currentScroll = el.scrollLeft
    if (direction === 'right') {
      // Snap to the start of the next hidden column
      const nextColumnStart = (Math.floor(currentScroll / COLUMN_WIDTH) + 1) * COLUMN_WIDTH
      el.scrollTo({ left: nextColumnStart, behavior: 'smooth' })
    } else {
      // Snap to the start of the previous column
      const prevColumnStart = (Math.ceil(currentScroll / COLUMN_WIDTH) - 1) * COLUMN_WIDTH
      el.scrollTo({ left: Math.max(0, prevColumnStart), behavior: 'smooth' })
    }
  }, [])

  return (
    <div className="relative">
      {startBlockedDialog}
      {updateMutation.isError && (
        <div
          role="alert"
          className="mb-3 flex items-center justify-between gap-2 rounded-md border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/30 px-3 py-2 text-sm text-red-700 dark:text-red-300"
        >
          <span>{getLocalizedError(updateMutation.error, t, 'workitems.detail.updateError')}</span>
          <button
            type="button"
            onClick={() => updateMutation.reset()}
            aria-label={t('common.close')}
            className="text-red-500 hover:text-red-700 dark:text-red-400 dark:hover:text-red-200 shrink-0"
          >
            <X className="h-4 w-4" />
          </button>
        </div>
      )}
      {canScrollLeft && (
        <div className="absolute left-0 top-0 bottom-0 z-20 pointer-events-none" style={{ width: 0 }}>
          <button
            type="button"
            aria-label={t('workitems.board.scrollLeft')}
            className="pointer-events-auto sticky top-1/2 -translate-y-1/2 ml-1 flex items-center justify-center w-8 h-8 rounded-full bg-white/90 dark:bg-gray-800/90 border border-gray-200 dark:border-gray-600 shadow-md hover:bg-gray-100 dark:hover:bg-gray-700 text-gray-600 dark:text-gray-300 transition-colors"
            onClick={() => scrollBy('left')}
          >
            <ChevronLeft size={20} />
          </button>
        </div>
      )}
      {canScrollRight && (
        <div className="absolute right-0 top-0 bottom-0 z-20 pointer-events-none" style={{ width: 0 }}>
          <button
            type="button"
            aria-label={t('workitems.board.scrollRight')}
            className="pointer-events-auto sticky top-1/2 -translate-y-1/2 -ml-9 flex items-center justify-center w-8 h-8 rounded-full bg-white/90 dark:bg-gray-800/90 border border-gray-200 dark:border-gray-600 shadow-md hover:bg-gray-100 dark:hover:bg-gray-700 text-gray-600 dark:text-gray-300 transition-colors"
            onClick={() => scrollBy('right')}
          >
            <ChevronRight size={20} />
          </button>
        </div>
      )}
      <div ref={scrollContainerRef} className="flex gap-4 overflow-x-auto pb-4">
        {sortedStatuses.map((status) => {
          const isValidTarget = draggedItem !== null && canDropOnStatus(status.name)
          const isHovered = hoveredColumn === status.name
          const columnClasses = isHovered
            ? 'border-2 border-dashed border-indigo-400 dark:border-indigo-500 bg-indigo-50/50 dark:bg-indigo-900/20 rounded-lg'
            : isValidTarget
              ? 'border-2 border-dashed border-gray-300 dark:border-gray-600 rounded-lg'
              : draggedItem !== null
                ? 'border-2 border-transparent rounded-lg opacity-60'
                : ''

          return (
            <div
              key={status.name}
              className={`min-w-[280px] w-72 shrink-0 p-2 transition-colors ${columnClasses}`}
              onDragOver={(e) => handleColumnDragOver(e, status.name)}
              onDragEnter={(e) => handleColumnDragEnter(e, status.name)}
              onDragLeave={(e) => handleColumnDragLeave(e, status.name)}
              onDrop={(e) => handleColumnDrop(e, status.name)}
            >
              <div className="flex items-center gap-2 mb-3 px-1">
                <span className={`w-2.5 h-2.5 rounded-full ${categoryDot[status.category] ?? 'bg-gray-400'}`} />
                <h3 className="text-sm font-medium text-gray-700 dark:text-gray-300">{t(`workitems.statuses.${status.name}`, { defaultValue: status.display_name })}</h3>
                <span className="text-xs text-gray-400 dark:text-gray-500">{itemsByStatus.get(status.name)?.length ?? 0}</span>
              </div>
              <div className="space-y-2">
                {(itemsByStatus.get(status.name) ?? []).map((item) => (
                  <BoardCard
                    key={item.id}
                    item={item}
                    agentSession={agentSessions?.get(item.id)}
                    transitionsMap={transitionsMap}
                    statuses={statuses}
                    isDragging={draggedItem?.itemNumber === item.item_number}
                    readOnly={readOnly}
                    isCompleted={strikethroughCompleted && (status.category === 'done' || status.category === 'cancelled')}
                    onClick={() => onItemClick(item)}
                    onMiddleClick={onItemMiddleClick ? () => onItemMiddleClick(item) : undefined}
                    onStatusChange={(newStatus) => {
                      void moveItem(item.item_number, item.status, item.blocker_summary, newStatus)
                    }}
                    onDragStart={() => setDraggedItem({
                      itemNumber: item.item_number,
                      fromStatus: item.status,
                      hasIncompleteSubItems: hasIncompleteSubItems(item.sub_item_summary),
                      blockerSummary: item.blocker_summary,
                    })}
                    onDragEnd={() => {
                      setDraggedItem(null)
                      setHoveredColumn(null)
                      dragCounterRef.current.clear()
                    }}
                  />
                ))}
              </div>
            </div>
          )
        })}
      </div>
    </div>
  )
}

function BoardCard({
  item,
  agentSession,
  transitionsMap,
  statuses,
  isDragging,
  readOnly,
  isCompleted,
  onClick,
  onMiddleClick,
  onStatusChange,
  onDragStart,
  onDragEnd,
}: {
  item: WorkItem
  agentSession?: AgentSession
  transitionsMap?: Record<string, { to_status: string }[]>
  statuses: WorkflowStatus[]
  isDragging?: boolean
  readOnly?: boolean
  isCompleted?: boolean
  onClick: () => void
  onMiddleClick?: () => void
  onStatusChange: (status: string) => void
  onDragStart: () => void
  onDragEnd: () => void
}) {
  const { t } = useTranslation()
  const [showMenu, setShowMenu] = useState(false)
  const allowed = transitionsMap?.[item.status]?.map((tr) => tr.to_status) ?? []
  const incompleteCount = remainingSubItems(item.sub_item_summary)

  return (
    <div
      className={`bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-3 shadow-sm hover:shadow-md cursor-pointer relative ${isDragging ? 'opacity-50' : ''}`}
      draggable={!readOnly}
      onClick={onClick}
      {...middleClickProps(onMiddleClick)}
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = 'move'
        e.dataTransfer.setData('text/plain', String(item.item_number))
        onDragStart()
      }}
      onDragEnd={onDragEnd}
    >
      <div className="flex items-center gap-1.5 mb-1">
        <span className={`text-xs font-bold font-mono ${isCompleted ? 'text-gray-400 dark:text-gray-500' : 'text-gray-600 dark:text-gray-400'}`}>{item.display_id}</span>
        <span className={isCompleted ? 'opacity-40' : ''}><TypeBadge type={item.type} /></span>
        <span className={isCompleted ? 'opacity-40' : ''}><PriorityBadge priority={item.priority} /></span>
        {allowed.length > 0 && !readOnly && (
          <div className="relative ml-auto" onClick={(e) => e.stopPropagation()}>
            <Tooltip content={t('workitems.view.moveTo')}>
              <button
                className="text-gray-400 hover:text-gray-600 dark:text-gray-500 dark:hover:text-gray-300 text-xs px-1"
                onClick={(e) => { e.stopPropagation(); setShowMenu(!showMenu) }}
              >
              &hellip;
              </button>
            </Tooltip>
            {showMenu && (
              <div
                className="absolute right-0 top-5 z-10 bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-700 rounded-md shadow-lg py-1 min-w-[140px]"
                onClick={(e) => e.stopPropagation()}
              >
                {allowed.map((toStatus) => {
                  const ws = statuses.find((s) => s.name === toStatus)
                  const blockedBySubItems = ws?.category === 'done' && incompleteCount > 0
                  const optionButton = (
                    <button
                      type="button"
                      disabled={blockedBySubItems}
                      className={`block w-full text-left px-3 py-1.5 text-sm ${
                        blockedBySubItems
                          ? 'text-gray-400 dark:text-gray-500 cursor-not-allowed'
                          : 'text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700'
                      }`}
                      onClick={(e) => {
                        e.stopPropagation()
                        if (blockedBySubItems) return
                        onStatusChange(toStatus)
                        setShowMenu(false)
                      }}
                    >
                      {t(`workitems.statuses.${toStatus}`, { defaultValue: ws?.display_name ?? toStatus })}
                    </button>
                  )
                  if (blockedBySubItems) {
                    return (
                      <Tooltip
                        key={toStatus}
                        content={t('subItems.incompleteHint', { count: incompleteCount })}
                        className="relative block w-full"
                      >
                        {optionButton}
                      </Tooltip>
                    )
                  }
                  return <div key={toStatus}>{optionButton}</div>
                })}
              </div>
            )}
          </div>
        )}
      </div>
      <p className={`text-sm font-medium line-clamp-2 ${isCompleted ? 'line-through text-gray-400 dark:text-gray-500' : 'text-gray-900 dark:text-gray-100'}`}>{item.title}</p>
      {item.description && (
        <p className={`text-xs line-clamp-1 mt-0.5 ${isCompleted ? 'text-gray-300 dark:text-gray-600' : 'text-gray-500 dark:text-gray-400'}`}>{item.description}</p>
      )}
      {(agentSession || isBlocked(item) || item.parent || (item.sub_item_summary && item.sub_item_summary.total > 0) || (item.repositories && item.repositories.length > 0)) && (
        <div className="mt-1.5 flex items-center gap-1 flex-wrap">
          <AgentIndicator session={agentSession} />
          <BlockedBadge summary={item.blocker_summary} />
          <ParentChip parent={item.parent} isCompleted={isCompleted} />
          <SubItemRollup summary={item.sub_item_summary} isCompleted={isCompleted} />
          <RepoTags repositories={item.repositories} maxVisible={3} isCompleted={isCompleted} className="flex-wrap" />
        </div>
      )}
      {!isCompleted && item.sla && (
        <div className="mt-1.5">
          <SLAIndicator sla={item.sla} compact />
        </div>
      )}
    </div>
  )
}
