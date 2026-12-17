import { useCallback, useEffect, useRef, useState, type JSX } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { getWorkItem, updateWorkItem } from '@/api/workitems'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { atMost, REFETCH_HOLD_MS, type GraphMoveError } from '@/hooks/useGraphItemMove'
import { membersQueryKey } from '@/hooks/useProjects'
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
  /**
   * Assigns the node to `userId`. It reads who holds the item now first, since the graph's rows can
   * be stale: someone else's item asks before it is taken (`nameOf` names them), and a Cancel or a
   * dismiss saves nothing. Resolves when it settles or is cancelled; never rejects. A node already
   * asking or saving is ignored.
   */
  assign: (node: GraphNode, userId: string, nameOf: (assigneeId: string) => string) => Promise<void>
  /** The take-over question; render once. */
  dialog: JSX.Element | null
}

/** How long a card says "Assigned to you" after its item is assigned. */
const ASSIGNED_SHOWN_MS = 2000

/** The take-over question on screen: the item and whom it is taken from. */
interface TakeOver {
  displayId: string
  name: string
}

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
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const [pending, setPending] = useState<ReadonlySet<string>>(() => new Set())
  const [assigned, setAssigned] = useState<ReadonlySet<string>>(() => new Set())
  const [error, setError] = useState<GraphMoveError | undefined>(undefined)
  const [question, setQuestion] = useState<TakeOver | null>(null)
  const answerRef = useRef<((ok: boolean) => void) | null>(null)
  // The nodes asking or saving, for the guard in `assign`, which must see one started this tick.
  const savingIds = useRef(new Set<string>())
  const timers = useRef(new Map<string, ReturnType<typeof setTimeout>>())
  // A save that settles after the view is gone must not start a timer nobody clears.
  const mounted = useRef(true)

  useEffect(() => {
    mounted.current = true
    const live = timers.current
    return () => {
      mounted.current = false
      for (const timer of live.values()) clearTimeout(timer)
      // A view that goes away mid-question gets a Cancel.
      answerRef.current?.(false)
    }
  }, [])

  const ask = useCallback((q: TakeOver) => {
    answerRef.current?.(false)
    setQuestion(q)
    return new Promise<boolean>((resolve) => {
      answerRef.current = resolve
    })
  }, [])

  const answer = useCallback((ok: boolean) => {
    answerRef.current?.(ok)
    answerRef.current = null
    setQuestion(null)
  }, [])

  const nsOf = useCallback(
    (node: GraphNode) => paneNamespace(node.namespaceSlug, activeNamespace?.slug),
    [activeNamespace?.slug],
  )

  // Waited for, as a move's refetch is: the button stays pending until the graph holds the new
  // assignee, so it never offers itself again in between.
  const refresh = useCallback(
    (node: GraphNode) => atMost(invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, nsOf(node)), REFETCH_HOLD_MS),
    [qc, nsOf],
  )

  const { mutateAsync } = useMutation({
    mutationFn: ({ node, userId }: AssignVars) =>
      updateWorkItem(node.projectKey, node.itemNumber, { assignee_id: userId }, nsOf(node)),
    onSuccess: (_data, { node }) => refresh(node),
    onError: (_err, { node }) => {
      // A refusal can mean the card's picture is stale (the item's holder, the user's membership), so the card
      // is read again from the lists and the members it is drawn from, or it keeps offering an Assign that fails.
      const ns = nsOf(node)
      void invalidateWorkItemQueries(qc, node.projectKey, node.itemNumber, ns)
      void qc.invalidateQueries({ queryKey: membersQueryKey(node.projectKey, ns) })
    },
  })

  const showAssigned = useCallback((id: string) => {
    if (!mounted.current) return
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
    async (node: GraphNode, userId: string, nameOf: (assigneeId: string) => string): Promise<void> => {
      if (savingIds.current.has(node.id)) return
      // Claimed through the question too, so a second click while it is open is ignored.
      savingIds.current.add(node.id)
      setError(undefined)
      const busy = (on: boolean) => setPending((prev) => (on ? new Set(prev).add(node.id) : without(prev, node.id)))
      busy(true)
      try {
        // Who holds it now, not who held it when the graph loaded, decides whether to ask.
        const holder = (await getWorkItem(node.projectKey, node.itemNumber, nsOf(node))).assignee_id ?? null
        if (holder === userId) {
          // Taken by the user elsewhere meanwhile: nothing to save; the graph catches up.
          await refresh(node)
        } else {
          if (holder !== null) {
            busy(false)
            if (!(await ask({ displayId: node.displayId, name: nameOf(holder) }))) return
            busy(true)
          }
          await mutateAsync({ node, userId })
        }
        showAssigned(node.id)
      } catch (err) {
        setError({ displayId: node.displayId, cause: err })
      } finally {
        savingIds.current.delete(node.id)
        setPending((prev) => without(prev, node.id))
      }
    },
    [ask, mutateAsync, nsOf, refresh, showAssigned],
  )

  const dismissError = useCallback(() => setError(undefined), [])

  const dialog = question ? (
    <Modal open onClose={() => answer(false)} title={t('workitems.graph.card.takeOverTitle', { name: question.name })}>
      <p className="text-sm text-gray-600 dark:text-gray-300" data-testid="graph-take-over-confirm">
        {t('workitems.graph.card.takeOverBody', { id: question.displayId, name: question.name })}
      </p>
      <div className="mt-4 flex justify-end gap-3">
        <Button variant="secondary" onClick={() => answer(false)}>
          {t('common.cancel')}
        </Button>
        <Button onClick={() => answer(true)}>{t('workitems.graph.card.assignToMe')}</Button>
      </div>
    </Modal>
  ) : null

  return { pending, assigned, error, dismissError, assign, dialog }
}
