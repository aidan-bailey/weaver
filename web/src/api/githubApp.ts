import { api } from './client'

interface DataResponse<T> {
  data: T
}

export type GitHubInstallationStatus = 'active' | 'suspended' | 'removed'

/** An installation of this instance's GitHub App on a GitHub account. */
export interface GitHubInstallation {
  id: string
  installation_id: number
  account_login: string
  account_type: 'User' | 'Organization'
  repository_selection: 'all' | 'selected'
  status: GitHubInstallationStatus
  last_reconciled_at: string
  created_at: string
  updated_at: string
}

/** A namespace an installation is granted to. */
export interface GitHubInstallationGrant {
  slug: string
  name: string
}

export interface GitHubInstallationView extends GitHubInstallation {
  namespaces: GitHubInstallationGrant[]
}

/** The system admin's view of the App. */
export interface GitHubAppView {
  configured: boolean
  install_url: string
  installations: GitHubInstallationView[]
}

/** A repository an installation can access, as the picker lists it. */
export interface GitHubAppRepo {
  full_name: string
  url: string
  description: string
  private: boolean
  archived: boolean
  /** Already in the namespace catalog. */
  registered: boolean
}

export interface GitHubAppRepoList {
  repositories: GitHubAppRepo[]
  /** The installation has more repositories than one listing returns. */
  truncated: boolean
}

// --- System admin ---

export async function getGitHubApp() {
  const res = await api.get<DataResponse<GitHubAppView>>('/admin/github-app')
  return res.data.data
}

export async function reconcileGitHubApp() {
  const res = await api.post<DataResponse<GitHubAppView>>('/admin/github-app/installations/reconcile')
  return res.data.data
}

export async function grantGitHubInstallation(installationId: string, slug: string) {
  await api.put(`/admin/github-app/installations/${installationId}/namespaces/${slug}`)
}

export async function revokeGitHubInstallation(installationId: string, slug: string) {
  await api.delete(`/admin/github-app/installations/${installationId}/namespaces/${slug}`)
}

// --- Namespace owners/admins ---

export async function listNamespaceGitHubInstallations(slug: string) {
  const res = await api.get<DataResponse<GitHubInstallation[]>>(`/namespaces/${slug}/github-installations`)
  return res.data.data ?? []
}

export async function listGitHubInstallationRepos(slug: string, installationId: string) {
  const res = await api.get<DataResponse<GitHubAppRepoList>>(
    `/namespaces/${slug}/github-installations/${installationId}/repositories`,
  )
  return res.data.data
}
