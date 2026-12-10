import { useQuery, type UseQueryResult } from '@tanstack/react-query'
import { loadGlobalGraph, loadProjectGraph } from '@/api/workItemGraph'
import type { GlobalItemFilter, GlobalScope } from '@/api/global'
import type { WorkItemFilter } from '@/api/workitems'
import type { GraphData, GraphItem } from '@/utils/workItemGraphData'

export type GraphSource =
  | { kind: 'project'; projectKey: string; filter: WorkItemFilter }
  | { kind: 'global'; scope: GlobalScope; filter: GlobalItemFilter }

/**
 * The project key starts `['projects', projectKey, 'items']`, so the item
 * mutations' invalidations of that prefix reach the graph. `cursor` and
 * `limit` are left out of the key: paging supplies them.
 */
export function graphQueryKey(source: GraphSource): unknown[] {
  const keyFilter = { ...source.filter, cursor: undefined, limit: undefined }
  return source.kind === 'project'
    ? ['projects', source.projectKey, 'items', 'graph', keyFilter]
    : ['global', 'items', 'graph', source.scope, keyFilter]
}

/** Identifies one graph's layout: a new value means a new load, which lays out afresh. */
export function graphLayoutKey(source: GraphSource): string {
  return JSON.stringify(graphQueryKey(source))
}

/**
 * Every item matching the source's filter, up to the graph's cap, with its
 * relations. There is no `placeholderData`: a new key starts empty, so a new
 * load never reuses the previous layout.
 */
export function useWorkItemGraph(
  source: GraphSource,
  opts: { enabled: boolean; refetchInterval?: number },
): UseQueryResult<GraphData<GraphItem>> {
  return useQuery({
    queryKey: graphQueryKey(source),
    queryFn: (): Promise<GraphData<GraphItem>> =>
      source.kind === 'project' ? loadProjectGraph(source.projectKey, source.filter) : loadGlobalGraph(source.scope, source.filter),
    enabled: opts.enabled && (source.kind === 'global' || !!source.projectKey),
    refetchInterval: opts.refetchInterval || false,
  })
}
