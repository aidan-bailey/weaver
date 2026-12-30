import { describe, expect, it } from 'vitest'
import {
  activeFocus,
  canvasGraph,
  diffModels,
  type GraphModel,
  factStatus,
  focusAnchors,
  focusSet,
  graphModel,
  nodeLabelSize,
  nodeRadius,
  placeNear,
  placementScales,
  relationText,
  searchEntities,
  seedPosition,
  visibleIds,
} from './memoryGraphModel'
import { visibleGraph } from './memoryGraph'
import type { MemoryGraph, MemoryGraphFact } from './memoryTypes'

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

const entities = ['E1', 'E2', 'E3', 'E4'].map((id) => ({ id, name: `name ${id}` }))

// f5 names EX, which is not an entity: visibleGraph keeps it, the model must not draw it.
const fixture: MemoryGraph = {
  extracting: false,
  entities,
  facts: [
    fact('f1', { current_in: ['a.md'] }),
    fact('f2', { valid: false, current_in: ['a.md'] }),
    fact('f3', { source_entity_id: 'E2', target_entity_id: 'E3', current_in: [] }),
    fact('f4', { source_entity_id: 'E3', target_entity_id: 'E3', current_in: ['a.md'] }),
    fact('f5', { source_entity_id: 'E1', target_entity_id: 'EX', current_in: ['a.md'] }),
  ],
}

describe('factStatus', () => {
  it('is invalid for valid:false, even when no current file states it', () => {
    expect(factStatus(fact('x', { valid: false, current_in: [] }))).toBe('invalid')
  })
  it('is older for a valid fact no current file states', () => {
    expect(factStatus(fact('x', { current_in: [] }))).toBe('older')
  })
  it('is current otherwise, even with invalid_at set', () => {
    expect(factStatus(fact('x', { current_in: ['a.md'], invalid_at: '2026-01-01T00:00:00Z' }))).toBe('current')
  })
})

describe('nodeRadius', () => {
  it('grows with the square root of the fact count and caps at 14', () => {
    expect(nodeRadius(0)).toBe(2)
    expect(nodeRadius(1)).toBe(3)
    expect(nodeRadius(9)).toBe(5)
    expect(nodeRadius(100)).toBe(12)
    expect(nodeRadius(10_000)).toBe(14)
  })
})

describe('nodeLabelSize', () => {
  it('grows from 11 px with the square root of the facts and caps at 18', () => {
    expect(nodeLabelSize(0)).toBe(11)
    expect(nodeLabelSize(100)).toBe(15)
    expect(nodeLabelSize(10_000)).toBe(18)
  })
})

describe('relationText', () => {
  it('lower-cases and spaces a relation', () => {
    expect(relationText('DEPENDS_ON')).toBe('depends on')
    expect(relationText('uses')).toBe('uses')
  })
})

describe('canvasGraph', () => {
  it("keeps the entities and gives each fact its ends, relation and factStatus's status", () => {
    const g = canvasGraph({ ...fixture, facts: [...fixture.facts, fact('f6', { valid: false, current_in: [] })] })
    expect(g.entities).toEqual(entities)
    expect(g.facts[0]).toEqual({ id: 'f1', source_entity_id: 'E1', target_entity_id: 'E2', relation: 'REL_f1', status: 'current' })
    expect(g.facts.map((f) => f.status)).toEqual(['current', 'invalid', 'older', 'current', 'current', 'invalid'])
  })
})

