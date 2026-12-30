// The geometry of the memory Graph view's layout and of a drawing that fills its stage, pure and free
// of any rendering library so the layout worker, the canvas and a Vitest suite can share it: connected
// components, the split into main components and a block of small ones, where each is placed, and for
// a filled stage the turn for an upright one, the camera and the side of each name. Sigma's y axis
// points up.
import type { Point } from './memoryGraphModel'

export interface View {
  width: number
  height: number
}

export interface Box {
  minX: number
  minY: number
  maxX: number
  maxY: number
}

/** The size assumed for a container that has not been measured yet. */
export const DEFAULT_VIEW: View = { width: 1200, height: 600 }
/** Pixels kept free on every side of the stage. */
export const STAGE_PADDING = 30
/** A component other than the largest is main from this many entities. */
export const MAIN_COMPONENT_MIN = 12

const BLOCK_GAP_PX = 40
const BLOCK_ITEM_GAP_PX = 10
const BLOCK_MIN_WIDTH_PX = 120
const PAIR_GAP_PX = 6
const MAIN_GAP_FRACTION = 0.04
const BLOCK_WIDTH_FRACTION = 0.3
const NAME_GAP_PX = 4
/** What a character of a name takes, as a share of its font size: an estimate, not a measure. */
const NAME_CHAR_WIDTH = 0.6

/** The part of the view graph units can fill: a 0×0 or non-finite view is `DEFAULT_VIEW`; the padding comes off each side. */
export function usableView(view: View): View {
  const ok = Number.isFinite(view.width) && Number.isFinite(view.height) && view.width > 0 && view.height > 0
  const v = ok ? view : DEFAULT_VIEW
  return { width: Math.max(1, v.width - 2 * STAGE_PADDING), height: Math.max(1, v.height - 2 * STAGE_PADDING) }
}

/**
 * The undirected connected components of the graph, biggest first (ties by first ID), each with its
 * IDs sorted. An edge naming an ID that is not in `ids` is ignored.
 */
export function connectedComponents(ids: string[], edges: [string, string][]): string[][] {
  const adjacent = new Map<string, string[]>()
  for (const id of ids) adjacent.set(id, [])
  for (const [a, b] of edges) {
    if (!adjacent.has(a) || !adjacent.has(b)) continue
    adjacent.get(a)!.push(b)
    adjacent.get(b)!.push(a)
  }
  const seen = new Set<string>()
  const components: string[][] = []
  for (const id of [...adjacent.keys()].sort()) {
    if (seen.has(id)) continue
    const component: string[] = []
    const stack = [id]
    seen.add(id)
    while (stack.length > 0) {
      const next = stack.pop()!
      component.push(next)
      for (const n of adjacent.get(next)!) {
        if (seen.has(n)) continue
        seen.add(n)
        stack.push(n)
      }
    }
    components.push(component.sort())
  }
  return components.sort((a, b) => b.length - a.length || (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0))
}

/** The largest component is always main; any other is main from `MAIN_COMPONENT_MIN` entities. */
export function splitComponents(components: string[][]): { main: string[][]; small: string[][] } {
  const main: string[][] = []
  const small: string[][] = []
  components.forEach((c, i) => (i === 0 || c.length >= MAIN_COMPONENT_MIN ? main : small).push(c))
  return { main, small }
}

/** The bounding box of the points. */
export function boxAround(points: Point[]): Box {
  const box: Box = { minX: Infinity, minY: Infinity, maxX: -Infinity, maxY: -Infinity }
  for (const p of points) {
    box.minX = Math.min(box.minX, p.x)
    box.minY = Math.min(box.minY, p.y)
    box.maxX = Math.max(box.maxX, p.x)
    box.maxY = Math.max(box.maxY, p.y)
  }
  return box
}

/** The bounding box of the positions of `ids`. */
export function boxOf(positions: Record<string, Point>, ids: string[]): Box {
  return boxAround(ids.map((id) => positions[id]))
}

/** Graph units per pixel when the box is fitted to the usable view; a zero extent counts as 1. */
export function unitPerPixel(box: Box, view: View): number {
  const usable = usableView(view)
  return Math.max((box.maxX - box.minX || 1) / usable.width, (box.maxY - box.minY || 1) / usable.height)
}

/**
 * Shifted copies of the main components' positions: side by side, left to right in the given order,
 * top edges aligned, each gap 4% of the larger extent of the component to its left.
 */
