import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getGitHubApp,
  grantGitHubInstallation,
  listGitHubInstallationRepos,
  listNamespaceGitHubInstallations,
  reconcileGitHubApp,
  revokeGitHubInstallation,
} from '@/api/githubApp'

const appKey = ['admin', 'github-app']
const namespaceInstallationsKey = (slug: string) => ['namespaces', slug, 'github-installations']
const installationReposKey = (slug: string, installationId: string) =>
  ['namespaces', slug, 'github-installations', installationId, 'repositories']

// --- System admin ---

export function useGitHubApp() {
  return useQuery({ queryKey: appKey, queryFn: getGitHubApp })
}

export function useReconcileGitHubApp() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: reconcileGitHubApp,
    onSuccess: (view) => {
      qc.setQueryData(appKey, view)
      // Statuses feed the catalogs' auth badges and the pickers.
      qc.invalidateQueries({ queryKey: ['namespaces'] })
    },
  })
}

/** Grants change which repositories the App covers, so namespace catalogs refetch too. */
function useGrantChange(fn: (installationId: string, slug: string) => Promise<void>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ installationId, slug }: { installationId: string; slug: string }) => fn(installationId, slug),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: appKey })
      qc.invalidateQueries({ queryKey: ['namespaces'] })
    },
  })
}

export function useGrantGitHubInstallation() {
  return useGrantChange(grantGitHubInstallation)
}

export function useRevokeGitHubInstallation() {
  return useGrantChange(revokeGitHubInstallation)
}

// --- Namespace owners/admins ---

/** Installations granted to the namespace. Only managers may call it, so pass enabled = canManage. */
export function useNamespaceGitHubInstallations(slug: string, enabled: boolean) {
  return useQuery({
    queryKey: namespaceInstallationsKey(slug),
    queryFn: () => listNamespaceGitHubInstallations(slug),
    enabled: enabled && !!slug,
  })
}

/** An installation's repositories. Each fetch calls GitHub, so results stay fresh for a minute. */
export function useGitHubInstallationRepos(slug: string, installationId: string | null) {
  return useQuery({
    queryKey: installationReposKey(slug, installationId ?? ''),
    queryFn: () => listGitHubInstallationRepos(slug, installationId as string),
    enabled: !!slug && !!installationId,
    staleTime: 60_000,
    retry: false,
  })
}
