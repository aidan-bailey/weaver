import { useSyncExternalStore } from 'react'
import { agentLiveKey, createAgentLiveRegistry, type AgentLiveState } from '@/utils/agentLive'

/**
 * The tab's one registry of item agent streams. It sits apart from `useAgentSession.ts`, which reads
 * it, so the import graph has no cycle.
 */
export const agentLive = createAgentLiveRegistry()

/** useAgentLiveState reads what the item's stream told the page: whether Weaver's feed is connected to loom's stream, and a count of transcript changes. */
export function useAgentLiveState(projectKey: string, itemNumber: number, namespace?: string) {
  const key = agentLiveKey(projectKey, itemNumber, namespace)
  return useSyncExternalStore(agentLive.subscribe, (): AgentLiveState => agentLive.get(key))
}
