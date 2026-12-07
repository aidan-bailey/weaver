import { api, nsPrefix } from './client'
import type {
  AssistantSkill,
  AssistantSkillInput,
  AssistantSkillsInEffect,
  AssistantSkillVersion,
  SkillScopeRef,
} from './assistantSkillTypes'

export type {
  AssistantSkillScope,
  AssistantSkill,
  AssistantSkillVersion,
  AssistantSkillSummary,
  AssistantSkillsInEffect,
  AssistantSkillInput,
  SkillScopeRef,
} from './assistantSkillTypes'

interface DataResponse<T> {
  data: T
}

function collectionPath(ref: SkillScopeRef): string {
  switch (ref.scope) {
    case 'global':
      return '/admin/assistant-skills'
    case 'namespace':
      return `/namespaces/${ref.namespace}/assistant-skills`
    case 'project':
      return `${nsPrefix(ref.namespace)}/projects/${ref.projectKey}/assistant-skills`
    case 'user':
      return '/user/assistant-skills'
  }
}

export const assistantSkillsApi = {
  async list(ref: SkillScopeRef) {
    const res = await api.get<DataResponse<AssistantSkill[]>>(collectionPath(ref))
    return res.data.data
  },

  async create(ref: SkillScopeRef, input: AssistantSkillInput) {
    const res = await api.post<DataResponse<AssistantSkill>>(collectionPath(ref), input)
    return res.data.data
  },

  async get(id: string) {
    const res = await api.get<DataResponse<AssistantSkill>>(`/assistant-skills/${id}`)
    return res.data.data
  },

  async update(id: string, patch: Partial<AssistantSkillInput>) {
    const res = await api.patch<DataResponse<AssistantSkill>>(`/assistant-skills/${id}`, patch)
    return res.data.data
  },

  async remove(id: string) {
    await api.delete(`/assistant-skills/${id}`)
  },

  async versions(id: string) {
    const res = await api.get<DataResponse<AssistantSkillVersion[]>>(`/assistant-skills/${id}/versions`)
    return res.data.data
  },

  async version(id: string, v: number) {
    const res = await api.get<DataResponse<AssistantSkillVersion>>(`/assistant-skills/${id}/versions/${v}`)
    return res.data.data
  },

  async restore(id: string, v: number) {
    const res = await api.post<DataResponse<AssistantSkill>>(`/assistant-skills/${id}/versions/${v}/restore`)
    return res.data.data
  },

  /** The skills a chat in this context can invoke. */
  async inEffect(namespace?: string, projectKey?: string) {
    const res = await api.get<DataResponse<AssistantSkillsInEffect>>('/assistant/skills', {
      params: { namespace, project: projectKey },
    })
    return res.data.data
  },
}
