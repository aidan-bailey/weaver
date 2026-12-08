// The memory Graph view's model: what each entity and fact looks like as a graph node and edge, how
// two models differ, where a new node starts, and what a hover or selection focuses. Pure and
// client-free, and it imports no rendering library, so a Vitest suite can import it and the layout
// worker and the canvas can share it.
import { entityFacts, type VisibleGraph } from './memoryGraph'
import type { MemoryGraph, MemoryGraphEntity, MemoryGraphFact } from './memoryTypes'

export interface Point {
  x: number
  y: number
}

export type FactStatus = 'current' | 'invalid' | 'older'

export interface EntityAttrs {
  label: string
  size: number
}

export interface FactAttrs {
  source: string
  target: string
  label: string
  status: FactStatus
}

/** The graph as nodes keyed by entity ID and edges keyed by fact ID, in the graph's order. */
export interface GraphModel {
  nodes: Map<string, EntityAttrs>
  edges: Map<string, FactAttrs>
}

/** What turns one model into another; each list holds IDs. */
export interface ModelDiff {
  addNodes: string[]
  dropNodes: string[]
  updateNodes: string[]
  addEdges: string[]
  dropEdges: string[]
  updateEdges: string[]
}

export interface IdSets {
  entities: Set<string>
  facts: Set<string>
}

/** What the view highlights: an entity with its neighbours, a fact with its two entities, or nothing. */
export type Focus = { kind: 'entity'; id: string } | { kind: 'fact'; id: string } | null

export const MIN_NODE_SIZE = 4
export const MAX_NODE_SIZE = 16

/** Invalid wins over older: a fact the panel judged false is drawn as such whichever file states it. */
export function factStatus(f: MemoryGraphFact): FactStatus {
  if (!f.valid) return 'invalid'
  return f.current_in.length === 0 ? 'older' : 'current'
}

/** A node's size grows with the log of its fact count, from `MIN_NODE_SIZE` to `MAX_NODE_SIZE`. */
export function entitySize(factCount: number): number {
  return Math.min(MAX_NODE_SIZE, MIN_NODE_SIZE + 2 * Math.log2(1 + factCount))
}

/**
 * The model for a graph. A fact counts towards its source and, if different, its target, and only
 * when both entities exist; a fact naming a missing entity makes no edge. Parallel facts each keep
 * an edge.
 */
export function graphModel(g: MemoryGraph): GraphModel {
  const known = new Set(g.entities.map((e) => e.id))
  const counts = new Map<string, number>()
  const edges = new Map<string, FactAttrs>()
  for (const f of g.facts) {
    if (!known.has(f.source_entity_id) || !known.has(f.target_entity_id)) continue
    edges.set(f.id, {
      source: f.source_entity_id,
      target: f.target_entity_id,
      label: f.relation,
      status: factStatus(f),
    })
    counts.set(f.source_entity_id, (counts.get(f.source_entity_id) ?? 0) + 1)
    if (f.target_entity_id !== f.source_entity_id) {
      counts.set(f.target_entity_id, (counts.get(f.target_entity_id) ?? 0) + 1)
    }
  }
  const nodes = new Map<string, EntityAttrs>()
  for (const e of g.entities) nodes.set(e.id, { label: e.name, size: entitySize(counts.get(e.id) ?? 0) })
  return { nodes, edges }
}

/**
 * What turns `prev` into `next`. Adds and updates follow `next`'s order, drops follow `prev`'s. An
 * edge whose endpoints changed is dropped and added again, since a graph edge cannot be rewired.
 */
export function diffModels(prev: GraphModel, next: GraphModel): ModelDiff {
  const d: ModelDiff = { addNodes: [], dropNodes: [], updateNodes: [], addEdges: [], dropEdges: [], updateEdges: [] }
  for (const [id, n] of next.nodes) {
    const p = prev.nodes.get(id)
    if (!p) d.addNodes.push(id)
    else if (p.label !== n.label || p.size !== n.size) d.updateNodes.push(id)
  }
  for (const id of prev.nodes.keys()) if (!next.nodes.has(id)) d.dropNodes.push(id)
  const rewired = new Set<string>()
  for (const [id, e] of next.edges) {
    const p = prev.edges.get(id)
    if (!p) d.addEdges.push(id)
    else if (p.source !== e.source || p.target !== e.target) {
      rewired.add(id)
      d.addEdges.push(id)
    } else if (p.label !== e.label || p.status !== e.status) d.updateEdges.push(id)
  }
  for (const id of prev.edges.keys()) if (!next.edges.has(id) || rewired.has(id)) d.dropEdges.push(id)
  return d
}

