import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { X } from 'lucide-react'
import { useUpdateWorkItem } from '@/hooks/useWorkItems'
import { WorkItemBoard, type BoardMoves } from './WorkItemBoard'
import { useStartBlockedConfirm } from './StartBlockedConfirm'
import { TransitionWarningsBanner } from './TransitionWarningsBanner'
import type { AgentSession } from '@/api/agentSessions'
import type { WorkItem } from '@/api/workitems'
import type { WorkflowStatus, WorkflowTransition } from '@/api/workflows'
import { getLocalizedError } from '@/utils/apiError'
import { needsStartConfirm, statusCategory } from '@/utils/dependencies'
import {
  NO_PENDING_MOVES,
  dropMove,
  pendingTarget,
  pruneSettledMoves,
  settleMove,
  startMove,
  statusWithPending,
  type PendingMoves,
} from '@/utils/pendingMoves'
import { hasIncompleteSubItems, remainingSubItems } from '@/utils/subItems'
import { localTimeFormatter } from '@/utils/localTime'
import { formatTransitionWarning, transitionActionWarnings } from '@/utils/transitionWarnings'
import { statusBoardColumns, withHeldStatusColumns } from '@/utils/workItemBoard'
import { statusText } from '@/utils/workflowStatus'

interface BoardViewProps {
  projectKey: string
  items: WorkItem[]
  /** The project default workflow's statuses: a column each, and the moves the board offers. */
  statuses: WorkflowStatus[]
  /** Every status an item can hold; an item whose status is outside `statuses` gets a column named from these. Absent: `statuses`. */
  allStatuses?: WorkflowStatus[]
  transitionsMap?: Record<string, WorkflowTransition[]>
  onItemClick: (item: WorkItem) => void
  /** The detail page URL of an item: the card's title link and its middle click open it. */
  hrefFor: (item: WorkItem) => string
  readOnly?: boolean
  strikethroughCompleted?: boolean
  /** Agent sessions by work item ID; an item with one shows its status. */
  agentSessions?: ReadonlyMap<string, AgentSession>
}

/** A project's board: one column per workflow status, with drag and drop and a "Move to" menu. */
export function BoardView({ projectKey, items, statuses, allStatuses, transitionsMap, onItemClick, hrefFor, readOnly = false, strikethroughCompleted = true, agentSessions }: BoardViewProps) {
  const { t, i18n } = useTranslation()
  const updateMutation = useUpdateWorkItem(projectKey)
  const { confirm: confirmStartBlocked, dialog: startBlockedDialog } = useStartBlockedConfirm()
  const [transitionMessages, setTransitionMessages] = useState<string[]>([])
  // Moves still waiting for the API: the banner is cleared only when none is, so a second move keeps the first one's warning.
  const movesInFlight = useRef(0)
  // Where each moving card sits until its move is done and the items show it there; the API can hold a move for a minute while actions run.
  const [pending, setPending] = useState<PendingMoves>(NO_PENDING_MOVES)
  useEffect(() => {
    setPending((prev) => pruneSettledMoves(prev, items))
  }, [items, pending])

  const columns = useMemo(() => {
    const label = (s: WorkflowStatus) => statusText(t, s.name, s.display_name)
    // No columns until the workflow loads; then an item of a type on another workflow still has one.
    if (statuses.length === 0) return []
    return withHeldStatusColumns(statusBoardColumns(statuses, label), items, allStatuses ?? statuses, label)
  }, [statuses, allStatuses, items, t])

  /** Moves an item to `toStatus`, asking first when that starts a blocked item. Cancelling the confirm leaves the card where it was. */
  const moveItem = useCallback(
    async (item: WorkItem, toStatus: string) => {
      const from = statusCategory(statuses, item.status)
      const to = statusCategory(statuses, toStatus)
      if (needsStartConfirm({ blocker_summary: item.blocker_summary }, from, to) && !(await confirmStartBlocked({ projectKey, itemNumber: item.item_number }))) {
        return
      }
      if (movesInFlight.current === 0) setTransitionMessages([])
      movesInFlight.current++
      setPending((prev) => startMove(prev, item.id, toStatus))
      try {
        const data = await updateMutation.mutateAsync({ itemNumber: item.item_number, input: { status: toStatus } })
        setPending((prev) => settleMove(prev, item.id))
        const added = transitionActionWarnings(data.warnings).map((w) => formatTransitionWarning(w, t, localTimeFormatter(i18n.language), item.display_id))
        if (added.length > 0) setTransitionMessages((prev) => [...prev, ...added])
      } catch {
        // The card goes back at once; the red banner reads the mutation's error state.
        setPending((prev) => dropMove(prev, item.id))
      } finally {
        movesInFlight.current--
      }
    },
    [statuses, confirmStartBlocked, projectKey, updateMutation, t, i18n.language],
  )

  const moves = useMemo<BoardMoves<WorkItem> | undefined>(() => {
    if (readOnly) return undefined
    const allowedFrom = (item: WorkItem) => transitionsMap?.[item.status]?.map((tr) => tr.to_status) ?? []
    const isDone = (status: string) => statuses.find((s) => s.name === status)?.category === 'done'
    return {
      canDrop: (item, toKey) => {
        if (!transitionsMap) return false
        if (pendingTarget(pending, item) !== undefined) return false
        if (item.status === toKey) return false
        if (!allowedFrom(item).includes(toKey)) return false
        if (hasIncompleteSubItems(item.sub_item_summary) && isDone(toKey)) return false
        return true
      },
      targets: (item) => {
        if (pendingTarget(pending, item) !== undefined) return []
        const incompleteCount = remainingSubItems(item.sub_item_summary)
        return allowedFrom(item).map((toStatus) => {
          const ws = statuses.find((s) => s.name === toStatus)
          return {
            key: toStatus,
            label: statusText(t, toStatus, ws?.display_name),
            disabledReason: isDone(toStatus) && incompleteCount > 0 ? t('subItems.incompleteHint', { count: incompleteCount }) : undefined,
          }
        })
      },
      onMove: (item, toKey) => { void moveItem(item, toKey) },
    }
  }, [readOnly, transitionsMap, statuses, t, moveItem, pending])

  const banner = (
    <>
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
      <TransitionWarningsBanner messages={transitionMessages} onDismiss={() => setTransitionMessages([])} />
    </>
  )

  return (
    <WorkItemBoard
      items={items}
      columns={columns}
      columnOf={(item) => statusWithPending(pending, item)}
      isPending={(item) => pendingTarget(pending, item) !== undefined}
      hrefFor={hrefFor}
      onOpen={onItemClick}
      strikethroughCompleted={strikethroughCompleted}
      agentSessions={agentSessions}
      moves={moves}
      banner={banner}
    />
  )
}
