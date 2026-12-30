import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { getRepoRefs, getRepoTree, getRepoFile } from '@/api/repoCode'

export const repoCodeKey = (repoId: string) => ['repoCode', repoId] as const

const STALE_MS = 60_000

/** Retry once on a network or server failure, never on a 4xx: the answer won't change. */
export function retryUnlessClientError(failureCount: number, error: unknown): boolean {
  const status = isAxiosError(error) ? error.response?.status : undefined
  if (status !== undefined && status >= 400 && status < 500) return false
  return failureCount < 1
}

export function useRepoRefs(repoId: string, enabled: boolean) {
  return useQuery({
    queryKey: [...repoCodeKey(repoId), 'refs', '', ''],
    queryFn: () => getRepoRefs(repoId),
    enabled,
    staleTime: STALE_MS,
    retry: retryUnlessClientError,
  })
}

export function useRepoTree(repoId: string, ref: string | undefined, path: string, enabled: boolean) {
  return useQuery({
    queryKey: [...repoCodeKey(repoId), 'tree', ref ?? '', path],
    queryFn: () => getRepoTree(repoId, ref, path),
    enabled,
    staleTime: STALE_MS,
    retry: retryUnlessClientError,
  })
}

export function useRepoFile(repoId: string, ref: string | undefined, path: string, enabled: boolean) {
  return useQuery({
    queryKey: [...repoCodeKey(repoId), 'file', ref ?? '', path],
    queryFn: () => getRepoFile(repoId, ref, path),
    enabled,
    staleTime: STALE_MS,
    retry: retryUnlessClientError,
  })
}
