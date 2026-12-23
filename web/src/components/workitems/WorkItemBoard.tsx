import { useCallback, useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronLeft, ChevronRight, Loader2 } from 'lucide-react'
import { PriorityBadge } from './PriorityBadge'
import { ComplexityBadge } from './ComplexityBadge'
import { isComplexity } from '@/utils/complexity'
import { RepoTags } from './RepoTags'
import { LabelChips } from '@/components/labels/LabelChips'
import { ParentChip, SubItemRollup } from './SubItemBadges'
import { BlockedBadge } from './BlockedBadge'
import { StatusBadge } from './StatusBadge'
import { TypeBadge } from './TypeBadge'
import { AgentIndicator } from '@/components/agent/AgentIndicator'
import { SLAIndicator } from '@/components/SLAIndicator'
import { Tooltip } from '@/components/ui/Tooltip'
import type { AgentSession } from '@/api/agentSessions'
import type { WorkItem } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { isBlocked } from '@/utils/dependencies'
import { isPlainLeftClick, middleClickProps, openInNewWindow } from '@/utils/middleClick'
import { descriptionPreview, groupIntoColumns, isClosedCategory, type BoardColumn } from '@/utils/workItemBoard'

const COLUMN_WIDTH = 304 // 288px (w-72) + 16px gap (gap-4 = 1rem)

/**
 * The root of a page that shows a board. From lg up the page is as tall as the window allows and the
 * board takes what the rows above it leave, so the cards scroll inside the board, under the column
 * names, with the board's horizontal scrollbar at the foot of the window. Below lg the page scrolls
 * as any other does. The board must be a direct child of this root, or stand in `PAGED_BOARD_CLASS`
 * (`pagedBoard.ts`), which is one, where a Load more button follows it.
 */
export const BOARD_PAGE_CLASS = 'space-y-4 lg:flex lg:h-(--app-fill-h) lg:flex-col'

// `basis-0`, not `flex-1`, whose 0% counts as the content's height where the page asks how tall the board must be: the
// answer is then the banner and the columns' least height, and not every card.
export const BOARD_ROOT_CLASS = 'relative lg:flex lg:grow lg:basis-0 lg:flex-col'

const categoryDot: Record<string, string> = {
  todo: 'bg-gray-400',
  in_progress: 'bg-blue-400',
  done: 'bg-green-400',
  cancelled: 'bg-red-400',
}

export interface BoardMoveTarget {
  key: string
  label: string
  /** Set to show the target greyed out in the menu, with this text as its tooltip. */
  disabledReason?: string
}

export interface BoardMoves<T> {
  /** True when dropping `item` on the column `toKey` is allowed. */
  canDrop: (item: T, toKey: string) => boolean
  /** The "Move to" menu of a card. */
  targets: (item: T) => BoardMoveTarget[]
  onMove: (item: T, toKey: string) => void
}

export interface WorkItemBoardProps<T extends WorkItem> {
  items: T[]
  columns: BoardColumn[]
  columnOf: (item: T) => string
  hrefFor: (item: T) => string
  onOpen: (item: T) => void
  /** Replaces the default mono display ID. */
  idBadge?: (item: T) => ReactNode
  /** The item's namespace, for its parent chip (the global page: `item.namespace_slug`). Absent: the active namespace. */
  namespaceOf?: (item: T) => string | undefined
  /** When set, the card shows a status badge resolved from these statuses. */
  statusesFor?: (item: T) => WorkflowStatus[] | undefined
  strikethroughCompleted?: boolean
  /** Agent sessions by work item ID; an item with one shows its status. */
  agentSessions?: ReadonlyMap<string, AgentSession>
  /** Absent: the board is read-only, with no drag and no "Move to" menu. */
  moves?: BoardMoves<T>
  /** True while an item's move is in flight: its card shows a spinner and can't be dragged. Absent: no card is pending. */
  isPending?: (item: T) => boolean
  /** Shown above the columns. */
  banner?: ReactNode
}

