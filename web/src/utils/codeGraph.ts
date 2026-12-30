// What the Code graph page draws and where its addresses lead. Client-free (of the API module it
// imports only types), so Vitest can import it.
//
// IDs and names come from the repository, where a function may be called `constructor`: key by them
// in a Map or a Set only.
import type { CodeGraphGroup, CodeGraphOutline, GraphNode, OutlineGroup } from '@/api/codeGraph'
import type { CanvasGraph } from './memoryGraphModel'

/** Two places in the outline's groups, and the number of links between them. */
export type Pair = [number, number, number]

/** How many groups are always drawn, the largest, however small they are. */
const ALWAYS_DRAWN = 150
/** The members a group beyond those needs to be drawn. */
const DRAWN_SIZE = 10
/** The links each group shows, its strongest. */
const LINKS_PER_GROUP = 3

/** The places of the groups that the drawing of all groups holds; `groups` has the largest first. */
export function drawnGroups(groups: OutlineGroup[]): Set<number> {
  return new Set(groups.flatMap((g, place) => (place < ALWAYS_DRAWN || g.size >= DRAWN_SIZE ? [place] : [])))
}

/** The pairs that are drawn: between two drawn groups, and among the strongest three of either. */
export function drawnLinks(links: Pair[], drawn: Set<number>): Pair[] {
  const strongest = links.filter(([a, b]) => drawn.has(a) && drawn.has(b)).sort((x, y) => y[2] - x[2])
  const seen = new Map<number, number>()
  const kept = new Set<Pair>()
  for (const pair of strongest) {
    const ranks = [pair[0], pair[1]].map((group) => {
      const rank = seen.get(group) ?? 0
      seen.set(group, rank + 1)
      return rank
    })
    if (ranks.some((rank) => rank < LINKS_PER_GROUP)) kept.add(pair)
  }
  return links.filter((pair) => kept.has(pair))
}

/** A line's ID, from its ends', so a newer answer keeps every line that is still there. */
const lineId = (from: string, to: string) => `${from}|${to}`

/** The groups as dots, sized by their members, with their strongest links as lines. */
export function groupsCanvas({ groups, group_links }: Pick<CodeGraphOutline, 'groups' | 'group_links'>): CanvasGraph {
  const drawn = drawnGroups(groups)
  return {
    entities: [...drawn].map((place) => ({ id: groups[place].id, name: groups[place].name, weight: groups[place].size })),
    facts: drawnLinks(group_links, drawn).map(([a, b, links]) => ({
      id: lineId(groups[a].id, groups[b].id),
      source_entity_id: groups[a].id,
      target_entity_id: groups[b].id,
      relation: String(links),
      status: 'current',
    })),
  }
}

/** One group's members as dots, with the links between them. A guess is drawn paler, with "~" before its relation. */
export function groupCanvas({ nodes, links }: Pick<CodeGraphGroup, 'nodes' | 'links'>): CanvasGraph {
  return {
    entities: nodes.map((n) => ({ id: n.id, name: n.name })),
    facts: links.map((l) => ({
      id: lineId(nodes[l.from].id, nodes[l.to].id),
      source_entity_id: nodes[l.from].id,
      target_entity_id: nodes[l.to].id,
      relation: l.guess ? `~${l.relation}` : l.relation,
      status: l.guess ? 'older' : 'current',
    })),
  }
}

/** Whether the graph has more groups than the answer names. */
export function leavesOutGroups({ counts, groups }: Pick<CodeGraphOutline, 'counts' | 'groups'>): boolean {
  return counts.groups > groups.length
}

/** What a group's answer lacks. Its `truncated` alone doesn't say: links and linked groups are cut too. */
export function leftOutOfGroup({ group, nodes, truncated }: Pick<CodeGraphGroup, 'group' | 'nodes' | 'truncated'>): 'members' | 'links' | null {
  if (group.size > nodes.length) return 'members'
  return truncated ? 'links' : null
}

/** Where a node is, as text; a file has no line. */
export function nodePlace({ path, line }: Pick<GraphNode, 'path' | 'line'>): string {
  return line > 0 ? `${path}:${line}` : path
}

/** What the page's address says: the group and the node of its panel ('' for none), and whether the group is drawn. */
export interface GraphAddress {
  group: string
  node: string
  draw: boolean
}

export function readGraphAddress(params: URLSearchParams): GraphAddress {
  const group = params.get('group') ?? ''
  return { group, node: params.get('node') ?? '', draw: group !== '' && params.get('draw') === '1' }
}

/** The page's address under a repository's base path; `draw` means nothing without a group, so it is left out then. */
export function codeGraphPath(base: string, { group = '', node = '', draw = false }: Partial<GraphAddress> = {}): string {
  const query = new URLSearchParams()
  if (group) query.set('group', group)
  if (node) query.set('node', node)
  if (group && draw) query.set('draw', '1')
  const qs = query.toString()
  return `${base}/graph${qs ? `?${qs}` : ''}`
}

/** Why a build can fail; the texts are `errors.<key>`. */
const FAILURES = new Set([
  'code_graph_extractor_missing',
  'code_graph_extractor_blocked',
  'code_graph_extractor_version',
  'code_graph_timeout',
  'code_graph_too_large',
  'code_graph_extract_failed',
])

export function isCodeGraphFailure(errorKey: string | undefined): boolean {
  return errorKey !== undefined && FAILURES.has(errorKey)
}

const BUILDING_POLL_MS = 15_000
const WAITING_POLL_MS = 60_000

/** How soon to ask for the graph again. A refusal decides before `data`, which is an older answer then. */
export function codeGraphRefetchInterval(data: { behind: boolean } | undefined, errorKey: string | undefined): number | false {
  if (errorKey === 'code_graph_not_ready') return BUILDING_POLL_MS
  if (isCodeGraphFailure(errorKey)) return WAITING_POLL_MS
  return errorKey === undefined && data?.behind ? WAITING_POLL_MS : false
}

/** The options that make a counted text say its number as the language writes it ("15,363"). */
export function counted(count: number, language: string): { count: number; replace: { count: string } } {
  return { count, replace: { count: count.toLocaleString(language) } }
}
