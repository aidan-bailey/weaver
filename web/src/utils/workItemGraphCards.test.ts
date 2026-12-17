import { describe, expect, it } from 'vitest'
import type { Point } from '@/utils/memoryGraphModel'
import {
  NO_CARDS,
  activateCard,
  clampPosition,
  clearCurrent,
  closeCard,
  closePinned,
  hangPosition,
  moveCard,
  nearestOnRect,
  pinCard,
  placeTooltip,
  raiseCard,
  selectCard,
  setCardDetails,
  syncCards,
  toggleShiftCard,
  unpinCard,
  type GraphCard,
  type GraphCards,
} from './workItemGraphCards'

const c = (id: string, pinned = false, at: Point | null = null, details = false): GraphCard => ({ id, pinned, at, details })
const S = (cards: GraphCard[], current: string | null): GraphCards => ({ cards, current, loadKey: 'k' })
const P = { x: 10, y: 20 }
const Q = { x: 30, y: 40 }

describe('selectCard', () => {
  it('a click opens the item’s card and replaces an unpinned one', () => {
    expect(selectCard(NO_CARDS, 'a', true)).toEqual({ cards: [c('a', false, null, true)], current: 'a', loadKey: null })
    expect(selectCard(S([c('a')], 'a'), 'b', false)).toEqual(S([c('b')], 'b'))
  })
  it('a click keeps pinned cards and raises the item’s own pinned card', () => {
    expect(selectCard(S([c('a', true, P)], 'a'), 'b', false)).toEqual(S([c('a', true, P), c('b')], 'b'))
    expect(selectCard(S([c('a', true, P), c('b')], 'b'), 'a', false)).toEqual(S([c('a', true, P)], 'a'))
  })
  it('a second click on the open unpinned card keeps it, whatever Details the click asks for', () => {
    const s = S([c('a', false, null, true)], 'a')
    expect(selectCard(s, 'a', true)).toBe(s)
    expect(selectCard(s, 'a', false)).toBe(s)
    const closed = S([c('a')], 'a')
    expect(selectCard(closed, 'a', true)).toBe(closed)
  })
  it('a second click raises the open unpinned card from under a pinned one, keeping its Details', () => {
    expect(selectCard(S([c('a', false, null, true), c('p', true, P)], 'a'), 'a', false)).toEqual(S([c('p', true, P), c('a', false, null, true)], 'a'))
  })
  it('a click on another item puts its new card on top and keeps the pinned ones', () => {
    expect(selectCard(S([c('a'), c('p', true, P)], 'a'), 'b', false)).toEqual(S([c('p', true, P), c('b')], 'b'))
  })
  it('a click on a pinned card that is not current makes it current, and one already current on top changes nothing', () => {
    expect(selectCard(S([c('b'), c('a', true, P)], null), 'a', false)).toEqual(S([c('a', true, P)], 'a'))
    const u = S([c('a', true, P)], 'a')
    expect(selectCard(u, 'a', true)).toBe(u)
  })
})

describe('activateCard', () => {
  it('activating a pinned card closes the other unpinned card', () => {
    expect(activateCard(S([c('p', true, P), c('a')], 'a'), 'p')).toEqual(S([c('p', true, P)], 'p'))
  })
  it('raises the card and makes it current', () => {
    expect(activateCard(S([c('p', true, P), c('q', true, Q)], null), 'p')).toEqual(S([c('q', true, Q), c('p', true, P)], 'p'))
  })
  it('does nothing for an item with no card, or one already active on top', () => {
    const s = S([c('p', true, P)], 'p')
    expect(activateCard(s, 'p')).toBe(s)
    expect(activateCard(s, 'zz')).toBe(s)
  })
})

describe('toggleShiftCard', () => {
  it('opens pinned without moving the current item, pins the current card, closes a pinned one', () => {
    expect(toggleShiftCard(S([c('a')], 'a'), 'b', true, P)).toEqual(S([c('a'), c('b', true, P, true)], 'a'))
    expect(toggleShiftCard(S([c('a')], 'a'), 'a', false, P)).toEqual(S([c('a', true, P)], 'a'))
    expect(toggleShiftCard(S([c('a'), c('b', true, P)], 'a'), 'b', false, P)).toEqual(S([c('a')], 'a'))
    expect(toggleShiftCard(S([c('a', true, P)], 'a'), 'a', false, P)).toEqual(S([], null))
  })
  it('keeps the current card’s Details when it pins it', () => {
    expect(toggleShiftCard(S([c('a', false, null, true)], 'a'), 'a', false, P)).toEqual(S([c('a', true, P, true)], 'a'))
  })
})

