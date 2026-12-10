import { describe, expect, it } from 'vitest'
import {
  LABEL_PRESET_COLORS,
  canCreateLabel,
  canCreateProjectLabel,
  dropUnlinkedRepositoryLabels,
  moveHighlight,
  sameLabelIds,
  contrastRatio,
  filterLabels,
  groupLabels,
  isHexColor,
  labelChipColors,
  labelDisplayName,
  qualifiedLabelName,
  splitVisible,
} from './labels'
import type { Label } from '@/api/labelTypes'
// The migration's text, read through Vite so the app's tsconfig needs no Node types.
import labelsMigration from '../../../api/internal/database/migrations/000085_labels.up.sql?raw'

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
  const page = { light: '#ffffff', dark: '#1f2937' } as const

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
    for (const hex of ['#ffffff', '#000000', '#fef08a', '#64748b', '#dc2626']) {
      it(`keeps text readable: ${hex} in ${theme}`, () => {
        const { background, color } = labelChipColors(hex, theme)
        const bg = composite(background, page[theme])
        expect(contrastRatio(color, bg)).toBeGreaterThanOrEqual(4.5)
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