describe('graphModel', () => {
  it('makes a node per entity, sized by its facts, a self-loop counted once', () => {
    const m = graphModel(canvasGraph(fixture))
    expect([...m.nodes.keys()]).toEqual(['E1', 'E2', 'E3', 'E4'])
    expect(m.nodes.get('E1')).toEqual({ label: 'name E1', size: nodeRadius(2), labelSize: nodeLabelSize(2), facts: 2 })
    expect(m.nodes.get('E3')).toMatchObject({ facts: 2, size: nodeRadius(2) })
    expect(m.nodes.get('E4')).toMatchObject({ facts: 0, size: nodeRadius(0), labelSize: 11 })
  })
  it('makes an edge per fact, parallel facts kept, a fact with a missing entity dropped', () => {
    const m = graphModel(canvasGraph(fixture))
    expect([...m.edges.keys()]).toEqual(['f1', 'f2', 'f3', 'f4'])
    expect(m.edges.get('f2')).toEqual({ source: 'E1', target: 'E2', label: 'rel f2', status: 'invalid' })
    expect(m.edges.get('f4')).toMatchObject({ source: 'E3', target: 'E3', status: 'current' })
  })
  it('sizes a node and its name by its weight when it has one, while facts stays the number of links', () => {
    const link = (id: string) => ({ id, source_entity_id: 'A', target_entity_id: 'B', relation: 'CALLS', status: 'current' as const })
    const m = graphModel({
      entities: [{ id: 'A', name: 'a', weight: 100 }, { id: 'B', name: 'b', weight: 0 }],
      facts: [link('l1'), link('l2')],
    })
    expect(m.nodes.get('A')).toEqual({ label: 'a', size: 12, labelSize: 15, facts: 2 })
    expect(m.nodes.get('B')).toEqual({ label: 'b', size: 2, labelSize: 11, facts: 2 })
  })
})

describe('graphModel on a filled stage', () => {
  const many = (count: number, weight?: number) => ({
    entities: Array.from({ length: count }, (_, i) => ({ id: `e${i}`, name: `n${i}`, weight })),
    facts: [],
  })
  const first = (count: number, weight?: number) => graphModel(many(count, weight), true).nodes.get('e0')!
  it('sizes a dot and its name by its share of all dots, so more dots are smaller ones', () => {
    expect(first(100, 24)).toMatchObject({ size: 7, labelSize: nodeLabelSize(25), facts: 0 })
    expect(first(400, 24).size).toBe(4.5)
    expect(first(4, 24).size).toBe(14) // the cap
  })
  it('keeps a dot without links from being a speck', () => {
    expect(first(1).size).toBe(12)
  })
  it('is off by default', () => {
    expect(graphModel(many(400, 24)).nodes.get('e0')!.size).toBe(nodeRadius(24))
  })
})

describe('diffModels', () => {
  const next: MemoryGraph = {
    ...fixture,
    entities: entities.map((e) => (e.id === 'E2' ? { ...e, name: 'renamed' } : e)),
    facts: [
      fact('f1', { valid: false, current_in: ['a.md'] }),
      fact('f2', { valid: false, current_in: ['a.md'] }),
      fact('f4', { source_entity_id: 'E3', target_entity_id: 'E3', current_in: ['a.md'] }),
      fact('f5', { source_entity_id: 'E1', target_entity_id: 'EX', current_in: ['a.md'] }),
      fact('f6', { source_entity_id: 'E4', target_entity_id: 'E1', current_in: ['a.md'] }),
    ],
  }
  const next2: MemoryGraph = {
    ...fixture,
    facts: fixture.facts.map((f) => (f.id === 'f1' ? { ...f, target_entity_id: 'E4' } : f)),
  }

  it('is empty for the same model', () => {
    const d = diffModels(graphModel(canvasGraph(fixture)), graphModel(canvasGraph(fixture)))
    for (const list of Object.values(d)) expect(list).toEqual([])
  })
  it('adds, drops and updates nodes and edges', () => {
    const d = diffModels(graphModel(canvasGraph(fixture)), graphModel(canvasGraph(next)))
    expect(d.addEdges).toEqual(['f6'])
    expect(d.dropEdges).toEqual(['f3'])
    expect(d.updateEdges).toEqual(['f1'])
    expect(d.addNodes).toEqual([])
    expect(d.dropNodes).toEqual([])
    expect(d.updateNodes.sort()).toEqual(['E1', 'E2', 'E3', 'E4']) // E2 renamed; E1, E3, E4 sizes changed
  })
  it('updates a node whose only change is its fact count, even at the size cap', () => {
    const base = graphModel(canvasGraph(fixture))
    const capped = (facts: number): GraphModel => ({
      nodes: new Map([['E1', { label: 'name E1', size: nodeRadius(facts), labelSize: nodeLabelSize(facts), facts }]]),
      edges: base.edges,
    })
    expect(nodeRadius(400)).toBe(nodeRadius(500))
    expect(diffModels(capped(400), capped(500)).updateNodes).toEqual(['E1'])
    expect(diffModels(capped(500), capped(500)).updateNodes).toEqual([])
  })
  it('adds and drops nodes', () => {
    const fewer: MemoryGraph = { ...fixture, entities: entities.slice(0, 3) }
    const d = diffModels(graphModel(canvasGraph(fixture)), graphModel(canvasGraph(fewer)))
    expect(d.dropNodes).toEqual(['E4'])
    expect(d.addNodes).toEqual([])
    const back = diffModels(graphModel(canvasGraph(fewer)), graphModel(canvasGraph(fixture)))
    expect(back.addNodes).toEqual(['E4'])
    expect(back.dropNodes).toEqual([])
  })
  it('drops and re-adds an edge whose endpoints changed', () => {
    const d = diffModels(graphModel(canvasGraph(fixture)), graphModel(canvasGraph(next2)))
    expect(d.dropEdges).toEqual(['f1'])
    expect(d.addEdges).toEqual(['f1'])
    expect(d.updateEdges).toEqual([])
  })
})

