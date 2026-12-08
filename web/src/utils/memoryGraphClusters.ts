import { fnv1a } from './memoryGraphModel'

/** The number of cluster colours in the palette. */
export const PALETTE_SIZE = 10

/** Entity count per cluster. */
export function clusterSizes(clusters: Record<string, number>): Map<number, number> {
  const sizes = new Map<number, number>()
  for (const c of Object.values(clusters)) sizes.set(c, (sizes.get(c) ?? 0) + 1)
  return sizes
}

/** Each cluster's hub: its entity with the most facts, ties to the smaller ID. */
export function clusterHubs(clusters: Record<string, number>, facts: (id: string) => number): Map<number, string> {
  const hubs = new Map<number, string>()
  const best = new Map<number, number>()
  for (const [id, c] of Object.entries(clusters)) {
    const f = facts(id)
    const hub = hubs.get(c)
    if (hub === undefined || f > best.get(c)! || (f === best.get(c) && id < hub)) {
      hubs.set(c, id)
      best.set(c, f)
    }
  }
  return hubs
}

/**
 * Each eligible cluster's palette slot (`0..PALETTE_SIZE-1`). Clusters rank by entity count (ties:
 * the smaller hub ID); the first `PALETTE_SIZE` with at least max(3, ⌈2% of all entities⌉) entities
 * are eligible and, largest first, take `fnv1a(hub) % PALETTE_SIZE` or the next free slot after it,
 * wrapping. An ineligible cluster has no entry.
 */
export function assignClusterSlots(clusters: Record<string, number>, facts: (id: string) => number): Map<number, number> {
  const sizes = clusterSizes(clusters)
  const hubs = clusterHubs(clusters, facts)
  const minSize = Math.max(3, Math.ceil(0.02 * Object.keys(clusters).length))
  const ranked = [...sizes.keys()].sort((a, b) => {
    const bySize = sizes.get(b)! - sizes.get(a)!
    if (bySize !== 0) return bySize
    const ha = hubs.get(a)!
    const hb = hubs.get(b)!
    return ha < hb ? -1 : ha > hb ? 1 : 0
  })
  const slots = new Map<number, number>()
  const taken = new Set<number>()
  for (const c of ranked) {
    if (slots.size >= PALETTE_SIZE || sizes.get(c)! < minSize) break
    let slot = fnv1a(hubs.get(c)!) % PALETTE_SIZE
    while (taken.has(slot)) slot = (slot + 1) % PALETTE_SIZE
    taken.add(slot)
    slots.set(c, slot)
  }
  return slots
}

/**
 * The cluster a new node joins: the most common among its placed neighbours' clusters, ties to the
 * larger cluster (a cluster missing from `sizes` counts as 0), then the smaller id. `null` with none.
 */
export function adoptCluster(neighbourClusters: number[], sizes: Map<number, number>): number | null {
  const counts = new Map<number, number>()
  for (const c of neighbourClusters) counts.set(c, (counts.get(c) ?? 0) + 1)
  let pick: number | null = null
  for (const [c, n] of counts) {
    if (pick === null) { pick = c; continue }
    const dn = n - counts.get(pick)!
    const ds = (sizes.get(c) ?? 0) - (sizes.get(pick) ?? 0)
    if (dn > 0 || (dn === 0 && (ds > 0 || (ds === 0 && c < pick)))) pick = c
  }
  return pick
}
