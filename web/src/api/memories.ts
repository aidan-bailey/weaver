import { isAxiosError } from 'axios'
import { api } from './client'
import { getErrorKey } from '@/utils/apiError'
import type {
  MemoryFileFacts,
  MemoryGraph,
  MemoryHistoryPage,
  MemoryList,
  MemoryProposal,
  MemoryProposalAccepted,
  MemoryVersionWithContent,
} from '@/utils/memoryTypes'

interface DataResponse<T> {
  data: T
}

const HISTORY_PAGE_SIZE = 50

/** Memory routes hang off the repository and take no namespace prefix. */
const base = (repoId: string) => `/repositories/${repoId}/memories`

async function getFile(repoId: string, path: string): Promise<MemoryVersionWithContent> {
  const res = await api.get<DataResponse<MemoryVersionWithContent>>(`${base(repoId)}/file`, { params: { path } })
  return res.data.data
}

export const memoriesApi = {
  async list(repoId: string, includeDeleted: boolean): Promise<MemoryList> {
    const res = await api.get<DataResponse<MemoryList>>(base(repoId), {
      params: includeDeleted ? { include_deleted: 'true' } : undefined,
    })
    return res.data.data
  },

  getFile,

  /** `created` is true when the write made a new version (201), false when the content was unchanged (200). */
  async putFile(
    repoId: string,
    path: string,
    content: string,
  ): Promise<{ created: boolean; version: MemoryVersionWithContent }> {
    const res = await api.put<DataResponse<MemoryVersionWithContent>>(
      `${base(repoId)}/file`,
      { content },
      { params: { path } },
    )
    return { created: res.status === 201, version: res.data.data }
  },

  async deleteFile(repoId: string, path: string): Promise<void> {
    await api.delete(`${base(repoId)}/file`, { params: { path } })
  },

  async listVersions(repoId: string, path: string, cursor?: string): Promise<MemoryHistoryPage> {
    const params: Record<string, string | number> = { path, limit: HISTORY_PAGE_SIZE }
    if (cursor) params.cursor = cursor
    const res = await api.get<DataResponse<MemoryHistoryPage>>(`${base(repoId)}/versions`, { params })
    return res.data.data
  },

  async getVersion(repoId: string, versionId: string): Promise<MemoryVersionWithContent> {
    const res = await api.get<DataResponse<MemoryVersionWithContent>>(`${base(repoId)}/versions/${versionId}`)
    return res.data.data
  },

  async getFacts(repoId: string, path: string): Promise<MemoryFileFacts> {
    const res = await api.get<DataResponse<MemoryFileFacts>>(`${base(repoId)}/facts`, { params: { path } })
    return res.data.data
  },

  /** The repository's entities and facts, for the Graph view. */
  async graph(repoId: string): Promise<MemoryGraph> {
    const res = await api.get<DataResponse<MemoryGraph>>(`${base(repoId)}/graph`)
    return res.data.data
  },

  /** Requeue the repository's failed extractions; `retried` is how many were requeued. */
  async retryFacts(repoId: string): Promise<{ retried: number }> {
    const res = await api.post<DataResponse<{ retried: number }>>(`${base(repoId)}/facts/retry`)
    return res.data.data
  },

  /** System admins only: re-extract every version of the repository (the API answers 202). */
  async rebuildFacts(repoId: string): Promise<void> {
    await api.post(`/admin/repositories/${repoId}/memories/rebuild`)
  },

  async listProposals(repoId: string): Promise<MemoryProposal[]> {
    const res = await api.get<DataResponse<{ proposals: MemoryProposal[] }>>(`${base(repoId)}/proposals`)
    return res.data.data.proposals
  },

  /** Writes the proposal's files as curation versions; one entry per file written. */
  async acceptProposal(repoId: string, id: string): Promise<MemoryProposalAccepted> {
    const res = await api.post<DataResponse<MemoryProposalAccepted>>(`${base(repoId)}/proposals/${id}/accept`)
    return res.data.data
  },

  async rejectProposal(repoId: string, id: string): Promise<void> {
    await api.post(`${base(repoId)}/proposals/${id}/reject`)
  },

  /** Supersedes the proposal; the worker drafts a new one later (the API answers 202). */
  async regenerateProposal(repoId: string, id: string): Promise<void> {
    await api.post(`${base(repoId)}/proposals/${id}/regenerate`)
  },

  /**
   * The file's current head, or null when it is deleted or never existed (the API answers a
   * deleted path with 404 `memory_file_not_found`). Any other error is rethrown.
   */
  async freshFile(repoId: string, path: string): Promise<MemoryVersionWithContent | null> {
    try {
      return await getFile(repoId, path)
    } catch (err) {
      if (isAxiosError(err) && err.response?.status === 404 && getErrorKey(err) === 'memory_file_not_found') {
        return null
      }
      throw err
    }
  },
}
