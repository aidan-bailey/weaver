import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  assistantAgentsAdminApi,
  type AssistantAgentCreate,
  type AssistantAgentDetail,
  type AssistantAgentPatch,
} from '@/api/assistantAgents'
import { ASSISTANT_TABS_KEY } from '@/hooks/useAssistant'
import { isClientError } from '@/utils/apiError'

/** Root of the admin page's queries: the list, one agent, and the options. */
export const ASSISTANT_AGENT_ADMIN_KEY = ['admin', 'assistant-agents'] as const

const LIST_KEY = [...ASSISTANT_AGENT_ADMIN_KEY, 'list'] as const
const OPTIONS_KEY = [...ASSISTANT_AGENT_ADMIN_KEY, 'options'] as const

function agentKey(key: string) {
  return [...ASSISTANT_AGENT_ADMIN_KEY, 'agent', key] as const
}

/** The dock's list of agents a chat can talk to (useAssistant's ASSISTANT_AGENTS_KEY, ADEVT-916). */
const DOCK_AGENTS_KEY = ['assistant', 'agents'] as const

/** A 4xx answer won't change on a retry (an unknown key, a non-admin). */
function retryUnlessClientError(count: number, err: unknown): boolean {
  return !isClientError(err) && count < 1
}

export function useAdminAssistantAgents() {
  return useQuery({ queryKey: LIST_KEY, queryFn: assistantAgentsAdminApi.list, retry: retryUnlessClientError })
}

export function useAdminAssistantAgent(key: string | undefined) {
  return useQuery({
    queryKey: agentKey(key ?? ''),
    queryFn: () => assistantAgentsAdminApi.get(key!),
    enabled: !!key,
    retry: retryUnlessClientError,
  })
}

/** The tool sets, rules, icons and size limit code offers; they change only with a release. */
export function useAssistantAgentOptions() {
  return useQuery({
    queryKey: OPTIONS_KEY,
    queryFn: assistantAgentsAdminApi.options,
    staleTime: Infinity,
    retry: retryUnlessClientError,
  })
}

/**
 * What an agent change refreshes: the admin list, and the dock's agents and tabs, which show an
 * agent's name and icon (and lose a deleted agent's chats).
 */
function invalidateAfterChange(qc: QueryClient) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: LIST_KEY }),
    qc.invalidateQueries({ queryKey: DOCK_AGENTS_KEY }),
    qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY }),
  ])
}

export function useCreateAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: AssistantAgentCreate) => assistantAgentsAdminApi.create(body),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => invalidateAfterChange(qc),
  })
}

export function useUpdateAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, patch }: { key: string; patch: AssistantAgentPatch }) => assistantAgentsAdminApi.update(key, patch),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => invalidateAfterChange(qc),
  })
}

export function useResetAssistantAgentInstructions() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (key: string) => assistantAgentsAdminApi.resetInstructions(key),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => invalidateAfterChange(qc),
  })
}

/** Deletes an agent. Its own query is left alone: the page leaves it, and a refetch would 404 under it. */
export function useDeleteAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (key: string) => assistantAgentsAdminApi.remove(key),
    onSettled: () => invalidateAfterChange(qc),
  })
}
