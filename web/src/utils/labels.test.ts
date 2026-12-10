import { describe, expect, it } from 'vitest'
import {
  LABEL_PRESET_COLORS,
  bulkLabelRows,
  canCreateLabel,
  canCreateProjectLabel,
  dropUnlinkedRepositoryLabels,
  moveHighlight,
  sameLabelIds,
  contrastRatio,
  filterLabels,
  groupLabels,
  isHexColor,
  isOwnLabel,
  labelChipColors,
  labelFromEvent,
  labelDisplayName,
  labelNameHasComma,
  normalizeHexInput,
  qualifiedLabelName,
  splitOwnLabels,
  splitVisible,
} from './labels'
import type { ItemLabel, Label } from '@/api/labelTypes'
// The migration's text, read through Vite so the app's tsconfig needs no Node types.
import labelsMigration from '../../../api/internal/database/migrations/000086_labels.up.sql?raw'

function label(over: Partial<Label> & Pick<Label, 'name' | 'scope'>): Label {
  return {
    id: over.id ?? over.name,
    color: '#2563eb',
    description: '',
    item_count: 0,
    can_manage: true,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...over,
  }
}

describe('LABEL_PRESET_COLORS', () => {
  it('matches the migration', () => {
    const array = labelsMigration.match(/ARRAY\[([^\]]*)\]/)
    expect(array).not.toBeNull()
    const hexes = [...array![1].matchAll(/'(#[0-9a-fA-F]{6})'/g)].map((m) => m[1])
    expect([...LABEL_PRESET_COLORS]).toEqual(hexes)
  })
})

describe('labelChipColors', () => {
  // Every surface a chip sits on: white cards and rows, the page's gray-50, a row's hover and the
  // gray-100 of selected rows and filter summaries; in the dark theme gray-800 cards and gray-900 rows.
  const surfaces = { light: ['#ffffff', '#f9fafb', '#f3f4f6'], dark: ['#1f2937', '#111827'] } as const
  const hostile = ['#ffffff', '#000000', '#fef08a', '#64748b', '#dc2626']

  // Composite an rgba() string over an opaque #rrggbb page colour.
  function composite(rgba: string, over: string): string {
    const m = rgba.match(/rgba\((\d+),\s*(\d+),\s*(\d+),\s*([\d.]+)\)/)
    expect(m, rgba).not.toBeNull()
    const [r, g, b, a] = [Number(m![1]), Number(m![2]), Number(m![3]), Number(m![4])]
    const base = [1, 3, 5].map((i) => parseInt(over.slice(i, i + 2), 16))
    const out = [r, g, b].map((c, i) => Math.round(c * a + base[i] * (1 - a)))
    return '#' + out.map((c) => c.toString(16).padStart(2, '0')).join('')
  }

  for (const theme of ['light', 'dark'] as const) {
    for (const hex of [...LABEL_PRESET_COLORS, ...hostile]) {
      it(`keeps text readable: ${hex} in ${theme} on ${surfaces[theme].join(', ')}`, () => {
        const { background, color } = labelChipColors(hex, theme)
        for (const surface of surfaces[theme]) {
          const bg = composite(background, surface)
          expect(contrastRatio(color, bg), `${hex} on ${surface}`).toBeGreaterThanOrEqual(4.5)
        }
      })
    }
  }

  it('draws the border at a stronger alpha than the background', () => {
    const { background, border } = labelChipColors('#2563eb', 'light')
    expect(background).toBe('rgba(37, 99, 235, 0.18)')
    expect(border).toBe('rgba(37, 99, 235, 0.35)')
  })
})

describe('contrastRatio', () => {
  it('is 21 for black on white and 1 for equal colours', () => {
    expect(contrastRatio('#000000', '#ffffff')).toBeCloseTo(21, 5)
    expect(contrastRatio('#336699', '#336699')).toBeCloseTo(1, 5)
  })
})