/** 32-bit FNV-1a of a string's UTF-16 code units. */
function hash(s: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

const UNIT = 2 ** 32

/** A deterministic point in the square `[-scale, scale]` for an ID, so a first layout is repeatable. */
export function seedPosition(id: string, scale: number): Point {
  return {
    x: (hash(id) / UNIT) * 2 * scale - scale,
    y: (hash(`${id}#y`) / UNIT) * 2 * scale - scale,
  }
}

/**
 * Where a new node starts: the mean of its neighbours' positions plus a deterministic offset of at
 * most `jitter` (and at least half of it, so two nodes never stack). With no neighbours it takes its
 * seed position at `fallbackScale`.
 */
export function placeNear(id: string, neighbours: Point[], jitter: number, fallbackScale: number): Point {
  if (neighbours.length === 0) return seedPosition(id, fallbackScale)
  const mx = neighbours.reduce((s, p) => s + p.x, 0) / neighbours.length
  const my = neighbours.reduce((s, p) => s + p.y, 0) / neighbours.length
  const angle = (hash(id) / UNIT) * 2 * Math.PI
  const length = jitter * (0.5 + 0.5 * (hash(`${id}#r`) / UNIT))
  return { x: mx + Math.cos(angle) * length, y: my + Math.sin(angle) * length }
}

/**
 * How a merged node is placed within a frozen frame (the extent of the first layout): the jitter
 * around its placed neighbours is 5% of the frame's diagonal, and a node with none takes a seed
 * position at half the frame's longer side, so it lands inside or near the frame. Both are at least
 * 1, so a frame with no extent (a one-node layout) still keeps nodes apart.
 */
export function placementScales(frame: { x: [number, number]; y: [number, number] }): { jitter: number; fallbackScale: number } {
  const spanX = frame.x[1] - frame.x[0]
  const spanY = frame.y[1] - frame.y[0]
  return {
    jitter: Math.max(1, 0.05 * Math.hypot(spanX, spanY)),
    fallbackScale: Math.max(1, 0.5 * Math.max(spanX, spanY)),
  }
}

/**
 * The visible entity and fact IDs. A fact naming an entity that is not in the view is left out: the
 * canvas never draws it.
 */
export function visibleIds(v: VisibleGraph): IdSets {
  const entities = new Set(v.entities.map((e) => e.id))
  const facts = new Set(v.facts.filter((f) => entities.has(f.source_entity_id) && entities.has(f.target_entity_id)).map((f) => f.id))
  return { entities, facts }
}

/** A hovered entity wins over the selection. */
export function activeFocus(hoveredEntity: string | null, selected: Focus): Focus {
  return hoveredEntity !== null ? { kind: 'entity', id: hoveredEntity } : selected
}

/**
 * The IDs a focus keeps lit: an entity, its neighbours and the visible facts between them (a
 * self-loop has no neighbour but itself), or a fact and its two entities. Null for no focus, or a
 * target that is not in the view.
 */
export function focusSet(v: VisibleGraph, focus: Focus): IdSets | null {
  if (focus === null) return null
  const inView = visibleIds(v)
  if (focus.kind === 'entity') {
    if (!inView.entities.has(focus.id)) return null
    const entities = new Set([focus.id])
    const facts = new Set<string>()
    for (const f of entityFacts(v, focus.id)) {
      if (!inView.facts.has(f.id)) continue
      facts.add(f.id)
      entities.add(f.source_entity_id)
      entities.add(f.target_entity_id)
    }
    return { entities, facts }
  }
  const f = v.facts.find((x) => x.id === focus.id)
  if (!f || !inView.facts.has(f.id)) return null
  return { entities: new Set([f.source_entity_id, f.target_entity_id]), facts: new Set([f.id]) }
}

/**
 * Entities whose name matches the query, case-insensitively: exact matches first, then prefix, then
 * substring; ties by name, then ID. A blank query matches nothing.
 */
export function searchEntities(entities: MemoryGraphEntity[], query: string, limit: number): MemoryGraphEntity[] {
  const q = query.trim().toLowerCase()
  if (q === '') return []
  const ranked: { e: MemoryGraphEntity; rank: number }[] = []
  for (const e of entities) {
    const name = e.name.toLowerCase()
    const rank = name === q ? 0 : name.startsWith(q) ? 1 : name.includes(q) ? 2 : -1
    if (rank >= 0) ranked.push({ e, rank })
  }
  ranked.sort((a, b) => a.rank - b.rank || a.e.name.localeCompare(b.e.name) || a.e.id.localeCompare(b.e.id))
  return ranked.slice(0, limit).map((r) => r.e)
}
