import type { Point } from '@/utils/memoryGraphModel'
import { clampPosition, type Size } from '@/utils/workItemGraphCards'

/**
 * The cards-show rule's nominal card box, in pixels: `spread` and `inView` measure node distances against it.
 * It is not the drawn card's size, which is in rem and follows the root font size (`zoomCardSize`).
 */
export const ZOOM_CARD: Size = { w: 224, h: 64 }

/**
 * The small card's drawn size in rem, as `GraphZoomCard`'s markup comes out (`w-56`; its header, title, padding and
 * border; the agent row's `text-xs` line and the `space-y-0.5` above it). Rem, so they scale with the root font size
 * the font-size setting writes.
 */
const ZOOM_CARD_W_REM = 14
const ZOOM_CARD_H_REM = 3.5
const ZOOM_CARD_AGENT_ROW_REM = 1.125

/** The box a small card is drawn in, in pixels, at a root font size of `remPx`: taller by the agent row when its node has one. */
export function zoomCardSize(hasAgentRow: boolean, remPx: number): Size {
  return { w: ZOOM_CARD_W_REM * remPx, h: (ZOOM_CARD_H_REM + (hasAgentRow ? ZOOM_CARD_AGENT_ROW_REM : 0)) * remPx }
}

/** Zoom is the fit ratio over the camera ratio: cards enter at 1.5× past the fit and leave below 1.25×. */
export const CARDS_ENTER_ZOOM = 1.5
export const CARDS_LEAVE_ZOOM = 1.25
/** Cards start with at most this many nodes in view. */
export const CARDS_ENTER_COUNT = 24
/** Cards stop with more nodes than this in view, whether or not they are showing. */
export const CARDS_CAP = 32
/** Spread, in card units, at which cards start (at least) and stop (below). */
export const CARDS_ENTER_SPREAD = 1.0
export const CARDS_LEAVE_SPREAD = 0.7

/** Two presses within this many ms, and this many px of each other, make a double click. */
export const DOUBLE_CLICK_WINDOW_MS = 300
export const DOUBLE_CLICK_SLOP_PX = 5

export interface CardsInput {
  /** Whether cards show now: the hysteresis state. */
  showing: boolean
  zoom: number
  /** The screen points of the nodes in view. */
  points: readonly Point[]
  /**
   * Whether this frame keeps the answer unless the cap is passed: every frame but a camera move's (a
   * resize, a selection change, a merge, a visibility change).
   */
  hold: boolean
}

/**
 * Whether cards show this frame. Entering is stricter than staying (zoom, count and spread each have
 * a gap between the two thresholds), so a node at a threshold doesn't flicker. Past the cap cards
 * never show; a held frame keeps the current answer; so does one with nothing in view while the zoom
 * clears its threshold. Only a camera move judges the zoom and the spread again: a dock opening beside
 * the canvas shrinks the drawing, and the spread with it, at the same zoom.
 */
export function cardsShow({ showing, zoom, points, hold }: CardsInput): boolean {
  const n = points.length
  if (n > CARDS_CAP) return false
  if (hold) return showing
  if (zoom < (showing ? CARDS_LEAVE_ZOOM : CARDS_ENTER_ZOOM)) return false
  if (n === 0) return showing
  if (!showing && n > CARDS_ENTER_COUNT) return false
  return spread(points) >= (showing ? CARDS_LEAVE_SPREAD : CARDS_ENTER_SPREAD)
}

/**
 * Whether the canvas must collect the nodes in view this frame: while zoom is under its threshold
 * (and the frame isn't held) the answer is false without looking at them. A held frame needs them
 * only while cards show, for the set and the cap. Past the cap the answer is false whatever the
 * rest, so the collection can stop at `CARDS_CAP + 1` nodes.
 */
export function needsInView(showing: boolean, zoom: number, hold: boolean): boolean {
  return hold ? showing : zoom >= (showing ? CARDS_LEAVE_ZOOM : CARDS_ENTER_ZOOM)
}

/**
 * How far apart the nodes are, in card units: the median over the points of the distance to the
 * nearest other point, each distance being `max(|dx| / card.w, |dy| / card.h)`. Fewer than two points
 * are as spread out as can be, `Infinity`.
 */
export function spread(points: readonly Point[], card: Size = ZOOM_CARD): number {
  if (points.length < 2) return Infinity
  const nearest = points.map((p, i) => {
    let best = Infinity
    points.forEach((q, j) => {
      if (i === j) return
      best = Math.min(best, Math.max(Math.abs(p.x - q.x) / card.w, Math.abs(p.y - q.y) / card.h))
    })
    return best
  })
  nearest.sort((a, b) => a - b)
  const mid = nearest.length >> 1
  return nearest.length % 2 === 1 ? nearest[mid] : (nearest[mid - 1] + nearest[mid]) / 2
}

/** Whether `point` is in the stage grown by half a card on each side, edges included. */
export function inView(point: Point, stage: Size, card: Size = ZOOM_CARD): boolean {
  return (
    point.x >= -card.w / 2 &&
    point.x <= stage.w + card.w / 2 &&
    point.y >= -card.h / 2 &&
    point.y <= stage.h + card.h / 2
  )
}

/**
 * The top-left of a full card standing in for its small card (of size `small`, `zoomCardSize` of its node): centred
 * across the node, its top where the small card's top is, then clamped into the stage with its height capped at the
 * stage's.
 */
export function inPlacePosition(node: Point, card: Size, stage: Size, small: Size): Point {
  return clampPosition(
    { x: node.x - card.w / 2, y: node.y - small.h / 2 },
    { w: card.w, h: Math.min(card.h, stage.h) },
    stage,
  )
}
