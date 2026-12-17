import { keepPreviousData, useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  getServerLog,
  getServerLogRetention,
  getServerLogStats,
  listServerLogs,
  resetServerLogRetention,
  setServerLogRetention,
  type ServerLogFilter,
  type ServerLogRetention,
  type ServerLogScope,
} from '@/api/serverLogs'
import { isNotFound } from '@/utils/apiError'
import { serverLogApiParams } from '@/utils/serverLogs'

/** How often a live list refetches. */
const LIVE_REFRESH_MS = 5000

export const serverLogKeys = {
  all: ['server-logs'] as const,
  list: (scope: ServerLogScope, filter: ServerLogFilter, live: boolean) => [...serverLogKeys.all, 'list', scope, filter, live] as const,
  entry: (scope: ServerLogScope, id: string) => [...serverLogKeys.all, 'entry', scope, id] as const,
  stats: ['server-logs', 'stats'] as const,
  retention: ['system-settings', 'server_log_retention'] as const,
}

/**
 * Pages by cursor: read `data.pages`, call `fetchNextPage` while `hasNextPage`. `live` is part of the key,
 * so switching it on starts a one-page query that refetches every 5 s. A `range` is turned into `from` on each
 * fetch, so it slides forward with every refresh. A change of filter keeps the previous list on screen
 * (`isPlaceholderData`) until the new one arrives, so the table never swaps for a spinner.
 */
export function useServerLogList(scope: ServerLogScope, filter: ServerLogFilter, opts: { live: boolean }) {
  return useInfiniteQuery({
    queryKey: serverLogKeys.list(scope, filter, opts.live),
    queryFn: ({ pageParam }) => listServerLogs(scope, serverLogApiParams(filter, scope, new Date()), pageParam || undefined),
    initialPageParam: '',
    getNextPageParam: (last) => (last.meta.has_more ? last.meta.cursor : undefined),
    placeholderData: keepPreviousData,
    refetchInterval: opts.live ? LIVE_REFRESH_MS : false,
  })
}

/** Disabled while `id` is undefined. A 404 (the entry was trimmed, or is not in this namespace) is final, so it is never retried. */
export function useServerLog(scope: ServerLogScope, id: string | undefined) {
  return useQuery({
    queryKey: serverLogKeys.entry(scope, id ?? ''),
    queryFn: () => getServerLog(scope, id!),
    enabled: !!id,
    retry: (count, err) => !isNotFound(err) && count < 1,
  })
}

/**
 * The stats endpoint aggregates the whole table, so this never polls and never refetches on window focus:
 * it is read on mount and refetched when invalidated (a retention save or reset).
 */
export function useServerLogStats() {
  return useQuery({
    queryKey: serverLogKeys.stats,
    queryFn: getServerLogStats,
    refetchOnWindowFocus: false,
  })
}

export function useServerLogRetention() {
  return useQuery({
    queryKey: serverLogKeys.retention,
    queryFn: getServerLogRetention,
  })
}

/** On success writes the saved values into the retention query and invalidates the stats. */
export function useSetServerLogRetention() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (v: ServerLogRetention) => setServerLogRetention(v),
    onSuccess: (saved) => {
      qc.setQueryData(serverLogKeys.retention, saved)
      qc.invalidateQueries({ queryKey: serverLogKeys.stats })
    },
  })
}

/** On success refetches the retention (now the defaults) and invalidates the stats; the mutation settles only once both have refetched. */
export function useResetServerLogRetention() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: resetServerLogRetention,
    onSuccess: () =>
      Promise.all([
        qc.invalidateQueries({ queryKey: serverLogKeys.retention }),
        qc.invalidateQueries({ queryKey: serverLogKeys.stats }),
      ]),
  })
}
