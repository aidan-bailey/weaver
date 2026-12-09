import { collectGraphPages, GRAPH_PAGE_SIZE, type GraphData } from '@/utils/workItemGraphData'
import { listWorkItems, type WorkItem, type WorkItemFilter } from './workitems'
import { listGlobalItems, type GlobalItemFilter, type GlobalScope, type GlobalWorkItem } from './global'

/** Loads a project's matching items, up to the graph's cap, with the relations that touch them. */
export function loadProjectGraph(projectKey: string, filter: WorkItemFilter): Promise<GraphData<WorkItem>> {
  return collectGraphPages((cursor) =>
    listWorkItems(projectKey, { ...filter, limit: GRAPH_PAGE_SIZE, cursor }, { include: 'relations' }),
  )
}

/** Loads the caller's matching items across projects, up to the graph's cap, with the relations that touch them. */
export function loadGlobalGraph(scope: GlobalScope, filter: GlobalItemFilter): Promise<GraphData<GlobalWorkItem>> {
  return collectGraphPages((cursor) =>
    listGlobalItems(scope, { ...filter, limit: GRAPH_PAGE_SIZE, cursor }, { include: 'relations' }),
  )
}
