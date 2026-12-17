import { useCallback } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { pushAgentSession, type AgentSessionView } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { agentDiffQueryKey } from '@/utils/agentChanges'
import { paneNamespace, type DockItem } from '@/utils/agentDock'
import { branchFacts, pushOutcome, pushSeen, type PushOutcome, type PushState } from '@/utils/agentPush'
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
      const rereadDiff = () => {
        // Loom commits what the worktree holds before it pushes, so a push that was refused or never confirmed may still
        // have moved the branch's head: read the change again, or a Land would send the head reviewed before it.
        void qc.refetchQueries({ queryKey: agentDiffQueryKey(item.projectKey, item.itemNumber, ns), exact: true }).catch(() => undefined)
      }
      // A failure records loom's push state as the page holds it then, so its alert goes once that state moves on.
      const seenNow = () => {
        const loom = qc.getQueryData<AgentSessionView | null>(agentSessionQueryKey(item.projectKey, item.itemNumber, ns))?.loom
        return pushSeen(loom ? branchFacts(loom) : null)
      }
      return run(itemKey, async (): Promise<PushOutcome> => {
        let pushed
        try {
          pushed = await pushAgentSession(item.projectKey, item.itemNumber, ns)
        } catch (error) {
          rereadDiff()
          return { kind: 'failed', error, seen: seenNow() }
        }
        // The push has answered; the session's notices changed, so re-read it without making the caller wait.
        void qc.invalidateQueries({ queryKey: agentSessionQueryKey(item.projectKey, item.itemNumber, ns) }).catch(() => undefined)
        rereadDiff()
        return pushOutcome(pushed, seenNow())
      })
    },
    [qc, activeNamespace?.slug, run],
  )

  return { stateOf, push }
}
