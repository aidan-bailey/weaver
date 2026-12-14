import { api } from './client'

/** Why the checks are paused, from the worker's last failed call. */
export interface ItemChecksPause {
  reason: string
  message: string
  since: string
  retry_at: string
}

export interface ItemChecksStatus {
  enabled: boolean
  waiting: number
  paused: ItemChecksPause | null
}

interface DataResponse<T> {
  data: T
}

export async function getItemChecksStatus(): Promise<ItemChecksStatus> {
  const res = await api.get<DataResponse<ItemChecksStatus>>('/admin/item-checks')
  return res.data.data
}

/** Marks every open item due again and answers with the new state. */
export async function recheckAllItems(): Promise<ItemChecksStatus> {
  const res = await api.post<DataResponse<ItemChecksStatus>>('/admin/item-checks/recheck')
  return res.data.data
}
