import { useCallback } from 'react'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { memoriesApi } from '@/api/memories'
import { getErrorKey } from '@/utils/apiError'
import { factsRefetchInterval, memoryListRefetchInterval } from '@/utils/memoryFacts'
import { graphRefetchInterval } from '@/utils/memoryGraph'
import { decideWrite, type WriteCheck } from '@/utils/memoryWriteCheck'

export const memoryKeys = {
  all: (repoId: string) => ['memories', repoId] as const,
  list: (repoId: string, includeDeleted: boolean) => [...memoryKeys.all(repoId), 'list', includeDeleted] as const,
  file: (repoId: string, path: string) => [...memoryKeys.all(repoId), 'file', path] as const,
  versions: (repoId: string, path: string) => [...memoryKeys.all(repoId), 'versions', path] as const,
  facts: (repoId: string, path: string) => [...memoryKeys.all(repoId), 'facts', path] as const,
  graph: (repoId: string) => [...memoryKeys.all(repoId), 'graph'] as const,
  proposals: (repoId: string) => [...memoryKeys.all(repoId), 'proposals'] as const,
  version: (repoId: string, id: string) => [...memoryKeys.all(repoId), 'version', id] as const,
}

/** Retry once on a network or server failure, never on a 4xx: the answer won't change. */
function retryUnlessClientError(failureCount: number, error: unknown): boolean {
  const status = isAxiosError(error) ? error.response?.status : undefined
  if (status !== undefined && status >= 400 && status < 500) return false
  return failureCount < 1
}

export function useMemoryList(repoId: string, includeDeleted: boolean) {
  return useQuery({
    queryKey: memoryKeys.list(repoId, includeDeleted),
    queryFn: () => memoriesApi.list(repoId, includeDeleted),
    // Toggling include_deleted changes the key; keep the shown list until the other variant arrives.
    // Only within one repository: another repository's files must never stand in for this one's.
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[1] === repoId ? prev : undefined),
    // The backfill's progress line moves while the worker extracts.
    refetchInterval: (query) => memoryListRefetchInterval(query.state.data),
    retry: retryUnlessClientError,
  })
}

export function useMemoryFile(repoId: string, path: string, enabled: boolean) {
  return useQuery({
    queryKey: memoryKeys.file(repoId, path),
    queryFn: () => memoriesApi.getFile(repoId, path),
    enabled,
    retry: retryUnlessClientError,
  })
}

/** A file's facts, polled while `extracting`. A 404 (`memory_facts_disabled`) is final, so it is never retried. */
export function useMemoryFacts(repoId: string, path: string, enabled: boolean) {
  return useQuery({
    queryKey: memoryKeys.facts(repoId, path),
    queryFn: () => memoriesApi.getFacts(repoId, path),
    enabled,
    refetchInterval: (query) => factsRefetchInterval(query.state.data),
    retry: retryUnlessClientError,
  })
}

/**
 * The repository's memory graph, refetched every `FACTS_POLL_MS` while `polling` (the caller passes
 * whether the list says extraction has not caught up) or while the graph says a version is still
 * being extracted. Client errors are final, so never retried.
 */
export function useMemoryGraph(repoId: string, enabled: boolean, polling: boolean) {
  return useQuery({
    queryKey: memoryKeys.graph(repoId),
    queryFn: () => memoriesApi.graph(repoId),
    enabled,
    refetchInterval: (query) => graphRefetchInterval(query.state.data, polling),
    retry: retryUnlessClientError,
  })
}

/** Both facts mutations refresh the list (its facts status and flags) and every facts query of the repo. */
function useFactsMutation(repoId: string, run: () => Promise<unknown>) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: run,
    onSuccess: () => qc.invalidateQueries({ queryKey: memoryKeys.all(repoId) }),
  })
}

export function useRetryFacts(repoId: string) {
  return useFactsMutation(repoId, () => memoriesApi.retryFacts(repoId))
}

export function useRebuildFacts(repoId: string) {
  return useFactsMutation(repoId, () => memoriesApi.rebuildFacts(repoId))
}

