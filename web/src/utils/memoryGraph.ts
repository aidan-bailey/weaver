// Filters, colours and status lines for the memory Graph view. Client-free, and it imports no
// rendering library, so a Vitest suite can import it.
import { FACTS_POLL_MS } from './memoryFacts'
import type { FactStatus } from './memoryGraphModel'
import type { MemoryFactSource, MemoryGraph, MemoryGraphEntity, MemoryGraphFact } from './memoryTypes'

/**
 * How often the graph refetches: every `FACTS_POLL_MS` while `polling` (the list says the backfill
 * has not caught up) or while the last graph said a version is still being extracted, else never.
 */
export function graphRefetchInterval(data: Pick<MemoryGraph, 'extracting'> | undefined, polling: boolean): number | false {
  return polling || data?.extracting ? FACTS_POLL_MS : false
}

/** What the Graph view shows; `file` '' means all files. */
export interface GraphFilters {
  file: string
  showInvalid: boolean
  showOlder: boolean
}

/** Reads the filters from the page's query string. A `file` that is not a live path is dropped. */
export function readGraphFilters(params: URLSearchParams, livePaths: string[]): GraphFilters {
  const file = params.get('file') ?? ''
  return {
    file: livePaths.includes(file) ? file : '',
    showInvalid: params.get('invalid') !== '0',
    showOlder: params.get('older') === '1',
  }
}

/** The query params for the filters (for `memoriesPath`): always `graph`, and only what differs from the defaults. */
export function graphFilterParams(f: GraphFilters): Record<string, string> {
  const params: Record<string, string> = { graph: '1' }
  if (f.file !== '') params.file = f.file
  if (!f.showInvalid) params.invalid = '0'
  if (f.showOlder) params.older = '1'
  return params
}

/** The entities and facts the filters leave in view; an entity stays only while a visible fact uses it. */
export interface VisibleGraph {
  entities: MemoryGraphEntity[]
  facts: MemoryGraphFact[]
}

/** An older fact is one no live file's latest ingested version states. */
const isOlder = (f: MemoryGraphFact) => f.current_in.length === 0

function inFile(f: MemoryGraphFact, file: string, showOlder: boolean): boolean {
  if (file === '') return true
  if (f.current_in.includes(file)) return true
  return showOlder && f.sources.some((s) => s.path === file)
}

/** Applies the filters, keeping the graph's order of facts and entities. */
export function visibleGraph(g: MemoryGraph, f: GraphFilters): VisibleGraph {
  const facts = g.facts.filter(
    (fact) => (f.showOlder || !isOlder(fact)) && (f.showInvalid || fact.valid) && inFile(fact, f.file, f.showOlder),
  )
  const used = new Set<string>()
  for (const fact of facts) {
    used.add(fact.source_entity_id)
    used.add(fact.target_entity_id)
  }
  return { entities: g.entities.filter((e) => used.has(e.id)), facts }
}

/** The view's facts whose source or target is the entity; a self-loop is listed once. */
export function entityFacts<F extends Pick<MemoryGraphFact, 'source_entity_id' | 'target_entity_id'>>(v: { facts: F[] }, entityId: string): F[] {
  return v.facts.filter((f) => f.source_entity_id === entityId || f.target_entity_id === entityId)
}

/** The canvas colours for a theme. */
export interface GraphColors {
  background: string
  foreground: string
  /** The cluster hues, indexed by the slot `assignClusterSlots` gives a cluster. */
  palette: readonly string[]
  /** A node outside any coloured cluster. */
  neutral: string
  link: string
  /** A plain hex: `linkPaint` applies the alpha. */
  invalidLink: string
  olderLink: string
  /** What a node or link outside the focus fades to. */
  faded: string
  /** The colour of a relation's label along its link. */
  relationLabel: string
}

// Tailwind shades for both themes. The palette skips amber, orange and yellow, which an invalid link
// uses, so no cluster hue reads as one. Labels sit on the background, so they stay readable.
const LIGHT: GraphColors = {
  background: '#ffffff', // white
  foreground: '#111827', // gray-900
  palette: ['#4f46e5', '#059669', '#db2777', '#0284c7', '#65a30d', '#7c3aed', '#e11d48', '#0d9488', '#c026d3', '#0891b2'],
  neutral: '#94a3b8', // slate-400
  link: '#6b7280', // gray-500
  invalidLink: '#d97706', // amber-600
  olderLink: '#9ca3af', // gray-400
  faded: '#e5e7eb', // gray-200
  relationLabel: '#6b7280', // gray-500
}

const DARK: GraphColors = {
  background: '#111827', // gray-900
  foreground: '#f3f4f6', // gray-100
  palette: ['#818cf8', '#34d399', '#f472b6', '#38bdf8', '#a3e635', '#a78bfa', '#fb7185', '#2dd4bf', '#e879f9', '#22d3ee'],
  neutral: '#64748b', // slate-500
  link: '#9ca3af', // gray-400
  invalidLink: '#f59e0b', // amber-500
  olderLink: '#4b5563', // gray-600
  faded: '#374151', // gray-700
  relationLabel: '#9ca3af', // gray-400
}

