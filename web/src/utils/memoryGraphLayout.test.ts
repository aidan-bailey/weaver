import { describe, expect, it } from 'vitest'
import { computeLayout, layoutIterations, type LayoutInput } from './memoryGraphLayout'
import { seedPosition } from './memoryGraphModel'

const clique = (p: string) => ['1', '2', '3', '4', '5'].map((n) => `${p}${n}`)
const input = (): LayoutInput => {
  const ids = [...clique('a'), ...clique('b')]
  const edges: [string, string][] = []
  for (const g of ['a', 'b']) for (const s of clique(g)) for (const t of clique(g)) if (s < t) edges.push([s, t])
  edges.push(['a1', 'a1'], ['a1', 'a2']) // a self-loop and a parallel edge
  return { nodes: ids.map((id) => ({ id, ...seedPosition(id, 10) })), edges }
}

describe('computeLayout', () => {
  it('is deterministic for the same input', () => {
    expect(computeLayout(input(), 100)).toEqual(computeLayout(input(), 100))
  })

  it('gives every node a finite position', () => {
    const pos = computeLayout(input(), 100)
    expect(Object.keys(pos).sort()).toEqual(input().nodes.map((n) => n.id).sort())
    for (const p of Object.values(pos)) {
      expect(Number.isFinite(p.x)).toBe(true)
      expect(Number.isFinite(p.y)).toBe(true)
    }
  })

  it('pulls connected nodes closer than unconnected ones', () => {
    const pos = computeLayout(input(), 200)
    const mean = (pairs: [string, string][]) =>
      pairs.reduce((s, [u, v]) => s + Math.hypot(pos[u].x - pos[v].x, pos[u].y - pos[v].y), 0) / pairs.length
    const within = clique('a').flatMap((u) => clique('a').filter((v) => u < v).map((v) => [u, v] as [string, string]))
    const across = clique('a').flatMap((u) => clique('b').map((v) => [u, v] as [string, string]))
    expect(mean(within)).toBeLessThan(mean(across))
  })

  it('returns nothing for an empty graph', () => {
    expect(computeLayout({ nodes: [], edges: [] }, 100)).toEqual({})
  })
})

describe('layoutIterations', () => {
  it('uses fewer iterations for bigger graphs, never none', () => {
    expect(layoutIterations(10)).toBeGreaterThanOrEqual(layoutIterations(5000))
    expect(layoutIterations(100000)).toBeGreaterThan(0)
  })
})
