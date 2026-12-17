import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getRepoSendState, requestRepoSend } from '@/api/repoSend'

/** Re-read the state this often while a send is pending or sending. */
export const SEND_POLL_MS = 2000

export const repoSendKey = (repoId: string, branch: string) => ['repoSend', repoId, branch] as const

export function useRepoSendState(repoId: string, branch: string | undefined, enabled: boolean) {
  return useQuery({
    queryKey: repoSendKey(repoId, branch ?? ''),
    queryFn: () => getRepoSendState(repoId, branch as string),
    enabled: enabled && !!repoId && !!branch,
    retry: false,
    // Every open of the dialog shows the branch as it is now, not as it was.
    staleTime: 0,
    refetchInterval: (query) => {
      const state = query.state.data?.send?.state
      return state === 'pending' || state === 'sending' ? SEND_POLL_MS : false
    },
  })
}

/** The branch's state is read again after a request, accepted or refused: a refusal such as send_branch_moved means the picture changed. */
export function useRequestRepoSend(repoId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: { branch: string; commit: string; upstream_commit: string | null }) => requestRepoSend(repoId, input),
    onSettled: (_data, _err, input) => qc.invalidateQueries({ queryKey: repoSendKey(repoId, input.branch) }),
  })
}
