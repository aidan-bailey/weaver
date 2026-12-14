import { useQueries, useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import {
  getTransitionActionOptions,
  listTransitionActions,
  createTransitionAction,
  updateTransitionAction,
  deleteTransitionAction,
  reorderTransitionActions,
  type TransitionAction,
  type TransitionActionInput,
  type TransitionActionPatch,
} from '@/api/transitionActions'

export function transitionActionsKey(workflowId: string, transitionId: string) {
  return ['workflows', workflowId, 'transitions', transitionId, 'actions'] as const
}

/** The agents a move may run, from the rule set the server validates an action against. */
export function useTransitionActionOptions() {
  return useQuery({
    queryKey: ['transition-action-options'],
    queryFn: getTransitionActionOptions,
  })
}

/**
 * Loads the action list of each transition in one go. A list that failed to
 * load is reported in `failed` and left out of `lists`, so one broken
 * transition doesn't hide the others.
 */
export function useTransitionActionLists(workflowId: string, transitionIds: readonly string[]) {
  const results = useQueries({
    queries: transitionIds.map((transitionId) => ({
      queryKey: transitionActionsKey(workflowId, transitionId),
      queryFn: () => listTransitionActions(workflowId, transitionId),
      enabled: !!workflowId,
    })),
  })

  const lists: Record<string, TransitionAction[] | undefined> = {}
  const failed = new Set<string>()
  let isLoading = false
  results.forEach((result, i) => {
    const transitionId = transitionIds[i]
    lists[transitionId] = result.data
    if (result.isError) failed.add(transitionId)
    if (result.isLoading) isLoading = true
  })
  return { lists, failed: failed as ReadonlySet<string>, isLoading }
}

export function useCreateTransitionAction(workflowId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ transitionId, input }: { transitionId: string; input: TransitionActionInput }) =>
      createTransitionAction(workflowId, transitionId, input),
    onSettled: (_data, _err, { transitionId }) =>
      qc.invalidateQueries({ queryKey: transitionActionsKey(workflowId, transitionId) }),
  })
}

export function useUpdateTransitionAction(workflowId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({
      transitionId,
      actionId,
      patch,
    }: {
      transitionId: string
      actionId: string
      patch: TransitionActionPatch
    }) => updateTransitionAction(workflowId, transitionId, actionId, patch),
    onSettled: (_data, _err, { transitionId }) =>
      qc.invalidateQueries({ queryKey: transitionActionsKey(workflowId, transitionId) }),
  })
}

export function useDeleteTransitionAction(workflowId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ transitionId, actionId }: { transitionId: string; actionId: string }) =>
      deleteTransitionAction(workflowId, transitionId, actionId),
    onSettled: (_data, _err, { transitionId }) =>
      qc.invalidateQueries({ queryKey: transitionActionsKey(workflowId, transitionId) }),
  })
}

export function useReorderTransitionActions(workflowId: string) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: ({ transitionId, actionIds }: { transitionId: string; actionIds: string[] }) =>
      reorderTransitionActions(workflowId, transitionId, actionIds),
    onSettled: (_data, _err, { transitionId }) =>
      qc.invalidateQueries({ queryKey: transitionActionsKey(workflowId, transitionId) }),
  })
}
