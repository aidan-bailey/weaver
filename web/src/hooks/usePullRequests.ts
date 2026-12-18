import { useInfiniteQuery, useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import {
  closePullRequest,
  createPullRequestComment,
  deletePullRequestComment,
  getPullRequest,
  getPullRequestCompare,
  linkPullRequestItem,
  listItemPullRequests,
  listOpenableSessions,
  listPullRequestComments,
  listPullRequestEvents,
  listPullRequests,
  mergePullRequest,
  openPullRequest,
  reopenPullRequest,
  retryPullRequestGitHub,
  unlinkPullRequestItem,
  updatePullRequest,
  updatePullRequestComment,
  type OpenPullRequestInput,
  type PullRequestFilter,
  type UpdatePullRequestInput,
} from '@/api/pullRequests'
import { agentSessionQueryKey } from '@/utils/agentSession'
import { getErrorKey, getErrorParams, isNotFound } from '@/utils/apiError'
import { namespacedKey } from '@/utils/namespacedKey'
import { openConflictKind, pullRequestPollMs, pullRequestRefreshScopes, type PullRequestScope } from '@/utils/pullRequests'

export const pullRequestKeys = {
  all: (projectKey: string) => ['projects', projectKey, 'pull-requests'] as const,
  lists: (projectKey: string) => [...pullRequestKeys.all(projectKey), 'list'] as const,
  list: (projectKey: string, filter: PullRequestFilter) => [...pullRequestKeys.lists(projectKey), filter] as const,
  detail: (projectKey: string, repoId: string, number: number) =>
    [...pullRequestKeys.all(projectKey), 'detail', repoId, number] as const,
  compare: (projectKey: string, repoId: string, number: number) =>
    [...pullRequestKeys.all(projectKey), 'compare', repoId, number] as const,
  events: (projectKey: string, repoId: string, number: number) =>
    [...pullRequestKeys.all(projectKey), 'events', repoId, number] as const,
  comments: (projectKey: string, repoId: string, number: number) =>
    [...pullRequestKeys.all(projectKey), 'comments', repoId, number] as const,
  item: (projectKey: string, itemNumber: number) => [...pullRequestKeys.all(projectKey), 'item', itemNumber] as const,
  sessions: (projectKey: string, itemNumber: number) =>
    [...pullRequestKeys.all(projectKey), 'sessions', itemNumber] as const,
}

/** Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. `enabled` (default true) holds the request back. */
export function usePullRequestList(projectKey: string, filter: PullRequestFilter, opts: { enabled?: boolean } = {}) {
  return useInfiniteQuery({
    queryKey: pullRequestKeys.list(projectKey, filter),
    queryFn: ({ pageParam }) => listPullRequests(projectKey, filter, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    enabled: !!projectKey && (opts.enabled ?? true),
  })
}

/**
 * Disabled while `route` is null. A 404 is not retried. Refetches every few seconds while the pull request waits for the
 * worker (`pullRequestPollMs`), so the page follows the branch to GitHub without a reload.
 */
export function usePullRequest(projectKey: string, route: { repoId: string; number: number } | null) {
  return useQuery({
    queryKey: pullRequestKeys.detail(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => getPullRequest(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route,
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (q) => pullRequestPollMs(q.state.data),
  })
}

/**
 * Disabled while `route` is null or `enabled` is false. Never retried: its errors (the mirror is busy, the base branch
 * or a commit is gone, the branch never reached the mirror) are answers the page shows, and a retry only delays them.
 */
export function usePullRequestCompare(
  projectKey: string,
  route: { repoId: string; number: number } | null,
  opts: { enabled?: boolean } = {},
) {
  return useQuery({
    queryKey: pullRequestKeys.compare(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => getPullRequestCompare(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route && (opts.enabled ?? true),
    retry: false,
  })
}

export function usePullRequestEvents(projectKey: string, route: { repoId: string; number: number } | null) {
  return useQuery({
    queryKey: pullRequestKeys.events(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => listPullRequestEvents(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route,
  })
}

export function usePullRequestComments(projectKey: string, route: { repoId: string; number: number } | null) {
  return useQuery({
    queryKey: pullRequestKeys.comments(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => listPullRequestComments(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route,
  })
}

/** An item's pull requests, as rows. `enabled` (default true) holds the request back. */
export function useItemPullRequests(projectKey: string, itemNumber: number, opts: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: pullRequestKeys.item(projectKey, itemNumber),
    queryFn: () => listItemPullRequests(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0 && (opts.enabled ?? true),
  })
}

/**
 * The item's sessions the Open dialog can offer. `enabled` (default true) holds the request back, e.g. until the dialog opens.
 * `namespace` is the project's slug when it is not the active namespace; the key widens only then.
 */
export function useOpenableSessions(projectKey: string, itemNumber: number, opts: { enabled?: boolean; namespace?: string } = {}) {
  return useQuery({
    queryKey: namespacedKey(pullRequestKeys.sessions(projectKey, itemNumber), opts.namespace),
    queryFn: () => listOpenableSessions(projectKey, itemNumber, opts.namespace),
    enabled: !!projectKey && itemNumber > 0 && (opts.enabled ?? true),
  })
}

function invalidatePullRequests(qc: QueryClient, projectKey: string, namespace?: string) {
  return qc.invalidateQueries({ queryKey: namespacedKey(pullRequestKeys.all(projectKey), namespace) })
}

/** Refreshes the groups of queries a change to one pull request touches (`pullRequestRefreshScopes` picks them). */
function invalidatePullRequestScopes(qc: QueryClient, projectKey: string, repoId: string, number: number, scopes: PullRequestScope[]) {
  const key = (scope: PullRequestScope): readonly unknown[] => {
    switch (scope) {
      case 'detail':
        return pullRequestKeys.detail(projectKey, repoId, number)
      case 'events':
        return pullRequestKeys.events(projectKey, repoId, number)
      case 'compare':
        return pullRequestKeys.compare(projectKey, repoId, number)
      case 'lists':
        return pullRequestKeys.lists(projectKey)
      case 'item':
        return [...pullRequestKeys.all(projectKey), 'item']
      case 'sessions':
        return [...pullRequestKeys.all(projectKey), 'sessions']
    }
  }
  return Promise.all(scopes.map((scope) => qc.invalidateQueries({ queryKey: key(scope) })))
}

/**
 * Refreshes what a comment changes: the pull request's comments and the lists' comment counts (the project's and
 * repositories' lists, and the items' tabs). Never the compare, which re-runs git on the mirror, nor the detail,
 * which has no comment count.
 */
function invalidatePullRequestComments(qc: QueryClient, projectKey: string, repoId: string, number: number) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: pullRequestKeys.comments(projectKey, repoId, number) }),
    qc.invalidateQueries({ queryKey: pullRequestKeys.lists(projectKey) }),
    qc.invalidateQueries({ queryKey: [...pullRequestKeys.all(projectKey), 'item'] }),
  ])
}

/**
 * Refreshes the item page's own queries (its Activity list, `['projects', projectKey, 'items', itemNumber, 'events']`,
 * records a pull_request_linked or pull_request_unlinked entry) beside the project's pull request queries.
 */
function invalidateItemPullRequests(qc: QueryClient, projectKey: string, itemNumber: number, namespace?: string) {
  return Promise.all([
    invalidatePullRequests(qc, projectKey, namespace),
    qc.invalidateQueries({ queryKey: namespacedKey(['projects', projectKey, 'items', itemNumber], namespace) }),
  ])
}

/**
 * Opens a pull request from one of the item's sessions; refreshes the project's pull requests and the item's queries
 * (the item's session view among them). A refusal because the session's own pull request was opened meanwhile
 * refreshes the same, so the page shows it. `namespace` is the project's slug when it is not the active namespace; the request and the invalidations follow it.
 */
export function useOpenPullRequest(projectKey: string, itemNumber: number, namespace?: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: OpenPullRequestInput) => openPullRequest(projectKey, body, namespace),
    onSuccess: () => invalidateItemPullRequests(qc, projectKey, itemNumber, namespace),
    // Not awaited: the caller hears of the refusal at once, and the refetches land behind it.
    onError: (err) => {
      if (openConflictKind(getErrorKey(err), getErrorParams(err)) === 'session') void invalidateItemPullRequests(qc, projectKey, itemNumber, namespace)
    },
  })
}

export function useUpdatePullRequest(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: UpdatePullRequestInput) => updatePullRequest(projectKey, repoId, number, body),
    onSuccess: () => invalidatePullRequestScopes(qc, projectKey, repoId, number, pullRequestRefreshScopes('edit')),
  })
}

