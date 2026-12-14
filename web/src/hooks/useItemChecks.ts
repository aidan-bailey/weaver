import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { dismissFinding, getItemChecksStatus, listFindings, recheckAllItems, restoreFinding } from '@/api/itemChecks'
import { invalidateWorkItemQueries } from '@/hooks/useWorkItems'
import { usePublicSettings } from '@/hooks/useSystemSettings'

/** Whether item checks is on, from the public settings; false until they load. */
export function useItemChecksOn(): boolean {
  return usePublicSettings().data?.feature_item_checks === true
}

export const itemChecksStatusKey = ['item-checks', 'status'] as const

/** The count waiting and the paused state; polled while item checks is on, not fetched while it is off. */
export function useItemChecksStatus(enabled: boolean) {
  return useQuery({
    queryKey: itemChecksStatusKey,
    queryFn: getItemChecksStatus,
    enabled,
    refetchInterval: enabled ? 15_000 : false,
  })
}

/** Writes the status the server answers with into the status query. */
export function useRecheckAllItems() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: recheckAllItems,
    onSuccess: (status) => {
      qc.setQueryData(itemChecksStatusKey, status)
    },
  })
}

/** Under the item's own key prefix, so every update of the item refetches its findings. */
export function itemFindingsKey(projectKey: string, itemNumber: number) {
  return ['projects', projectKey, 'items', itemNumber, 'findings'] as const
}

/** The item's findings, dismissed ones included; not fetched while item checks is off. */
export function useItemFindings(projectKey: string, itemNumber: number, enabled: boolean) {
  return useQuery({
    queryKey: itemFindingsKey(projectKey, itemNumber),
    queryFn: () => listFindings(projectKey, itemNumber, true),
    enabled,
  })
}

/** Dismisses a finding, then refreshes the item's queries, the lists and their row marks. */
export function useDismissFinding(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (findingId: string) => dismissFinding(projectKey, itemNumber, findingId),
    onSuccess: () => invalidateWorkItemQueries(qc, projectKey, itemNumber),
  })
}

/** Restores a dismissed finding, then refreshes the same queries. */
export function useRestoreFinding(projectKey: string, itemNumber: number) {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (findingId: string) => restoreFinding(projectKey, itemNumber, findingId),
    onSuccess: () => invalidateWorkItemQueries(qc, projectKey, itemNumber),
  })
}
