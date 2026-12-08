import { describe, expect, it } from 'vitest'
import { adoptCluster, assignClusterSlots, clusterHubs, clusterSizes, PALETTE_SIZE } from './memoryGraphClusters'
import { fnv1a } from './memoryGraphModel'

type Fixture = { clusters: Record<string, number>; facts: Map<string, number> }

const fixture = (): Fixture => ({ clusters: {}, facts: new Map() })
const factsOf = (f: Fixture) => (id: string) => f.facts.get(id) ?? 0
const slotOf = (id: string) => fnv1a(id) % PALETTE_SIZE

// n entities in cluster c, named `${p}NN`; the first has the most facts (it is the hub).
function cluster(c: number, n: number, p: string, f: Fixture) {
  for (let i = 0; i < n; i++) {
    const id = `${p}${String(i).padStart(2, '0')}`
    f.clusters[id] = c
    f.facts.set(id, i === 0 ? 50 : 1)
  }
}

// A prefix whose hub (`${prefix}00`) hashes to `slot`, distinct from `not`.
function prefixForSlot(slot: number, not: string[] = []): string {
  for (let i = 0; ; i++) {
    const p = `h${i}_`
    if (!not.includes(p) && slotOf(`${p}00`) === slot) return p
  }
}

describe('clusterSizes and clusterHubs', () => {
  it('counts entities per cluster', () => {
    expect(clusterSizes({ a: 1, b: 1, c: 2 })).toEqual(new Map([[1, 2], [2, 1]]))
  })
  it('picks the entity with the most facts, ties to the smaller id', () => {
    const facts = new Map([['b', 5], ['a', 5], ['c', 9], ['d', 1], ['e', 1]])
    const hubs = clusterHubs({ a: 1, b: 1, c: 2, d: 3, e: 3 }, (id) => facts.get(id) ?? 0)
    expect(hubs).toEqual(new Map([[1, 'a'], [2, 'c'], [3, 'd']]))
  })
})

describe('assignClusterSlots', () => {
  it('colours a cluster only from max(3, 2% of entities) entities', () => {
    const f = fixture()
    cluster(1, 20, 'big', f)
    cluster(2, 19, 'mid', f)
    for (let i = 0; i < 961; i++) f.clusters[`solo${i}`] = 1000 + i
    expect(Object.keys(f.clusters)).toHaveLength(1000)
    const slots = assignClusterSlots(f.clusters, factsOf(f))
    expect([...slots.keys()]).toEqual([1])
  })

  it('uses the floor of 3 entities for a small graph', () => {
    const f = fixture()
    cluster(1, 3, 'a', f)
    cluster(2, 2, 'b', f)
    expect([...assignClusterSlots(f.clusters, factsOf(f)).keys()]).toEqual([1])
  })

  it('colours at most the ten largest', () => {
    const f = fixture()
    for (let c = 0; c < 12; c++) cluster(c, 30 + c, `c${String(c).padStart(2, '0')}_`, f)
    const slots = assignClusterSlots(f.clusters, factsOf(f))
    expect(slots.size).toBe(PALETTE_SIZE)
    expect(slots.has(0)).toBe(false)
    expect(slots.has(1)).toBe(false)
    for (let c = 2; c < 12; c++) expect(slots.has(c)).toBe(true)
    for (const s of slots.values()) expect(s).toBeGreaterThanOrEqual(0)
    expect(new Set(slots.values()).size).toBe(PALETTE_SIZE)
  })

  it("gives a cluster its hub's hash slot, or the next free one, wrapping", () => {
    const f = fixture()
    const p1 = prefixForSlot(9)
    const p2 = prefixForSlot(9, [p1])
    const p3 = prefixForSlot(0, [p1, p2])
    cluster(1, 40, p1, f)
    cluster(2, 30, p2, f) // hub also hashes to 9, taken: wraps to 0
    cluster(3, 20, p3, f) // hub hashes to 0, taken: next free is 1
    const slots = assignClusterSlots(f.clusters, factsOf(f))
    expect(slots.get(1)).toBe(slotOf(`${p1}00`))
    expect(slots.get(1)).toBe(9)
    expect(slots.get(2)).toBe(0)
    expect(slots.get(3)).toBe(1)
  })

  it('ranks equal-sized clusters by the smaller hub id', () => {
    const f = fixture()
    const pa = prefixForSlot(4)
    const pb = prefixForSlot(4, [pa])
    const [lo, hi] = [pa, pb].sort()
    cluster(7, 10, hi, f) // the smaller cluster id, but the larger hub id
    cluster(3, 10, lo, f)
    const slots = assignClusterSlots(f.clusters, factsOf(f))
    expect(slots.get(3)).toBe(4)
    expect(slots.get(7)).toBe(5)
  })

  it('keeps a hub its colour when a smaller cluster appears or ranks shuffle below it', () => {
    const base = () => {
      const f = fixture()
      cluster(1, 60, 'alpha_', f)
      cluster(2, 50, 'beta_', f)
      cluster(3, 40, 'gamma_', f)
      cluster(4, 30, 'delta_', f)
      return f
    }
    const before = assignClusterSlots(base().clusters, factsOf(base()))

    const withSmaller = base()
    cluster(5, 25, 'eps_', withSmaller)
    const after = assignClusterSlots(withSmaller.clusters, factsOf(withSmaller))
    for (const c of [1, 2, 3, 4]) expect(after.get(c)).toBe(before.get(c))

    // ranks below cluster 2 reshuffle (3 and 4 swap sizes), all still smaller than it
    const shuffled = fixture()
    cluster(1, 60, 'alpha_', shuffled)
    cluster(2, 50, 'beta_', shuffled)
    cluster(3, 30, 'gamma_', shuffled)
    cluster(4, 40, 'delta_', shuffled)
    const reordered = assignClusterSlots(shuffled.clusters, factsOf(shuffled))
    expect(reordered.get(1)).toBe(before.get(1))
    expect(reordered.get(2)).toBe(before.get(2))
    expect(before.get(1)).toBe(slotOf('alpha_00'))
  })

  it('gives nothing when every cluster is too small', () => {
    const f = fixture()
    for (let c = 0; c < 15; c++) cluster(c, 2, `c${String(c).padStart(2, '0')}_`, f)
    expect(assignClusterSlots(f.clusters, factsOf(f)).size).toBe(0)
    expect(assignClusterSlots({}, () => 0).size).toBe(0)
  })

  it('is deterministic for the same input', () => {
    const f = fixture()
    for (let c = 0; c < 6; c++) cluster(c, 10 + c, `c${c}_`, f)
    expect(assignClusterSlots(f.clusters, factsOf(f))).toEqual(assignClusterSlots(f.clusters, factsOf(f)))
  })
})

describe('adoptCluster', () => {
  it('takes the most common neighbour cluster, ties to the larger cluster then the smaller id', () => {
    expect(adoptCluster([4, 4, 7], new Map([[4, 10], [7, 99]]))).toBe(4)
    expect(adoptCluster([4, 7], new Map([[4, 10], [7, 99]]))).toBe(7)
    expect(adoptCluster([4, 7], new Map([[4, 10], [7, 10]]))).toBe(4)
    expect(adoptCluster([7, 4], new Map([[4, 10], [7, 10]]))).toBe(4)
  })
  it('counts a cluster missing from sizes as size 0', () => {
    expect(adoptCluster([4, 7], new Map([[7, 1]]))).toBe(7)
    expect(adoptCluster([7, 4], new Map())).toBe(4)
  })
  it('gives null with no placed neighbour', () => {
    expect(adoptCluster([], new Map())).toBeNull()
  })
})
