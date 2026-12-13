import type { Point } from '@/utils/memoryGraphModel'
import { clampPosition, type Size } from '@/utils/workItemGraphCards'

/** The box a small card takes on the canvas, in pixels. The rule measures node distances against it. */
export const ZOOM_CARD: Size = { w: 224, h: 64 }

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
  /** Whether this frame is a resize's, which keeps the answer unless the cap is passed. */
  resize: boolean
}

/**
 * Whether cards show this frame. Entering is stricter than staying (zoom, count and spread each have
 * a gap between the two thresholds), so a node at a threshold doesn't flicker. Past the cap cards
 * never show; a resize keeps the current answer; nothing in view keeps it too.
 */
export function cardsShow({ showing, zoom, points, resize }: CardsInput): boolean {
  const n = points.length
  if (n > CARDS_CAP) return false
  if (resize) return showing
  if (zoom < (showing ? CARDS_LEAVE_ZOOM : CARDS_ENTER_ZOOM)) return false
  if (n === 0) return showing
  if (!showing && n > CARDS_ENTER_COUNT) return false
  return spread(points) >= (showing ? CARDS_LEAVE_SPREAD : CARDS_ENTER_SPREAD)
}

/**
 * Whether the canvas must collect the nodes in view this frame: while zoom is under its threshold
 * (and no resize) the answer is false without looking at them. A resize needs them only to test the cap.
 */
export function needsInView(showing: boolean, zoom: number, resize: boolean): boolean {
  return resize ? showing : zoom >= (showing ? CARDS_LEAVE_ZOOM : CARDS_ENTER_ZOOM)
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
 * The top-left of a full card standing in for its small card: centred across the node, its top where
 * the small card's top is, then clamped into the stage with its height capped at the stage's.
 */
export function inPlacePosition(node: Point, card: Size, stage: Size): Point {
  return clampPosition(
    { x: node.x - card.w / 2, y: node.y - ZOOM_CARD.h / 2 },
    { w: card.w, h: Math.min(card.h, stage.h) },
    stage,
  )
}