export function WorkItemBoard<T extends WorkItem>({
  items,
  columns,
  columnOf,
  hrefFor,
  onOpen,
  idBadge,
  namespaceOf,
  statusesFor,
  strikethroughCompleted = true,
  agentSessions,
  moves,
  isPending,
  banner,
}: WorkItemBoardProps<T>) {
  const { t } = useTranslation()
  const idPrefix = useId()
  const [draggedItem, setDraggedItem] = useState<T | null>(null)
  const [hoveredColumn, setHoveredColumn] = useState<string | null>(null)
  const dragCounterRef = useRef(new Map<string, number>())

  const itemsByColumn = groupIntoColumns(items, columns, columnOf)

  const canDropOn = useCallback((toKey: string) => {
    if (!draggedItem || !moves) return false
    return moves.canDrop(draggedItem, toKey)
  }, [draggedItem, moves])

  const handleColumnDragOver = useCallback((e: React.DragEvent, key: string) => {
    if (canDropOn(key)) {
      e.preventDefault()
      e.dataTransfer.dropEffect = 'move'
    }
  }, [canDropOn])

  const handleColumnDragEnter = useCallback((e: React.DragEvent, key: string) => {
    e.preventDefault()
    const counters = dragCounterRef.current
    counters.set(key, (counters.get(key) ?? 0) + 1)
    if (canDropOn(key)) {
      setHoveredColumn(key)
    }
  }, [canDropOn])

  const handleColumnDragLeave = useCallback((_e: React.DragEvent, key: string) => {
    const counters = dragCounterRef.current
    const next = (counters.get(key) ?? 1) - 1
    counters.set(key, next)
    if (next <= 0) {
      counters.delete(key)
      if (hoveredColumn === key) setHoveredColumn(null)
    }
  }, [hoveredColumn])

  const handleColumnDrop = useCallback((e: React.DragEvent, key: string) => {
    e.preventDefault()
    dragCounterRef.current.clear()
    setHoveredColumn(null)
    if (!draggedItem || !moves || !canDropOn(key)) return
    setDraggedItem(null)
    moves.onMove(draggedItem, key)
  }, [draggedItem, moves, canDropOn])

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
  }, [updateScrollIndicators, columns.length])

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
    <div className={BOARD_ROOT_CLASS}>
      {banner}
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
      <div ref={scrollContainerRef} className="overflow-x-auto pb-4 lg:min-h-80 lg:grow lg:basis-0">
        {/* At least as tall as the scrolling box, so a short column is a drop target all the way down. */}
        <div className="flex min-h-full gap-4">
          {columns.map((column, index) => {
            const isValidTarget = draggedItem !== null && canDropOn(column.key)
            const isHovered = hoveredColumn === column.key
            const columnClasses = isHovered
              ? 'border-2 border-dashed border-indigo-400 dark:border-indigo-500 bg-indigo-50/50 dark:bg-indigo-900/20 rounded-lg'
              : isValidTarget
                ? 'border-2 border-dashed border-gray-300 dark:border-gray-600 rounded-lg'
                : draggedItem !== null
                  ? 'border-2 border-transparent rounded-lg opacity-60'
                  : ''
            const headingId = `${idPrefix}-column-${index}`
            const columnItems = itemsByColumn.get(column.key) ?? []
            const completed = strikethroughCompleted && isClosedCategory(column.category)

            return (
              <section
                key={column.key}
                aria-labelledby={headingId}
                className={`min-w-[280px] w-72 shrink-0 p-2 transition-colors ${columnClasses}`}
                onDragOver={(e) => handleColumnDragOver(e, column.key)}
                onDragEnter={(e) => handleColumnDragEnter(e, column.key)}
                onDragLeave={(e) => handleColumnDragLeave(e, column.key)}
                onDrop={(e) => handleColumnDrop(e, column.key)}
              >
                {/* Pinned to the top of the board while its cards scroll under it, on the page's background,
                    out to the column's padding so no card shows beside or above it. */}
                <div className="sticky top-0 z-10 -mx-2 -mt-2 mb-1 flex items-center gap-2 bg-gray-50 px-3 pt-2 pb-2 dark:bg-gray-900">
                  <span className={`w-2.5 h-2.5 rounded-full ${categoryDot[column.category] ?? 'bg-gray-400'}`} />
                  <h3 id={headingId} className="text-sm font-medium text-gray-700 dark:text-gray-300">{column.label}</h3>
                  <span className="text-xs text-gray-400 dark:text-gray-500">{columnItems.length}</span>
                </div>
                <ul className="space-y-2">
                  {columnItems.map((item) => (
                    <li key={item.id}>
                      <BoardCard
                        item={item}
                        href={hrefFor(item)}
                        idBadge={idBadge}
                        namespaceSlug={namespaceOf?.(item)}
                        statuses={statusesFor?.(item)}
                        showStatus={statusesFor !== undefined}
                        agentSession={agentSessions?.get(item.id)}
                        moves={moves}
                        isDragging={draggedItem?.id === item.id}
                        isPending={isPending?.(item) ?? false}
                        isCompleted={completed}
                        onOpen={() => onOpen(item)}
                        onMiddleClick={() => openInNewWindow(hrefFor(item))}
                        onDragStart={() => setDraggedItem(item)}
                        onDragEnd={() => {
                          setDraggedItem(null)
                          setHoveredColumn(null)
                          dragCounterRef.current.clear()
                        }}
                      />
                    </li>
                  ))}
                </ul>
              </section>
            )
          })}
        </div>
      </div>
    </div>
  )
}

