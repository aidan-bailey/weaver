/**
 * The work item graph's selection cards: which cards are open, which item is current, where a pinned
 * card sits and whether its Details are open. Pure functions over an immutable state, so the page can
 * keep it in one `useState` and Vitest can test it without a DOM.
 *
 * The rules:
 * - At most one unpinned card exists, and it is the current item's. It hangs beside its dot.
 * - A pinned card stays where the user put it, until it is unpinned or closed.
 * - `cards` runs bottom to top: the last card is drawn on top.
 * - `selectCard` (a click on a dot, or Find) makes the item current. An item with a pinned card has
 *   that card raised; the current item's open unpinned card is kept as it is (raised if a pinned card
 *   covers it); otherwise the unpinned card, if any, is replaced by a new one for the item, which
 *   starts from `details`.
 * - `activateCard` (a click on a pinned card) is `selectCard` for an item that has a card.
 * - `toggleShiftCard` (Shift-click on a dot) adds a pinned card for an item with none, pins the
 *   current item's unpinned card, or closes a pinned card. It never changes the current item.
 * - `pinCard` pins an unpinned card where it is. `unpinCard` sends the current item's card back
 *   beside its dot and closes any other card.
 * - `closeCard` removes a card, and clears the current item when it was the current item's.
 * - `clearCurrent` (Escape, a click on empty canvas) removes the unpinned card and clears the current
 *   item. `closePinned` (Close all) removes every pinned card and keeps the unpinned one.
 * - `syncCards` follows a load: a new `loadKey` clears the current item, and a card whose item is no
 *   longer drawn closes.
 * - Every function returns its state argument itself when the event changes nothing.
 */
import type { Point } from '@/utils/memoryGraphModel'

export interface Size {
  w: number
  h: number
}
export interface Rect {
  x: number
  y: number
  w: number
  h: number
}
/** A node's screen point (px from the stage's top-left) and full radius. */
export interface NodeAt {
  point: Point
  radius: number
}
/** Where a node is drawn now; null when it is hidden or gone. */
export type NodeLocator = (id: string) => NodeAt | null

export interface GraphCard {
  id: string
  pinned: boolean
  /** The pinned card's top-left in the stage; null while the card hangs beside its dot. */
  at: Point | null
  details: boolean
}

export interface GraphCards {
  /** Bottom to top: the last is drawn on top. */
  cards: readonly GraphCard[]
  current: string | null
  /** The `layoutKey` the cards were last synced to. */
  loadKey: string | null
}

export const NO_CARDS: GraphCards = { cards: [], current: null, loadKey: null }

const find = (s: GraphCards, id: string): GraphCard | undefined => s.cards.find((card) => card.id === id)

/** `s` with `cards` and `current`, or `s` itself when both are as they were. */
function withState(s: GraphCards, cards: readonly GraphCard[], current: string | null): GraphCards {
  const same = current === s.current && cards.length === s.cards.length && cards.every((card, i) => card === s.cards[i])
  return same ? s : { ...s, cards, current }
}

/** `card` replaced by `next`, in place. */
const replace = (s: GraphCards, card: GraphCard, next: GraphCard): GraphCards =>
  ({ ...s, cards: s.cards.map((x) => (x === card ? next : x)) })

/** Makes the item's existing card current and on top, closing any other unpinned card. */
export function activateCard(s: GraphCards, id: string): GraphCards {
  const card = find(s, id)
  if (!card) return s
  return withState(s, [...s.cards.filter((x) => x.pinned && x !== card), card], id)
}

/** A click on a dot, or Find: the item becomes current, with a pinned card raised or a new unpinned one. */
export function selectCard(s: GraphCards, id: string, details: boolean): GraphCards {
  const own = find(s, id)
  if (own?.pinned) return activateCard(s, id)
  // A second click on the current item's open card keeps it, so a Details part the user opened stays open.
  if (own && s.current === id) return raiseCard(s, id)
  return withState(s, [...s.cards.filter((x) => x.pinned), { id, pinned: false, at: null, details }], id)
}

/** A Shift-click on a dot: opens a pinned card, pins the current item's card, or closes a pinned card. */
export function toggleShiftCard(s: GraphCards, id: string, details: boolean, at: Point): GraphCards {
  const card = find(s, id)
  if (!card) return withState(s, [...s.cards, { id, pinned: true, at, details }], s.current)
  if (card.pinned) return closeCard(s, id)
  return replace(s, card, { ...card, pinned: true, at })
}

/** Pins an unpinned card at `at`; the current item stays. */
export function pinCard(s: GraphCards, id: string, at: Point): GraphCards {
  const card = find(s, id)
  if (!card || card.pinned) return s
  return replace(s, card, { ...card, pinned: true, at })
}

