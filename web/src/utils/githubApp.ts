import type { GitHubAppRepo, GitHubInstallationGrant, GitHubInstallationStatus } from '@/api/githubApp'
import type { SourceRepo } from '@/api/repositories'

/** The query parameter GitHub's setup redirect carries back (the App's Setup URL sets it). */
const INSTALL_RETURN_PARAM = 'github_app'
const INSTALL_RETURN_VALUE = 'installed'

/** Repositories whose full name contains query (case-insensitive), sorted by full name. */
export function filterAppRepos(repos: GitHubAppRepo[], query: string): GitHubAppRepo[] {
  const q = query.trim().toLowerCase()
  return repos
    .filter((r) => !q || r.full_name.toLowerCase().includes(q))
    .sort((a, b) => a.full_name.localeCompare(b.full_name, undefined, { sensitivity: 'base' }))
}

/** Namespaces not yet granted the installation, sorted by name: the grant select's options. */
export function ungrantedNamespaces<T extends { slug: string; display_name: string }>(
  all: T[],
  granted: GitHubInstallationGrant[],
): T[] {
  const taken = new Set(granted.map((g) => g.slug))
  return all
    .filter((n) => !taken.has(n.slug))
    .sort((a, b) => a.display_name.localeCompare(b.display_name, undefined, { sensitivity: 'base' }))
}

/** A not-found sync on an App-covered repository: the installation may not include it. */
export function showAppNotFoundHint(repo: Pick<SourceRepo, 'auth' | 'sync_status' | 'sync_error'>): boolean {
  return repo.auth === 'app' && repo.sync_status === 'error' && repo.sync_error === 'repo_not_found'
}

/** Whether the page was reached through the App's Setup URL after an install or update. */
export function isInstallReturn(params: URLSearchParams): boolean {
  return params.get(INSTALL_RETURN_PARAM) === INSTALL_RETURN_VALUE
}

/** A copy of params without the install-return marker. */
export function withoutInstallReturn(params: URLSearchParams): URLSearchParams {
  const next = new URLSearchParams(params)
  next.delete(INSTALL_RETURN_PARAM)
  return next
}

export function installationStatusColor(status: GitHubInstallationStatus): 'green' | 'yellow' | 'gray' {
  switch (status) {
    case 'active':
      return 'green'
    case 'suspended':
      return 'yellow'
    default:
      return 'gray'
  }
}
