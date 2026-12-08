// Filters, colours and status lines for the memory Graph view. Client-free, and it imports no
// rendering library, so a Vitest suite can import it.
import { FACTS_POLL_MS } from './memoryFacts'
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
  /** What a node or link outside the focus fades to. */
  faded: string
}

// Tailwind shades for both themes. Labels are drawn beside their node or along their link in the
// foreground colour, on the background, so they stay readable. An invalid link is amber at reduced
// opacity (and dashed); an older one fades towards the background.
const LIGHT: GraphColors = {
  background: '#ffffff', // white
  foreground: '#111827', // gray-900
  node: '#6366f1', // indigo-500
  link: '#6b7280', // gray-500
  invalidLink: '#d97706b3', // amber-600 at 70%
  olderLink: '#9ca3af', // gray-400
  faded: '#e5e7eb', // gray-200
}

const DARK: GraphColors = {
  background: '#111827', // gray-900
  foreground: '#f3f4f6', // gray-100
  node: '#818cf8', // indigo-400
  link: '#9ca3af', // gray-400
  invalidLink: '#f59e0bb3', // amber-500 at 70%
  olderLink: '#4b5563', // gray-600
  faded: '#374151', // gray-700
}

export function graphColors(theme: 'light' | 'dark'): GraphColors {
  return theme === 'dark' ? DARK : LIGHT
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
