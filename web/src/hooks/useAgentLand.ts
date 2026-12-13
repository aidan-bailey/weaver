import { useCallback, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { landAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { NO_LAND, landOutcome, landSettled, landStarted, type LandOutcome, type LandState } from '@/utils/agentLand'
import { agentSessionQueryKey } from '@/utils/agentSession'

export interface AgentLand {
  /** The land state of the agent with this key; idle for none and for one that never landed. */
  stateOf(itemKey: string | null): LandState
  /**
   * Lands the item's change at the reviewed head (null: none sent). The promise resolves when the request settles
   * and its outcome is stored, never rejects; a call for an agent already landing returns that land's promise.
   */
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
  // The lands in flight by agent, read synchronously so a second click before the next render joins the first
  // land (and the dialog it came from closes with it) instead of starting another.
  const inFlight = useRef(new Map<string, Promise<void>>())

  const stateOf = useCallback((itemKey: string | null): LandState => (itemKey === null ? NO_LAND : (states[itemKey] ?? NO_LAND)), [states])

  const land = useCallback(
    (item: DockItem, itemKey: string, head: string | null): Promise<void> => {
      const running = inFlight.current.get(itemKey)
      if (running) return running
      setStates((prev) => landStarted(prev, itemKey))
      const ns = paneNamespace(item.namespace, activeNamespace?.slug)
      const settle = async (): Promise<void> => {
        let outcome: LandOutcome
        let refused = false
        let answered = false
        try {
          const landed = await landAgentSession(item.projectKey, item.itemNumber, head, ns)
          answered = true
          outcome = landOutcome(landed)
        } catch (error) {
          outcome = { kind: 'failed', error }
          refused = isAxiosError(error) && error.response?.status === 409
        }
        setStates((prev) => landSettled(prev, itemKey, outcome))
        // The request has settled; what follows only refreshes what the page shows, so the caller does not wait for it.
        if (refused) {
          // Loom refused: the change may have moved since it was reviewed, so show it as it is now.
          void qc.refetchQueries({ queryKey: agentDiffQueryKey(item.projectKey, item.itemNumber, ns), exact: true }).catch(() => undefined)
        } else if (answered) {
          void qc.invalidateQueries({ queryKey: agentSessionQueryKey(item.projectKey, item.itemNumber, ns) }).catch(() => undefined)
        }
      }
      // Released only if the entry is still this land's: `finally` runs before the promise resolves, so a caller that
      // resumes finds the agent idle.
      const promise: Promise<void> = settle().finally(() => {
        if (inFlight.current.get(itemKey) === promise) inFlight.current.delete(itemKey)
      })
      inFlight.current.set(itemKey, promise)
      return promise
    },
    [qc, activeNamespace?.slug],
  )

  return { stateOf, land }
}