describe('label names', () => {
  it('shows a repository label with its repository and a project label bare', () => {
    const repo = { name: 'api', scope: 'repository' as const, repository_name: 'weaver' }
    const project = { name: 'bug', scope: 'project' as const }
    expect(labelDisplayName(repo)).toBe('weaver · api')
    expect(qualifiedLabelName(repo)).toBe('weaver/api')
    expect(labelDisplayName(project)).toBe('bug')
    expect(qualifiedLabelName(project)).toBe('bug')
  })
})

describe('groupLabels', () => {
  const labels = [
    label({ name: 'r1', scope: 'repository', repository_id: 'r-2', repository_name: 'zeta' }),
    label({ name: 'g', scope: 'global' }),
    label({ name: 'r2', scope: 'repository', repository_id: 'r-1', repository_name: 'alpha' }),
    label({ name: 'n', scope: 'namespace', namespace: 'acme' }),
    label({ name: 'p', scope: 'project', project_key: 'WEB' }),
  ]

  it('orders project, namespace, global, then repositories by name', () => {
    const groups = groupLabels(labels)
    expect(groups.map((g) => g.scope)).toEqual(['project', 'namespace', 'global', 'repository', 'repository'])
    expect(groups.filter((g) => g.scope === 'repository').map((g) => g.owner)).toEqual(['alpha', 'zeta'])
    expect(groups[0].labels.map((l) => l.name)).toEqual(['p'])
  })

  it('drops repositories that are not linked when linkedRepositoryIds is given', () => {
    const groups = groupLabels(labels, { linkedRepositoryIds: ['r-2'] })
    expect(groups.map((g) => g.owner).filter((o) => o === 'alpha' || o === 'zeta')).toEqual(['zeta'])
    expect(groups.map((g) => g.scope)).toEqual(['project', 'namespace', 'global', 'repository'])
  })

  it('keeps two repositories with the same name as two groups', () => {
    const twin = [
      label({ name: 'a', scope: 'repository', repository_id: 'r-1', repository_name: 'weaver' }),
      label({ name: 'b', scope: 'repository', repository_id: 'r-2', repository_name: 'weaver' }),
    ]
    const groups = groupLabels(twin)
    expect(groups).toHaveLength(2)
    expect(new Set(groups.map((g) => g.key)).size).toBe(2)
  })
})

describe('filterLabels', () => {
  const labels = [
    label({ name: 'bug', scope: 'project', description: 'Something is Broken' }),
    label({ name: 'api', scope: 'repository', repository_id: 'r', repository_name: 'Weaver' }),
  ]

  it('matches name, repository name and description, ignoring case', () => {
    expect(filterLabels(labels, 'BROKEN').map((l) => l.name)).toEqual(['bug'])
    expect(filterLabels(labels, 'weav').map((l) => l.name)).toEqual(['api'])
    expect(filterLabels(labels, 'BU').map((l) => l.name)).toEqual(['bug'])
  })

  it('returns everything for an empty query', () => {
    expect(filterLabels(labels, '  ')).toHaveLength(2)
  })
})

describe('isHexColor', () => {
  it('accepts #rrggbb in either case only', () => {
    expect(isHexColor('#2563EB')).toBe(true)
    expect(isHexColor('#2563eb')).toBe(true)
    expect(isHexColor('2563eb')).toBe(false)
    expect(isHexColor('#fff')).toBe(false)
    expect(isHexColor('#12345g')).toBe(false)
  })
})

describe('splitVisible', () => {
  it('splits at max', () => {
    expect(splitVisible([1, 2, 3, 4, 5], 3)).toEqual({ visible: [1, 2, 3], hidden: [4, 5] })
    expect(splitVisible([1, 2], 3)).toEqual({ visible: [1, 2], hidden: [] })
  })
})

