import { useEffect, useRef } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getIssue,
  getIssueFilterOptions,
  getIssueSummary,
  linkItemIssue,
  listIssues,
  listItemIssues,
  requestIssueSync,
  unlinkItemIssue,
  type IssueFilter,
  type IssueSummaryRepo,
} from '@/api/githubIssues'
import { isNotFound } from '@/utils/apiError'
import { issueSummaryPollMs, latestIssueSync } from '@/utils/githubIssues'

export const issueKeys = {
  all: (projectKey: string) => ['projects', projectKey, 'issues'] as const,
  lists: (projectKey: string) => [...issueKeys.all(projectKey), 'list'] as const,
  list: (projectKey: string, filter: IssueFilter) => [...issueKeys.lists(projectKey), filter] as const,
  summary: (projectKey: string, filter: IssueFilter) => [...issueKeys.all(projectKey), 'summary', filter] as const,
  filters: (projectKey: string, repository?: string) => [...issueKeys.all(projectKey), 'filters', repository ?? ''] as const,
  detail: (projectKey: string, repoId: string, number: number) =>
    [...issueKeys.all(projectKey), 'detail', repoId, number] as const,
}

/**
 * Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. `enabled` (default true) holds the request back.
 * `refetchInterval` (ms) rereads every loaded page that often; absent, it doesn't poll.
 */
export function useIssueList(projectKey: string, filter: IssueFilter, opts: { enabled?: boolean; refetchInterval?: number } = {}) {
  return useInfiniteQuery({
    queryKey: issueKeys.list(projectKey, filter),
    queryFn: ({ pageParam }) => listIssues(projectKey, filter, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    enabled: !!projectKey && (opts.enabled ?? true),
    refetchInterval: opts.refetchInterval,
  })
}

/**
 * `poll` (default true) refetches at issueSummaryPollMs of the latest data. The previous filter's summary
 * stays as `data` while a changed filter loads, so the filter row and the sync line don't flicker. A 404 is not retried.
 */
export function useIssueSummary(projectKey: string, filter: IssueFilter, opts: { poll?: boolean } = {}) {
  const poll = opts.poll ?? true
  return useQuery({
    queryKey: issueKeys.summary(projectKey, filter),
    queryFn: () => getIssueSummary(projectKey, filter),
    enabled: !!projectKey,
    placeholderData: keepPreviousData,
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (query) => (poll && query.state.data ? issueSummaryPollMs(query.state.data.repositories, query.state.data.sync_enabled) : false),
  })
}

/** `enabled` (default true) holds the request back. */
export function useIssueFilterOptions(projectKey: string, repository?: string, opts: { enabled?: boolean } = {}) {
  return useQuery({
    queryKey: issueKeys.filters(projectKey, repository),
    queryFn: () => getIssueFilterOptions(projectKey, repository),
    enabled: !!projectKey && (opts.enabled ?? true),
  })
}

/** Disabled while `route` is null. A 404 is not retried. */
export function useIssue(projectKey: string, route: { repoId: string; number: number } | null) {
  return useQuery({
    queryKey: issueKeys.detail(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => getIssue(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route,
    retry: (count, err) => !isNotFound(err) && count < 1,
  })
}

/** The issues linked to a work item. */
export function useItemIssues(projectKey: string, itemNumber: number) {
  return useQuery({
    queryKey: ['projects', projectKey, 'items', itemNumber, 'issues'],
    queryFn: () => listItemIssues(projectKey, itemNumber),
    enabled: !!projectKey && itemNumber > 0,
  })
}

interface ItemIssueChange {
  itemNumber: number
  repositoryId: string
  number: number
}

/**
 * A link change shows on the item (its links and activity) and on the issue (its items), so both are refetched.
 * `isPending` lasts until they have been, so a row's button is not enabled again before the row goes.
 */
function useItemIssueChange<T>(projectKey: string, mutationFn: (change: ItemIssueChange) => Promise<T>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn,
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items'] }),
        qc.invalidateQueries({ queryKey: issueKeys.all(projectKey) }),
      ]),
  })
}

export function useLinkItemIssue(projectKey: string) {
  return useItemIssueChange(projectKey, ({ itemNumber, repositoryId, number }) =>
    linkItemIssue(projectKey, itemNumber, { repository_id: repositoryId, number }),
  )
}

export function useUnlinkItemIssue(projectKey: string) {
  return useItemIssueChange(projectKey, ({ itemNumber, repositoryId, number }) =>
    unlinkItemIssue(projectKey, itemNumber, repositoryId, number),
  )
}

/** Invalidates every summary of the project on success. */
export function useRequestIssueSync(projectKey: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => requestIssueSync(projectKey),
    onSuccess: () =>
      qc.invalidateQueries({
        queryKey: issueKeys.all(projectKey),
        predicate: (query) => query.queryKey[3] === 'summary',
      }),
  })
}

/** Invalidates the project's issue lists and filter options when latestIssueSync(repos) changes after its first value. */
export function useRefreshIssuesOnSync(projectKey: string, repos: IssueSummaryRepo[] | undefined): void {
  const qc = useQueryClient()
  const seen = useRef<string | null>(null)
  useEffect(() => {
    if (!repos) return
    const latest = latestIssueSync(repos)
    if (seen.current === null) {
      seen.current = latest
      return
    }
    if (latest === seen.current) return
    seen.current = latest
    qc.invalidateQueries({ queryKey: issueKeys.lists(projectKey) })
    qc.invalidateQueries({
      queryKey: issueKeys.all(projectKey),
      predicate: (query) => query.queryKey[3] === 'filters',
    })
  }, [qc, projectKey, repos])
}
