import { describe, expect, it } from 'vitest'
import {
  entityFacts,
  factStatusLines,
  graphColors,
  graphFilterParams,
  graphRefetchInterval,
  linkKind,
  linkPaint,
  LINK_WIDTH,
  nodePaint,
  readGraphFilters,
  visibleGraph,
  withAlpha,
  type GraphFilters,
} from './memoryGraph'
import { FACTS_POLL_MS } from './memoryFacts'
import type { MemoryFactSource, MemoryGraph, MemoryGraphFact } from './memoryTypes'

const src = (path: string, version: number): MemoryFactSource => ({ path, version, version_id: `${path}-v${version}` })

const fact = (id: string, over: Partial<MemoryGraphFact>): MemoryGraphFact => ({
  id,
  fact: `fact ${id}`,
  relation: `REL_${id}`,
  source_entity_id: 'E1',
  target_entity_id: 'E2',
  valid: true,
  current_in: [],
  valid_at: null,
  invalid_at: null,
  sources: [],
  invalidated_by: null,
  replaced_by: [],
  ...over,
})

const graph: MemoryGraph = {
  extracting: false,
  entities: ['E1', 'E2', 'E3', 'E4', 'E5'].map((id) => ({ id, name: `name ${id}` })),
  facts: [
    fact('cur', { current_in: ['a.md'], sources: [src('a.md', 2)] }),
    fact('inv', {
      source_entity_id: 'E3',
      target_entity_id: 'E4',
      valid: false,
      current_in: ['a.md'],
      sources: [src('a.md', 2)],
      invalidated_by: src('b.md', 1),
      invalid_at: '2026-03-01T00:00:00Z',
    }),
    fact('old', { source_entity_id: 'E5', target_entity_id: 'E2', sources: [src('a.md', 1)] }),
    fact('bOnly', { source_entity_id: 'E2', target_entity_id: 'E1', current_in: ['b.md'], sources: [src('b.md', 1)] }),
    fact('loop', { source_entity_id: 'E1', target_entity_id: 'E1', current_in: ['b.md'], sources: [src('b.md', 1)] }),
    fact('ended', {
      source_entity_id: 'E2',
      target_entity_id: 'E3',
      current_in: ['b.md'],
      sources: [src('b.md', 1)],
      invalid_at: '2026-02-01T00:00:00Z',
    }),
  ],
}

const defaults: GraphFilters = { file: '', showInvalid: true, showOlder: false }
const ids = (facts: MemoryGraphFact[]) => facts.map((f) => f.id)
const byId = (id: string) => graph.facts.find((f) => f.id === id)!

describe('graphRefetchInterval', () => {
  it('polls while the backfill runs, whatever the graph says', () => {
    expect(graphRefetchInterval(undefined, true)).toBe(FACTS_POLL_MS)
    expect(graphRefetchInterval({ extracting: false }, true)).toBe(FACTS_POLL_MS)
  })

  it('polls while the last graph says a version is being extracted', () => {
    expect(graphRefetchInterval({ extracting: true }, false)).toBe(FACTS_POLL_MS)
  })

  it('stops once caught up and nothing is being extracted', () => {
    expect(graphRefetchInterval({ extracting: false }, false)).toBe(false)
    expect(graphRefetchInterval(undefined, false)).toBe(false)
  })
})

describe('readGraphFilters', () => {
  it('defaults to all files, invalid shown, older hidden', () => {
    expect(readGraphFilters(new URLSearchParams(), ['a.md'])).toEqual(defaults)
  })

  it('reads the params back as written', () => {
    const p = new URLSearchParams('file=a.md&invalid=0&older=1')
    expect(readGraphFilters(p, ['a.md', 'b.md'])).toEqual({ file: 'a.md', showInvalid: false, showOlder: true })
  })

  it('drops a file that is not live', () => {
    expect(readGraphFilters(new URLSearchParams('file=gone.md'), ['a.md', 'b.md']).file).toBe('')
  })
})

describe('graphFilterParams', () => {
  it('gives only graph=1 for the defaults', () => {
    expect(graphFilterParams(defaults)).toEqual({ graph: '1' })
  })

  it('round-trips through readGraphFilters', () => {
    for (const f of [
      defaults,
      { file: 'a.md', showInvalid: false, showOlder: true },
      { file: 'b.md', showInvalid: true, showOlder: true },
      { file: '', showInvalid: false, showOlder: false },
    ]) {
      const params = new URLSearchParams(graphFilterParams(f))
      expect(readGraphFilters(params, ['a.md', 'b.md'])).toEqual(f)
    }
  })
})

