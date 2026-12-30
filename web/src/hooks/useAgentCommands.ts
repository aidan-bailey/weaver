// The slash commands of an agent's session, for the `/` picker of its box.
import { useCallback } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getAgentCommands } from '@/api/agentSessions'
import type { LoomCommand } from '@/api/loomTypes'
import { namespacedKey } from '@/utils/namespacedKey'

/** How long a list is kept before the next `/` reads it again. */
const COMMANDS_STALE_MS = 30_000

interface CommandsOf {
  /** Weaver's agent session id: an item's next session may have other commands. */
  sessionKey: string
  projectKey: string
  itemNumber: number
  namespace: string
}

const commandsQuery = ({ sessionKey, projectKey, itemNumber, namespace }: CommandsOf) => ({
  // Not under the session view's key, which is invalidated at each send.
  queryKey: namespacedKey(['agent-commands', projectKey, itemNumber, sessionKey], namespace),
  queryFn: ({ signal }: { signal: AbortSignal }) => getAgentCommands(projectKey, itemNumber, namespace, signal),
  staleTime: COMMANDS_STALE_MS,
  retry: false,
})

export interface AgentCommands {
  /** Undefined until loom has answered, and where it has no list: an older loom, or a session that can't say now. */
  commands: LoomCommand[] | undefined
  /** Reads the list, unless a fresh one is held; the same function while the session is the same. */
  load: () => void
}

/** The session's commands, read only when asked for: most messages are none. */
export function useAgentCommands({ sessionKey, projectKey, itemNumber, namespace }: CommandsOf): AgentCommands {
  const qc = useQueryClient()
  const { data, isError } = useQuery({ ...commandsQuery({ sessionKey, projectKey, itemNumber, namespace }), enabled: false })
  const load = useCallback(
    () => void qc.prefetchQuery(commandsQuery({ sessionKey, projectKey, itemNumber, namespace })),
    [qc, sessionKey, projectKey, itemNumber, namespace],
  )
  return { commands: isError ? undefined : (data?.commands ?? undefined), load }
}