describe('pinCard and unpinCard', () => {
  it('pin pins the card where it is and keeps the current item', () => {
    expect(pinCard(S([c('a')], 'a'), 'a', P)).toEqual(S([c('a', true, P)], 'a'))
  })
  it('pin changes nothing for a missing or already pinned card', () => {
    const s = S([c('a', true, P)], 'a')
    expect(pinCard(s, 'a', Q)).toBe(s)
    expect(pinCard(s, 'zz', Q)).toBe(s)
  })
  it('unpin keeps the current card’s Details', () => {
    expect(unpinCard(S([c('a', true, P, true)], 'a'), 'a')).toEqual(S([c('a', false, null, true)], 'a'))
  })
  it('unpin sends the current card back beside its dot and closes another', () => {
    expect(unpinCard(S([c('a', true, P)], 'a'), 'a')).toEqual(S([c('a')], 'a'))
    expect(unpinCard(S([c('a'), c('b', true, P)], 'a'), 'b')).toEqual(S([c('a')], 'a'))
  })
  it('unpin changes nothing for a missing or unpinned card', () => {
    const s = S([c('a')], 'a')
    expect(unpinCard(s, 'a')).toBe(s)
    expect(unpinCard(s, 'zz')).toBe(s)
  })
})

describe('closing', () => {
  it('Escape closes the unpinned card only; Close all closes the pinned ones', () => {
    expect(clearCurrent(S([c('p', true, P), c('a')], 'a'))).toEqual(S([c('p', true, P)], null))
    expect(closePinned(S([c('p', true, P), c('a')], 'a'))).toEqual(S([c('a')], 'a'))
    expect(closePinned(S([c('p', true, P)], 'p'))).toEqual(S([], null))
  })
  it('Escape on a pinned current item leaves its card and clears the item', () => {
    expect(clearCurrent(S([c('p', true, P)], 'p'))).toEqual(S([c('p', true, P)], null))
  })
  it('closing the current item’s card clears the current item', () => {
    expect(closeCard(S([c('a', true, P)], 'a'), 'a')).toEqual(S([], null))
  })
  it('closing another card keeps the current item', () => {
    expect(closeCard(S([c('a'), c('b', true, P)], 'a'), 'b')).toEqual(S([c('a')], 'a'))
  })
  it('each close returns the same state when nothing closes', () => {
    const s = S([c('a')], 'a')
    expect(closeCard(s, 'zz')).toBe(s)
    expect(closePinned(s)).toBe(s)
    const none = S([c('p', true, P)], null)
    expect(clearCurrent(none)).toBe(none)
    expect(clearCurrent(NO_CARDS)).toBe(NO_CARDS)
  })
})

describe('raiseCard, moveCard, setCardDetails', () => {
  it('raise puts a card on top; a no-op returns the same state', () => {
    const s = S([c('a', true, P), c('b', true, P)], null)
    expect(raiseCard(s, 'a').cards.map((x) => x.id)).toEqual(['b', 'a'])
    expect(raiseCard(s, 'b')).toBe(s)
    expect(raiseCard(s, 'zz')).toBe(s)
  })
  it('raise does not change the current item', () => {
    expect(raiseCard(S([c('a', true, P), c('b', true, P)], 'b'), 'a').current).toBe('b')
  })
  it('move sets a pinned card’s position', () => {
    expect(moveCard(S([c('a', true, P)], 'a'), 'a', Q)).toEqual(S([c('a', true, Q)], 'a'))
  })
  it('move changes nothing for the same position, an unpinned card or a missing one', () => {
    const s = S([c('a', true, P), c('b')], 'b')
    expect(moveCard(s, 'a', { ...P })).toBe(s)
    expect(moveCard(s, 'b', Q)).toBe(s)
    expect(moveCard(s, 'zz', Q)).toBe(s)
  })
  it('setCardDetails opens and closes a card’s Details, and is a no-op when unchanged', () => {
    const s = S([c('a'), c('b', true, P)], 'a')
    expect(setCardDetails(s, 'b', true)).toEqual(S([c('a'), c('b', true, P, true)], 'a'))
    expect(setCardDetails(s, 'a', false)).toBe(s)
    expect(setCardDetails(s, 'zz', true)).toBe(s)
  })
})

describe('syncCards', () => {
  it('a new load clears the current card and keeps drawn pinned cards; an undrawn card closes', () => {
    const s = S([c('p', true, P), c('q', true, P), c('a')], 'a')
    expect(syncCards(s, 'k2', (id) => id !== 'q')).toEqual({ cards: [c('p', true, P)], current: null, loadKey: 'k2' })
    expect(syncCards(s, 'k', () => true)).toBe(s)
    expect(syncCards(s, 'k', (id) => id !== 'a')).toEqual(S([c('p', true, P), c('q', true, P)], null))
  })
  it('a new load clears a pinned current item but keeps its card', () => {
    expect(syncCards(S([c('p', true, P)], 'p'), 'k2', () => true)).toEqual({ cards: [c('p', true, P)], current: null, loadKey: 'k2' })
  })
  it('the first sync records the key', () => {
    expect(syncCards(NO_CARDS, 'k', () => true)).toEqual({ cards: [], current: null, loadKey: 'k' })
  })
})

