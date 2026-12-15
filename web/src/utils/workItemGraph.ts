import type { ItemLabel } from '@/api/labelTypes'
import type { RelatedItem, RelationEdge, WorkItemRepoSummary } from '@/api/workitems'
import type { GraphData, GraphItem } from './workItemGraphData'

export type EdgeKind = 'subItem' | 'blocks' | 'relatesTo' | 'duplicates' | 'causedBy'

export interface NodeStates {
  canStart: boolean
  blocked: boolean
  readyToClose: boolean
}

/** What the card's Details part shows of a loaded item. */
export interface GraphNodeDetail {
  description: string | null
  labels: ItemLabel[]
  milestoneId: string | null
  /** `YYYY-MM-DD`, as the API sends it. */
  dueDate: string | null
  createdAt: string
  updatedAt: string
  /** Empty when the row carries none. */
  repositories: WorkItemRepoSummary[]
}

export interface GraphNode extends NodeStates {
  id: string
  displayId: string
  title: string
  status: string
  /** The status's category; '' when the workflow doesn't know the status. */
  category: string
  /** Null on a stand-in parent, whose summary carries no type. */
  type: string | null
  /** Null on a stand-in, which carries no priority. */
  priority: string | null
  /** Null when unset, and on a stand-in, which carries no complexity. */
  complexity: string | null
  /** The assignee's user ID; null when unassigned, and on a stand-in. */
  assigneeId: string | null
  /** The sub-item rollup; null on a stand-in, which isn't loaded. */
  subItems: { total: number; completed: number } | null
  namespaceSlug: string
  projectKey: string
  itemNumber: number
  /** An item the list didn't load, drawn only because a line reaches it. */
  standIn: boolean
  /** Null on a stand-in, which isn't loaded. */
  detail: GraphNodeDetail | null
}

export interface GraphEdge {
  key: string
  kind: EdgeKind
  source: string
  target: string
}

export interface WorkItemGraph {
  nodes: Map<string, GraphNode>
  edges: GraphEdge[]
  /** Nodes with a line, a sub-item rollup, or a stand-in's own presence. */
  linked: Set<string>
  /** The other nodes: loaded items with no line and no sub-items. */
  unlinked: Set<string>
}

export interface NodeLinks {
  parent: GraphNode | null
  subItems: GraphNode[]
  blockedBy: GraphNode[]
  blocks: GraphNode[]
  relatesTo: GraphNode[]
  duplicates: GraphNode[]
  duplicatedBy: GraphNode[]
  causedBy: GraphNode[]
  causes: GraphNode[]
}

export type GraphViewState = 'loading' | 'error' | 'empty' | 'nothingLinked' | 'graph'

const NO_STATES: NodeStates = { canStart: false, blocked: false, readyToClose: false }

/**
 * The states drawn on a node. `completed` is the API rollup's, which counts
 * cancelled sub-items too, so an open parent whose sub-items are all done or
 * cancelled is ready to close. An unknown category ('') gets no state but
 * `blocked`.
 */
export function itemStates(
  category: string,
  openBlockers: number,
  subItems: { total: number; completed: number } | null,
): NodeStates {
  const open = category === 'todo' || category === 'in_progress'
  return {
    canStart: category === 'todo' && openBlockers === 0,
    blocked: openBlockers > 0,
    readyToClose: open && subItems !== null && subItems.total > 0 && subItems.completed === subItems.total,
  }
}

function itemNode(item: GraphItem, home: string): GraphNode {
  const category = item.status_category ?? ''
  const subItems = item.sub_item_summary
    ? { total: item.sub_item_summary.total, completed: item.sub_item_summary.completed }
    : { total: 0, completed: 0 }
  return {
    id: item.id,
    displayId: item.display_id,
    title: item.title,
    status: item.status,
    category,
    type: item.type,
    priority: item.priority,
    complexity: item.complexity ?? null,
    assigneeId: item.assignee_id ?? null,
    subItems,
    namespaceSlug: item.namespace_slug ?? home,
    projectKey: item.project_key,
    itemNumber: item.item_number,
    standIn: false,
    detail: {
      description: item.description,
      labels: item.label_details,
      milestoneId: item.milestone_id,
      dueDate: item.due_date,
      createdAt: item.created_at,
      updatedAt: item.updated_at,
      repositories: item.repositories ?? [],
    },
    ...itemStates(category, item.blocker_summary?.open ?? 0, subItems),
  }
}

function relatedNode(r: RelatedItem): GraphNode {
  return {
    id: r.id,
    displayId: r.display_id,
    title: r.title,
    status: r.status,
    category: r.status_category,
    type: r.type,
    priority: null,
    complexity: null,
    assigneeId: null,
    subItems: null,
    namespaceSlug: r.namespace_slug,
    projectKey: r.project_key,
    itemNumber: r.item_number,
    standIn: true,
    detail: null,
    ...NO_STATES,
  }
}

function parentNode(parent: NonNullable<GraphItem['parent']>, child: GraphNode): GraphNode {
  return {
    id: parent.id,
    displayId: parent.display_id,
    title: parent.title,
    status: parent.status,
    category: parent.status_category,
    type: null,
    priority: null,
    complexity: null,
    assigneeId: null,
    subItems: null,
    namespaceSlug: child.namespaceSlug,
    projectKey: parent.project_key,
    itemNumber: parent.item_number,
    standIn: true,
    detail: null,
    ...NO_STATES,
  }
}

