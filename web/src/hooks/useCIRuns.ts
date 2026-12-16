import { useEffect, useRef } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getCIRun, getCISummary, listCIRuns, requestCISync, type CIFilter, type CISummary } from '@/api/ciRuns'
import type { GlobalScope } from '@/api/global'
import { isNotFound } from '@/utils/apiError'
import { ciSummaryPollMs, latestCIChange } from '@/utils/ciRuns'

// Every key starts with 'ci'. The CI endpoints are global, so the keys carry the scope, not a project.
export const ciKeys = {
  all: ['ci'] as const,
  lists: () => [...ciKeys.all, 'list'] as const,
  list: (scope: GlobalScope, filter: CIFilter) => [...ciKeys.lists(), scope, filter] as const,
  summary: (scope: GlobalScope, repository?: string) => [...ciKeys.all, 'summary', scope, repository ?? ''] as const,
  detail: (repoId: string, runId: number) => [...ciKeys.all, 'detail', repoId, runId] as const,
}

const RUN_POLL_MS = 5000

/** Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. `enabled` holds the request back. */
export function useCIRunList(scope: GlobalScope, filter: CIFilter, enabled: boolean) {
  return useInfiniteQuery({
    queryKey: ciKeys.list(scope, filter),
    queryFn: ({ pageParam }) => listCIRuns(scope, filter, pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    enabled,
  })
}

/**
 * Polls at ciSummaryPollMs of the latest data. The previous scope's or repository's summary stays as `data`
 * while a changed one loads, so the sync line doesn't flicker. A 404 is not retried.
 */
export function useCISummary(scope: GlobalScope, repository?: string) {
  return useQuery({
    queryKey: ciKeys.summary(scope, repository),
    queryFn: () => getCISummary(scope, repository),
    placeholderData: keepPreviousData,
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (query) =>
      query.state.data ? ciSummaryPollMs(query.state.data.repositories, query.state.data.sync_enabled) : false,
  })
}

/** Refetches every 5 s while the run is running. A 404 is not retried. */
export function useCIRun(repoId: string, runId: number) {
  return useQuery({
    queryKey: ciKeys.detail(repoId, runId),
    queryFn: () => getCIRun(repoId, runId),
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (query) => (query.state.data?.state === 'running' ? RUN_POLL_MS : false),
  })
}

/** Invalidates the summaries on success, so the sync line shows the sync it started. */
export function useRequestCISync(scope: GlobalScope) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => requestCISync(scope),
    onSuccess: () => qc.invalidateQueries({ queryKey: [...ciKeys.all, 'summary'] }),
  })
}

/** Invalidates the run lists when latestCIChange of the summary moves after its first value. */
export function useRefreshCIOnChange(summary: CISummary | undefined): void {
  const qc = useQueryClient()
  const seen = useRef<{ value: string | null } | null>(null)
  useEffect(() => {
    if (!summary) return
    const latest = latestCIChange(summary.repositories)
    if (seen.current === null) {
      seen.current = { value: latest }
      return
    }
    if (latest === seen.current.value) return
    seen.current.value = latest
    qc.invalidateQueries({ queryKey: ciKeys.lists() })
  }, [qc, summary])
}
