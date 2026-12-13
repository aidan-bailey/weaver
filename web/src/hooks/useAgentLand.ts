import { useCallback, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { landAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { NO_LAND, landOutcome, landSettled, landStarted, type LandState } from '@/utils/agentLand'
import { agentSessionQueryKey } from '@/utils/agentSession'

export interface AgentLand {
  /** The land state of the agent with this key; idle for none and for one that never landed. */
  stateOf(itemKey: string | null): LandState
  /** Lands the item's change at the reviewed head (null: none sent). Returns when it settles, never throws; a land already running does nothing. */
  land(item: DockItem, itemKey: string, head: string | null): Promise<void>
}

/**
 * The page's land state, one entry per agent. It is not a `useMutation`: several agents can land at once, and
 * the state must outlive every component under the page (a tab, a dialog or the pane switching to another
 * agent unmounts its observers, and a mutation's result goes with them). Mount it once, high on the page.
 */
export function useAgentLand(): AgentLand {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const [states, setStates] = useState<Record<string, LandState>>({})
  // The agents whose land is in flight, read synchronously so a second click before the next render does nothing.
  const inFlight = useRef(new Set<string>())

  const stateOf = useCallback((itemKey: string | null): LandState => (itemKey === null ? NO_LAND : (states[itemKey] ?? NO_LAND)), [states])

  const land = useCallback(
    async (item: DockItem, itemKey: string, head: string | null): Promise<void> => {
      if (inFlight.current.has(itemKey)) return
      inFlight.current.add(itemKey)
      setStates((prev) => landStarted(prev, itemKey))
      const ns = paneNamespace(item.namespace, activeNamespace?.slug)
      try {
        let landed
        try {
          landed = await landAgentSession(item.projectKey, item.itemNumber, head, ns)
        } catch (error) {
          setStates((prev) => landSettled(prev, itemKey, { kind: 'failed', error }))
          // Settled: the button is enabled again, so a click during the refetch below must not be dropped.
          inFlight.current.delete(itemKey)
          // Loom refused: the change may have moved since it was reviewed, so show it as it is now.
          if (isAxiosError(error) && error.response?.status === 409) {
            await qc.refetchQueries({ queryKey: agentDiffQueryKey(item.projectKey, item.itemNumber, ns), exact: true }).catch(() => undefined)
          }
          return
        }
        setStates((prev) => landSettled(prev, itemKey, landOutcome(landed)))
        inFlight.current.delete(itemKey)
        await qc.invalidateQueries({ queryKey: agentSessionQueryKey(item.projectKey, item.itemNumber, ns) }).catch(() => undefined)
      } finally {
        // A safety net: both paths above have released the guard already.
        inFlight.current.delete(itemKey)
      }
    },
    [qc, activeNamespace?.slug],
  )

  return { stateOf, land }
}
