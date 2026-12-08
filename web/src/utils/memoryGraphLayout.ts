// ForceAtlas2 layout for the memory graph. Only the layout worker
// (src/workers/memoryGraphLayout.worker.ts) imports this module's values, so
// ForceAtlas2 stays out of every main-thread chunk; the canvas imports types
// from here and nothing else.
import Graph from 'graphology'
import forceAtlas2 from 'graphology-layout-forceatlas2'
import type { Point } from './memoryGraphModel'

export interface LayoutInput {
  nodes: { id: string; x: number; y: number }[]
  edges: [source: string, target: string][]
}

export type LayoutPositions = Record<string, Point>

export interface LayoutRequest {
  id: number
  input: LayoutInput
  /** Defaults to `layoutIterations(input.nodes.length)` in the worker. */
  iterations?: number
}

export interface LayoutResponse {
  id: number
  positions: LayoutPositions
}

/** Fewer iterations for bigger graphs, so a layout stays within a few seconds. */
export function layoutIterations(nodeCount: number): number {
  if (nodeCount <= 500) return 500
  if (nodeCount <= 2000) return 300
  return 150
}

/** Runs ForceAtlas2 from the nodes' seed positions; deterministic for one input. */
export function computeLayout(input: LayoutInput, iterations: number): LayoutPositions {
  if (input.nodes.length === 0) return {}
  const graph = new Graph({ multi: true, allowSelfLoops: true })
  for (const n of input.nodes) graph.addNode(n.id, { x: n.x, y: n.y })
  for (const [source, target] of input.edges) graph.addEdge(source, target)
  return forceAtlas2(graph, {
    iterations,
    settings: { ...forceAtlas2.inferSettings(graph), barnesHutOptimize: true },
  })
}
