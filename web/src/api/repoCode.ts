import { api } from './client'
import type { RepoTreeEntry } from '@/utils/repoCode'

export type { RepoEntryType, RepoTreeEntry } from '@/utils/repoCode'

interface DataResponse<T> {
  data: T
}

export interface RepoRef { name: string; commit: string }

export interface RepoRefs {
  default_branch: string
  branches: RepoRef[]
  tags: RepoRef[]
  truncated: boolean
  synced_at: string | null
}

export interface RepoTree {
  ref: string
  commit: string
  path: string
  entries: RepoTreeEntry[]
  truncated: boolean
  synced_at: string | null
}

export interface RepoFile {
  ref: string
  commit: string
  path: string
  size: number
  binary: boolean
  content?: string
  total_lines: number
  start_line: number
  end_line: number
  truncated: boolean
  synced_at: string | null
}

/** Repository code routes take no namespace prefix; empty `ref` and `path` are left out. */
function codeParams(ref: string | undefined, path: string): Record<string, string> {
  const params: Record<string, string> = {}
  if (ref) params.ref = ref
  if (path) params.path = path
  return params
}

export async function getRepoRefs(repoId: string): Promise<RepoRefs> {
  const res = await api.get<DataResponse<RepoRefs>>(`/repositories/${repoId}/branches`)
  return res.data.data
}

export async function getRepoTree(repoId: string, ref: string | undefined, path: string): Promise<RepoTree> {
  const res = await api.get<DataResponse<RepoTree>>(`/repositories/${repoId}/tree`, { params: codeParams(ref, path) })
  return res.data.data
}

export async function getRepoFile(repoId: string, ref: string | undefined, path: string): Promise<RepoFile> {
  const res = await api.get<DataResponse<RepoFile>>(`/repositories/${repoId}/file`, { params: codeParams(ref, path) })
  return res.data.data
}
