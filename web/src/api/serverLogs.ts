import { api } from './client'

interface DataResponse<T> {
  data: T
}

export type ServerLogKind = 'api' | 'action' | 'task'
export type ServerLogActorType = 'user' | 'api_key' | 'system_key' | 'agent_session' | 'assistant' | 'system' | 'anonymous'
export type ServerLogOutcome = 'ok' | 'error'
export type ServerLogStatusClass = '2xx' | '3xx' | '4xx' | '5xx'
export type ServerLogRange = '15m' | '1h' | '24h' | '7d'

/** One log entry. Times are UTC ISO strings. A list row never carries `metadata`; the detail response does. */
export interface ServerLogEntry {
  id: string
  time: string
  kind: ServerLogKind
  source: 'api' | 'worker'
  name: string
  trigger?: string
  outcome: ServerLogOutcome
  /** An error key (translate as `errors.<key>`). */
  error_key?: string
  duration_ms: number
  request_id?: string
  method?: string
  path?: string
  status?: number
  remote_addr?: string
  user_agent?: string
  attempt?: number
  actor_type: ServerLogActorType
  user_id?: string
  user_email?: string
  key_type?: string
  key_id?: string
  key_name?: string
  namespace_id?: string
  namespace_slug?: string
  project_id?: string
  work_item_id?: string
  item_display_id?: string
  session_id?: string
  conversation_id?: string
  metadata?: Record<string, unknown>
  size_bytes?: number
}

/** The filter bar's state, which is also what the URL holds. The API's parameter names differ (`serverLogApiParams`). */
export interface ServerLogFilter {
  range?: ServerLogRange
  from?: string
  to?: string
  kind?: ServerLogKind[]
  actor?: ServerLogActorType[]
  status?: ServerLogStatusClass[]
  method?: string
  outcome?: ServerLogOutcome
  q?: string
  request?: string
  item?: string
  session?: string
  user?: string
  key?: string
  /** A slug, or 'none'; system scope only. */
  namespace?: string
}

export type ServerLogScope = { kind: 'system' } | { kind: 'namespace'; slug: string }

export interface ServerLogPage {
  data: ServerLogEntry[]
  /** `cursor` is set only while `has_more` is true. */
  meta: { cursor: string; has_more: boolean }
}

export interface ServerLogStats {
  total_bytes: number
  entries: number
  oldest_at: string | null
  pending: number | null
}

export interface ServerLogRetention {
  max_age_days: number
  max_size_mb: number
}

const RETENTION_PATH = '/admin/settings/server_log_retention'

// These routes are not under `/{namespace}`, so no nsPrefix.
function logsPath(scope: ServerLogScope): string {
  return scope.kind === 'system' ? '/admin/logs' : `/namespaces/${encodeURIComponent(scope.slug)}/logs`
}

export async function listServerLogs(scope: ServerLogScope, params: Record<string, string>, cursor?: string): Promise<ServerLogPage> {
  const res = await api.get<ServerLogPage>(logsPath(scope), { params: cursor ? { ...params, cursor } : params })
  return res.data
}

/** A 404 means the entry was trimmed, or is not in this namespace. */
export async function getServerLog(scope: ServerLogScope, id: string): Promise<ServerLogEntry> {
  const res = await api.get<DataResponse<ServerLogEntry>>(`${logsPath(scope)}/${encodeURIComponent(id)}`)
  return res.data.data
}

/** Aggregates the whole table: call it rarely. */
export async function getServerLogStats(): Promise<ServerLogStats> {
  const res = await api.get<DataResponse<ServerLogStats>>('/admin/logs/stats')
  return res.data.data
}

export async function getServerLogRetention(): Promise<ServerLogRetention> {
  const res = await api.get<DataResponse<ServerLogRetention>>(RETENTION_PATH)
  return res.data.data
}

export async function setServerLogRetention(v: ServerLogRetention): Promise<ServerLogRetention> {
  const res = await api.put<DataResponse<ServerLogRetention>>(RETENTION_PATH, v)
  return res.data.data
}

export async function resetServerLogRetention(): Promise<void> {
  await api.delete(RETENTION_PATH)
}
