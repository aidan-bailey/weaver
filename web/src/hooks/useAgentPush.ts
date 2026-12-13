import { useCallback } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { pushAgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { pushOutcome, type PushOutcome, type PushState } from '@/utils/agentPush'
import { agentSessionQueryKey } from '@/utils/agentSession'
import { useAgentActions } from './useAgentActions'

export interface AgentPush {
  /** The push state of the agent with this key; idle for none and for one that never pushed. */
  stateOf(itemKey: string | null): PushState
  /**
   * Pushes the item's session branch to origin. The promise resolves when the request settles and its outcome is
   * stored, never rejects; a call for an agent already pushing returns that push's promise.
   */
  push(item: DockItem, itemKey: string): Promise<void>
}

/** The page's push state, one entry per agent: `useAgentActions` holds it, and this is the push request on top. Mount it once, high on the page. */
export function useAgentPush(): AgentPush {
  const qc = useQueryClient()
  const { activeNamespace } = useNamespaceContext()
  const { stateOf, run } = useAgentActions<PushOutcome>()

  const push = useCallback(
    (item: DockItem, itemKey: string): Promise<void> => {
      const ns = paneNamespace(item.namespace, activeNamespace?.slug)
      return run(itemKey, async (): Promise<PushOutcome> => {
        try {
          const pushed = await pushAgentSession(item.projectKey, item.itemNumber, ns)
          // The push has answered; the session's notices changed, so re-read it without making the caller wait.
          void qc.invalidateQueries({ queryKey: agentSessionQueryKey(item.projectKey, item.itemNumber, ns) }).catch(() => undefined)
          return pushOutcome(pushed)
        } catch (error) {
          return { kind: 'failed', error }
        }
      })
    },
    [qc, activeNamespace?.slug, run],
  )

  return { stateOf, push }
}
