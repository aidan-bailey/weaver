import type { ItemLabel, Label, LabelScope, LabelScopeRef } from '@/api/labelTypes'
import type { WorkItem, WorkItemEvent } from '@/api/workitems'

/** The palette the label colour picker offers; the first is the default. Kept equal to the one in migration 000087. */
export const LABEL_PRESET_COLORS: readonly string[] = [
  '#64748b',
  '#dc2626',
  '#ea580c',
  '#d97706',
  '#16a34a',
  '#0d9488',
  '#2563eb',
  '#4f46e5',
  '#9333ea',
  '#db2777',
]

/** True for `#rrggbb`, in either case. */
export function isHexColor(value: string): boolean {
  return /^#[0-9a-fA-F]{6}$/.test(value)
}

/** A colour typed or pasted as six hex digits without the `#` gets one; anything else is returned as typed, minus surrounding spaces. */
export function normalizeHexInput(value: string): string {
  const trimmed = value.trim()
  return /^[0-9a-fA-F]{6}$/.test(trimmed) ? `#${trimmed}` : trimmed
}

/** True when the name has a comma, which the API rejects because a list of names is comma-separated. */
export function labelNameHasComma(name: string): boolean {
  return name.includes(',')
}

type RGB = [number, number, number]

function parseHex(hex: string): RGB {
  return [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16)) as RGB
}

function toHex(rgb: RGB): string {
  return '#' + rgb.map((c) => Math.round(c).toString(16).padStart(2, '0')).join('')
}

