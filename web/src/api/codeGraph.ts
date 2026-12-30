import { api } from './client'

interface DataResponse<T> {
  data: T
}

/** What an answer was read from; every one says so. */
export interface CodeGraphMeta {
  commit: string
  built_at: string
  /** The default branch's newest commit; the graph is `behind` when it differs from `commit`. */
  head_commit: string
  behind: boolean
  /** The source files of the commit, and those the graph has. */
  files: number
  files_read: number
  /** Why the newest build failed, while an older graph is still answered. */
  last_error: { error_key: string; message: string } | null
}

export interface GroupRef {
  /** The ID of the member the group is named after. */
  id: string
  name: string
  place: string
}

/** A function, a type or a file. Its texts are the repository's own: a stranger's. */
export interface GraphNode {
  id: string
  name: string
  path: string
  /** 0 for a file. */
  line: number
  kind: 'file' | 'function' | 'definition'
  links: number
  comment?: string
}

export type GroupedNode = GraphNode & { group: GroupRef }

/** A link between two places in the answer's `nodes`. */
export interface CodeGraphLink {
  from: number
  to: number
  relation: string
  guess: boolean
}

export interface OutlineGroup extends GroupRef {
  size: number
  top: string[]
}

export interface CodeGraphOutline extends CodeGraphMeta {
  counts: { files: number; functions: number; definitions: number; links: number; guesses: number; groups: number }
  /** The largest first. */
  groups: OutlineGroup[]
  /** Two places in `groups` and the number of links between them, the most linked first. */
  group_links: [number, number, number][]
  /** Whether a list was cut. */
  truncated: boolean
}

export interface CodeGraphGroup extends CodeGraphMeta {
  group: GroupRef & { size: number }
  /** The most linked first. */
  nodes: GraphNode[]
  links: CodeGraphLink[]
  linked_groups: (GroupRef & { links: number })[]
  truncated: boolean
}

export interface CodeGraphSearch extends CodeGraphMeta {
  nodes: GroupedNode[]
}

export interface CodeGraphNeighbour {
  node: GroupedNode
  relation: string
  guess: boolean
  /** Whether the link leaves the node asked about. */
  out: boolean
}

export interface CodeGraphNode extends CodeGraphMeta {
  node: GroupedNode
  links: CodeGraphNeighbour[]
  /** The links it has; `links` holds the first of them. */
  total: number
}

/** Repository code routes take no namespace prefix. */
async function get<T>(repoId: string, route: string, params?: Record<string, string | number | boolean>): Promise<T> {
  const res = await api.get<DataResponse<T>>(`/repositories/${repoId}/graph${route}`, { params })
  return res.data.data
}

export const codeGraphApi = {
  outline: (repoId: string) => get<CodeGraphOutline>(repoId, ''),
  group: (repoId: string, id: string) => get<CodeGraphGroup>(repoId, '/group', { name: id }),
  node: (repoId: string, id: string) => get<CodeGraphNode>(repoId, '/node', { id }),
  /** The best `limit` matches, without the nodes around them. */
  search: (repoId: string, question: string, limit: number) =>
    get<CodeGraphSearch>(repoId, '/search', { q: question, expand: false, limit }),
}
