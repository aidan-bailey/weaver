import type { ItemLabel, Label, LabelScope } from '@/api/labelTypes'

/** The palette the label colour picker offers; the first is the default. Kept equal to the one in migration 000085. */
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

const PAGE_BACKGROUND = { light: '#ffffff', dark: '#1f2937' } as const
const TEXT_BASE = { light: '#111827', dark: '#f9fafb' } as const
const MIN_CONTRAST = 4.5

function mix(a: RGB, b: RGB, shareOfA: number): RGB {
  return a.map((c, i) => c * shareOfA + b[i] * (1 - shareOfA)) as RGB
}

/**
 * The chip's inline colours for a label colour: a tinted background and border, and a text colour
 * that keeps at least 4.5:1 contrast against the background as it sits on the page. The text starts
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
