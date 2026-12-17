import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  assistantAgentsAdminApi,
  type AssistantAgentCreate,
  type AssistantAgentDetail,
  type AssistantAgentPatch,
} from '@/api/assistantAgents'
import { ASSISTANT_AGENTS_KEY, ASSISTANT_TABS_KEY } from '@/hooks/useAssistant'
import { isClientError } from '@/utils/apiError'

/** Root of the admin page's queries: the list, one agent, and the options. */
export const ASSISTANT_AGENT_ADMIN_KEY = ['admin', 'assistant-agents'] as const

const LIST_KEY = [...ASSISTANT_AGENT_ADMIN_KEY, 'list'] as const
const OPTIONS_KEY = [...ASSISTANT_AGENT_ADMIN_KEY, 'options'] as const

function agentKey(key: string) {
  return [...ASSISTANT_AGENT_ADMIN_KEY, 'agent', key] as const
}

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
 * agent's name and icon (and lose a deleted agent's chats). It starts the refetches and returns
 * nothing: a mutation's onSettled that returned them would keep `mutateAsync` pending, and Save
 * disabled, until the list, the dock's agents and the tabs had all answered.
 */
function invalidateAfterChange(qc: QueryClient) {
  void qc.invalidateQueries({ queryKey: LIST_KEY })
  void qc.invalidateQueries({ queryKey: ASSISTANT_AGENTS_KEY }) // the dock's list of agents
  void qc.invalidateQueries({ queryKey: ASSISTANT_TABS_KEY })
}

export function useCreateAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: AssistantAgentCreate) => assistantAgentsAdminApi.create(body),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => {
      invalidateAfterChange(qc)
    },
  })
}

export function useUpdateAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ key, patch }: { key: string; patch: AssistantAgentPatch }) => assistantAgentsAdminApi.update(key, patch),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => {
      invalidateAfterChange(qc)
    },
  })
}

export function useResetAssistantAgentInstructions() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (key: string) => assistantAgentsAdminApi.resetInstructions(key),
    onSuccess: (agent: AssistantAgentDetail) => qc.setQueryData(agentKey(agent.key), agent),
    onSettled: () => {
      invalidateAfterChange(qc)
    },
  })
}

/** Deletes an agent. Its own query is left alone: the page leaves it, and a refetch would 404 under it. */
export function useDeleteAssistantAgent() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (key: string) => assistantAgentsAdminApi.remove(key),
    // The deleted agent's own query goes too, or browser Back within gcTime shows its old editor until
    // the refetch answers 404. It goes after the invalidations start, with nothing awaited, so the
    // caller's navigation follows at once: the page still observes the query here, and a render in
    // between would ask for the agent again.
    onSettled: (_data, err, key) => {
      invalidateAfterChange(qc)
      if (!err) qc.removeQueries({ queryKey: agentKey(key) })
    },
  })
}