function BoardCard<T extends WorkItem>({
  item,
  href,
  idBadge,
  namespaceSlug,
  statuses,
  showStatus,
  agentSession,
  moves,
  isDragging,
  isPending = false,
  isCompleted,
  onOpen,
  onMiddleClick,
  onDragStart,
  onDragEnd,
}: {
  item: T
  href: string
  idBadge?: (item: T) => ReactNode
  namespaceSlug?: string
  statuses?: WorkflowStatus[]
  showStatus: boolean
  agentSession?: AgentSession
  moves?: BoardMoves<T>
  isDragging?: boolean
  isPending?: boolean
  isCompleted?: boolean
  onOpen: () => void
  onMiddleClick: () => void
  onDragStart: () => void
  onDragEnd: () => void
}) {
  const { t } = useTranslation()
  const [showMenu, setShowMenu] = useState(false)
  const targets = moves?.targets(item) ?? []

  return (
    <div
      className={`bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-3 shadow-sm hover:shadow-md cursor-pointer relative ${isDragging ? 'opacity-50' : ''} ${isPending ? 'opacity-60' : ''}`}
      aria-busy={isPending || undefined}
      draggable={moves !== undefined && !isPending}
      onClick={onOpen}
      {...middleClickProps(onMiddleClick)}
      onDragStart={(e) => {
        e.dataTransfer.effectAllowed = 'move'
        e.dataTransfer.setData('text/plain', String(item.item_number))
        onDragStart()
      }}
      onDragEnd={onDragEnd}
    >
      <div className="flex items-center gap-1.5 mb-1 flex-wrap">
        {idBadge ? idBadge(item) : (
          <span className={`text-xs font-bold font-mono ${isCompleted ? 'text-gray-400 dark:text-gray-500' : 'text-gray-600 dark:text-gray-400'}`}>{item.display_id}</span>
        )}
        <span className={isCompleted ? 'opacity-40' : ''}><TypeBadge type={item.type} /></span>
        <span className={isCompleted ? 'opacity-40' : ''}><PriorityBadge priority={item.priority} /></span>
        {isComplexity(item.complexity) && (
          <span className={isCompleted ? 'opacity-40' : ''}><ComplexityBadge complexity={item.complexity} /></span>
        )}
        {showStatus && (
          <span className={isCompleted ? 'opacity-40' : ''}><StatusBadge status={item.status} statuses={statuses} /></span>
        )}
        {isPending && (
          <Loader2 role="status" aria-label={t('common.saving')} className="ml-auto h-3.5 w-3.5 animate-spin text-gray-400 dark:text-gray-500" />
        )}
        {targets.length > 0 && (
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
                {targets.map((target) => {
                  const disabled = target.disabledReason !== undefined
                  const optionButton = (
                    <button
                      type="button"
                      disabled={disabled}
                      className={`block w-full text-start px-3 py-1.5 text-sm ${
                        disabled
                          ? 'text-gray-400 dark:text-gray-500 cursor-not-allowed'
                          : 'text-gray-700 dark:text-gray-300 hover:bg-gray-50 dark:hover:bg-gray-700'
                      }`}
                      onClick={(e) => {
                        e.stopPropagation()
                        if (disabled) return
                        moves?.onMove(item, target.key)
                        setShowMenu(false)
                      }}
                    >
                      {target.label}
                    </button>
                  )
                  if (disabled) {
                    return (
                      <Tooltip
                        key={target.key}
                        content={target.disabledReason}
                        className="relative block w-full"
                      >
                        {optionButton}
                      </Tooltip>
                    )
                  }
                  return <div key={target.key}>{optionButton}</div>
                })}
              </div>
            )}
          </div>
        )}
      </div>
      <p className="text-sm font-medium line-clamp-2">
        <a
          href={href}
          // The card is the drag source; a draggable link inside it would be dragged instead.
          draggable={moves ? false : undefined}
          className={isCompleted ? 'line-through text-gray-400 dark:text-gray-500' : 'text-gray-900 dark:text-gray-100'}
          onClick={(e) => {
            e.stopPropagation()
            if (isPlainLeftClick(e)) {
              e.preventDefault()
              onOpen()
            }
          }}
        >
          {item.title}
        </a>
      </p>
      {item.description && (
        <p className="text-xs line-clamp-1 mt-0.5 text-gray-500 dark:text-gray-400">{descriptionPreview(item.description)}</p>
      )}
      {(agentSession || isBlocked(item) || item.parent || (item.sub_item_summary && item.sub_item_summary.total > 0) || (item.repositories && item.repositories.length > 0) || item.label_details.length > 0) && (
        <div className="mt-1.5 flex items-center gap-1 flex-wrap">
          <AgentIndicator session={agentSession} />
          <BlockedBadge summary={item.blocker_summary} />
          <ParentChip parent={item.parent} isCompleted={isCompleted} namespaceSlug={namespaceSlug} />
          <SubItemRollup summary={item.sub_item_summary} isCompleted={isCompleted} />
          <RepoTags repositories={item.repositories} maxVisible={3} isCompleted={isCompleted} className="flex-wrap" />
          <LabelChips labels={item.label_details} maxVisible={3} isCompleted={isCompleted} />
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
