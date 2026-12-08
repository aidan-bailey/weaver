// The memory graph's layout: Louvain communities, a cluster-weighted ForceAtlas2 run per main
// component, the small components packed in a block beside them, and an overlap-removal pass. Only
// the layout worker (src/workers/memoryGraphLayout.worker.ts) imports this module's values, so
// Louvain, ForceAtlas2 and Noverlap stay out of every main-thread chunk; the canvas imports types
// from here and nothing else.
import Graph from 'graphology'
import louvain from 'graphology-communities-louvain'
import forceAtlas2 from 'graphology-layout-forceatlas2'
import noverlap from 'graphology-layout-noverlap'
import { nodeRadius, type Point } from './memoryGraphModel'
import {
  boxOf,
  connectedComponents,
  packBlock,
  placeMainRow,
  splitComponents,
  unitPerPixel,
  type View,
} from './memoryGraphPacking'

export interface LayoutNode {
  id: string
  x: number
  y: number
  facts: number
}

export interface LayoutInput {
  nodes: LayoutNode[]
  edges: [source: string, target: string][]
  view: View
}

export type LayoutPositions = Record<string, Point>
export type LayoutClusters = Record<string, number>

export interface LayoutResult {
  positions: LayoutPositions
  clusters: LayoutClusters
}

export interface LayoutRequest {
  id: number
  input: LayoutInput
  /** Defaults to `layoutIterations(input.nodes.length)` in the worker. */
  iterations?: number
}

export interface LayoutResponse {
  id: number
  positions: LayoutPositions
  clusters: LayoutClusters
}

/** The most iterations of each overlap-removal pass; more only adds time, the packing is settled by then. */
const NOVERLAP_MAX_ITERATIONS = 40

/** The pull of a link between two clusters, relative to 1 for a link inside one. */
export const INTER_CLUSTER_WEIGHT = 0.02

/**
 * Fewer ForceAtlas2 iterations for bigger graphs, so a first layout stays within a few seconds.
 * Measured in a browser: 1,321 entities at 1000 iterations took 2.6 s; 3,303 at 300 took 3.4 s.
 * Fewer than that leaves a big graph unsettled, and the overlap pass then presses it into a
 * uniform disc with the clusters mixed.
 */
export function layoutIterations(nodeCount: number): number {
  if (nodeCount <= 1500) return 1000
  if (nodeCount <= 2500) return 500
  if (nodeCount <= 4000) return 300
  return 150
}

/** A small seeded generator, so Louvain's random walk gives one answer for one graph. */
function mulberry32(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

/** Louvain communities of the undirected graph, `id → cluster number`; deterministic for one input. */
export function detectClusters(ids: string[], edges: [string, string][]): LayoutClusters {
  const graph = new Graph({ type: 'undirected', multi: false, allowSelfLoops: false })
  for (const id of [...ids].sort()) graph.addNode(id)
  for (const [source, target] of edges) {
    if (source === target || !graph.hasNode(source) || !graph.hasNode(target)) continue
    graph.mergeEdge(source, target)
  }
  if (graph.order === 0) return {}
  if (graph.size === 0) return Object.fromEntries(graph.nodes().map((id, i) => [id, i]))
  return louvain(graph, { rng: mulberry32(1), resolution: 1 })
}

/** ForceAtlas2 on one main component, from its seeds, links inside a cluster pulling harder than links between. */
function layoutComponent(
  ids: string[],
  edges: [string, string][],
  seeds: Map<string, LayoutNode>,
  clusters: LayoutClusters,
  iterations: number,
): LayoutPositions {
  const n = ids.length
  const graph = new Graph({ multi: true, allowSelfLoops: true })
  for (const id of ids) graph.addNode(id, { x: seeds.get(id)!.x, y: seeds.get(id)!.y })
  for (const [source, target] of edges) {
    if (!graph.hasNode(source) || !graph.hasNode(target)) continue
    graph.addEdge(source, target, { weight: clusters[source] === clusters[target] ? 1 : INTER_CLUSTER_WEIGHT })
  }
  return forceAtlas2(graph, {
    iterations,
    settings: {
      ...forceAtlas2.inferSettings(graph),
      linLogMode: false,
      outboundAttractionDistribution: false,
      strongGravityMode: false,
      gravity: 1,
      scalingRatio: 1,
      slowDown: 1 + Math.log(n),
      barnesHutOptimize: n > 200,
      edgeWeightInfluence: 1,
    },
  })
}

/** Pushes apart the nodes of one main component whose discs, at `unit` graph units per pixel, would overlap. */
function removeOverlaps(ids: string[], positions: LayoutPositions, facts: (id: string) => number, unit: number): void {
  const graph = new Graph()
  for (const id of ids) {
    graph.addNode(id, { x: positions[id].x, y: positions[id].y, size: (nodeRadius(facts(id)) + 1.2) * unit })
  }
  noverlap.assign(graph, {
    maxIterations: NOVERLAP_MAX_ITERATIONS,
    settings: { margin: 0.6 * unit, ratio: 1, speed: 3, gridSize: 40 },
  })
  for (const id of ids) positions[id] = { x: graph.getNodeAttribute(id, 'x'), y: graph.getNodeAttribute(id, 'y') }
}

/**
 * Lays the graph out: clusters by Louvain, each main component by cluster-weighted ForceAtlas2 and
 * set side by side, the small components packed in a block to their right, then two passes of
 * overlap removal. Deterministic for one input.
 */
export function computeLayout(input: LayoutInput, iterations: number): LayoutResult {
  if (input.nodes.length === 0) return { positions: {}, clusters: {} }
  const ids = input.nodes.map((n) => n.id)
  const seeds = new Map(input.nodes.map((n) => [n.id, n]))
  const facts = (id: string) => seeds.get(id)!.facts
  const radiusPx = (id: string) => nodeRadius(facts(id))

  const clusters = detectClusters(ids, input.edges)
  const { main, small } = splitComponents(connectedComponents(ids, input.edges))

  const positions: LayoutPositions = {}
  for (const component of main) {
    const inside = new Set(component)
    const edges = input.edges.filter(([s, t]) => inside.has(s) && inside.has(t))
    Object.assign(positions, layoutComponent(component, edges, seeds, clusters, iterations))
  }

  const arrange = (): number => {
    Object.assign(positions, placeMainRow(main, positions))
    const mainBox = boxOf(positions, main.flat())
    const unit = unitPerPixel(mainBox, input.view)
    Object.assign(positions, packBlock(small, radiusPx, unit, mainBox))
    return unit
  }
  arrange()

  for (let pass = 0; pass < 2; pass++) {
    const unit = unitPerPixel(boxOf(positions, ids), input.view)
    for (const component of main) removeOverlaps(component, positions, facts, unit)
    arrange()
  }
  return { positions, clusters }
}
