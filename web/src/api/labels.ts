import { api, nsPrefix } from './client'
import type { WorkItem } from './workitems'
import type { Label, LabelChange, LabelInput, LabelScopeRef } from './labelTypes'

interface DataResponse<T> {
  data: T
}

/** The collection route of a scope. */
function collectionPath(ref: LabelScopeRef): string {
  switch (ref.scope) {
    case 'global':
      return '/admin/labels'
    case 'namespace':
      return `/namespaces/${ref.namespace}/labels`
    case 'repository':
      return `/namespaces/${ref.namespace}/repositories/${ref.repositoryId}/labels`
    case 'project':
      return `${nsPrefix(ref.namespace)}/projects/${ref.projectKey}/labels`
  }
}

export const labelsApi = {
  async list(ref: LabelScopeRef): Promise<Label[]> {
    const res = await api.get<DataResponse<Label[]>>(collectionPath(ref))
    return res.data.data
  },

  async create(ref: LabelScopeRef, input: LabelInput): Promise<Label> {
    const res = await api.post<DataResponse<Label>>(collectionPath(ref), input)
    return res.data.data
  },

  async update(id: string, patch: Partial<LabelInput>): Promise<Label> {
    const res = await api.patch<DataResponse<Label>>(`/labels/${id}`, patch)
    return res.data.data
  },

  async remove(id: string): Promise<void> {
    await api.delete(`/labels/${id}`)
  },

  /** Attaches and detaches labels (IDs or names) on one item; answers the updated item. */
  async changeItemLabels(
    projectKey: string,
    itemNumber: number,
    change: LabelChange,
    namespace?: string,
  ): Promise<WorkItem> {
    const res = await api.post<DataResponse<WorkItem>>(
      `${nsPrefix(namespace)}/projects/${projectKey}/items/${itemNumber}/labels`,
      change,
    )
    return res.data.data
  },
}
