import { useCallback, useRef, useState, type JSX } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { updateWorkItem } from '@/api/workitems'
import { useStartBlockedConfirm } from '@/components/workitems/StartBlockedConfirm'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { invalidateWorkItemQueries } from '@/hooks/useWorkItems'
import { paneNamespace } from '@/utils/agentDock'
import { localTimeFormatter } from '@/utils/localTime'
import { formatTransitionWarning, transitionActionWarnings } from '@/utils/transitionWarnings'
import type { GraphNode } from '@/utils/workItemGraph'
import { moveNeedsStartConfirm, type CardMove } from '@/utils/workItemGraphActions'

export interface GraphMoveError {
  displayId: string
  cause: unknown
}

export interface GraphItemMove {
  /** The status a node is moving to, by node id. */
  pending: ReadonlyMap<string, string>
  /** Transition-action warnings of finished moves, formatted; cleared when a move starts with none in flight. */
  warnings: string[]
  dismissWarnings: () => void
  /** The last failed move's error and its item's display ID, until dismissed or the next move starts. */
  error: GraphMoveError | undefined
  dismissError: () => void
  /** Asks the start-blocked confirm when it applies, then saves. Resolves when the move settles or is cancelled; never rejects. */
  move: (node: GraphNode, to: CardMove) => Promise<void>
  /** The start-blocked dialog; render once. */
  dialog: JSX.Element | null
}

/** The longest a saved move stays pending while the graph refetches. */
export const REFETCH_HOLD_MS = 10_000

/** Resolves when `promise` settles or after `ms`, whichever comes first. */
export function atMost(promise: Promise<void>, ms: number): Promise<void> {
  return Promise.race([promise, new Promise<void>((resolve) => setTimeout(resolve, ms))])
}

interface MoveVars {
  node: GraphNode
  to: CardMove
}

/**
 * Moves graph nodes to another status. A node can belong to a namespace other
 * than the active one (the All-namespaces level), so every request, confirm and
 * invalidation carries the node's namespace through `paneNamespace`.
 */
export function useGraphItemMove(): GraphItemMove {
  const { t, i18n } = useTranslation()
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const { confirm, dialog } = useStartBlockedConfirm()
  const [pending, setPending] = useState<ReadonlyMap<string, string>>(() => new Map())
  const [warnings, setWarnings] = useState<string[]>([])
  const [error, setError] = useState<GraphMoveError | undefined>(undefined)
  // Mirrors `pending` for the guard in `move`, which must see a move started this tick.
  const movingIds = useRef(new Set<string>())
  const movesInFlight = useRef(0)

  const nsOf = useCallback(
    (node: GraphNode) => paneNamespace(node.namespaceSlug, activeNamespace?.slug),
    [activeNamespace?.slug],
  )

  const mutation = useMutation({
    mutationFn: ({ node, to }: MoveVars) => updateWorkItem(node.projectKey, node.itemNumber, { status: to.status }, nsOf(node)),
    // Returned, so `mutateAsync` resolves (and the node stays pending) until the graph has refetched
    // with the new status: until then the card would offer the old status's moves again. A failed
    // refetch resolves too, and a hung one is waited for no longer than `REFETCH_HOLD_MS`.
    onSuccess: (_data, { node }) =>
      atMost(invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, nsOf(node)), REFETCH_HOLD_MS),
    onError: (_err, { node }) => {
      void invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, nsOf(node), { itemOnly: true })
    },
  })
  const { mutateAsync } = mutation

  const move = useCallback(
    async (node: GraphNode, to: CardMove): Promise<void> => {
      if (movingIds.current.has(node.id)) return
      // The id stays claimed through the question, so a second click on the card is ignored.
      movingIds.current.add(node.id)
      if (moveNeedsStartConfirm(node, to)) {
        const ok = await confirm({ projectKey: node.projectKey, itemNumber: node.itemNumber, namespace: nsOf(node) })
        if (!ok) {
          movingIds.current.delete(node.id)
          return
        }
      }
      if (movesInFlight.current === 0) setWarnings([])
      setError(undefined)
      movesInFlight.current++
      setPending((prev) => new Map(prev).set(node.id, to.status))
      try {
        const data = await mutateAsync({ node, to })
        const added = transitionActionWarnings(data.warnings).map((w) => formatTransitionWarning(w, t, localTimeFormatter(i18n.language), node.displayId))
        if (added.length > 0) setWarnings((prev) => [...prev, ...added])
      } catch (err) {
        setError({ displayId: node.displayId, cause: err })
      } finally {
        movesInFlight.current--
        movingIds.current.delete(node.id)
        setPending((prev) => {
          const next = new Map(prev)
          next.delete(node.id)
          return next
        })
      }
    },
    [confirm, mutateAsync, nsOf, t, i18n.language],
  )

  const dismissWarnings = useCallback(() => setWarnings([]), [])
  const dismissError = useCallback(() => setError(undefined), [])

  return { pending, warnings, dismissWarnings, error, dismissError, move, dialog }
}