describe('moveHighlight', () => {
  it('moves down and up, wrapping at both ends', () => {
    expect(moveHighlight(0, 3, 'ArrowDown')).toBe(1)
    expect(moveHighlight(2, 3, 'ArrowDown')).toBe(0)
    expect(moveHighlight(1, 3, 'ArrowUp')).toBe(0)
    expect(moveHighlight(0, 3, 'ArrowUp')).toBe(2)
  })

  it('starts from the ends when nothing is highlighted', () => {
    expect(moveHighlight(-1, 3, 'ArrowDown')).toBe(0)
    expect(moveHighlight(-1, 3, 'ArrowUp')).toBe(2)
  })

  it('jumps to the first and last row', () => {
    expect(moveHighlight(1, 4, 'Home')).toBe(0)
    expect(moveHighlight(1, 4, 'End')).toBe(3)
  })

  it('returns -1 for an empty list', () => {
    for (const key of ['ArrowDown', 'ArrowUp', 'Home', 'End'] as const) {
      expect(moveHighlight(0, 0, key)).toBe(-1)
    }
  })
})

describe('canCreateLabel', () => {
  const existing = [
    label({ name: 'bug', scope: 'project' }),
    label({ name: 'api', scope: 'repository', repository_id: 'r', repository_name: 'weaver' }),
  ]

  it('accepts a new name', () => {
    expect(canCreateLabel('perf', existing)).toBe(true)
    expect(canCreateLabel('  perf  ', existing)).toBe(true)
  })

  it('rejects an empty name and a name with a comma', () => {
    expect(canCreateLabel('', existing)).toBe(false)
    expect(canCreateLabel('   ', existing)).toBe(false)
    expect(canCreateLabel('a,b', existing)).toBe(false)
  })

  it('rejects a name that is taken, ignoring case, bare or qualified', () => {
    expect(canCreateLabel('BUG', existing)).toBe(false)
    expect(canCreateLabel('weaver/api', existing)).toBe(false)
    expect(canCreateLabel('Weaver/API', existing)).toBe(false)
    expect(canCreateLabel('api', existing)).toBe(false)
  })
})

describe('canCreateProjectLabel', () => {
  it('follows can_manage of a project label when the project has one', () => {
    const labels = [
      label({ name: 'a', scope: 'project', can_manage: false }),
      label({ name: 'b', scope: 'project', can_manage: true }),
    ]
    expect(canCreateProjectLabel(labels, false)).toBe(true)
    expect(canCreateProjectLabel([labels[0]], true)).toBe(false)
  })

  it('ignores labels of other scopes', () => {
    const labels = [label({ name: 'g', scope: 'global', can_manage: true })]
    expect(canCreateProjectLabel(labels, false)).toBe(false)
  })

  it('falls back to the viewer role when the project has no labels yet', () => {
    expect(canCreateProjectLabel([], true)).toBe(true)
    expect(canCreateProjectLabel([], false)).toBe(false)
    expect(canCreateProjectLabel([label({ name: 'g', scope: 'global' })], true)).toBe(true)
  })
})

describe('dropUnlinkedRepositoryLabels', () => {
  const selected = [
    label({ id: '1', name: 'bug', scope: 'project' }),
    label({ id: '2', name: 'api', scope: 'repository', repository_id: 'r1', repository_name: 'weaver' }),
    label({ id: '3', name: 'web', scope: 'repository', repository_id: 'r2', repository_name: 'site' }),
  ]

  it('keeps non-repository labels and labels of linked repositories', () => {
    expect(dropUnlinkedRepositoryLabels(selected, ['r1']).map((l) => l.id)).toEqual(['1', '2'])
    expect(dropUnlinkedRepositoryLabels(selected, []).map((l) => l.id)).toEqual(['1'])
  })
})

describe('sameLabelIds', () => {
  it('compares ids regardless of order', () => {
    const a = label({ id: 'a', name: 'a', scope: 'project' })
    const b = label({ id: 'b', name: 'b', scope: 'project' })
    expect(sameLabelIds([a, b], [b, a])).toBe(true)
    expect(sameLabelIds([a], [a, b])).toBe(false)
    expect(sameLabelIds([], [])).toBe(true)
  })
})