describe('visibleGraph', () => {
  it('shows every current fact by default, without the older fact or its entity', () => {
    const v = visibleGraph(graph, defaults)
    expect(ids(v.facts)).toEqual(['cur', 'inv', 'bOnly', 'loop', 'ended'])
    expect(v.entities.map((e) => e.id)).toEqual(['E1', 'E2', 'E3', 'E4'])
  })

  it('adds older facts and their entities with showOlder', () => {
    const v = visibleGraph(graph, { ...defaults, showOlder: true })
    expect(ids(v.facts)).toContain('old')
    expect(v.entities.map((e) => e.id)).toContain('E5')
  })

  it('drops invalid facts, and entities only they use, with showInvalid false', () => {
    const v = visibleGraph(graph, { ...defaults, showInvalid: false })
    expect(ids(v.facts)).not.toContain('inv')
    expect(v.entities.map((e) => e.id)).toEqual(['E1', 'E2', 'E3'])
  })

  it('matches a file by current_in while older facts are hidden', () => {
    const v = visibleGraph(graph, { ...defaults, file: 'a.md' })
    expect(ids(v.facts)).toEqual(['cur', 'inv'])
  })

  it('matches a file by any source path while older facts are shown', () => {
    const v = visibleGraph(graph, { file: 'a.md', showInvalid: true, showOlder: true })
    expect(ids(v.facts)).toEqual(['cur', 'inv', 'old'])
  })

  it('keeps a self-loop with its entity listed once', () => {
    const v = visibleGraph(graph, { file: 'b.md', showInvalid: false, showOlder: false })
    expect(ids(v.facts)).toContain('loop')
    expect(v.entities.filter((e) => e.id === 'E1')).toHaveLength(1)
  })

  it('returns nothing when the filter matches nothing', () => {
    const v = visibleGraph(graph, { file: 'none.md', showInvalid: true, showOlder: true })
    expect(v).toEqual({ entities: [], facts: [] })
  })
})

describe('entityFacts', () => {
  it('lists the visible facts touching the entity, a self-loop once', () => {
    const v = visibleGraph(graph, defaults)
    expect(ids(entityFacts(v, 'E1'))).toEqual(['cur', 'bOnly', 'loop'])
    expect(ids(entityFacts(v, 'E4'))).toEqual(['inv'])
    expect(entityFacts(v, 'E5')).toEqual([])
  })
})

describe('graphColors', () => {
  it('differs between themes in background and foreground', () => {
    const light = graphColors('light')
    const dark = graphColors('dark')
    expect(light.background).not.toBe(dark.background)
    expect(light.foreground).not.toBe(dark.foreground)
  })

  it('has ten palette hues per theme, none amber, orange or yellow', () => {
    expect(graphColors('dark').palette).toEqual(['#818cf8', '#34d399', '#f472b6', '#38bdf8', '#a3e635', '#a78bfa', '#fb7185', '#2dd4bf', '#e879f9', '#22d3ee'])
    expect(graphColors('light').palette).toEqual(['#4f46e5', '#059669', '#db2777', '#0284c7', '#65a30d', '#7c3aed', '#e11d48', '#0d9488', '#c026d3', '#0891b2'])
  })

  it('tells an invalid link from a normal one in each theme', () => {
    for (const theme of ['light', 'dark'] as const) {
      const c = graphColors(theme)
      expect(c.invalidLink).not.toBe(c.link)
    }
  })

  it('fades towards the background in each theme', () => {
    for (const t of ['light', 'dark'] as const) {
      const c = graphColors(t)
      expect(c.faded).not.toBe(c.background)
      expect(c.faded).not.toBe(c.neutral)
    }
  })
})

describe('withAlpha', () => {
  it('appends the alpha byte', () => {
    expect(withAlpha('#9ca3af', 0.3)).toBe('#9ca3af4d')
    expect(withAlpha('#111827', 1)).toBe('#111827ff')
    expect(withAlpha('#111827', 0)).toBe('#11182700')
  })
})

