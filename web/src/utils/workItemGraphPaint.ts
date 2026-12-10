import type { EdgeKind, GraphNode } from './workItemGraph'

/** The graph's colours for one theme. The canvas and labels match the memory graph's, so both sit on one surface. */
export interface WorkItemGraphColors {
  background: string
  label: string
  /** Fills, one per status category: the status badges' gray, blue, green and red. */
  todo: string
  inProgress: string
  done: string
  cancelled: string
  /** Rings: an item that can start, and an item an open blocker holds up. */
  canStart: string
  blocked: string
  /** The outer halo of an item that is ready to close. */
  halo: string
  subItemEdge: string
  blocksEdge: string
  relatedEdge: string
  /** What a node or line outside the focus fades to. */
  faded: string
}

// Tailwind shades, as the status badges use. Dark shades are a step lighter so that they read on gray-900.
const LIGHT: WorkItemGraphColors = {
  background: '#ffffff', // white
  label: '#111827', // gray-900
  todo: '#9ca3af', // gray-400
  inProgress: '#3b82f6', // blue-500
  done: '#22c55e', // green-500
  cancelled: '#ef4444', // red-500
  canStart: '#16a34a', // green-600
  blocked: '#dc2626', // red-600
  halo: '#f59e0b', // amber-500
  subItemEdge: '#9ca3af', // gray-400
  blocksEdge: '#dc2626', // red-600
  relatedEdge: '#6b7280', // gray-500
  faded: '#e5e7eb', // gray-200
}

const DARK: WorkItemGraphColors = {
  background: '#111827', // gray-900
  label: '#f3f4f6', // gray-100
  todo: '#6b7280', // gray-500
  inProgress: '#60a5fa', // blue-400
  done: '#4ade80', // green-400
  cancelled: '#f87171', // red-400
  canStart: '#4ade80', // green-400
  blocked: '#f87171', // red-400
  halo: '#fbbf24', // amber-400
  subItemEdge: '#6b7280', // gray-500
  blocksEdge: '#f87171', // red-400
  relatedEdge: '#9ca3af', // gray-400
  faded: '#374151', // gray-700
}

export function workItemGraphColors(theme: 'light' | 'dark'): WorkItemGraphColors {
  return theme === 'dark' ? DARK : LIGHT
}

/** How far a faded node's fill moves toward the canvas colour. */
const FADE_MIX = 0.55

/** A `#rrggbb` colour mixed toward the canvas background, for a done, cancelled or stand-in node. */
export function fadeColor(colors: WorkItemGraphColors, base: string): string {
  const from = parseHex(base)
  const to = parseHex(colors.background)
  const mixed = from.map((c, i) => Math.round(c + (to[i] - c) * FADE_MIX))
  return '#' + mixed.map((c) => c.toString(16).padStart(2, '0')).join('')
}

function parseHex(hex: string): [number, number, number] {
  const n = parseInt(hex.slice(1, 7), 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

/**
 * The widths, in pixels, of the rings around a node's disc: the halo, the gap inside it and the state
 * ring. Each is wider than 2 px because the canvas's `layerBorder` doesn't draw a band of 2 px or less.
 */
export const HALO_PX = 3
export const GAP_PX = 3
export const RING_PX = 3

const BASE_RADIUS_PX = 6
const MAX_RADIUS_PX = 18

/** A node's full radius in pixels: the disc, which grows with the square root of the sub-item count up to a cap, plus the halo, gap and ring. */
export function nodeSize(subItemTotal: number): number {
  const disc = Math.min(MAX_RADIUS_PX, BASE_RADIUS_PX + 2 * Math.sqrt(Math.max(0, subItemTotal)))
  return disc + HALO_PX + GAP_PX + RING_PX
}

/** A node's attributes for the canvas. Its styles read them through attribute bindings, never function values. */
export interface NodePaint {
  color: string
  ringColor: string
  gapColor: string
  haloColor: string
  size: number
  label: string
  labelColor: string
}

const NONE = 'transparent'

function fillFor(colors: WorkItemGraphColors, category: string): string {
  switch (category) {
    case 'in_progress':
      return colors.inProgress
    case 'done':
      return colors.done
    case 'cancelled':
      return colors.cancelled
    default:
      return colors.todo
  }
}

/** The mark before a node's label: '‼' for a critical item, '!' for a high one, none otherwise. */
export function priorityMark(priority: string | null): string {
  if (priority === 'critical') return '‼'
  if (priority === 'high') return '!'
  return ''
}

export function nodePaint(colors: WorkItemGraphColors, node: GraphNode): NodePaint {
  const fill = fillFor(colors, node.category)
  const mark = priorityMark(node.priority)
  const faded = node.standIn || node.category === 'done' || node.category === 'cancelled'
  return {
    color: faded ? fadeColor(colors, fill) : fill,
    ringColor: node.blocked ? colors.blocked : node.canStart ? colors.canStart : NONE,
    gapColor: node.readyToClose ? colors.background : NONE,
    haloColor: node.readyToClose ? colors.halo : NONE,
    size: nodeSize(node.subItems?.total ?? 0),
    label: mark ? `${mark} ${node.displayId}` : node.displayId,
    labelColor: colors.label,
  }
}

/** A line's attributes for the canvas. `dashSize` is 0 for a solid line. */
export interface EdgePaint {
  color: string
  size: number
  dashSize: number
  head: 'arrow' | 'none'
}

const DASH_PX = 6

export function edgePaint(colors: WorkItemGraphColors, kind: EdgeKind): EdgePaint {
  switch (kind) {
    case 'subItem':
      return { color: colors.subItemEdge, size: 1, dashSize: 0, head: 'none' }
    case 'blocks':
      return { color: colors.blocksEdge, size: 2, dashSize: 0, head: 'arrow' }
    case 'relatesTo':
      return { color: colors.relatedEdge, size: 1.5, dashSize: DASH_PX, head: 'none' }
    case 'duplicates':
    case 'causedBy':
      return { color: colors.relatedEdge, size: 1.5, dashSize: DASH_PX, head: 'arrow' }
  }
}
