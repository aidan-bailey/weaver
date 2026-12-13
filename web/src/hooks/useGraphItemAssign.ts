import { useCallback, useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { updateWorkItem } from '@/api/workitems'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { atMost, REFETCH_HOLD_MS, type GraphMoveError } from '@/hooks/useGraphItemMove'
import { invalidateWorkItemQueries } from '@/hooks/useWorkItems'
import { paneNamespace } from '@/utils/agentDock'
import type { GraphNode } from '@/utils/workItemGraph'

export interface GraphItemAssign {
  /** Node ids whose assignment is saving; held until the graph has refetched, for at most REFETCH_HOLD_MS. */
  pending: ReadonlySet<string>
  /** Node ids assigned in the last ASSIGNED_SHOWN_MS: their card shows "Assigned to you". */
  assigned: ReadonlySet<string>
  /** The last failed assignment's error and item display ID, until dismissed or the next assignment starts. */
  error: GraphMoveError | undefined
  dismissError: () => void
  /** Assigns the node to `userId`. Resolves when it settles; never rejects. A node already pending is ignored. */
  assign: (node: GraphNode, userId: string) => Promise<void>
}

/** How long a card says "Assigned to you" after its item is assigned. */
const ASSIGNED_SHOWN_MS = 2000

interface AssignVars {
  node: GraphNode
  userId: string
}

/** `set` without `id`; the same set when it doesn't hold it. */
function without(set: ReadonlySet<string>, id: string): ReadonlySet<string> {
  if (!set.has(id)) return set
  const next = new Set(set)
  next.delete(id)
  return next
}

/**
 * Assigns graph nodes to the current user from their cards. It lives in the view, as
 * `useGraphItemMove` does, so a save outlives its card. A node can belong to a namespace other than
 * the active one (the All-namespaces level), so the request and its invalidation carry the node's
 * namespace through `paneNamespace`.
 */
export function useGraphItemAssign(): GraphItemAssign {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const [pending, setPending] = useState<ReadonlySet<string>>(() => new Set())
  const [assigned, setAssigned] = useState<ReadonlySet<string>>(() => new Set())
  const [error, setError] = useState<GraphMoveError | undefined>(undefined)
  // Mirrors `pending` for the guard in `assign`, which must see a save started this tick.
  const savingIds = useRef(new Set<string>())
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>())

  useEffect(() => {
    const live = timers.current
    return () => {
      for (const timer of live.values()) clearTimeout(timer)
    }
  }, [])

  const nsOf = useCallback(
    (node: GraphNode) => paneNamespace(node.namespaceSlug, activeNamespace?.slug),
    [activeNamespace?.slug],
  )

  const { mutateAsync } = useMutation({
    mutationFn: ({ node, userId }: AssignVars) =>
      updateWorkItem(node.projectKey, node.itemNumber, { assignee_id: userId }, nsOf(node)),
    // Returned, as a move's is: the button stays pending until the graph holds the new assignee,
    // so it never offers itself again in between.
    onSuccess: (_data, { node }) =>
      atMost(invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, nsOf(node)), REFETCH_HOLD_MS),
    onError: (_err, { node }) => {
      void invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, nsOf(node), { itemOnly: true })
    },
  })

  const showAssigned = useCallback((id: string) => {
    clearTimeout(timers.current.get(id))
    setAssigned((prev) => new Set(prev).add(id))
    timers.current.set(
      id,
      setTimeout(() => {
        timers.current.delete(id)
        setAssigned((prev) => without(prev, id))
      }, ASSIGNED_SHOWN_MS),
    )
  }, [])

  const assign = useCallback(
    async (node: GraphNode, userId: string): Promise<void> => {
      if (savingIds.current.has(node.id)) return
      savingIds.current.add(node.id)
      setError(undefined)
      setPending((prev) => new Set(prev).add(node.id))
      try {
        await mutateAsync({ node, userId })
        showAssigned(node.id)
      } catch (err) {
        setError({ displayId: node.displayId, cause: err })
      } finally {
        savingIds.current.delete(node.id)
        setPending((prev) => without(prev, node.id))
      }
    },
    [mutateAsync, showAssigned],
  )

  const dismissError = useCallback(() => setError(undefined), [])

  return { pending, assigned, error, dismissError, assign }
}