describe('linkKind', () => {
  it('is invalid or older by status, cluster for two ends in one coloured cluster, else cross', () => {
    expect(linkKind('invalid', 1, 1)).toBe('invalid')
    expect(linkKind('older', 1, 1)).toBe('older')
    expect(linkKind('current', 3, 3)).toBe('cluster')
    expect(linkKind('current', 3, 4)).toBe('cross')
    expect(linkKind('current', null, null)).toBe('cross')
    expect(linkKind('current', 3, null)).toBe('cross')
  })
})

describe('nodePaint', () => {
  it('fills with the slot hue or the neutral, rings and backs with the background', () => {
    const c = graphColors('dark')
    expect(nodePaint(c, 2)).toEqual({ color: '#f472b6', fadedColor: '#374151', labelColor: '#f3f4f6', borderColor: '#111827', labelBackgroundColor: '#111827bf' })
    expect(nodePaint(c, null).color).toBe('#64748b')
    expect(nodePaint(graphColors('light'), null).color).toBe('#94a3b8')
  })
})

describe('linkPaint', () => {
  const dark = graphColors('dark')

  it('draws a cluster link in its hue at 49%, 85% focused, faded to the faded colour at 45%', () => {
    expect(linkPaint(dark, 'cluster', '#34d399')).toEqual({
      color: '#34d3997d',
      focusColor: '#34d399d9',
      fadedColor: '#37415173',
      solidColor: '#34d3997d',
      focusSolidColor: '#34d399d9',
      fadedSolidColor: '#37415173',
      dashSize: 0,
      labelColor: '#9ca3af',
      labelBackgroundColor: '#111827d9',
    })
  })

  it('draws a cross or older link at 30%, 57% focused', () => {
    expect(linkPaint(dark, 'cross', null)).toMatchObject({ color: '#9ca3af4d', focusColor: '#9ca3af91', solidColor: '#9ca3af4d', focusSolidColor: '#9ca3af91', dashSize: 0 })
    expect(linkPaint(dark, 'older', null)).toMatchObject({ color: '#4b55634d', focusColor: '#4b556391', solidColor: '#4b55634d', focusSolidColor: '#4b556391', dashSize: 0 })
  })

  it('draws an invalid link dashed amber at 60%, its solid layers transparent', () => {
    const p = linkPaint(graphColors('light'), 'invalid', null)
    expect(p).toMatchObject({ color: '#d9770699', focusColor: '#d97706e6', solidColor: 'transparent', focusSolidColor: 'transparent', fadedSolidColor: 'transparent', dashSize: 4 })
  })

  it('labels relations in the muted colour on the background at 85%', () => {
    const p = linkPaint(graphColors('light'), 'cross', null)
    expect(p.labelColor).toBe('#6b7280')
    expect(p.labelBackgroundColor).toBe('#ffffffd9')
  })
})

describe('LINK_WIDTH', () => {
  it('is widest focused, thinnest faded', () => {
    expect(LINK_WIDTH).toEqual({ rest: 1.08, focus: 1.8, faded: 0.6 })
  })
})

describe('factStatusLines', () => {
  it('lists invalid-since, from and replaced-by for an invalidated fact', () => {
    const f = { ...byId('inv'), valid_at: '2026-01-01T00:00:00Z', replaced_by: [{ id: 'cur', fact: 'fact cur' }] }
    expect(factStatusLines(f)).toEqual([
      { kind: 'invalidSince', date: '2026-03-01T00:00:00Z', by: src('b.md', 1) },
      { kind: 'from', date: '2026-01-01T00:00:00Z' },
      { kind: 'replacedBy', facts: [{ id: 'cur', fact: 'fact cur' }] },
    ])
  })

  it('names the contradicting version when an invalid fact has no end date', () => {
    const f = { ...byId('inv'), invalid_at: null }
    expect(factStatusLines(f)).toEqual([{ kind: 'contradictedBy', by: src('b.md', 1) }])
  })

  it('reports an end date on a valid fact as ended', () => {
    const lines = factStatusLines(byId('ended'))
    expect(lines).toEqual([{ kind: 'ended', date: '2026-02-01T00:00:00Z' }])
  })

  it('flags a fact no current file states as older', () => {
    expect(factStatusLines(byId('old'))).toContainEqual({ kind: 'older' })
  })

  it('gives nothing for a current fact with no dates', () => {
    expect(factStatusLines(byId('cur'))).toEqual([])
  })
})
