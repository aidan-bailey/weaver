import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { agentEnvApi } from '@/api/agentEnv'
import type { AgentEnvInput, AgentEnvPatch, AgentEnvScopeRef } from '@/api/agentEnvTypes'

/** Root of every agent environment query key. */
export const AGENT_ENV_KEY = ['agent-env'] as const

function scopeKey(ref: AgentEnvScopeRef): unknown[] {
  switch (ref.scope) {
    case 'namespace':
      return [...AGENT_ENV_KEY, 'namespace', ref.namespace]
    case 'repository':
      return [...AGENT_ENV_KEY, 'repository', ref.namespace, ref.repositoryId]
    case 'project':
      return [...AGENT_ENV_KEY, 'project', ref.namespace ?? '', ref.projectKey]
  }
}

function defaultsKey(slug: string, repositoryId: string): unknown[] {
  return [...AGENT_ENV_KEY, 'defaults', slug, repositoryId]
}

/** The variables one owner defines. */
export function useAgentEnv(ref: AgentEnvScopeRef) {
  return useQuery({
    queryKey: scopeKey(ref),
    queryFn: () => agentEnvApi.list(ref),
  })
}

/**
 * A variable write changes more than its own list: the candidates and "overridden" flags of the
 * repositories below it. So it refreshes every agent env query. The variables a start offers are
 * launch options, under the agent session's query key, which this leaves alone: the Start dialog
 * fetches them afresh each time it opens.
 */
function useInvalidateAgentEnv() {
  const qc = useQueryClient()
  return () => qc.invalidateQueries({ queryKey: AGENT_ENV_KEY })
}

export function useCreateAgentEnv(ref: AgentEnvScopeRef) {
  const invalidate = useInvalidateAgentEnv()
  return useMutation({
    mutationFn: (input: AgentEnvInput) => agentEnvApi.create(ref, input),
    onSuccess: invalidate,
  })
}

export function useUpdateAgentEnv(ref: AgentEnvScopeRef) {
  const invalidate = useInvalidateAgentEnv()
  return useMutation({
    mutationFn: ({ name, patch }: { name: string; patch: AgentEnvPatch }) => agentEnvApi.update(ref, name, patch),
    onSuccess: invalidate,
  })
}

export function useDeleteAgentEnv(ref: AgentEnvScopeRef) {
  const invalidate = useInvalidateAgentEnv()
  return useMutation({
    mutationFn: (name: string) => agentEnvApi.remove(ref, name),
    onSuccess: invalidate,
  })
}

/** A repository's default names, and the candidates they are picked from. */
export function useAgentEnvDefaults(slug: string, repositoryId: string) {
  return useQuery({
    queryKey: defaultsKey(slug, repositoryId),
    queryFn: () => agentEnvApi.defaults(slug, repositoryId),
  })
}

export function useSetAgentEnvDefaults(slug: string, repositoryId: string) {
  const invalidate = useInvalidateAgentEnv()
  return useMutation({
    mutationFn: (names: string[]) => agentEnvApi.setDefaults(slug, repositoryId, names),
    onSuccess: invalidate,
  })
}