export function placeMainRow(main: string[][], positions: Record<string, Point>): Record<string, Point> {
  const placed: Record<string, Point> = {}
  let left = 0
  let top = 0
  main.forEach((ids, i) => {
    const box = boxOf(positions, ids)
    if (i === 0) top = box.maxY
    const dx = left - box.minX
    const dy = top - box.maxY
    for (const id of ids) placed[id] = { x: positions[id].x + dx, y: positions[id].y + dy }
    const width = box.maxX - box.minX
    const height = box.maxY - box.minY
    left += width + MAIN_GAP_FRACTION * Math.max(width, height)
  })
  return placed
}

interface Cell {
  w: number
  h: number
  /** Each id's centre relative to the cell's top-left corner, y pointing down. */
  at: Record<string, Point>
}

function cellOf(ids: string[], radiusPx: (id: string) => number, unit: number): Cell {
  const radii = ids.map((id) => radiusPx(id))
  const maxR = Math.max(...radii)
  if (ids.length === 1) {
    return { w: 2 * maxR * unit, h: 2 * maxR * unit, at: { [ids[0]]: { x: maxR * unit, y: maxR * unit } } }
  }
  if (ids.length === 2) {
    const d = (radii[0] + radii[1] + PAIR_GAP_PX) * unit
    const h = 2 * maxR * unit
    return {
      w: d + radii[0] * unit + radii[1] * unit,
      h,
      at: { [ids[0]]: { x: radii[0] * unit, y: h / 2 }, [ids[1]]: { x: radii[0] * unit + d, y: h / 2 } },
    }
  }
  const n = ids.length
  const ring = ((2 * maxR + PAIR_GAP_PX) * unit * n) / (2 * Math.PI) + maxR * unit
  const size = 2 * ring + 2 * maxR * unit
  const at: Record<string, Point> = {}
  ids.forEach((id, k) => {
    const angle = (2 * Math.PI * k) / n
    at[id] = { x: size / 2 + ring * Math.cos(angle), y: size / 2 + ring * Math.sin(angle) }
  })
  return { w: size, h: size, at }
}

/**
 * Positions for the small components, packed in a block to the right of the main row: it starts 40 px
 * out, is as wide as 30% of the main row (at least 120 px), and fills rows going down from the main
 * row's top, 10 px between items. A lone entity sits at its cell's centre, a pair side by side 6 px
 * apart edge to edge, a larger group on a ring. `unit` is graph units per pixel.
 */
export function packBlock(small: string[][], radiusPx: (id: string) => number, unit: number, main: Box): Record<string, Point> {
  const gap = BLOCK_ITEM_GAP_PX * unit
  const left = main.maxX + BLOCK_GAP_PX * unit
  const width = Math.max(BLOCK_WIDTH_FRACTION * (main.maxX - main.minX), BLOCK_MIN_WIDTH_PX * unit)
  const positions: Record<string, Point> = {}
  let rowTop = main.maxY
  let rowHeight = 0
  let x = left
  for (const ids of small) {
    const cell = cellOf(ids, radiusPx, unit)
    if (x > left && x + cell.w > left + width) {
      rowTop -= rowHeight + gap
      rowHeight = 0
      x = left
    }
    for (const id of ids) positions[id] = { x: x + cell.at[id].x, y: rowTop - cell.at[id].y }
    rowHeight = Math.max(rowHeight, cell.h)
    x += cell.w + gap
  }
  return positions
}

/** The positions turned a quarter clockwise, so what stood left stands on top. */
export function upright(positions: Record<string, Point>): Record<string, Point> {
  return Object.fromEntries(Object.entries(positions).map(([id, p]) => [id, { x: p.y, y: -p.x }]))
}

/**
 * The camera that draws the box as large as the stage allows, with `padding` pixels free on every
 * side. The box is in the renderer's framed units, of which one measures `pixelsPerUnit` at ratio 1.
 * With nothing to fit (a box without extent, a stage without a size) the ratio is 1.
 */
export function cameraToFill(box: Box, pixelsPerUnit: number, stage: View, padding: number): { x: number; y: number; ratio: number } {
  const across = ((box.maxX - box.minX) * pixelsPerUnit) / Math.max(1, stage.width - 2 * padding)
  const up = ((box.maxY - box.minY) * pixelsPerUnit) / Math.max(1, stage.height - 2 * padding)
  return { x: (box.minX + box.maxX) / 2, y: (box.minY + box.maxY) / 2, ratio: Math.max(across, up) || 1 }
}

/**
 * The side of its dot a name goes to: right, or left where the stage's edge would cut it and the left
 * has more room. `x` is the dot's middle and `radius` its radius, both in pixels on the stage.
 */
export function nameSide(name: string, labelSize: number, radius: number, x: number, stageWidth: number): 'left' | 'right' {
  const needed = radius + NAME_GAP_PX + NAME_CHAR_WIDTH * labelSize * name.length
  const room = stageWidth - x
  return room < needed && x > room ? 'left' : 'right'
}