describe('seedPosition', () => {
  it('is deterministic, inside the square, and distinct across ids', () => {
    expect(seedPosition('abc', 10)).toEqual(seedPosition('abc', 10))
    const pts = Array.from({ length: 1000 }, (_, i) => seedPosition(`id-${i}`, 10))
    for (const p of pts) {
      expect(Math.abs(p.x)).toBeLessThanOrEqual(10)
      expect(Math.abs(p.y)).toBeLessThanOrEqual(10)
    }
    expect(new Set(pts.map((p) => `${p.x},${p.y}`)).size).toBe(1000)
  })
})

describe('placeNear', () => {
  it('places a node within jitter of its neighbours mean, not on it, deterministically', () => {
    const p = placeNear('n', [{ x: 0, y: 0 }, { x: 10, y: 0 }], 1, 100)
    const d = Math.hypot(p.x - 5, p.y)
    expect(d).toBeGreaterThan(0)
    expect(d).toBeLessThanOrEqual(1)
    expect(placeNear('n', [{ x: 0, y: 0 }, { x: 10, y: 0 }], 1, 100)).toEqual(p)
  })
  it('falls back to the seed position with no neighbours', () => {
    expect(placeNear('n', [], 1, 100)).toEqual(seedPosition('n', 100))
  })
})

describe('placementScales', () => {
  it('keeps both scales at 1 for a frame with no extent', () => {
    expect(placementScales({ x: [3, 3], y: [-2, -2] })).toEqual({ jitter: 1, fallbackScale: 1 })
  })
  it('takes the jitter from the diagonal and the fallback from the longer side', () => {
    const s = placementScales({ x: [-50, 50], y: [0, 40] })
    expect(s.jitter).toBeCloseTo(0.05 * Math.hypot(100, 40))
    expect(s.fallbackScale).toBe(50)
  })
})

describe('visibleIds', () => {
  it('holds the entity and fact ids of the view, leaving out a fact with a missing entity', () => {
    const v = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(visibleIds(v)).toEqual({ entities: new Set(['E1', 'E2', 'E3']), facts: new Set(['f1', 'f2', 'f4']) })
  })
})