/** The open proposals; `enabled` is false when facts are off, since the routes 404 then. */
export function useMemoryProposals(repoId: string, enabled: boolean) {
  return useQuery({
    queryKey: memoryKeys.proposals(repoId),
    queryFn: () => memoriesApi.listProposals(repoId),
    enabled,
    retry: retryUnlessClientError,
  })
}

export type ProposalAction = 'accept' | 'reject' | 'regenerate'

/**
 * Accept, reject or regenerate one proposal. Every outcome refreshes the repository's memory
 * queries (list, proposals, facts, files, versions) under `memoryKeys.all`, and so does a failure:
 * a 409 means the proposal's state changed, and the refetch shows how. Accept resolves to the
 * versions it wrote.
 */
export function useProposalAction(repoId: string) {
  const qc = useQueryClient()
  const refresh = () => qc.invalidateQueries({ queryKey: memoryKeys.all(repoId) })
  return useMutation({
    mutationFn: async ({ id, action }: { id: string; action: ProposalAction }) => {
      if (action === 'accept') return memoriesApi.acceptProposal(repoId, id)
      if (action === 'reject') await memoriesApi.rejectProposal(repoId, id)
      else await memoriesApi.regenerateProposal(repoId, id)
      return null
    },
    onSettled: refresh,
  })
}

export function useMemoryVersions(repoId: string, path: string, enabled: boolean) {
  return useInfiniteQuery({
    queryKey: memoryKeys.versions(repoId, path),
    queryFn: ({ pageParam }) => memoriesApi.listVersions(repoId, path, pageParam),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
    enabled,
    retry: retryUnlessClientError,
  })
}

export function useMemoryVersion(repoId: string, versionId: string | null) {
  return useQuery({
    queryKey: memoryKeys.version(repoId, versionId ?? ''),
    queryFn: () => memoriesApi.getVersion(repoId, versionId as string),
    enabled: versionId !== null,
    // A version is immutable, so a cached one never goes stale.
    staleTime: Infinity,
    retry: retryUnlessClientError,
  })
}

export type WriteResult = { kind: 'done'; created: boolean } | { kind: 'blocked'; check: WriteCheck }

/**
 * Writes guarded by a fresh read: unless `force`, each call fetches the file's current head and
 * returns `blocked` when `decideWrite` does not say `ok`. Errors are thrown for the caller to show.
 */
export function useMemoryWrite(repoId: string) {
  const qc = useQueryClient()

  const invalidateAll = useCallback(
    () => qc.invalidateQueries({ queryKey: memoryKeys.all(repoId) }),
    [qc, repoId],
  )

  /** Run a write; on a 403 `memory_write_forbidden`, refresh the list so `can_write` follows. */
  const guarded = useCallback(
    async <T,>(run: () => Promise<T>): Promise<T> => {
      try {
        return await run()
      } catch (err) {
        if (isAxiosError(err) && err.response?.status === 403 && getErrorKey(err) === 'memory_write_forbidden') {
          await qc.invalidateQueries({ queryKey: [...memoryKeys.all(repoId), 'list'] })
        }
        throw err
      }
    },
    [qc, repoId],
  )

  const checkThenPut = useCallback(
    (
      path: string,
      content: string,
      intent: 'update' | 'create',
      expectedVersionId: string | null,
      force = false,
    ): Promise<WriteResult> =>
      guarded(async () => {
        if (!force) {
          const check = decideWrite(intent, expectedVersionId, await memoriesApi.freshFile(repoId, path))
          if (check.kind !== 'ok') return { kind: 'blocked', check }
        }
        const { created } = await memoriesApi.putFile(repoId, path, content)
        await invalidateAll()
        return { kind: 'done', created }
      }),
    [guarded, invalidateAll, repoId],
  )

  const checkThenDelete = useCallback(
    (path: string, expectedVersionId: string, force = false): Promise<WriteResult> =>
      guarded(async () => {
        if (!force) {
          const check = decideWrite('update', expectedVersionId, await memoriesApi.freshFile(repoId, path))
          if (check.kind !== 'ok') return { kind: 'blocked', check }
        }
        await memoriesApi.deleteFile(repoId, path)
        await invalidateAll()
        return { kind: 'done', created: false }
      }),
    [guarded, invalidateAll, repoId],
  )

  return { checkThenPut, checkThenDelete }
}
