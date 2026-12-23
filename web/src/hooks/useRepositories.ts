import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  listNamespaceRepos,
  createNamespaceRepo,
  updateNamespaceRepo,
  deleteNamespaceRepo,
  syncNamespaceRepo,
  getRepoLoomState,
  requestRepoLoomSetup,
  moveRepoLoomOrigin,
  listProjectRepos,
  listAvailableProjectRepos,
  assignProjectRepo,
  unassignProjectRepo,
  setProjectHomeRepo,
  listItemRepos,
  linkItemRepo,
  unlinkItemRepo,
} from '@/api/repositories'
import type { CreateRepoInput, RepoLoomState, UpdateRepoInput } from '@/api/repositories'
import { namespacedKey } from '@/utils/namespacedKey'
import { invalidateProjectLabelReach } from './useLabels'
import { hasPendingSync } from '@/utils/sourceRepo'

/** Poll the catalog this often while a repository waits for the worker. */
const PENDING_POLL_MS = 5000

const namespaceReposKey = (slug: string) => ['namespaces', slug, 'repositories']
const projectReposKey = (projectKey: string, namespaceSlug?: string) =>
  namespaceSlug ? ['projects', namespaceSlug, projectKey, 'repositories'] : ['projects', projectKey, 'repositories']
const itemReposKey = (projectKey: string, itemNumber: number, namespace?: string) =>
  namespacedKey(['projects', projectKey, 'items', itemNumber, 'repositories'], namespace)

// --- Namespace catalog (managers see archived repositories too) ---

export function useNamespaceRepos(slug: string) {
  return useQuery({
    queryKey: namespaceReposKey(slug),
    queryFn: () => listNamespaceRepos(slug, true),
    enabled: !!slug,
    refetchInterval: (query) => (hasPendingSync(query.state.data ?? []) ? PENDING_POLL_MS : false),
  })
}

export function useCreateNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: CreateRepoInput) => createNamespaceRepo(slug, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useUpdateNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ id, input }: { id: string; input: UpdateRepoInput }) => updateNamespaceRepo(slug, id, input),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useDeleteNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => deleteNamespaceRepo(slug, id),
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

export function useSyncNamespaceRepo(slug: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => syncNamespaceRepo(slug, id),
    // The API marks the repository pending, which turns polling on.
    onSuccess: () => qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
  })
}

// --- Loom workspace ---

const repoLoomKey = (slug: string, repoId: string) => ['namespaces', slug, 'repositories', repoId, 'loom']

/** Poll the repository's loom state this often while loom's set-up is under way. */
const LOOM_SETUP_POLL_MS = 5000

export function useRepoLoomState(slug: string, repoId: string, enabled: boolean) {
  return useQuery({
    queryKey: repoLoomKey(slug, repoId),
    queryFn: () => getRepoLoomState(slug, repoId),
    enabled: enabled && !!slug && !!repoId,
    retry: false,
    // Every open of the dialog reads the state again; the panel uses nothing from before it opened.
    staleTime: 0,
    refetchOnMount: 'always',
    refetchInterval: (query) => {
      const setup = query.state.data?.setup.state
      return setup === 'pending' || setup === 'cloning' ? LOOM_SETUP_POLL_MS : false
    },
  })
}

/** After a move or a set-up request the loom state, the catalog's repositories and loom's workspaces show something different. */
function useRepoLoomSettled(slug: string, repoId: string) {
  const qc = useQueryClient()
  return (state: RepoLoomState) => {
    qc.setQueryData(repoLoomKey(slug, repoId), state)
    return Promise.all([
      qc.invalidateQueries({ queryKey: namespaceReposKey(slug) }),
      qc.invalidateQueries({ queryKey: ['namespaces', slug, 'loom', 'workspaces'] }),
    ])
  }
}

/**
 * A failed or unconfirmed move or set-up may still have changed loom, so the state is read again, as a push that was
 * never confirmed is (spec section 7).
 */
function useRepoLoomReread(slug: string, repoId: string) {
  const qc = useQueryClient()
  return () => {
    void qc.invalidateQueries({ queryKey: repoLoomKey(slug, repoId) })
  }
}

export function useRequestRepoLoomSetup(slug: string, repoId: string) {
  return useMutation({
    mutationFn: () => requestRepoLoomSetup(slug, repoId),
    onSuccess: useRepoLoomSettled(slug, repoId),
    onError: useRepoLoomReread(slug, repoId),
  })
}

export function useMoveRepoLoomOrigin(slug: string, repoId: string) {
  return useMutation({
    mutationFn: (target: 'weaver' | 'github') => moveRepoLoomOrigin(slug, repoId, target),
    onSuccess: useRepoLoomSettled(slug, repoId),
    onError: useRepoLoomReread(slug, repoId),
  })
}

// --- Project assignment ---

/** The query behind `useProjectRepos`, for a caller that must wait for the list (`ensureQueryData`). */
export const projectReposQuery = (projectKey: string, namespaceSlug?: string) => ({
  queryKey: projectReposKey(projectKey, namespaceSlug),
  queryFn: () => listProjectRepos(projectKey, namespaceSlug),
})

export function useProjectRepos(projectKey: string, namespaceSlug?: string) {
  return useQuery({
    ...projectReposQuery(projectKey, namespaceSlug),
    enabled: !!projectKey,
    refetchInterval: (query) => (hasPendingSync(query.state.data ?? []) ? PENDING_POLL_MS : false),
  })
}

export function useAvailableProjectRepos(projectKey: string) {
  return useQuery({
    queryKey: [...projectReposKey(projectKey), 'available'],
    queryFn: () => listAvailableProjectRepos(projectKey),
    enabled: !!projectKey,
  })
}

export function useAssignProjectRepo(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => assignProjectRepo(projectKey, repoId),
    onSuccess: () =>
      Promise.all([qc.invalidateQueries({ queryKey: projectReposKey(projectKey) }), invalidateProjectLabelReach(qc, projectKey)]),
  })
}

export function useUnassignProjectRepo(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => unassignProjectRepo(projectKey, repoId),
    // Unassigning the home repository clears the project's setting, so the project is refetched too.
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: projectReposKey(projectKey) }),
        qc.invalidateQueries({ queryKey: ['projects', projectKey], exact: true }),
        invalidateProjectLabelReach(qc, projectKey),
      ]),
  })
}

export function useSetProjectHomeRepo(projectKey: string, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string | null) => setProjectHomeRepo(projectKey, repoId, namespace),
    onSuccess: (updated) => {
      qc.setQueryData(['projects', projectKey], updated)
      qc.invalidateQueries({ queryKey: ['projects'] })
    },
  })
}

// --- Work item links ---

export function useItemRepos(projectKey: string, itemNumber: number, namespace?: string) {
  return useQuery({
    queryKey: itemReposKey(projectKey, itemNumber, namespace),
    queryFn: () => listItemRepos(projectKey, itemNumber, namespace),
    enabled: !!projectKey && itemNumber > 0,
  })
}

export function useLinkItemRepo(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => linkItemRepo(projectKey, itemNumber, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
  })
}

export function useUnlinkItemRepo(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (repoId: string) => unlinkItemRepo(projectKey, itemNumber, repoId),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
  })
}
