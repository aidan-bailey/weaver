import type { EdgeKind, GraphNode } from './workItemGraph'
import { AGENT_GLYPH } from './workItemGraphAgentLayer'
import type { AgentMark, ReadyRule } from './workItemGraphAgents'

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
  return mixColor(base, colors.background, FADE_MIX)
}

/** `from` moved toward `to` by `share` (0 to 1), both `#rrggbb`. */
function mixColor(from: string, to: string, share: number): string {
  const a = parseHex(from)
  const b = parseHex(to)
  const mixed = a.map((c, i) => Math.round(c + (b[i] - c) * share))
  return '#' + mixed.map((c) => c.toString(16).padStart(2, '0')).join('')
}

function parseHex(hex: string): [number, number, number] {
  const n = parseInt(hex.slice(1, 7), 16)
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255]
}

/** WCAG relative luminance of a `#rrggbb` colour. */
function luminance(hex: string): number {
  const [r, g, b] = parseHex(hex).map((c) => {
    const s = c / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG contrast ratio of two `#rrggbb` colours. */
function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi + 0.05) / (lo + 0.05)
}

/** The two inks an agent mark is drawn in: gray-900 and white, in both themes. */
const DARK_INK = '#111827'
const LIGHT_INK = '#ffffff'
/** How far a muted (stalled) mark's ink moves toward the fill under it. */
const MUTED_MIX = 0.5

/**
 * The colour of an agent mark drawn on `fill`: whichever ink contrasts more with it, so the glyph reads on
 * every status colour in both themes; a muted mark's ink is mixed halfway toward the fill.
 */
export function agentInk(fill: string, muted: boolean): string {
  const ink = contrast(fill, DARK_INK) >= contrast(fill, LIGHT_INK) ? DARK_INK : LIGHT_INK
  return muted ? mixColor(ink, fill, MUTED_MIX) : ink
}

/**
 * The widths, in pixels, of the rings around a node's disc: the halo, the gap inside it and the state
 * ring. Each is wider than 2 px because the canvas's `layerBorder` doesn't draw a band of 2 px or less.
 */
export const HALO_PX = 3
export const GAP_PX = 3
export const RING_PX = 3

/**
 * The half-width of the agent mark's glyph box on a circle, as a share of the node's radius (bands
 * included): the box spans 40% of the node, as wide as a leaf node's disc (6 of its 15 px radius).
 * Another shape's box is this divided by its `SHAPE_SCALE`, so the glyph keeps its pixel size.
 */
export const AGENT_MARK_BOX = 0.4

/** A node's shape, by Sigma's shape names (`rectangle` is the feedback pill). */
export type NodeShape = 'circle' | 'diamond' | 'hexagon' | 'square' | 'rectangle'

/** Each work item type and its shape, in the legend's order. */
export const TYPE_SHAPES: readonly { type: string; shape: NodeShape }[] = [
  { type: 'task', shape: 'circle' },
  { type: 'bug', shape: 'diamond' },
  { type: 'epic', shape: 'hexagon' },
  { type: 'ticket', shape: 'square' },
  { type: 'feedback', shape: 'rectangle' },
]

/** The shape of an item of `type`: a circle for a parent stand-in (no type) or a type the list doesn't name. */
export function nodeShape(type: string | null): NodeShape {
  return TYPE_SHAPES.find((t) => t.type === type)?.shape ?? 'circle'
}

/**
 * What a shape's Sigma `size` is multiplied by so that it is as deep (centre to nearest edge) as the
 * circle of the same size, and the fixed-pixel bands leave it the circle's fill. Sigma's shapes read
 * `size` as the circle's radius, the square's half-side, the diamond's and hexagon's circumradius
 * and the rectangle's long half-side; the pill is 1.6 times as wide as it is tall.
 */
export const SHAPE_SCALE: Readonly<Record<NodeShape, number>> = {
  circle: 1,
  square: 1,
  diamond: Math.SQRT2,
  hexagon: 2 / Math.sqrt(3),
  rectangle: 1.6,
}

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
  /** Which rule paints the halo, null for none; the merged one is the caller's `merged` flag. */
  readyRule: ReadyRule | null
  /** The node's shape, from its type. */
  shape: NodeShape
  /** The Sigma size: the circle's `nodeSize` times the shape's `SHAPE_SCALE`. */
  size: number
  label: string
  labelColor: string
  /** The agent mark inside the disc, or null; a stand-in never has one. */
  agentMark: AgentMark | null
  /** The mark's glyph code (`AGENT_GLYPH`), 0 with no mark. */
  agentGlyph: number
  /** The glyph's colour, transparent with no mark. */
  agentInk: string
  /** The glyph box's half-width as a share of `size`: `AGENT_MARK_BOX` over the shape's scale. */
  agentBox: number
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

/** Whether a node is drawn faded: a stand-in, or an item in a done or cancelled status. */
export function nodeFaded(node: GraphNode): boolean {
  return node.standIn || node.category === 'done' || node.category === 'cancelled'
}

/** Whether a drawn node needs new colours: its agent mark or its merged flag changed. */
export function nodeNeedsRestyle(
  drawn: { agentMark: AgentMark | null; readyRule: ReadyRule | null },
  mark: AgentMark | null,
  merged: boolean,
): boolean {
  return drawn.agentMark !== mark || (drawn.readyRule === 'merged') !== merged
}

/** `merged` is whether the merged rule makes the node ready to close (`mergedReadyNodes`); the sub-items rule comes from the node. */
export function nodePaint(
  colors: WorkItemGraphColors,
  node: GraphNode,
  agentMark: AgentMark | null = null,
  merged = false,
): NodePaint {
  const base = fillFor(colors, node.category)
  const mark = priorityMark(node.priority)
  const fill = nodeFaded(node) ? fadeColor(colors, base) : base
  const agent = node.standIn ? null : agentMark
  const rule: ReadyRule | null = node.readyToClose ? 'subItems' : merged && !node.standIn ? 'merged' : null
  const shape = nodeShape(node.type)
  const scale = SHAPE_SCALE[shape]
  return {
    color: fill,
    ringColor: node.blocked ? colors.blocked : node.canStart ? colors.canStart : NONE,
    gapColor: rule !== null ? colors.background : NONE,
    haloColor: rule !== null ? colors.halo : NONE,
    readyRule: rule,
    shape,
    size: nodeSize(node.subItems?.total ?? 0) * scale,
    label: mark ? `${mark} ${node.displayId}` : node.displayId,
    labelColor: colors.label,
    agentMark: agent,
    agentGlyph: agent ? AGENT_GLYPH[agent] : 0,
    agentInk: agent ? agentInk(fill, agent === 'stalled') : NONE,
    agentBox: AGENT_MARK_BOX / scale,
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