export function graphColors(theme: 'light' | 'dark'): GraphColors {
  return theme === 'dark' ? DARK : LIGHT
}

/** A `#rrggbb` colour with the alpha as a last byte (`#rrggbbaa`), rounded to the nearest of 255 steps. */
export function withAlpha(hex: string, alpha: number): string {
  return hex + Math.round(Math.min(1, Math.max(0, alpha)) * 255).toString(16).padStart(2, '0')
}

/** How a link is drawn: in its cluster's hue, between clusters, for an older fact, or dashed for an invalid one. */
export type LinkKind = 'cluster' | 'cross' | 'older' | 'invalid'

/** A link's kind: by status first, else `cluster` when both ends sit in one coloured cluster. */
export function linkKind(status: FactStatus, sourceSlot: number | null, targetSlot: number | null): LinkKind {
  if (status === 'invalid' || status === 'older') return status
  return sourceSlot !== null && sourceSlot === targetSlot ? 'cluster' : 'cross'
}

/**
 * A node's colours for the canvas, set on it as attributes so that its styles read them through
 * attribute bindings, never through function values (which make Sigma restyle every item on any
 * graph-state change). The ring is the background colour, which cuts a thin gap between nodes.
 */
export interface NodePaint {
  color: string
  fadedColor: string
  labelColor: string
  borderColor: string
  labelBackgroundColor: string
}

/**
 * A link's colours for the canvas, as `NodePaint` is a node's: at rest, focused and faded. An invalid
 * link draws only its dashed layer, so its solid layers are transparent in every state.
 */
export interface LinkPaint {
  color: string
  focusColor: string
  fadedColor: string
  solidColor: string
  focusSolidColor: string
  fadedSolidColor: string
  dashSize: number
  labelColor: string
  labelBackgroundColor: string
}

/** A node in the cluster's slot hue, or the neutral with no slot. */
export function nodePaint(c: GraphColors, slot: number | null): NodePaint {
  return {
    color: slot === null ? c.neutral : (c.palette[slot] ?? c.neutral),
    fadedColor: c.faded,
    labelColor: c.foreground,
    borderColor: c.background,
    labelBackgroundColor: withAlpha(c.background, 0.75),
  }
}

/** Link widths in pixels: at rest, in the focus, and outside it. */
export const LINK_WIDTH = { rest: 1.08, focus: 1.8, faded: 0.6 } as const

/** Alpha at rest and focused, by link kind. */
const LINK_ALPHA: Record<LinkKind, { rest: number; focus: number }> = {
  cluster: { rest: 0.49, focus: 0.85 },
  cross: { rest: 0.3, focus: 0.57 },
  older: { rest: 0.3, focus: 0.57 },
  invalid: { rest: 0.6, focus: 0.9 },
}

/** A link's colours; `clusterColor` is the cluster's hue, used by a `cluster` link only. */
export function linkPaint(c: GraphColors, kind: LinkKind, clusterColor: string | null): LinkPaint {
  const base = { cluster: clusterColor ?? c.link, cross: c.link, older: c.olderLink, invalid: c.invalidLink }[kind]
  const alpha = LINK_ALPHA[kind]
  const dashed = kind === 'invalid'
  const color = withAlpha(base, alpha.rest)
  const focusColor = withAlpha(base, alpha.focus)
  const fadedColor = withAlpha(c.faded, 0.45)
  return {
    color,
    focusColor,
    fadedColor,
    solidColor: dashed ? 'transparent' : color,
    focusSolidColor: dashed ? 'transparent' : focusColor,
    fadedSolidColor: dashed ? 'transparent' : fadedColor,
    dashSize: dashed ? 4 : 0,
    labelColor: c.relationLabel,
    labelBackgroundColor: withAlpha(c.background, 0.85),
  }
}

/** One status line under a fact in the detail panel; `date` is the ISO string as the API sent it. */
export type FactStatusLine =
  | { kind: 'invalidSince'; date: string; by: MemoryFactSource }
  | { kind: 'contradictedBy'; by: MemoryFactSource }
  | { kind: 'ended'; date: string }
  | { kind: 'from'; date: string }
  | { kind: 'replacedBy'; facts: { id: string; fact: string }[] }
  | { kind: 'older' }

/** The fact's status lines, in display order. A current fact with no dates has none. */
export function factStatusLines(f: MemoryGraphFact): FactStatusLine[] {
  const lines: FactStatusLine[] = []
  if (!f.valid && f.invalidated_by) {
    lines.push(
      f.invalid_at
        ? { kind: 'invalidSince', date: f.invalid_at, by: f.invalidated_by }
        : { kind: 'contradictedBy', by: f.invalidated_by },
    )
  } else if (f.invalid_at) {
    lines.push({ kind: 'ended', date: f.invalid_at })
  }
  if (f.valid_at) lines.push({ kind: 'from', date: f.valid_at })
  if (f.replaced_by.length > 0) lines.push({ kind: 'replacedBy', facts: f.replaced_by })
  if (isOlder(f)) lines.push({ kind: 'older' })
  return lines
}
