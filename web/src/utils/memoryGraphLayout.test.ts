import { describe, expect, it } from 'vitest'
import { computeLayout, detectClusters, layoutIterations, type LayoutInput } from './memoryGraphLayout'
import { nodeRadius, seedPosition } from './memoryGraphModel'

// Two groups of 20 densely linked inside, one bridge between them.
function twoGroups(): LayoutInput {
  const ids = (p: string) => Array.from({ length: 20 }, (_, i) => `${p}${String(i).padStart(2, '0')}`)
  const a = ids('a')
  const b = ids('b')
  const edges: [string, string][] = []
  for (const g of [a, b]) for (let i = 0; i < g.length; i++) for (let j = i + 1; j < g.length; j += 3) edges.push([g[i], g[j]])
  edges.push([a[0], b[0]])
  const nodes = [...a, ...b].map((id) => ({ id, ...seedPosition(id, 100), radius: nodeRadius(3) }))
  return { nodes, edges, view: { width: 1300, height: 620 } }
}

const centroid = (pos: Record<string, { x: number; y: number }>, ids: string[]) => ({
  x: ids.reduce((s, id) => s + pos[id].x, 0) / ids.length,
  y: ids.reduce((s, id) => s + pos[id].y, 0) / ids.length,
})

describe('detectClusters', () => {
  it('finds the two groups, the same way every time', () => {
    const { nodes, edges } = twoGroups()
    const c = detectClusters(nodes.map((n) => n.id), edges)
    expect(new Set(nodes.filter((n) => n.id.startsWith('a')).map((n) => c[n.id])).size).toBe(1)
    expect(new Set(nodes.filter((n) => n.id.startsWith('b')).map((n) => c[n.id])).size).toBe(1)
    expect(c.a00).not.toBe(c.b00)
    expect(detectClusters(nodes.map((n) => n.id), edges)).toEqual(c)
  })

  it('ignores self-loops and edges naming unknown ids', () => {
    const c = detectClusters(['x', 'y'], [['x', 'x'], ['x', 'y'], ['x', 'ghost']])
    expect(Object.keys(c).sort()).toEqual(['x', 'y'])
  })
})

describe('computeLayout', () => {
  it('is deterministic for the same input', () => {
    expect(computeLayout(twoGroups(), 200)).toEqual(computeLayout(twoGroups(), 200))
  })

  it('gives every node a finite position and a cluster', () => {
    const input = twoGroups()
    const { positions, clusters } = computeLayout(input, 100)
    const ids = input.nodes.map((n) => n.id).sort()
    expect(Object.keys(positions).sort()).toEqual(ids)
    expect(Object.keys(clusters).sort()).toEqual(ids)
    for (const p of Object.values(positions)) {
      expect(Number.isFinite(p.x)).toBe(true)
      expect(Number.isFinite(p.y)).toBe(true)
    }
  })

  it('lays the two groups out apart: each tighter than the gap between them', () => {
    const { positions } = computeLayout(twoGroups(), 300)
    const a = twoGroups().nodes.map((n) => n.id).filter((id) => id.startsWith('a'))
    const b = twoGroups().nodes.map((n) => n.id).filter((id) => id.startsWith('b'))
    const ca = centroid(positions, a)
    const cb = centroid(positions, b)
    const gap = Math.hypot(ca.x - cb.x, ca.y - cb.y)
    for (const [ids, c] of [[a, ca], [b, cb]] as const) {
      const spread = ids.reduce((s, id) => s + Math.hypot(positions[id].x - c.x, positions[id].y - c.y), 0) / ids.length
      expect(spread).toBeLessThan(0.5 * gap)
    }
  })

  it('sets a small component to the right of the main one', () => {
    const base = twoGroups()
    const input: LayoutInput = {
      ...base,
      nodes: [...base.nodes, ...['p1', 'p2'].map((id) => ({ id, ...seedPosition(id, 100), radius: nodeRadius(1) }))],
      edges: [...base.edges, ['p1', 'p2']],
    }
    const { positions } = computeLayout(input, 200)
    const mainMaxX = Math.max(...base.nodes.map((n) => positions[n.id].x))
    expect(positions.p1.x).toBeGreaterThan(mainMaxX)
    expect(positions.p2.x).toBeGreaterThan(mainMaxX)
  })

  it('lays out a small graph through ForceAtlas2: connected nodes end closer than unconnected', () => {
    const ids = ['n0', 'n1', 'n2', 'n3', 'n4']
    const edges: [string, string][] = ids.slice(1).map((id, i) => [ids[i], id])
    const input: LayoutInput = {
      nodes: ids.map((id) => ({ id, ...seedPosition(id, 10), radius: nodeRadius(2) })),
      edges,
      view: { width: 1000, height: 600 },
    }
    const { positions: pos } = computeLayout(input, 300)
    const dist = ([u, v]: [string, string]) => Math.hypot(pos[u].x - pos[v].x, pos[u].y - pos[v].y)
    const linked = new Set(edges.map(([u, v]) => `${u}|${v}`))
    const unlinked: [string, string][] = []
    for (let i = 0; i < ids.length; i++) for (let j = i + 1; j < ids.length; j++) if (!linked.has(`${ids[i]}|${ids[j]}`)) unlinked.push([ids[i], ids[j]])
    const mean = (pairs: [string, string][]) => pairs.reduce((s, p) => s + dist(p), 0) / pairs.length
    expect(mean(edges)).toBeLessThan(mean(unlinked))
  })

  it('copes with a 0×0 view and returns nothing for an empty graph', () => {
    const { positions } = computeLayout({ ...twoGroups(), view: { width: 0, height: 0 } }, 100)
    expect(Object.keys(positions)).toHaveLength(40)
    for (const p of Object.values(positions)) {
      expect(Number.isFinite(p.x)).toBe(true)
      expect(Number.isFinite(p.y)).toBe(true)
    }
    expect(computeLayout({ nodes: [], edges: [], view: { width: 1000, height: 600 } }, 100)).toEqual({ positions: {}, clusters: {} })
  })
})

describe('layoutIterations', () => {
  it('steps down at each tier boundary', () => {
    const tiers: [number, number][] = [[10, 1000], [1500, 1000], [1501, 500], [2500, 500], [2501, 300], [4000, 300], [4001, 150], [100000, 150]]
    for (const [count, iterations] of tiers) expect(layoutIterations(count)).toBe(iterations)
  })

  it('never gives a bigger graph more iterations, nor fewer than one', () => {
    let previous = Infinity
    for (const n of [0, 1, 500, 1500, 1501, 2500, 2501, 4000, 4001, 100000]) {
      const iterations = layoutIterations(n)
      expect(iterations).toBeLessThanOrEqual(previous)
      expect(iterations).toBeGreaterThanOrEqual(1)
      previous = iterations
    }
  })
})
