import { api, nsPrefix } from './client'
import type { Project } from './projects'

interface DataResponse<T> {
  data: T
}

export type RepoProvider = 'github' | 'generic'
export type RepoSyncStatus = 'pending' | 'ok' | 'error' | 'unsupported'
export type RepoVisibility = 'public' | 'private' | 'internal'

/** The state of Weaver's copy of a repository; 'none' means no project links the repository. */
export type RepoMirrorStatus = 'none' | 'pending' | 'syncing' | 'ok' | 'error'

/** Weaver's copy of the repository: a git repository inside Weaver that follows the upstream and takes pushes. */
export interface RepoMirror {
  status: RepoMirrorStatus
  /** An error key (translate as `errors.<key>`), set when status is 'error'. */
  error: string | null
  default_branch: string | null
  head_sha: string | null
  branch_count: number | null
  size_bytes: number | null
  /** The last successful sync. */
  last_synced_at: string | null
  /** The last try, successful or not. */
  last_attempt_at: string | null
}

/** Where a repository's GitHub credentials come from. */
export type RepoAuth = 'token' | 'app' | 'none'

/** A repository in a namespace's catalog. The token itself is never sent. */
export interface SourceRepo {
  id: string
  namespace_id: string
  name: string
  url: string
  provider: RepoProvider
  has_token: boolean
  /** Set on catalog and project responses; absent on work item responses. */
  auth?: RepoAuth
  full_name: string | null
  description: string | null
  default_branch: string | null
  visibility: RepoVisibility | null
  archived: boolean | null
  stars: number | null
  sync_status: RepoSyncStatus
  /** An error key (translate as `errors.<key>`), set when sync_status is 'error'. */
  sync_error: string | null
  last_synced_at: string | null
  /** The loom workspace agent sessions for this repository run in; null when unmapped. */
  loom_workspace: string | null
  /** Whether Serena's language servers run over this repository (a system administrator turns it on). */
  code_intelligence: boolean
  /** Whether Weaver builds a code graph of this repository (a system administrator turns it on). */
  code_graph: boolean
  /** Set on catalog and project responses; absent on work item responses. */
  mirror?: RepoMirror
  /** Weaver's git URL for the repository's copy; always sent, null when Weaver does not host copies or the response is not annotated (work item responses). */
  clone_url: string | null
  created_at: string
  updated_at: string
}

/** A repository linked to a work item. */
export interface WorkItemRepo extends SourceRepo {
  /** False once the repository is unassigned from the item's project. */
  assigned: boolean
  linked_by: string
  linked_at: string
}

export interface CreateRepoInput {
  url: string
  name?: string
  token?: string
}

/** Omitted fields are unchanged; `token: ''` removes the stored token; `loom_workspace: null` unmaps it. */
export interface UpdateRepoInput {
  name?: string
  token?: string
  loom_workspace?: string | null
  /** Accepted from system administrators only; anyone else is refused with 403. */
  code_intelligence?: boolean
  /** Accepted from system administrators only, as `code_intelligence` is. */
  code_graph?: boolean
}

// --- Namespace catalog ---

export async function listNamespaceRepos(slug: string, includeArchived = false) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`/namespaces/${slug}/repositories`, {
    params: includeArchived ? { include_archived: 'true' } : undefined,
  })
  return res.data.data ?? []
}

export async function createNamespaceRepo(slug: string, input: CreateRepoInput) {
  const res = await api.post<DataResponse<SourceRepo>>(`/namespaces/${slug}/repositories`, input)
  return res.data.data
}

export async function updateNamespaceRepo(slug: string, repoId: string, input: UpdateRepoInput) {
  const res = await api.patch<DataResponse<SourceRepo>>(`/namespaces/${slug}/repositories/${repoId}`, input)
  return res.data.data
}

export async function deleteNamespaceRepo(slug: string, repoId: string) {
  await api.delete(`/namespaces/${slug}/repositories/${repoId}`)
}

export async function syncNamespaceRepo(slug: string, repoId: string) {
  await api.post(`/namespaces/${slug}/repositories/${repoId}/sync`)
}

// --- Loom workspace ---

/** What a loom workspace pushes to: Weaver's copy, GitHub, another repository's copy in Weaver, nowhere, or what loom did not report. */
export type RepoLoomOrigin = 'weaver' | 'github' | 'other_copy' | 'none' | 'unknown'

/** A repository's loom workspace and the automatic set-up of one. */
export interface RepoLoomState {
  workspace: string | null
  /** Null while there is no workspace. */
  origin: RepoLoomOrigin | null
  /** state is null when no set-up is wanted; error is an error key (translate as `errors.<key>`) and detail is loom's own text. */
  setup: { state: 'pending' | 'cloning' | 'failed' | null; error: string | null; detail: string | null; at: string | null }
  /** Set when the move left something for the user to check; empty otherwise. */
  warning: string
}

export async function getRepoLoomState(slug: string, repoId: string) {
  const res = await api.get<DataResponse<RepoLoomState>>(`/namespaces/${slug}/repositories/${repoId}/loom`)
  return res.data.data
}

/** Asks for the automatic set-up (a clone from Weaver's copy) of a repository with no workspace. */
export async function requestRepoLoomSetup(slug: string, repoId: string) {
  const res = await api.post<DataResponse<RepoLoomState>>(`/namespaces/${slug}/repositories/${repoId}/loom/setup`)
  return res.data.data
}

export async function moveRepoLoomOrigin(slug: string, repoId: string, target: 'weaver' | 'github') {
  const res = await api.put<DataResponse<RepoLoomState>>(`/namespaces/${slug}/repositories/${repoId}/loom/origin`, { target })
  return res.data.data
}

// --- Project assignment ---

export async function listProjectRepos(projectKey: string, namespaceSlug?: string) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`${nsPrefix(namespaceSlug)}/projects/${projectKey}/repositories`)
  return res.data.data ?? []
}

export async function listAvailableProjectRepos(projectKey: string) {
  const res = await api.get<DataResponse<SourceRepo[]>>(`${nsPrefix()}/projects/${projectKey}/repositories/available`)
  return res.data.data ?? []
}

export async function assignProjectRepo(projectKey: string, repoId: string) {
  const res = await api.post<DataResponse<SourceRepo>>(`${nsPrefix()}/projects/${projectKey}/repositories`, {
    repository_id: repoId,
  })
  return res.data.data
}

export async function unassignProjectRepo(projectKey: string, repoId: string) {
  await api.delete(`${nsPrefix()}/projects/${projectKey}/repositories/${repoId}`)
}

/** Sets the project's home repository, or clears it with null. Returns the updated project. */
export async function setProjectHomeRepo(projectKey: string, repoId: string | null, namespace?: string) {
  const res = await api.put<{ data: Project }>(`${nsPrefix(namespace)}/projects/${projectKey}/home-repository`, {
    source_repository_id: repoId,
  })
  return res.data.data
}

// --- Work item links ---

export async function listItemRepos(projectKey: string, itemNumber: number, namespace?: string) {
  const res = await api.get<DataResponse<WorkItemRepo[]>>(`${nsPrefix(namespace)}/projects/${projectKey}/items/${itemNumber}/repositories`)
  return res.data.data ?? []
}

export async function linkItemRepo(projectKey: string, itemNumber: number, repoId: string) {
  const res = await api.post<DataResponse<WorkItemRepo>>(`${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/repositories`, {
    repository_id: repoId,
  })
  return res.data.data
}

export async function unlinkItemRepo(projectKey: string, itemNumber: number, repoId: string) {
  await api.delete(`${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/repositories/${repoId}`)
}