/** Sends the current item's pinned card back beside its dot; closes any other pinned card. */
export function unpinCard(s: GraphCards, id: string): GraphCards {
  const card = find(s, id)
  if (!card?.pinned) return s
  if (id !== s.current) return closeCard(s, id)
  return replace(s, card, { ...card, pinned: false, at: null })
}

/** Puts a card on top without changing the current item. */
export function raiseCard(s: GraphCards, id: string): GraphCards {
  const card = find(s, id)
  if (!card || s.cards[s.cards.length - 1] === card) return s
  return { ...s, cards: [...s.cards.filter((x) => x !== card), card] }
}

/** Removes a card; the current item's card also clears the current item. */
export function closeCard(s: GraphCards, id: string): GraphCards {
  const card = find(s, id)
  if (!card) return s
  return withState(s, s.cards.filter((x) => x !== card), s.current === id ? null : s.current)
}

/** Escape, or a click on empty canvas: removes the unpinned card and clears the current item. */
export function clearCurrent(s: GraphCards): GraphCards {
  return withState(s, s.cards.filter((x) => x.pinned), null)
}

/** Close all: removes every pinned card, keeping the unpinned one. */
export function closePinned(s: GraphCards): GraphCards {
  const current = s.current !== null && find(s, s.current)?.pinned ? null : s.current
  return withState(s, s.cards.filter((x) => !x.pinned), current)
}

/** Sets where a pinned card sits. */
export function moveCard(s: GraphCards, id: string, at: Point): GraphCards {
  const card = find(s, id)
  if (!card?.pinned || (card.at?.x === at.x && card.at?.y === at.y)) return s
  return replace(s, card, { ...card, at })
}

/** Opens or closes a card's Details. */
export function setCardDetails(s: GraphCards, id: string, open: boolean): GraphCards {
  const card = find(s, id)
  if (!card || card.details === open) return s
  return replace(s, card, { ...card, details: open })
}

/**
 * Follows a load: a new `loadKey` clears the current item and its unpinned card, then every card
 * whose item is not `drawn` closes and a current item that is not drawn is cleared.
 */
export function syncCards(s: GraphCards, loadKey: string, drawn: (id: string) => boolean): GraphCards {
  const fresh = loadKey !== s.loadKey
  let cards = s.cards
  let current = s.current
  if (fresh) {
    cards = cards.filter((x) => x.pinned)
    current = null
  }
  cards = cards.filter((x) => drawn(x.id))
  if (current !== null && !drawn(current)) current = null
  const next = withState(s, cards, current)
  return fresh ? { ...next, loadKey } : next
}

/** Keeps a card inside the stage: `x` in `[0, max(0, stage.w - card.w)]`, `y` likewise. */
export function clampPosition(at: Point, card: Size, stage: Size): Point {
  return {
    x: Math.max(0, Math.min(at.x, stage.w - card.w)),
    y: Math.max(0, Math.min(at.y, stage.h - card.h)),
  }
}

/**
 * Where an unpinned card sits: hung toward the stage's middle (left of the node past the stage's
 * middle column, above it past the middle row), its near corner `radius + 10` px from the node's
 * centre on each axis, then clamped into the stage with the card's height capped at the stage's.
 */
export function hangPosition(node: NodeAt, card: Size, stage: Size): Point {
  const left = node.point.x > stage.w / 2
  const above = node.point.y > stage.h / 2
  const off = node.radius + 10
  const h = Math.min(card.h, stage.h)
  return clampPosition(
    {
      x: left ? node.point.x - off - card.w : node.point.x + off,
      y: above ? node.point.y - off - h : node.point.y + off,
    },
    { w: card.w, h },
    stage,
  )
}

/**
 * Where a hover tooltip's top-left sits: `gap` px from the pointer on the side of each axis that has
 * more room (right and below when the two are equal), then clamped into the stage, so a tooltip too
 * big for either side still lies inside it.
 */
export function placeTooltip(point: Point, size: Size, stage: Size, gap: number): Point {
  const left = point.x > stage.w - point.x
  const above = point.y > stage.h - point.y
  return clampPosition(
    {
      x: left ? point.x - gap - size.w : point.x + gap,
      y: above ? point.y - gap - size.h : point.y + gap,
    },
    size,
    stage,
  )
}

/** `p` clamped into `rect`. */
export function nearestOnRect(p: Point, rect: Rect): Point {
  return {
    x: Math.max(rect.x, Math.min(p.x, rect.x + rect.w)),
    y: Math.max(rect.y, Math.min(p.y, rect.y + rect.h)),
  }
}