describe('labelFromEvent', () => {
  const event = (event_type: string, metadata: Record<string, unknown>) => ({ event_type, metadata })

  it('returns null for another event type or a snapshot without a string name', () => {
    expect(labelFromEvent(event('repository_linked', { label_name: 'bug' }))).toBeNull()
    expect(labelFromEvent(event('labeled', {}))).toBeNull()
    expect(labelFromEvent(event('labeled', { label_name: 7 }))).toBeNull()
  })

  it('reads the snapshot of a labeled or unlabeled event', () => {
    const meta = { label_id: 'l1', label_name: 'api', label_color: '#2563eb', label_scope: 'repository', repository_name: 'weaver' }
    const expected = { name: 'api', color: '#2563eb', scope: 'repository', repository_name: 'weaver' }
    expect(labelFromEvent(event('labeled', meta))).toEqual(expected)
    expect(labelFromEvent(event('unlabeled', meta))).toEqual(expected)
  })

  it('takes the live name and colour when the label still exists, so a rename shows', () => {
    const meta = { label_id: 'l1', label_name: 'old', label_color: '#2563eb', label_scope: 'project' }
    const live = [
      label({ id: 'other', name: 'x', scope: 'project' }),
      label({ id: 'l1', name: 'new', color: '#dc2626', scope: 'project' }),
    ]
    expect(labelFromEvent(event('labeled', meta), live)).toMatchObject({ name: 'new', color: '#dc2626', scope: 'project' })
  })

  it('keeps the snapshot when the live list lacks the label (deleted)', () => {
    const meta = { label_id: 'gone', label_name: 'old', label_color: '#2563eb', label_scope: 'project' }
    expect(labelFromEvent(event('unlabeled', meta), [label({ id: 'l1', name: 'x', scope: 'project' })])).toMatchObject({
      name: 'old',
      color: '#2563eb',
    })
  })

  it('falls back to slate for a colour that is not #rrggbb', () => {
    expect(labelFromEvent(event('labeled', { label_name: 'x', label_color: 'red', label_scope: 'project' }))?.color).toBe('#64748b')
    expect(labelFromEvent(event('labeled', { label_name: 'x', label_scope: 'project' }))?.color).toBe('#64748b')
  })

  it('treats an unknown scope as project and drops a repository name that is not a string', () => {
    const l = labelFromEvent(event('labeled', { label_name: 'x', label_scope: 'weird', repository_name: 3 }))
    expect(l?.scope).toBe('project')
    expect(l?.repository_name).toBeUndefined()
  })
})

describe('isOwnLabel and splitOwnLabels', () => {
  const global = label({ name: 'security', scope: 'global' })
  const ns = label({ name: 'blocked', scope: 'namespace', namespace: 'personal' })
  const otherNs = label({ name: 'blocked', scope: 'namespace', namespace: 'work' })
  const bug = label({ name: 'bug', scope: 'project', project_key: 'ADEVT' })
  const apiRepoA = label({ id: 'a', name: 'api', scope: 'repository', repository_id: 'repo-a', repository_name: 'weaver' })
  const apiRepoB = label({ id: 'b', name: 'api', scope: 'repository', repository_id: 'repo-b', repository_name: 'weaver' })
  const all = [bug, ns, global, apiRepoA, apiRepoB]

  it('splits a project list into the project labels and what reaches it from elsewhere', () => {
    const { own, inherited } = splitOwnLabels(all, { scope: 'project', namespace: 'personal', projectKey: 'ADEVT' })
    expect(own).toEqual([bug])
    expect(inherited).toEqual([ns, global, apiRepoA, apiRepoB])
  })

  it('does not take another project\'s label for the project\'s own', () => {
    const other = label({ name: 'bug', scope: 'project', project_key: 'OTHER' })
    expect(isOwnLabel(other, { scope: 'project', projectKey: 'ADEVT' })).toBe(false)
  })

  it('splits a namespace list: the namespace\'s labels are own, global ones inherited', () => {
    const { own, inherited } = splitOwnLabels([ns, global], { scope: 'namespace', namespace: 'personal' })
    expect(own).toEqual([ns])
    expect(inherited).toEqual([global])
    expect(isOwnLabel(otherNs, { scope: 'namespace', namespace: 'personal' })).toBe(false)
  })

  it('treats a repository\'s labels as own by repository id, not by name', () => {
    const ref = { scope: 'repository', namespace: 'personal', repositoryId: 'repo-a' } as const
    const { own, inherited } = splitOwnLabels([apiRepoA, apiRepoB, ns, global], ref)
    expect(own).toEqual([apiRepoA])
    expect(inherited).toEqual([apiRepoB, ns, global])
  })

  it('treats every global label as own in a global list', () => {
    const { own, inherited } = splitOwnLabels([global], { scope: 'global' })
    expect(own).toEqual([global])
    expect(inherited).toEqual([])
  })
})

