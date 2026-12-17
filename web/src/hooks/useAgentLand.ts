import { useCallback } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { landAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { landOutcome, type LandOutcome, type LandState } from '@/utils/agentLand'
import { agentSessionQueryKey } from '@/utils/agentSession'
import { useAgentActions } from './useAgentActions'

export interface AgentLand {
  /** The land state of the agent with this key; idle for none and for one that never landed. */
  stateOf(itemKey: string | null): LandState
  /**
   * Lands the item's change at the reviewed head (null: none sent). The promise resolves when the request settles
   * and its outcome is stored, never rejects; a call for an agent already landing returns that land's promise.
   */
  land(item: DockItem, itemKey: string, head: string | null): Promise<void>
}

/** The page's land state, one entry per agent: `useAgentActions` holds it, and this is the land request on top. Mount it once, high on the page. */
export function useAgentLand(): AgentLand {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const { stateOf, run } = useAgentActions<LandOutcome>()

  const land = useCallback(
    (item: DockItem, itemKey: string, head: string | null): Promise<void> => {
      const ns = paneNamespace(item.namespace, activeNamespace?.slug)
      return run(itemKey, async (): Promise<LandOutcome> => {
        let landed
        try {
          landed = await landAgentSession(item.projectKey, item.itemNumber, head, ns)
        } catch (error) {
          if (isAxiosError(error) && error.response?.status === 409) {
            // Loom refused: the change may have moved since it was reviewed, so show it as it is now.
            void qc.refetchQueries({ queryKey: agentDiffQueryKey(item.projectKey, item.itemNumber, ns), exact: true }).catch(() => undefined)
          }
          return { kind: 'failed', error }
        }
        // The request has answered; what follows only refreshes what the page shows, so the caller does not wait for it.
        void qc.invalidateQueries({ queryKey: agentSessionQueryKey(item.projectKey, item.itemNumber, ns) }).catch(() => undefined)
        return landOutcome(landed)
      })
    },
    [qc, activeNamespace?.slug, run],
  )

  return { stateOf, land }
}
