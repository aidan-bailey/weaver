import { describe, expect, it } from 'vitest'
import type { Point } from '@/utils/memoryGraphModel'
import { cardsShow, inPlacePosition, inView, needsInView, spread, ZOOM_CARD, ZOOM_CARD_AGENT_ROW_H, zoomCardSize } from './workItemGraphZoom'

const pair = (d: number): Point[] => [
  { x: 0, y: 0 },
  { x: d * 224, y: 0 },
]
const row = (n: number): Point[] => Array.from({ length: n }, (_, i) => ({ x: i * 300, y: 0 }))
const heap = (n: number): Point[] => Array.from({ length: n }, (_, i) => ({ x: i * 10, y: 0 }))

const show = (showing: boolean, zoom: number, points: Point[], hold = false) =>
  cardsShow({ showing, zoom, points, hold })

describe('spread', () => {
  it('measures the nearest neighbour in card units', () => {
    expect(spread(pair(1))).toBe(1)
    expect(spread([{ x: 0, y: 0 }, { x: 112, y: 0 }])).toBe(0.5)
    expect(spread([{ x: 0, y: 0 }, { x: 0, y: 64 }])).toBe(1)
    expect(spread([{ x: 0, y: 0 }, { x: 100, y: 64 }])).toBe(1)
    expect(spread([{ x: 0, y: 0 }, { x: 224, y: 0 }, { x: 1000, y: 0 }])).toBe(1)
    expect(
      spread([{ x: 0, y: 0 }, { x: 112, y: 0 }, { x: 1000, y: 0 }, { x: 1000, y: 128 }]),
    ).toBe(1.25)
    expect(spread([{ x: 0, y: 0 }])).toBe(Infinity)
    expect(spread([])).toBe(Infinity)
  })
})

describe('cardsShow', () => {
  it('shows once zoomed 1.5x past the fit, and stops below 1.25x', () => {
    expect(show(false, 1.5, row(5))).toBe(true)
    expect(show(false, 1.49, row(5))).toBe(false)
    expect(show(true, 1.3, row(5))).toBe(true)
    expect(show(true, 1.25, row(5))).toBe(true)
    expect(show(true, 1.24, row(5))).toBe(false)
    expect(show(false, 1.3, row(5))).toBe(false)
  })

  it('starts with 24 nodes in view or fewer and stops past 32, the cap', () => {
    expect(show(false, 2, row(24))).toBe(true)
    expect(show(false, 2, row(25))).toBe(false)
    expect(show(true, 2, row(32))).toBe(true)
    expect(show(true, 2, row(33))).toBe(false)
    expect(show(false, 2, row(33))).toBe(false)
  })

  it('starts at a spread of 1.0 and stops below 0.7', () => {
    expect(show(false, 2, pair(1))).toBe(true)
    expect(show(false, 2, pair(0.99))).toBe(false)
    expect(show(false, 2, pair(0.8))).toBe(false)
    expect(show(true, 2, pair(0.8))).toBe(true)
    expect(show(true, 2, pair(0.7))).toBe(true)
    expect(show(true, 2, pair(0.69))).toBe(false)
  })

  it('counts one node as spread out', () => {
    expect(show(false, 2, [{ x: 5, y: 5 }])).toBe(true)
  })

  it('keeps the answer with nothing in view', () => {
    expect(show(true, 2, [])).toBe(true)
    expect(show(false, 2, [])).toBe(false)
    expect(show(true, 1.0, [])).toBe(false)
  })

  it('keeps the answer on a held frame except past the cap', () => {
    expect(show(false, 2, row(3), true)).toBe(false)
    expect(show(true, 1.0, heap(10), true)).toBe(true)
    expect(show(true, 2, heap(10), true)).toBe(true)
    expect(show(true, 2, [], true)).toBe(true)
    expect(show(true, 2, row(32), true)).toBe(true)
    expect(show(true, 2, row(33), true)).toBe(false)
  })
})

describe('needsInView', () => {
  it('asks for the nodes only when the answer could depend on them', () => {
    expect(needsInView(false, 1.49, false)).toBe(false)
    expect(needsInView(false, 1.5, false)).toBe(true)
    expect(needsInView(true, 1.25, false)).toBe(true)
    expect(needsInView(true, 1.24, false)).toBe(false)
    expect(needsInView(true, 0.5, true)).toBe(true)
    expect(needsInView(false, 3, true)).toBe(false)
  })
})

describe('inView', () => {
  it('takes the canvas grown by half a card', () => {
    const stage = { w: 800, h: 600 }
    expect(inView({ x: -112, y: 300 }, stage)).toBe(true)
    expect(inView({ x: 400, y: 632 }, stage)).toBe(true)
    expect(inView({ x: -113, y: 300 }, stage)).toBe(false)
    expect(inView({ x: 400, y: 633 }, stage)).toBe(false)
  })
})

describe('inPlacePosition', () => {
  const stage = { w: 1000, h: 600 }
  const card = { w: 320, h: 180 }
  it('centres the card across its node and keeps it inside', () => {
    expect(inPlacePosition({ x: 500, y: 300 }, card, stage)).toEqual({ x: 340, y: 268 })
    expect(inPlacePosition({ x: 950, y: 300 }, card, stage)).toEqual({ x: 680, y: 268 })
    expect(inPlacePosition({ x: 500, y: 590 }, card, stage)).toEqual({ x: 340, y: 420 })
    expect(inPlacePosition({ x: 500, y: 300 }, { w: 320, h: 900 }, stage)).toEqual({ x: 340, y: 0 })
  })
})

describe('zoomCardSize', () => {
  it('is the fixed card box for a node with no agent row', () => {
    expect(zoomCardSize(false)).toEqual(ZOOM_CARD)
  })
  it('is the agent row taller for a node with one, and as wide', () => {
    expect(zoomCardSize(true)).toEqual({ w: ZOOM_CARD.w, h: ZOOM_CARD.h + ZOOM_CARD_AGENT_ROW_H })
    expect(ZOOM_CARD_AGENT_ROW_H).toBeGreaterThan(0)
  })
})

describe('inPlacePosition against the small card it replaces', () => {
  const stage = { w: 1000, h: 600 }
  const card = { w: 320, h: 180 }
  const node = { x: 500, y: 300 }
  // The layer centres a small card on its node, so its top is the node's y less half its own height.
  const smallTop = (hasAgent: boolean) => node.y - zoomCardSize(hasAgent).h / 2

  it.each([false, true])('puts the full card top where the small card top is (agent row: %s)', (hasAgent) => {
    expect(inPlacePosition(node, card, stage, zoomCardSize(hasAgent)).y).toBe(smallTop(hasAgent))
  })
  it('puts the card of a node with an agent row higher than one without', () => {
    expect(inPlacePosition(node, card, stage, zoomCardSize(true)).y).toBeLessThan(inPlacePosition(node, card, stage, zoomCardSize(false)).y)
  })
  it('assumes the fixed card box when no small card size is given', () => {
    expect(inPlacePosition(node, card, stage)).toEqual(inPlacePosition(node, card, stage, ZOOM_CARD))
  })
})