describe('geometry', () => {
  const stage = { w: 1000, h: 600 }
  const card = { w: 320, h: 200 }
  it('hangs toward the middle and stays inside the stage', () => {
    expect(hangPosition({ point: { x: 100, y: 100 }, radius: 8 }, card, stage)).toEqual({ x: 118, y: 118 })
    expect(hangPosition({ point: { x: 900, y: 500 }, radius: 8 }, card, stage)).toEqual({ x: 562, y: 282 })
    expect(hangPosition({ point: { x: 100, y: 100 }, radius: 8 }, card, { w: 300, h: 250 })).toEqual({ x: 0, y: 50 })
  })
  it('hangs left and below, or right and above, in the mixed quadrants', () => {
    expect(hangPosition({ point: { x: 900, y: 100 }, radius: 8 }, card, stage)).toEqual({ x: 562, y: 118 })
    expect(hangPosition({ point: { x: 100, y: 500 }, radius: 8 }, card, stage)).toEqual({ x: 118, y: 282 })
  })
  it('hangs right and below for a node exactly on the middle lines', () => {
    expect(hangPosition({ point: { x: 500, y: 300 }, radius: 8 }, card, stage)).toEqual({ x: 518, y: 318 })
  })
  it('caps a card taller than the stage at the stage’s height', () => {
    expect(hangPosition({ point: { x: 900, y: 500 }, radius: 8 }, { w: 320, h: 900 }, stage)).toEqual({ x: 562, y: 0 })
  })
  it('clamps a position into the stage', () => {
    expect(clampPosition({ x: 900, y: -5 }, card, stage)).toEqual({ x: 680, y: 0 })
    expect(clampPosition({ x: 5, y: 5 }, { w: 2000, h: 2000 }, stage)).toEqual({ x: 0, y: 0 })
  })
  it('finds the nearest point on a rect', () => {
    const rect = { x: 10, y: 20, w: 100, h: 100 }
    expect(nearestOnRect({ x: 0, y: 50 }, rect)).toEqual({ x: 10, y: 50 })
    expect(nearestOnRect({ x: 500, y: 500 }, rect)).toEqual({ x: 110, y: 120 })
    expect(nearestOnRect({ x: 50, y: 60 }, rect)).toEqual({ x: 50, y: 60 })
  })
})

describe('placeTooltip', () => {
  const gap = 14
  const inside = (at: Point, tip: { w: number; h: number }, stage: { w: number; h: number }) => {
    expect(at.x).toBeGreaterThanOrEqual(0)
    expect(at.y).toBeGreaterThanOrEqual(0)
    expect(at.x + tip.w).toBeLessThanOrEqual(stage.w)
    expect(at.y + tip.h).toBeLessThanOrEqual(stage.h)
  }

  it('hangs below and right of the pointer when there is room', () => {
    expect(placeTooltip({ x: 100, y: 100 }, { w: 200, h: 120 }, { w: 1000, h: 600 }, gap)).toEqual({ x: 114, y: 114 })
  })
  it('goes above the pointer when there is more room above', () => {
    expect(placeTooltip({ x: 100, y: 500 }, { w: 200, h: 120 }, { w: 1000, h: 600 }, gap)).toEqual({ x: 114, y: 366 })
  })
  it('goes left of the pointer when there is more room to the left', () => {
    expect(placeTooltip({ x: 900, y: 100 }, { w: 200, h: 120 }, { w: 1000, h: 600 }, gap)).toEqual({ x: 686, y: 114 })
  })
  it('keeps the tooltip inside a 260 px stage', () => {
    const stage = { w: 600, h: 260 }
    const tip = { w: 240, h: 200 }
    for (const y of [0, 20, 130, 240, 260]) {
      for (const x of [0, 300, 600]) inside(placeTooltip({ x, y }, tip, stage, gap), tip, stage)
    }
  })
  it('flips below when there is no room above', () => {
    const at = placeTooltip({ x: 100, y: 20 }, { w: 200, h: 100 }, { w: 600, h: 260 }, gap)
    expect(at.y).toBe(34)
  })
  it('flips above when there is no room below', () => {
    const at = placeTooltip({ x: 100, y: 240 }, { w: 200, h: 100 }, { w: 600, h: 260 }, gap)
    expect(at.y).toBe(126)
  })
  it('hangs right and below when the pointer is exactly in the middle', () => {
    expect(placeTooltip({ x: 300, y: 130 }, { w: 100, h: 50 }, { w: 600, h: 260 }, gap)).toEqual({ x: 314, y: 144 })
  })
  it('pins a tooltip wider and taller than either side to the stage', () => {
    const stage = { w: 300, h: 120 }
    const tip = { w: 250, h: 100 }
    expect(placeTooltip({ x: 50, y: 50 }, tip, stage, gap)).toEqual({ x: 50, y: 20 })
  })
})
