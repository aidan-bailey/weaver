import { useEffect, useRef } from 'react'
import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getCIRun, getCISummary, listCIRuns, requestCISync, type CIFilter, type CISummary } from '@/api/ciRuns'
import type { GlobalScope } from '@/api/global'
import { isNotFound } from '@/utils/apiError'
import { ciChangeStep, ciPollStops, ciRunPollMs, ciSummaryPollMs, latestCIChange, type CIChangeSeen } from '@/utils/ciRuns'

// Every key starts with 'ci'. The CI endpoints are global, so the keys carry the scope, not a project.
export const ciKeys = {
  all: ['ci'] as const,
  lists: () => [...ciKeys.all, 'list'] as const,
  list: (scope: GlobalScope, filter: CIFilter) => [...ciKeys.lists(), scope, filter] as const,
  summary: (scope: GlobalScope, repository?: string) => [...ciKeys.all, 'summary', scope, repository ?? ''] as const,
  details: () => [...ciKeys.all, 'detail'] as const,
  detail: (repoId: string, runId: number) => [...ciKeys.details(), repoId, runId] as const,
}

/** The summary's poll while it has no data (its first read failed): it keeps asking, as the 30 s idle poll does. */
const SUMMARY_RETRY_POLL_MS = 30000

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
 * Polls at ciSummaryPollMs of the latest data, every 30 s while it has none, and not at all after a 403 or 404.
 * The previous scope's or repository's summary stays as `data` (with `isPlaceholderData`) while a changed one
 * loads, so the sync line doesn't flicker. A 404 is not retried.
 */
export function useCISummary(scope: GlobalScope, repository?: string) {
  return useQuery({
    queryKey: ciKeys.summary(scope, repository),
    queryFn: () => getCISummary(scope, repository),
    placeholderData: keepPreviousData,
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (query) => {
      if (ciPollStops(query.state.error)) return false
      const data = query.state.data
      return data ? ciSummaryPollMs(data.repositories, data.sync_enabled) : SUMMARY_RETRY_POLL_MS
    },
  })
}

/** Refetches at ciRunPollMs (while the run, its jobs or its logs are still to arrive), and stops after a 403 or 404. A 404 is not retried. */
export function useCIRun(repoId: string, runId: number) {
  return useQuery({
    queryKey: ciKeys.detail(repoId, runId),
    queryFn: () => getCIRun(repoId, runId),
    retry: (count, err) => !isNotFound(err) && count < 1,
    refetchInterval: (query) => {
      if (ciPollStops(query.state.error)) return false
      const data = query.state.data
      return data ? ciRunPollMs(data) : false
    },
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

/**
 * Invalidates the run lists, and every run page's query (an open one refetches), when latestCIChange of the scope's
 * summary moves. The first summary of each scope and
 * repository is only remembered, so switching scope invalidates nothing. Pass the summary only when it is the
 * scope's own (not `isPlaceholderData`), or the previous scope's value is remembered under the new key.
 */
export function useRefreshCIOnChange(scope: GlobalScope, repository: string | undefined, summary: CISummary | undefined): void {
  const qc = useQueryClient()
  const seen = useRef<CIChangeSeen>(null)
  const key = JSON.stringify(ciKeys.summary(scope, repository))
  useEffect(() => {
    if (!summary) return
    const step = ciChangeStep(seen.current, key, latestCIChange(summary.repositories))
    seen.current = step.seen
    if (!step.refresh) return
    qc.invalidateQueries({ queryKey: ciKeys.lists() })
    qc.invalidateQueries({ queryKey: ciKeys.details() })
  }, [qc, key, summary])
}