export function useClosePullRequest(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => closePullRequest(projectKey, repoId, number),
    onSuccess: () => invalidatePullRequestScopes(qc, projectKey, repoId, number, pullRequestRefreshScopes('close')),
  })
}

export function useReopenPullRequest(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => reopenPullRequest(projectKey, repoId, number),
    onSuccess: () => invalidatePullRequestScopes(qc, projectKey, repoId, number, pullRequestRefreshScopes('reopen')),
  })
}

/**
 * Merges the pull request on GitHub; the mutation takes the head the page reviewed. It settles by refreshing the
 * project's pull requests (the detail, events, compare and lists; after a refusal the detail shows the sync the API
 * asked for) and, when the pull request has a session item, that item's session. The merge can also move the linked
 * items to the workflow's merged status, so the project's item queries refresh too.
 */
export function useMergePullRequest(projectKey: string, repoId: string, number: number, sessionItemNumber: number | null) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (head: string) => mergePullRequest(projectKey, repoId, number, head),
    onSettled: () =>
      Promise.all([
        invalidatePullRequests(qc, projectKey),
        sessionItemNumber === null
          ? undefined
          : qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, sessionItemNumber) }),
        qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
        qc.invalidateQueries({ queryKey: ['global', 'items'] }),
      ]),
  })
}

