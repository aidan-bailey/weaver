import { api, nsPrefix } from './client'
import type { AgentEnvDefaults, AgentEnvInput, AgentEnvPatch, AgentEnvScopeRef, AgentEnvVar } from './agentEnvTypes'

interface DataResponse<T> {
  data: T
}

/** The collection route of an owner. */
function collectionPath(ref: AgentEnvScopeRef): string {
  switch (ref.scope) {
    case 'namespace':
      return `/namespaces/${ref.namespace}/agent-env`
    case 'repository':
      return `/namespaces/${ref.namespace}/repositories/${ref.repositoryId}/agent-env`
    case 'project':
      return `${nsPrefix(ref.namespace)}/projects/${ref.projectKey}/agent-env`
  }
}

function defaultsPath(slug: string, repositoryId: string): string {
  return `/namespaces/${slug}/repositories/${repositoryId}/agent-env-defaults`
}

export const agentEnvApi = {
  async list(ref: AgentEnvScopeRef): Promise<AgentEnvVar[]> {
    const res = await api.get<DataResponse<AgentEnvVar[]>>(collectionPath(ref))
    return res.data.data
  },

  async create(ref: AgentEnvScopeRef, input: AgentEnvInput): Promise<AgentEnvVar> {
    const res = await api.post<DataResponse<AgentEnvVar>>(collectionPath(ref), input)
    return res.data.data
  },

  async update(ref: AgentEnvScopeRef, name: string, patch: AgentEnvPatch): Promise<AgentEnvVar> {
    const res = await api.patch<DataResponse<AgentEnvVar>>(`${collectionPath(ref)}/${encodeURIComponent(name)}`, patch)
    return res.data.data
  },

  async remove(ref: AgentEnvScopeRef, name: string): Promise<void> {
    await api.delete(`${collectionPath(ref)}/${encodeURIComponent(name)}`)
  },

  async defaults(slug: string, repositoryId: string): Promise<AgentEnvDefaults> {
    const res = await api.get<DataResponse<AgentEnvDefaults>>(defaultsPath(slug, repositoryId))
    return res.data.data
  },

  async setDefaults(slug: string, repositoryId: string, names: string[]): Promise<AgentEnvDefaults> {
    const res = await api.put<DataResponse<AgentEnvDefaults>>(defaultsPath(slug, repositoryId), { names })
    return res.data.data
  },
}
