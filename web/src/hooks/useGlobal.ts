import { useEffect, useMemo } from 'react'
import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import type { AgentSession } from '@/api/agentSessions'
import {
  getAgentAccounts,
  listGlobalAgentSessions,
  listGlobalItems,
  listGlobalMilestones,
  listGlobalRepositories,
  type GlobalItemFilter,
  type GlobalScope,
} from '@/api/global'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { AGENT_POLL_IDLE_MS, sessionsByItem } from '@/utils/agentSession'
import { isForbidden } from '@/utils/apiError'

// Every query key starts with 'global', so one invalidation reaches all four views.
// Each hook pages by cursor: read `data.pages`, and call `fetchNextPage` while `hasNextPage`.

/** The caller's work items across projects. A `cursor` in `filter` is ignored; paging supplies it. */
export function useGlobalItems(scope: GlobalScope, filter: GlobalItemFilter = {}, opts: { refetchInterval?: number; enabled?: boolean } = {}) {
  const rest = { ...filter, cursor: undefined }
  return useInfiniteQuery({
    queryKey: ['global', 'items', scope, rest],
    queryFn: ({ pageParam }) => listGlobalItems(scope, { ...rest, cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    refetchInterval: opts.refetchInterval || false,
    enabled: opts.enabled ?? true,
  })
}

export function useGlobalMilestones(scope: GlobalScope, status?: 'open' | 'closed') {
  return useInfiniteQuery({
    queryKey: ['global', 'milestones', scope, status ?? ''],
    queryFn: ({ pageParam }) => listGlobalMilestones(scope, { status, cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
  })
}

export function useGlobalRepositories(scope: GlobalScope) {
  return useInfiniteQuery({
    queryKey: ['global', 'repositories', scope],
    queryFn: ({ pageParam }) => listGlobalRepositories(scope, { cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
  })
}

/**
 * Active agent sessions, polled at the worker's sync interval. `enabled` is off while loom is.
 * `includeEnded` reads each item's latest session instead, ended ones too, under its own query key.
 */
export function useGlobalAgentSessions(scope: GlobalScope, enabled: boolean, includeEnded = false) {
  return useInfiniteQuery({
    queryKey: includeEnded ? ['global', 'agent-sessions', scope, 'include-ended'] : ['global', 'agent-sessions', scope],
    queryFn: ({ pageParam }) => listGlobalAgentSessions(scope, { cursor: pageParam || undefined, includeEnded }),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    enabled,
    refetchInterval: AGENT_POLL_IDLE_MS,
  })
}

/**
 * Each loom account's plan usage for the scope, polled like the sessions. A refused caller (a 403: one who
 * cannot start agents) is not asked again, by retry, poll or window focus, until a reload. Any other error
 * hides the bar (it keeps the last data, so the reader checks `isError`) until the next poll succeeds.
 */
export function useAgentAccounts(scope: GlobalScope, enabled: boolean) {
  return useQuery({
    queryKey: ['global', 'agent-accounts', scope],
    queryFn: () => getAgentAccounts(scope),
    enabled,
    refetchInterval: (query) => (isForbidden(query.state.error) ? false : AGENT_POLL_IDLE_MS),
    refetchOnWindowFocus: (query) => !isForbidden(query.state.error),
    retry: false,
  })
}

/**
 * Every active agent session of the scope by work item ID, read to the last page (a session belongs
 * to whichever item page it falls on); empty while loom is off, and with no request then. With
 * `includeEnded`, each item's latest session, ended ones included.
 */
export function useGlobalAgentSessionsByItem(scope: GlobalScope, opts: { includeEnded?: boolean } = {}): ReadonlyMap<string, AgentSession> {
  const { enabled } = useLoomSettings()
  const query = useGlobalAgentSessions(scope, enabled, opts.includeEnded ?? false)
  const { hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage } = query
  useEffect(() => {
    // A page that failed (after its retry) waits for the next poll, whose refetch clears the error:
    // asking again at once would repeat the request for as long as that page fails.
    if (hasNextPage && !isFetchingNextPage && !isFetchNextPageError) void fetchNextPage()
  }, [hasNextPage, isFetchingNextPage, isFetchNextPageError, fetchNextPage])
  return useMemo(() => sessionsByItem(query.data?.pages.flatMap((page) => page.data)), [query.data])
}