/**
 * "Try again" on a failed GitHub step: the API clears the stored error and asks for the branch to be sent and the pull
 * request synced again. Refreshes the detail, events and lists; read the result with `await mutateAsync()`.
 */
export function useRetryPullRequestGitHub(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => retryPullRequestGitHub(projectKey, repoId, number),
    onSuccess: () => invalidatePullRequestScopes(qc, projectKey, repoId, number, ['detail', 'events', 'lists']),
  })
}

export function useCreatePullRequestComment(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (body: string) => createPullRequestComment(projectKey, repoId, number, body),
    onSuccess: () => invalidatePullRequestComments(qc, projectKey, repoId, number),
  })
}

export function useUpdatePullRequestComment(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ commentId, body }: { commentId: string; body: string }) =>
      updatePullRequestComment(projectKey, repoId, number, commentId, body),
    onSuccess: () => invalidatePullRequestComments(qc, projectKey, repoId, number),
  })
}

export function useDeletePullRequestComment(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (commentId: string) => deletePullRequestComment(projectKey, repoId, number, commentId),
    onSuccess: () => invalidatePullRequestComments(qc, projectKey, repoId, number),
  })
}

/** Links the item numbered `itemNumber`; refreshes the project's pull requests and that item's queries. */
export function useLinkPullRequestItem(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (itemNumber: number) => linkPullRequestItem(projectKey, repoId, number, itemNumber),
    onSuccess: (_pr, itemNumber) => invalidateItemPullRequests(qc, projectKey, itemNumber),
  })
}

/** Unlinks the item numbered `itemNumber`; refreshes the project's pull requests and that item's queries. */
export function useUnlinkPullRequestItem(projectKey: string, repoId: string, number: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (itemNumber: number) => unlinkPullRequestItem(projectKey, repoId, number, itemNumber),
    onSuccess: (_void, itemNumber) => invalidateItemPullRequests(qc, projectKey, itemNumber),
  })
}