function luminance(hex: string): number {
  const [r, g, b] = parseHex(hex).map((c) => {
    const s = c / 255
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** The WCAG contrast ratio of two opaque `#rrggbb` colours, 1 to 21. */
export function contrastRatio(fg: string, bg: string): number {
  const a = luminance(fg)
  const b = luminance(bg)
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05)
}

// The darkest surface a chip sits on in each theme, which the tint is composited over: the text then
// reads on every lighter one (light theme) as the text there is dark. Light: gray-100, the hover and
// selected rows and summaries over the gray-50 page; dark: gray-800 cards (gray-900 rows are darker, and
// the light text gains there).
const PAGE_BACKGROUND = { light: '#f3f4f6', dark: '#1f2937' } as const
const TEXT_BASE = { light: '#111827', dark: '#f9fafb' } as const
const MIN_CONTRAST = 4.5

function mix(a: RGB, b: RGB, shareOfA: number): RGB {
  return a.map((c, i) => c * shareOfA + b[i] * (1 - shareOfA)) as RGB
}

/**
 * The chip's inline colours for a label colour: a tinted background and border, and a text colour
 * that keeps at least 4.5:1 contrast against the background as it sits on any page surface. The text starts
 * as 72% label colour and 28% theme text, and gives up label colour in 8-point steps until it reads.
 */
export function labelChipColors(
  hex: string,
  theme: 'light' | 'dark',
): { background: string; color: string; border: string } {
  const rgb = parseHex(hex)
  const rgba = (alpha: number) => `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha})`
  const composited = toHex(mix(rgb, parseHex(PAGE_BACKGROUND[theme]), 0.18))
  const base = parseHex(TEXT_BASE[theme])

  let share = 72
  let color = toHex(mix(rgb, base, share / 100))
  while (contrastRatio(color, composited) < MIN_CONTRAST && share > 0) {
    share = Math.max(0, share - 8)
    color = toHex(mix(rgb, base, share / 100))
  }
  return { background: rgba(0.18), color, border: rgba(0.35) }
}

type NamedLabel = Pick<ItemLabel, 'name' | 'scope' | 'repository_name'>

function repositoryPrefix(label: NamedLabel): string | undefined {
  return label.scope === 'repository' ? label.repository_name || undefined : undefined
}

/** What a chip reads: `weaver · api` for a repository label, the bare name otherwise. */
export function labelDisplayName(label: NamedLabel): string {
  const repo = repositoryPrefix(label)
  return repo ? `${repo} · ${label.name}` : label.name
}

/** The name the API accepts and an item's `labels` carries: `weaver/api` for a repository label, the bare name otherwise. */
export function qualifiedLabelName(label: NamedLabel): string {
  const repo = repositoryPrefix(label)
  return repo ? `${repo}/${label.name}` : label.name
}

export interface LabelGroup {
  /** Stable key: the scope, and for a repository its id (two repositories may share a name). */
  key: string
  scope: LabelScope
  /** The repository's name for a repository group, the project key or namespace slug otherwise. */
  owner: string
  labels: Label[]
}

const SCOPE_ORDER: LabelScope[] = ['project', 'namespace', 'global']

/**
 * Groups labels by where they live: project, namespace, global, then one group per repository by
 * name. With `linkedRepositoryIds`, repository groups of other repositories are dropped.
 */
export function groupLabels(labels: Label[], opts?: { linkedRepositoryIds?: string[] }): LabelGroup[] {
  const linked = opts?.linkedRepositoryIds ? new Set(opts.linkedRepositoryIds) : null
  const byKey = new Map<string, LabelGroup>()
  for (const label of labels) {
    let key: string
    let owner: string
    if (label.scope === 'repository') {
      if (linked && !(label.repository_id && linked.has(label.repository_id))) continue
      key = `repository:${label.repository_id ?? label.repository_name ?? ''}`
      owner = label.repository_name ?? ''
    } else {
      key = label.scope
      owner = label.scope === 'project' ? (label.project_key ?? '') : label.scope === 'namespace' ? (label.namespace ?? '') : ''
    }
    const group = byKey.get(key)
    if (group) group.labels.push(label)
    else byKey.set(key, { key, scope: label.scope, owner, labels: [label] })
  }
  const groups = [...byKey.values()]
  const scoped = SCOPE_ORDER.flatMap((scope) => groups.filter((g) => g.scope === scope))
  const repos = groups
    .filter((g) => g.scope === 'repository')
    .sort((a, b) => a.owner.localeCompare(b.owner) || a.key.localeCompare(b.key))
  return [...scoped, ...repos]
}

/** Labels whose name, repository name or description contains the query, ignoring case. */
export function filterLabels(labels: Label[], query: string): Label[] {
  const q = query.trim().toLowerCase()
  if (!q) return labels
  return labels.filter((l) =>
    [l.name, l.repository_name ?? '', l.description].some((field) => field.toLowerCase().includes(q)),
  )
}

/** Splits a list into the first `max` items and the rest. */
export function splitVisible<T>(items: T[], max: number): { visible: T[]; hidden: T[] } {
  return { visible: items.slice(0, max), hidden: items.slice(max) }
}

/** The next highlighted row for a navigation key: wraps at both ends, and is -1 when there are no rows. */
export function moveHighlight(index: number, count: number, key: 'ArrowDown' | 'ArrowUp' | 'Home' | 'End'): number {
  if (count <= 0) return -1
  switch (key) {
    case 'Home':
      return 0
    case 'End':
      return count - 1
    case 'ArrowDown':
      return index < 0 || index >= count - 1 ? 0 : index + 1
    case 'ArrowUp':
      return index <= 0 || index >= count ? count - 1 : index - 1
  }
}

/** True when the trimmed query can name a new label: not empty, no comma, and no label has that name (bare or qualified) ignoring case. */
export function canCreateLabel(query: string, labels: Label[]): boolean {
  const name = query.trim().toLowerCase()
  if (!name || name.includes(',')) return false
  return !labels.some((l) => l.name.toLowerCase() === name || qualifiedLabelName(l).toLowerCase() === name)
}

/**
 * Whether the viewer may create a project label. A project label's `can_manage` answers it once the
 * project has one; before that, the viewer's own standing (project owner or admin, or instance admin) does.
 */
export function canCreateProjectLabel(labels: Label[], viewerManagesProject: boolean): boolean {
  const own = labels.filter((l) => l.scope === 'project')
  return own.length > 0 ? own.some((l) => l.can_manage) : viewerManagesProject
}

/** The selection without the labels of repositories that are not in `linkedRepositoryIds`. */
export function dropUnlinkedRepositoryLabels<T extends ItemLabel>(selected: T[], linkedRepositoryIds: string[]): T[] {
  const linked = new Set(linkedRepositoryIds)
  return selected.filter((l) => l.scope !== 'repository' || (l.repository_id !== undefined && linked.has(l.repository_id)))
}

/** True when both lists hold the same label ids, in any order. */
export function sameLabelIds(a: ItemLabel[], b: ItemLabel[]): boolean {
  if (a.length !== b.length) return false
  const ids = new Set(a.map((l) => l.id))
  return b.every((l) => ids.has(l.id))
}

const DEFAULT_LABEL_COLOR = LABEL_PRESET_COLORS[0]
const LABEL_SCOPES: readonly string[] = ['global', 'namespace', 'project', 'repository']

/**
 * The label a `labeled` or `unlabeled` event names, for drawing a chip. The event's snapshot
 * carries everything, so the timeline needs no label list; with `live` (the labels that reach
 * the project) a label that still exists shows under its current name and colour, so a rename
 * reaches old events. Null for another event type or a snapshot with no name.
 */
export function labelFromEvent(
  event: Pick<WorkItemEvent, 'event_type' | 'metadata'>,
  live?: Label[],
): Pick<ItemLabel, 'name' | 'color' | 'scope' | 'repository_name'> | null {
  if (event.event_type !== 'labeled' && event.event_type !== 'unlabeled') return null
  const meta = event.metadata ?? {}
  if (typeof meta.label_name !== 'string') return null

  const current = typeof meta.label_id === 'string' ? live?.find((l) => l.id === meta.label_id) : undefined
  if (current) {
    return { name: current.name, color: current.color, scope: current.scope, repository_name: current.repository_name }
  }
  const color = typeof meta.label_color === 'string' && isHexColor(meta.label_color) ? meta.label_color : DEFAULT_LABEL_COLOR
  const scope = typeof meta.label_scope === 'string' && LABEL_SCOPES.includes(meta.label_scope) ? (meta.label_scope as LabelScope) : 'project'
  const repository_name = typeof meta.repository_name === 'string' ? meta.repository_name : undefined
  return { name: meta.label_name, color, scope, repository_name }
}

/** True when the label lives at exactly the scope `ref` names: the same namespace slug, project key or repository id. */
export function isOwnLabel(label: Label, ref: LabelScopeRef): boolean {
  if (label.scope !== ref.scope) return false
  switch (ref.scope) {
    case 'global':
      return true
    case 'namespace':
      return label.namespace === ref.namespace
    case 'repository':
      return label.repository_id === ref.repositoryId
    case 'project':
      // A project label carries its key but not its namespace; the list is one project's, so the key is enough.
      return label.project_key === ref.projectKey
  }
}

/** Splits a collection into the labels managed at `ref` and those that reach it from elsewhere, each in list order. */
export function splitOwnLabels(labels: Label[], ref: LabelScopeRef): { own: Label[]; inherited: Label[] } {
  const own: Label[] = []
  const inherited: Label[] = []
  for (const l of labels) (isOwnLabel(l, ref) ? own : inherited).push(l)
  return { own, inherited }
}

export interface BulkLabelRow {
  label: Label
  /** On every selected item, on some of them, or on none. */
  state: 'all' | 'some' | 'none'
}

/**
 * The rows of the bulk Labels control: each offered label with how many of the selected items carry it.
 * A repository label is offered only when every selected item has that repository (the API refuses it
 * on an item that doesn't), so with nothing selected none is. List order is kept.
 */
export function bulkLabelRows(
  labels: Label[],
  selected: Pick<WorkItem, 'label_details' | 'repositories'>[],
): BulkLabelRow[] {
  const rows: BulkLabelRow[] = []
  for (const label of labels) {
    if (label.scope === 'repository') {
      const repoId = label.repository_id
      if (!repoId || selected.length === 0 || !selected.every((i) => i.repositories?.some((r) => r.id === repoId))) continue
    }
    const count = selected.filter((i) => i.label_details.some((l) => l.id === label.id)).length
    rows.push({ label, state: count === 0 ? 'none' : count === selected.length ? 'all' : 'some' })
  }
  return rows
}