describe('normalizeHexInput', () => {
  it('adds the # to six hex digits typed or pasted without it', () => {
    expect(normalizeHexInput('2563EB')).toBe('#2563EB')
    expect(normalizeHexInput('  2563eb ')).toBe('#2563eb')
  })

  it('leaves anything else as typed, apart from surrounding spaces', () => {
    expect(normalizeHexInput('#2563eb')).toBe('#2563eb')
    expect(normalizeHexInput('2563e')).toBe('2563e')
    expect(normalizeHexInput('#25')).toBe('#25')
    expect(normalizeHexInput('blue12')).toBe('blue12')
    expect(normalizeHexInput('')).toBe('')
  })
})

describe('labelNameHasComma', () => {
  it('flags a comma anywhere in the name', () => {
    expect(labelNameHasComma('a,b')).toBe(true)
    expect(labelNameHasComma(',')).toBe(true)
    expect(labelNameHasComma('plain name')).toBe(false)
    expect(labelNameHasComma('')).toBe(false)
  })
})

describe('bulkLabelRows', () => {
  const bug = label({ name: 'bug', scope: 'project', project_key: 'P' })
  const blocked = label({ name: 'blocked', scope: 'namespace' })
  const security = label({ name: 'security', scope: 'global' })
  const api = label({ id: 'api', name: 'api', scope: 'repository', repository_id: 'weaver', repository_name: 'weaver' })
  const web = label({ id: 'web', name: 'web', scope: 'repository', repository_id: 'site', repository_name: 'site' })
  const all = [bug, blocked, security, api, web]

  const asItemLabel = (l: Label): ItemLabel => ({ id: l.id, name: l.name, color: l.color, description: l.description, scope: l.scope })
  const item = (labels: Label[], repositoryIds: string[]) => ({
    label_details: labels.map(asItemLabel),
    repositories: repositoryIds.map((id) => ({ id, name: id, url: '', provider: 'github' })),
  })
  const X = item([bug], ['weaver'])
  const Y = item([bug, blocked], ['weaver'])
  const Z = item([], [])
  const states = (rows: ReturnType<typeof bulkLabelRows>) => Object.fromEntries(rows.map((r) => [r.label.name, r.state]))

  it('marks a label on every selected item all, on some some, on none none, and offers a linked repository label', () => {
    expect(states(bulkLabelRows(all, [X, Y]))).toEqual({ bug: 'all', blocked: 'some', security: 'none', api: 'none' })
  })

  it('offers a repository label only when every selected item has the repository', () => {
    const rows = bulkLabelRows(all, [X, Z])
    expect(rows.map((r) => r.label.name)).not.toContain('api')
    expect(states(rows)).toMatchObject({ bug: 'some', blocked: 'none', security: 'none' })
  })

  it('offers no repository label for another repository the items do not all share', () => {
    expect(bulkLabelRows(all, [X, Y]).map((r) => r.label.name)).not.toContain('web')
  })

  it('offers every non-repository label as none, and no repository label, with nothing selected', () => {
    const rows = bulkLabelRows(all, [])
    expect(states(rows)).toEqual({ bug: 'none', blocked: 'none', security: 'none' })
  })

  it('treats an item whose repositories are absent as having none', () => {
    const bare = { label_details: [asItemLabel(bug)] }
    expect(bulkLabelRows(all, [bare]).map((r) => r.label.name)).toEqual(['bug', 'blocked', 'security'])
  })

  it('keeps the list order', () => {
    expect(bulkLabelRows([security, bug], [X]).map((r) => r.label.name)).toEqual(['security', 'bug'])
  })
})
