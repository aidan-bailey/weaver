import { describe, expect, it } from 'vitest'
import {
  entityFacts,
  factStatusLines,
  graphColors,
  graphFilterParams,
  graphRefetchInterval,
  linkPaint,
  nodePaint,
  readGraphFilters,
  visibleGraph,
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
      expect(c.faded).not.toBe(c.node)
    }
  })
})

describe('nodePaint', () => {
  it('takes the node, faded and label colours from the theme', () => {
    const c = graphColors('light')
    expect(nodePaint(c)).toEqual({ color: c.node, fadedColor: c.faded, labelColor: c.foreground })
  })
})

describe('linkPaint', () => {
  const c = graphColors('dark')

  it('draws a current link solid in the link colour, fading to the faded colour', () => {
    expect(linkPaint(c, 'current')).toEqual({
      color: c.link,
      fadedColor: c.faded,
      solidColor: c.link,
      fadedSolidColor: c.faded,
      dashSize: 0,
      labelColor: c.foreground,
      labelBackgroundColor: c.background,
    })
  })

  it('draws an older link solid in the lighter older colour', () => {
    expect(linkPaint(c, 'older')).toMatchObject({ color: c.olderLink, solidColor: c.olderLink, dashSize: 0 })
  })

  it('draws an invalid link dashed only, faded or not', () => {
    expect(linkPaint(c, 'invalid')).toMatchObject({
      color: c.invalidLink,
      fadedColor: c.faded,
      solidColor: 'transparent',
      fadedSolidColor: 'transparent',
      dashSize: 4,
    })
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
