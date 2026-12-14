import { api, nsPrefix } from './client'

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

export type FindingKind = 'duplicate' | 'overlap' | 'conflict' | 'stale' | 'self_stale'

/** One stored item check finding, as the item asked about shows it: `statement` is its own side. */
export interface ItemFinding {
  id: string
  kind: FindingKind
  confidence: 'high' | 'medium'
  explanation: string
  statement: string
  other_statement: string
  other: {
    display_id: string
    project_key: string
    item_number: number
    title: string
    status: string
    status_category: string
  }
  dismissed_at: string | null
  dismissed_by: string | null
  created_at: string
  updated_at: string
}

function findingsPath(projectKey: string, itemNumber: number): string {
  return `${nsPrefix()}/projects/${projectKey}/items/${itemNumber}/findings`
}

export async function listFindings(projectKey: string, itemNumber: number, includeDismissed: boolean): Promise<ItemFinding[]> {
  const res = await api.get<DataResponse<ItemFinding[]>>(
    `${findingsPath(projectKey, itemNumber)}${includeDismissed ? '?include_dismissed=true' : ''}`,
  )
  return res.data.data
}

export async function dismissFinding(projectKey: string, itemNumber: number, findingId: string): Promise<void> {
  await api.post(`${findingsPath(projectKey, itemNumber)}/${findingId}/dismiss`)
}

export async function restoreFinding(projectKey: string, itemNumber: number, findingId: string): Promise<void> {
  await api.post(`${findingsPath(projectKey, itemNumber)}/${findingId}/restore`)
}
