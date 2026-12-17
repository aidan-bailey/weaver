import { api } from './client'
import type {
  AssistantAgentCreate,
  AssistantAgentDetail,
  AssistantAgentOptions,
  AssistantAgentPatch,
  AssistantAgentSummary,
} from './assistantAgentTypes'

export type {
  AssistantAgentCreate,
  AssistantAgentDetail,
  AssistantAgentOptions,
  AssistantAgentPatch,
  AssistantAgentPlace,
  AssistantAgentSummary,
  AssistantToolOption,
  AssistantToolSetOption,
} from './assistantAgentTypes'

interface DataResponse<T> {
  data: T
}

const BASE = '/admin/assistant-agents'

function agentPath(key: string): string {
  return `${BASE}/${encodeURIComponent(key)}`
}

/** The admin API of the assistant's agents (system admins only). */
export const assistantAgentsAdminApi = {
  async list() {
    const res = await api.get<DataResponse<AssistantAgentSummary[]>>(BASE)
    return res.data.data
  },

  async get(key: string) {
    const res = await api.get<DataResponse<AssistantAgentDetail>>(agentPath(key))
    return res.data.data
  },

  async options() {
    const res = await api.get<DataResponse<AssistantAgentOptions>>(`${BASE}/options`)
    return res.data.data
  },

  async create(body: AssistantAgentCreate) {
    const res = await api.post<DataResponse<AssistantAgentDetail>>(BASE, body)
    return res.data.data
  },

  async update(key: string, patch: AssistantAgentPatch) {
    const res = await api.patch<DataResponse<AssistantAgentDetail>>(agentPath(key), patch)
    return res.data.data
  },

  async remove(key: string) {
    await api.delete(agentPath(key))
  },

  async resetInstructions(key: string) {
    const res = await api.post<DataResponse<AssistantAgentDetail>>(`${agentPath(key)}/reset-instructions`)
    return res.data.data
  },
}
