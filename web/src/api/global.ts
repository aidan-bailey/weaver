import { api } from './client'
import { workItemFilterParams, type RelatedItem, type RelationEdge, type WorkItem, type WorkItemFilter, type WorkItemListMeta } from './workitems'
import type { Milestone } from './milestones'
import type { SourceRepo } from './repositories'
import type { ActiveAgentSession, AgentAccounts } from './agentSessions'
import type { StatusCategory } from '@/utils/globalView'

// The global endpoints sit at the top of /api/v1, outside any namespace, so
// they are called without `nsPrefix()`.

// --- Types ---

/** Narrows a global list to some namespaces (slugs) and projects (keys); empty means everything the caller can see. */
export interface GlobalScope {
  namespace?: string[]
  project?: string[]
}

/** The per-project item filter, except `status` (names differ per workflow), which `status_category` replaces. */
export interface GlobalItemFilter extends Omit<WorkItemFilter, 'status'> {
  status_category?: StatusCategory[]
}

/** Labels a row with the namespace and project it lives in. */
interface GlobalLabels {
  namespace_slug: string
  namespace_name: string
  namespace_icon: string
  namespace_color: string
  project_name: string
}

export type GlobalWorkItem = WorkItem & GlobalLabels & {
  /** Sent only by the global endpoint. */
  status_category: string
}

export type GlobalMilestone = Milestone & GlobalLabels & { project_key: string }

/** A project in the caller's scope that links a repository. */
export interface GlobalRepoProject {
  namespace_slug: string
  project_key: string
  project_name: string
}

export type GlobalRepo = SourceRepo & Omit<GlobalLabels, 'project_name'> & { projects: GlobalRepoProject[] }

export type GlobalAgentSession = ActiveAgentSession & GlobalLabels & {
  display_id: string
  project_key: string
}

export interface GlobalItemsResponse {
  data: GlobalWorkItem[]
  meta: WorkItemListMeta
  /** Present only with `include=relations`. */
  relations?: RelationEdge[]
  related_items?: RelatedItem[]
}

export interface GlobalPageMeta {
  cursor: string
  has_more: boolean
}

export interface GlobalPage<T> {
  data: T[]
  meta: GlobalPageMeta
}

// --- API Functions ---

export function scopeParams(scope: GlobalScope, params = new URLSearchParams()): URLSearchParams {
  if (scope.namespace?.length) params.set('namespace', scope.namespace.join(','))
  if (scope.project?.length) params.set('project', scope.project.join(','))
  return params
}

function pageParams(scope: GlobalScope, cursor?: string): URLSearchParams {
  const params = scopeParams(scope)
  if (cursor) params.set('cursor', cursor)
  return params
}

export async function listGlobalItems(scope: GlobalScope, filter: GlobalItemFilter = {}, opts: { include?: 'relations' } = {}) {
  const { status_category, ...rest } = filter
  const params = scopeParams(scope, workItemFilterParams(rest))
  if (opts.include) params.set('include', opts.include)
  if (status_category?.length) params.set('status_category', status_category.join(','))
  const res = await api.get<GlobalItemsResponse>('/items', { params })
  return res.data
}

export async function listGlobalMilestones(scope: GlobalScope, opts: { status?: 'open' | 'closed'; cursor?: string } = {}) {
  const params = pageParams(scope, opts.cursor)
  if (opts.status) params.set('status', opts.status)
  const res = await api.get<GlobalPage<GlobalMilestone>>('/milestones', { params })
  return res.data
}

export async function listGlobalRepositories(scope: GlobalScope, opts: { cursor?: string } = {}) {
  const res = await api.get<GlobalPage<GlobalRepo>>('/repositories', { params: pageParams(scope, opts.cursor) })
  return res.data
}

/** The server's cap on an agent-session page (`model.MaxAgentSessionPageLimit`). */
const MAX_AGENT_SESSION_PAGE = 100

/**
 * `includeEnded` asks for each item's latest session, ended ones included, instead of the live sessions. That
 * list holds every item's latest session, so it is read in pages of the largest size the server allows.
 */
export async function listGlobalAgentSessions(scope: GlobalScope, opts: { cursor?: string; includeEnded?: boolean } = {}) {
  const params = pageParams(scope, opts.cursor)
  if (opts.includeEnded) {
    params.set('include_ended', 'true')
    params.set('limit', String(MAX_AGENT_SESSION_PAGE))
  }
  const res = await api.get<GlobalPage<GlobalAgentSession>>('/agent-sessions', { params })
  return res.data
}

/** Loom's accounts and their plan usage across the loom workspaces the scope's sessions run in. */
export async function getAgentAccounts(scope: GlobalScope): Promise<AgentAccounts> {
  const res = await api.get<{ data: AgentAccounts }>('/agent-sessions/accounts', { params: scopeParams(scope) })
  return res.data.data
}
