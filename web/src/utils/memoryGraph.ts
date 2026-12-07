// Filters, canvas data and status lines for the memory Graph view. Client-free so a Vitest suite
// can import it; the canvas package is imported as a type only, so neither the main bundle nor a
// test loads it.
import type { Data } from '@falkordb/canvas'
import type { MemoryFactSource, MemoryGraph, MemoryGraphEntity, MemoryGraphFact } from './memoryTypes'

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

/** The visible facts whose source or target is the entity; a self-loop is listed once. */
export function entityFacts(v: VisibleGraph, entityId: string): MemoryGraphFact[] {
  return v.facts.filter((f) => f.source_entity_id === entityId || f.target_entity_id === entityId)
}

/** The canvas colours for a theme. */
export interface GraphColors {
  background: string
  foreground: string
  node: string
  link: string
  invalidLink: string
  olderLink: string
}

const LIGHT: GraphColors = {
  background: '#ffffff',
  foreground: '#1f2937',
  node: '#6366f1',
  link: '#64748b',
  invalidLink: '#fca5a5',
  olderLink: '#cbd5e1',
}

const DARK: GraphColors = {
  background: '#0f172a',
  foreground: '#e2e8f0',
  node: '#818cf8',
  link: '#94a3b8',
  invalidLink: '#b45353',
  olderLink: '#475569',
}

export function graphColors(theme: 'light' | 'dark'): GraphColors {
  return theme === 'dark' ? DARK : LIGHT
}

/**
 * The canvas data for the visible graph. A node's id is its entity's 1-based index in `g.entities`
 * and a link's id its fact's 1-based index in `g.facts`, so a number survives a filter change. A
 * fact whose entity is not in `g.entities` is left out rather than dangling.
 */
export function toCanvasData(g: MemoryGraph, v: VisibleGraph, colors: GraphColors): Data {
  const nodeId = new Map(g.entities.map((e, i) => [e.id, i + 1]))
  const factId = new Map(g.facts.map((f, i) => [f.id, i + 1]))
  const nodes = v.entities.map((e) => ({
    id: nodeId.get(e.id)!,
    labels: ['Entity'],
    visible: true,
    color: colors.node,
    data: { name: e.name, entityId: e.id },
  }))
  const links = v.facts.flatMap((f) => {
    const source = nodeId.get(f.source_entity_id)
    const target = nodeId.get(f.target_entity_id)
    if (source === undefined || target === undefined) return []
    return [
      {
        id: factId.get(f.id)!,
        relationship: f.relation,
        source,
        target,
        visible: true,
        color: !f.valid ? colors.invalidLink : isOlder(f) ? colors.olderLink : colors.link,
        data: { factId: f.id, dashed: !f.valid },
      },
    ]
  })
  return { nodes, links }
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