describe('a view of IDs and ends only', () => {
  const bare = {
    entities: [{ id: 'E1' }, { id: 'E2' }, { id: 'E3' }],
    facts: [
      { id: 'f1', source_entity_id: 'E1', target_entity_id: 'E2' },
      { id: 'f5', source_entity_id: 'E1', target_entity_id: 'EX' },
    ],
  }
  it('gives its visible ids', () => {
    expect(visibleIds(bare)).toEqual({ entities: new Set(['E1', 'E2', 'E3']), facts: new Set(['f1']) })
  })
  it('gives its focus sets', () => {
    expect(focusSet(bare, { kind: 'entity', id: 'E1' })).toEqual({ entities: new Set(['E1', 'E2']), facts: new Set(['f1']) })
    expect(focusSet(bare, { kind: 'fact', id: 'f1' })).toEqual({ entities: new Set(['E1', 'E2']), facts: new Set(['f1']) })
    expect(focusAnchors(bare, { kind: 'fact', id: 'f1' })).toEqual(new Set(['E1', 'E2']))
  })
})

describe('focus', () => {
  const all = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: true })
  it('lets a hovered entity win over the selection', () => {
    expect(activeFocus('E3', { kind: 'fact', id: 'f1' })).toEqual({ kind: 'entity', id: 'E3' })
    expect(activeFocus(null, { kind: 'fact', id: 'f1' })).toEqual({ kind: 'fact', id: 'f1' })
  })
  it('focuses an entity, its neighbours and the visible facts between them', () => {
    expect(focusSet(all, { kind: 'entity', id: 'E1' })).toEqual({
      entities: new Set(['E1', 'E2']),
      facts: new Set(['f1', 'f2']),
    })
    const noInvalid = visibleGraph(fixture, { file: '', showInvalid: false, showOlder: true })
    expect(focusSet(noInvalid, { kind: 'entity', id: 'E1' })!.facts).toEqual(new Set(['f1']))
  })
  it('focuses a self-loop entity alone when its other fact is hidden', () => {
    const current = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(focusSet(current, { kind: 'entity', id: 'E3' })).toEqual({ entities: new Set(['E3']), facts: new Set(['f4']) })
  })
  it('focuses a fact and its two entities', () => {
    expect(focusSet(all, { kind: 'fact', id: 'f2' })).toEqual({ entities: new Set(['E1', 'E2']), facts: new Set(['f2']) })
  })
  it('gives null for no focus or a hidden target', () => {
    expect(focusSet(all, null)).toBeNull()
    const current = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(focusSet(current, { kind: 'fact', id: 'f3' })).toBeNull()
    expect(focusSet(current, { kind: 'fact', id: 'f5' })).toBeNull() // names the missing entity EX
    expect(focusSet(current, { kind: 'entity', id: 'E4' })).toBeNull()
  })
})

describe('focusAnchors', () => {
  const all = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: true })
  it("is the entity for an entity focus and a fact's two entities for a fact focus", () => {
    expect(focusAnchors(all, { kind: 'entity', id: 'E1' })).toEqual(new Set(['E1']))
    expect(focusAnchors(all, { kind: 'fact', id: 'f2' })).toEqual(new Set(['E1', 'E2']))
  })
  it('is null for no focus or a target that is not in the view', () => {
    expect(focusAnchors(all, null)).toBeNull()
    const current = visibleGraph(fixture, { file: '', showInvalid: true, showOlder: false })
    expect(focusAnchors(current, { kind: 'fact', id: 'f3' })).toBeNull()
    expect(focusAnchors(current, { kind: 'entity', id: 'E4' })).toBeNull()
  })
})

describe('searchEntities', () => {
  const es = [
    { id: 'b', name: 'Postgres' },
    { id: 'r', name: 'Redis' },
    { id: 'm', name: 'My Postgres' },
    { id: 'p', name: 'postgres-replica' },
    { id: 'a', name: 'Postgres' },
  ]
  it('ranks exact, then prefix, then substring, case-insensitively; duplicates by id', () => {
    expect(searchEntities(es, 'postgres', 10).map((e) => e.id)).toEqual(['a', 'b', 'p', 'm'])
  })
  it('honours the limit', () => {
    expect(searchEntities(es, 'postgres', 2).map((e) => e.id)).toEqual(['a', 'b'])
  })
  it('returns nothing for a blank or unmatched query', () => {
    expect(searchEntities(es, '   ', 10)).toEqual([])
    expect(searchEntities(es, 'zzz', 10)).toEqual([])
  })
})
