import { api } from './client'

interface DataResponse<T> {
  data: T
}

export type SendRelation = 'new' | 'ahead' | 'same' | 'behind' | 'diverged'

export interface RepoSend {
  id: string
  state: 'pending' | 'sending' | 'sent' | 'failed'
  commit: string
  error_key: string | null
  /** GitHub's words; only for a caller who may send, and left out when empty. */
  detail?: string
  requested_by: { id: string; display_name: string } | null
  requested_at: string
  finished_at: string | null
}

export interface RepoSendState {
  branch: string
  commit: string | null
  upstream_commit: string | null
  relation: SendRelation | null
  ahead: number
  behind: number
  commits: { hash: string; author: string; authored_at: string; subject: string }[]
  commits_truncated: boolean
  synced_at: string | null
  may_send: boolean
  /** An error key (without the `errors.` prefix) saying why the branch can't be sent, or null. */
  blocked: string | null
  send: RepoSend | null
}

export async function getRepoSendState(repoId: string, branch: string): Promise<RepoSendState> {
  const res = await api.get<DataResponse<RepoSendState>>(`/repositories/${repoId}/send`, { params: { branch } })
  return res.data.data
}

export async function requestRepoSend(
  repoId: string,
  input: { branch: string; commit: string; upstream_commit: string | null },
): Promise<RepoSend> {
  const res = await api.post<DataResponse<RepoSend>>(`/repositories/${repoId}/send`, input)
  return res.data.data
}
