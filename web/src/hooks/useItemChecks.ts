import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getItemChecksStatus, recheckAllItems } from '@/api/itemChecks'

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
