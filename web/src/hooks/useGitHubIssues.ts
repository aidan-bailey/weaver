import { useEffect, useRef } from 'react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import {
  getIssue,
  getIssueFilterOptions,
  getIssueSummary,
  listIssues,
  requestIssueSync,
  type IssueFilter,
  type IssueSummaryRepo,
} from '@/api/githubIssues'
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

/** Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. */
export function useIssueList(projectKey: string, filter: IssueFilter) {
  return useInfiniteQuery({
    queryKey: issueKeys.list(projectKey, filter),
    queryFn: ({ pageParam }) => listIssues(projectKey, filter, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    enabled: !!projectKey,
  })
}

/** `poll` (default true) refetches at issueSummaryPollMs of the latest data. */
export function useIssueSummary(projectKey: string, filter: IssueFilter, opts: { poll?: boolean } = {}) {
  const poll = opts.poll ?? true
  return useQuery({
    queryKey: issueKeys.summary(projectKey, filter),
    queryFn: () => getIssueSummary(projectKey, filter),
    enabled: !!projectKey,
    refetchInterval: (query) => (poll && query.state.data ? issueSummaryPollMs(query.state.data.repositories) : false),
  })
}

export function useIssueFilterOptions(projectKey: string, repository?: string) {
  return useQuery({
    queryKey: issueKeys.filters(projectKey, repository),
    queryFn: () => getIssueFilterOptions(projectKey, repository),
    enabled: !!projectKey,
  })
}

/** Disabled while `route` is null. A 404 is not retried. */
export function useIssue(projectKey: string, route: { repoId: string; number: number } | null) {
  return useQuery({
    queryKey: issueKeys.detail(projectKey, route?.repoId ?? '', route?.number ?? 0),
    queryFn: () => getIssue(projectKey, route!.repoId, route!.number),
    enabled: !!projectKey && !!route,
    retry: (count, err) => !(isAxiosError(err) && err.response?.status === 404) && count < 1,
  })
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