/** The relation types the graph draws; the rest are dropped. */
function relationEdge(r: RelationEdge): Omit<GraphEdge, 'key'> | null {
  switch (r.relation_type) {
    case 'blocks':
      return { kind: 'blocks', source: r.source_id, target: r.target_id }
    case 'blocked_by':
      return { kind: 'blocks', source: r.target_id, target: r.source_id }
    case 'relates_to':
      return { kind: 'relatesTo', source: r.source_id, target: r.target_id }
    case 'duplicates':
      return { kind: 'duplicates', source: r.source_id, target: r.target_id }
    case 'caused_by':
      return { kind: 'causedBy', source: r.source_id, target: r.target_id }
    default:
      return null
  }
}

/**
 * Turns loaded items and their relations into nodes and edges. Nodes are keyed
 * by item ID (a display ID repeats across namespaces) and the first node made
 * for an ID stays: items, then related items, then parent summaries.
 */
export function buildWorkItemGraph(
  data: Pick<GraphData<GraphItem>, 'items' | 'relations' | 'relatedItems'>,
  home: { namespaceSlug: string },
): WorkItemGraph {
  const nodes = new Map<string, GraphNode>()
  for (const item of data.items) {
    if (!nodes.has(item.id)) nodes.set(item.id, itemNode(item, home.namespaceSlug))
  }
  for (const r of data.relatedItems) {
    if (!nodes.has(r.id)) nodes.set(r.id, relatedNode(r))
  }
  for (const item of data.items) {
    const child = nodes.get(item.id)
    if (item.parent && child && !nodes.has(item.parent.id)) {
      nodes.set(item.parent.id, parentNode(item.parent, child))
    }
  }

  const edges: GraphEdge[] = []
  const keys = new Set<string>()
  for (const item of data.items) {
    if (!item.parent) continue
    const key = `sub:${item.id}`
    if (keys.has(key)) continue
    keys.add(key)
    edges.push({ key, kind: 'subItem', source: item.id, target: item.parent.id })
  }
  const blockPairs = new Set<string>()
  for (const r of data.relations) {
    if (keys.has(r.id)) continue
    const edge = relationEdge(r)
    if (!edge || !nodes.has(edge.source) || !nodes.has(edge.target)) continue
    if (edge.kind === 'blocks') {
      const pair = `${edge.source}>${edge.target}`
      if (blockPairs.has(pair)) continue
      blockPairs.add(pair)
    }
    keys.add(r.id)
    edges.push({ key: r.id, ...edge })
  }

  const linked = new Set<string>()
  for (const e of edges) {
    linked.add(e.source)
    linked.add(e.target)
  }
  const unlinked = new Set<string>()
  for (const node of nodes.values()) {
    if (node.standIn || (node.subItems?.total ?? 0) > 0) linked.add(node.id)
    if (!linked.has(node.id)) unlinked.add(node.id)
  }
  return { nodes, edges, linked, unlinked }
}

/**
 * Nodes for the Find box: display IDs that start with the query first, then
 * titles that contain it. Searches every node, hidden unlinked ones included.
 */
export function findGraphNodes(graph: WorkItemGraph, query: string, limit = 8): GraphNode[] {
  const q = query.trim().toLowerCase()
  if (!q) return []
  const byId: GraphNode[] = []
  const byTitle: GraphNode[] = []
  for (const node of graph.nodes.values()) {
    if (node.displayId.toLowerCase().startsWith(q)) byId.push(node)
    else if (node.title.toLowerCase().includes(q)) byTitle.push(node)
  }
  return [...byId, ...byTitle].slice(0, limit)
}

/** A node's neighbours by kind, each list in edge order and without repeats. */
export function nodeLinks(graph: WorkItemGraph, id: string): NodeLinks {
  const lists = {
    subItems: new Set<string>(),
    blockedBy: new Set<string>(),
    blocks: new Set<string>(),
    relatesTo: new Set<string>(),
    duplicates: new Set<string>(),
    duplicatedBy: new Set<string>(),
    causedBy: new Set<string>(),
    causes: new Set<string>(),
  }
  let parent: string | null = null
  for (const e of graph.edges) {
    const out = e.source === id
    const into = e.target === id
    if (!out && !into) continue
    switch (e.kind) {
      case 'subItem':
        if (out) parent ??= e.target
        if (into) lists.subItems.add(e.source)
        break
      case 'blocks':
        if (into) lists.blockedBy.add(e.source)
        if (out) lists.blocks.add(e.target)
        break
      case 'relatesTo':
        lists.relatesTo.add(out ? e.target : e.source)
        break
      case 'duplicates':
        if (out) lists.duplicates.add(e.target)
        if (into) lists.duplicatedBy.add(e.source)
        break
      case 'causedBy':
        if (out) lists.causedBy.add(e.target)
        if (into) lists.causes.add(e.source)
        break
    }
  }
  const nodesOf = (ids: Set<string>): GraphNode[] =>
    [...ids].flatMap((nodeId) => {
      const node = graph.nodes.get(nodeId)
      return node ? [node] : []
    })
  return {
    parent: parent === null ? null : (graph.nodes.get(parent) ?? null),
    subItems: nodesOf(lists.subItems),
    blockedBy: nodesOf(lists.blockedBy),
    blocks: nodesOf(lists.blocks),
    relatesTo: nodesOf(lists.relatesTo),
    duplicates: nodesOf(lists.duplicates),
    duplicatedBy: nodesOf(lists.duplicatedBy),
    causedBy: nodesOf(lists.causedBy),
    causes: nodesOf(lists.causes),
  }
}

/**
 * What the view shows. A failed refetch with a graph in hand keeps the graph:
 * an error replaces the view only while there is nothing to draw.
 */
export function graphViewState(q: {
  graph: WorkItemGraph | null
  isError: boolean
  showUnlinked: boolean
}): GraphViewState {
  if (!q.graph) return q.isError ? 'error' : 'loading'
  if (q.graph.nodes.size === 0) return 'empty'
  if (q.graph.linked.size === 0 && !q.showUnlinked) return 'nothingLinked'
  return 'graph'
}
