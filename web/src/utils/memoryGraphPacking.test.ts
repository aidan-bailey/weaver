import { describe, expect, it } from 'vitest'
import { boxOf, connectedComponents, packBlock, placeMainRow, splitComponents, unitPerPixel, usableView } from './memoryGraphPacking'

describe('usableView', () => {
  it('falls back to 1200×600 for a 0×0 container, then takes off the stage padding', () => {
    expect(usableView({ width: 0, height: 0 })).toEqual({ width: 1140, height: 540 })
    expect(usableView({ width: 1300, height: 620 })).toEqual({ width: 1240, height: 560 })
  })
  it('falls back for a non-finite view and never goes below 1', () => {
    expect(usableView({ width: NaN, height: 600 })).toEqual({ width: 1140, height: 540 })
    expect(usableView({ width: 40, height: 10 })).toEqual({ width: 1, height: 1 })
  })
})
describe('connectedComponents', () => {
  it('groups undirected, biggest first, ids sorted, an isolated id alone', () => {
    expect(connectedComponents(['e', 'a', 'c', 'b', 'd'], [['b', 'a'], ['c', 'b'], ['d', 'e']]))
      .toEqual([['a', 'b', 'c'], ['d', 'e']])
    expect(connectedComponents(['x'], [])).toEqual([['x']])
  })
  it('breaks size ties by first id and ignores an edge naming an unknown id', () => {
    expect(connectedComponents(['d', 'c', 'b', 'a'], [['d', 'c'], ['b', 'a'], ['a', 'zz']]))
      .toEqual([['a', 'b'], ['c', 'd']])
  })
})
describe('splitComponents', () => {
  it('always counts the largest as main, others from 12 entities', () => {
    const of = (n: number, p: string) => Array.from({ length: n }, (_, i) => `${p}${String(i).padStart(2, '0')}`)
    expect(splitComponents([of(5, 'a'), of(2, 'b')])).toEqual({ main: [of(5, 'a')], small: [of(2, 'b')] })
    expect(splitComponents([of(20, 'a'), of(12, 'b'), of(11, 'c')]))
      .toEqual({ main: [of(20, 'a'), of(12, 'b')], small: [of(11, 'c')] })
  })
})
describe('unitPerPixel', () => {
  it('is the larger of the two fits, a zero extent counting as 1', () => {
    const box = { minX: 0, minY: 0, maxX: 2280, maxY: 540 }
    expect(unitPerPixel(box, { width: 1200, height: 600 })).toBeCloseTo(2)
    expect(unitPerPixel({ minX: 5, minY: 5, maxX: 5, maxY: 5 }, { width: 1200, height: 600 })).toBeCloseTo(1 / 540)
  })
})
describe('packBlock', () => {
  // unit 2: one pixel is two graph units; the main row spans x 0..400, y 0..300
  const main = { minX: 0, minY: 0, maxX: 400, maxY: 300 }
  const r = (id: string) => (id.startsWith('h') ? 6 : 3)
  const small = [['h1', 'p2', 'p3'], ['a1', 'a2'], ['s1']]
  const pos = packBlock(small, r, 2, main)
  it('places every entity right of the main row, starting 40 px out, inside its width', () => {
    const width = Math.max(0.3 * 400, 120 * 2)
    for (const p of Object.values(pos)) {
      expect(p.x).toBeGreaterThanOrEqual(400 + 40 * 2 - 1e-9)
      expect(p.x).toBeLessThanOrEqual(400 + 40 * 2 + width + 1e-9)
      expect(p.y).toBeLessThanOrEqual(300 + 1e-9)
    }
  })
  it('sets a pair 6 px apart edge to edge', () => {
    const d = Math.hypot(pos.a1.x - pos.a2.x, pos.a1.y - pos.a2.y)
    expect(d).toBeCloseTo((3 + 3 + 6) * 2)
  })
  it('overlaps nothing', () => {
    const ids = Object.keys(pos)
    for (const i of ids) for (const j of ids) {
      if (i < j) expect(Math.hypot(pos[i].x - pos[j].x, pos[i].y - pos[j].y)).toBeGreaterThanOrEqual((r(i) + r(j)) * 2 - 1e-9)
    }
  })
  it('wraps into rows going down', () => {
    const many = Array.from({ length: 40 }, (_, i) => [`s${i}`])
    const rows = new Set(Object.values(packBlock(many, () => 3, 2, main)).map((p) => p.y))
    expect(rows.size).toBeGreaterThan(1)
  })
})
describe('placeMainRow', () => {
  it('sets components side by side without overlapping boxes, the first leftmost', () => {
    const positions = { a: { x: 0, y: 0 }, b: { x: 100, y: 50 }, c: { x: 0, y: 0 }, d: { x: 10, y: 10 } }
    const placed = placeMainRow([['a', 'b'], ['c', 'd']], positions)
    const first = boxOf(placed, ['a', 'b'])
    const second = boxOf(placed, ['c', 'd'])
    expect(second.minX).toBeGreaterThan(first.maxX)
    expect(second.maxY).toBeCloseTo(first.maxY)
  })
  it('leaves a gap of 4% of the left component\'s larger extent', () => {
    const positions = { a: { x: 0, y: 0 }, b: { x: 100, y: 50 }, c: { x: 7, y: 7 } }
    const placed = placeMainRow([['a', 'b'], ['c']], positions)
    expect(placed.c.x - 100).toBeCloseTo(4)
  })
})
