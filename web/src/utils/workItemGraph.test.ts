import { describe, expect, it } from 'vitest'
import type { RelatedItem, RelationEdge } from '@/api/workitems'
import type { GraphItem } from './workItemGraphData'
import {
  buildWorkItemGraph,
  findGraphNodes,
  graphViewState,
  itemStates,
  nodeLinks,
  type WorkItemGraph,
} from './workItemGraph'

const item = (n: number | string, over: Partial<GraphItem> = {}): GraphItem => ({
  id: `i${n}`,
  display_id: `P-${n}`,
  project_key: 'P',
  item_number: typeof n === 'number' ? n : 0,
  type: 'task',
  title: `Item ${n}`,
  status: 'Open',
  status_category: 'todo',
  parent: null,
  sub_item_summary: null,
  blocker_summary: { open: 0 },
  priority: 'medium',
  assignee_id: null,
  description: null,
  label_details: [],
  milestone_id: null,
  due_date: null,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-02T00:00:00Z',
  ...over,
})

const rel = (id: string, source: string, target: string, type: string): RelationEdge => ({
  id,
  source_id: source,
  target_id: target,
  relation_type: type,
})

const relatedItem = (id: string, over: Partial<RelatedItem> = {}): RelatedItem => ({
  id,
  display_id: 'R-1',
  project_key: 'R',
  item_number: 1,
  namespace_slug: 'other',
  type: 'bug',
  title: 'Related',
  status: 'Open',
  status_category: 'in_progress',
  ...over,
})

const parentOf = (id: string, over: Partial<NonNullable<GraphItem['parent']>> = {}): NonNullable<GraphItem['parent']> => ({
  id,
  project_key: 'Q',
  item_number: 9,
  display_id: 'Q-9',
  title: 'Parent',
  status: 'Done',
  status_category: 'done',
  ...over,
})

const build = (
  items: GraphItem[],
  relations: RelationEdge[] = [],
  relatedItems: RelatedItem[] = [],
  home = 'default',
): WorkItemGraph => buildWorkItemGraph({ items, relations, relatedItems }, { namespaceSlug: home })

describe('itemStates', () => {
  it('can start: to do with no open blocker', () => {
    expect(itemStates('todo', 0, { total: 0, completed: 0 })).toEqual({
      canStart: true,
      blocked: false,
      readyToClose: false,
    })
  })

  it('blocked: an open blocker', () => {
    const todo = itemStates('todo', 1, { total: 0, completed: 0 })
    expect(todo.canStart).toBe(false)
    expect(todo.blocked).toBe(true)
    expect(itemStates('in_progress', 2, { total: 0, completed: 0 }).blocked).toBe(true)
  })

  it('ready to close: open with every sub-item completed', () => {
    expect(itemStates('in_progress', 0, { total: 3, completed: 3 }).readyToClose).toBe(true)
    expect(itemStates('todo', 0, { total: 7, completed: 7 }).readyToClose).toBe(true)
  })

  it("counts the rollup's completed, which includes cancelled sub-items", () => {
    // The API's `completed` counts done and cancelled sub-items alike.
    expect(itemStates('todo', 0, { total: 2, completed: 2 }).readyToClose).toBe(true)
  })

  it('never ready to close when done or cancelled', () => {
    expect(itemStates('done', 0, { total: 2, completed: 2 }).readyToClose).toBe(false)
    expect(itemStates('cancelled', 0, { total: 2, completed: 2 }).readyToClose).toBe(false)
  })

  it('not ready to close with no sub-items or one still open', () => {
    expect(itemStates('todo', 0, { total: 0, completed: 0 }).readyToClose).toBe(false)
    expect(itemStates('todo', 0, { total: 3, completed: 2 }).readyToClose).toBe(false)
  })

  it('gives an unknown category no state but blocked', () => {
    expect(itemStates('', 0, { total: 2, completed: 2 })).toEqual({
      canStart: false,
      blocked: false,
      readyToClose: false,
    })
    expect(itemStates('', 1, null).blocked).toBe(true)
  })
})

describe('buildWorkItemGraph', () => {
  it('keys nodes by item id and copies what the tooltip needs', () => {
    const g = build(
      [
        item(1, {
          title: 'Alpha',
          status: 'In Progress',
          status_category: 'in_progress',
          type: 'bug',
          item_number: 1,
          sub_item_summary: { total: 3, completed: 3 },
          namespace_slug: 'ops',
          priority: 'high',
          complexity: 'xhigh',
          assignee_id: 'u1',
          description: 'Body',
          label_details: [{ id: 'l1', name: 'ui', color: '#fff', description: '', scope: 'project' }],
          milestone_id: 'm1',
          due_date: '2026-12-24',
          created_at: '2026-11-30T08:00:00Z',
          updated_at: '2026-12-05T09:30:00Z',
          repositories: [{ id: 'r1', name: 'web', url: 'https://example.test/web', provider: 'github' }],
        }),
        item(2, { status_category: undefined, blocker_summary: { open: 2 } }),
      ],
      [],
      [],
      'home',
    )
    expect([...g.nodes.keys()]).toEqual(['i1', 'i2'])
    expect(g.nodes.get('i1')).toEqual({
      id: 'i1',
      displayId: 'P-1',
      title: 'Alpha',
      status: 'In Progress',
      category: 'in_progress',
      type: 'bug',
      priority: 'high',
      complexity: 'xhigh',
      assigneeId: 'u1',
      subItems: { total: 3, completed: 3 },
      namespaceSlug: 'ops',
      projectKey: 'P',
      itemNumber: 1,
      standIn: false,
      canStart: false,
      blocked: false,
      readyToClose: true,
      detail: {
        description: 'Body',
        labels: [{ id: 'l1', name: 'ui', color: '#fff', description: '', scope: 'project' }],
        milestoneId: 'm1',
        dueDate: '2026-12-24',
        createdAt: '2026-11-30T08:00:00Z',
        updatedAt: '2026-12-05T09:30:00Z',
        repositories: [{ id: 'r1', name: 'web', url: 'https://example.test/web', provider: 'github' }],
      },
    })
    // No namespace_slug: the home namespace. No category: ''. No rollup: zeroes.
    expect(g.nodes.get('i2')).toMatchObject({
      namespaceSlug: 'home',
      category: '',
      subItems: { total: 0, completed: 0 },
      blocked: true,
      canStart: false,
      standIn: false,
      priority: 'medium',
      complexity: null,
      assigneeId: null,
    })
  })

  it('carries the detail of a loaded item, with no repositories as an empty list', () => {
    const g = build([item(1, { description: 'Text', milestone_id: 'm2', due_date: '2026-01-02' })])
    expect(g.nodes.get('i1')?.detail).toEqual({
      description: 'Text',
      labels: [],
      milestoneId: 'm2',
      dueDate: '2026-01-02',
      createdAt: '2026-12-01T00:00:00Z',
      updatedAt: '2026-12-02T00:00:00Z',
      repositories: [],
    })
  })

  it('gives every stand-in a null detail', () => {
    const g = build(
      [item(1, { parent: parentOf('p9') })],
      [rel('r1', 'i1', 'x1', 'blocks')],
      [relatedItem('x1')],
    )
    expect(g.nodes.get('p9')?.detail).toBeNull()
    expect(g.nodes.get('x1')?.detail).toBeNull()
  })

  it('gives an item without an assignee a null assigneeId', () => {
    const g = build([item(1, { assignee_id: undefined })])
    expect(g.nodes.get('i1')?.assigneeId).toBeNull()
  })

  it("draws a stand-in parent in the child's namespace and the parent's project", () => {
    const g = build([item(1, { namespace_slug: 'ops', parent: parentOf('p9') })])
    expect(g.nodes.get('p9')).toMatchObject({
      standIn: true,
      namespaceSlug: 'ops',
      projectKey: 'Q',
      itemNumber: 9,
      displayId: 'Q-9',
      type: null,
      priority: null,
      complexity: null,
      assigneeId: null,
      subItems: null,
      category: 'done',
      canStart: false,
      blocked: false,
      readyToClose: false,
    })
    expect(g.edges).toEqual([{ key: 'sub:i1', kind: 'subItem', source: 'i1', target: 'p9' }])
  })

  it('draws no stand-in for a parent that is itself a loaded item', () => {
    const g = build([item(1, { parent: parentOf('i2', { display_id: 'P-2' }) }), item(2)])
    expect(g.nodes.size).toBe(2)
    expect(g.nodes.get('i2')?.standIn).toBe(false)
    expect(g.edges).toEqual([{ key: 'sub:i1', kind: 'subItem', source: 'i1', target: 'i2' }])
  })

  it('draws a stand-in for an off-page relation end from the related item', () => {
    const g = build([item(1)], [rel('r1', 'i1', 'x1', 'blocks')], [relatedItem('x1')])
    expect(g.nodes.get('x1')).toMatchObject({
      standIn: true,
      type: 'bug',
      namespaceSlug: 'other',
      projectKey: 'R',
      displayId: 'R-1',
      category: 'in_progress',
      priority: null,
      complexity: null,
      assigneeId: null,
      subItems: null,
      canStart: false,
      blocked: false,
      readyToClose: false,
    })
    expect(g.edges).toEqual([{ key: 'r1', kind: 'blocks', source: 'i1', target: 'x1' }])
  })

  it('makes one node for a parent that is also a related item', () => {
    const g = build(
      [item(1, { parent: parentOf('p9') })],
      [rel('r1', 'i1', 'p9', 'relates_to')],
      [relatedItem('p9')],
    )
    expect(g.nodes.size).toBe(2)
    expect(g.nodes.get('p9')?.type).toBe('bug')
    expect(g.nodes.get('p9')?.namespaceSlug).toBe('other')
  })

  it('never replaces a loaded item with a related item or a parent summary', () => {
    const g = build(
      [item(1, { title: 'Real', parent: parentOf('i2') }), item(2, { title: 'Loaded' })],
      [],
      [relatedItem('i2', { title: 'Copy' })],
    )
    expect(g.nodes.get('i2')).toMatchObject({ title: 'Loaded', standIn: false })
  })

  it('turns blocked_by into blocker → blocked', () => {
    const g = build([item(1), item(2)], [rel('x', 'i1', 'i2', 'blocked_by')])
    expect(g.edges).toEqual([{ key: 'x', kind: 'blocks', source: 'i2', target: 'i1' }])
  })

  it('points duplicates and caused by from source to target, and relates to has no direction kind of its own', () => {
    const g = build(
      [item(1), item(2), item(3), item(4)],
      [
        rel('a', 'i1', 'i2', 'duplicates'),
        rel('b', 'i2', 'i3', 'caused_by'),
        rel('c', 'i3', 'i4', 'relates_to'),
        rel('d', 'i1', 'i3', 'blocks'),
      ],
    )
    expect(g.edges).toEqual([
      { key: 'a', kind: 'duplicates', source: 'i1', target: 'i2' },
      { key: 'b', kind: 'causedBy', source: 'i2', target: 'i3' },
      { key: 'c', kind: 'relatesTo', source: 'i3', target: 'i4' },
      { key: 'd', kind: 'blocks', source: 'i1', target: 'i3' },
    ])
  })

  it('gives one blocks edge for a pair joined by both blocks and blocked_by', () => {
    const g = build(
      [item(1), item(2)],
      [rel('a', 'i1', 'i2', 'blocks'), rel('b', 'i2', 'i1', 'blocked_by')],
    )
    expect(g.edges).toEqual([{ key: 'a', kind: 'blocks', source: 'i1', target: 'i2' }])
  })

  it('keeps one edge per relation id', () => {
    const g = build([item(1), item(2)], [rel('a', 'i1', 'i2', 'relates_to'), rel('a', 'i1', 'i2', 'relates_to')])
    expect(g.edges).toHaveLength(1)
  })

  it('keeps a sub-item edge and a blocks edge between one pair', () => {
    const g = build([item(1), item(2, { parent: parentOf('i1', { display_id: 'P-1' }) })], [rel('b', 'i2', 'i1', 'blocks')])
    expect(g.edges.map((e) => e.key)).toEqual(['sub:i2', 'b'])
    expect(g.edges.map((e) => e.kind)).toEqual(['subItem', 'blocks'])
  })

  it('lists sub-item edges in item order, before relation edges', () => {
    const g = build(
      [item(1, { parent: parentOf('i3') }), item(2), item(3), item(4, { parent: parentOf('i2') })],
      [rel('r', 'i2', 'i3', 'relates_to')],
    )
    expect(g.edges.map((e) => e.key)).toEqual(['sub:i1', 'sub:i4', 'r'])
  })

  it('drops a relation of an unknown type or with an end that is no node', () => {
    // 'gone' is a relation end the loader's cap cut: in neither items nor relatedItems.
    const g = build(
      [item(1), item(2)],
      [
        rel('a', 'i1', 'i2', 'mystery'),
        rel('b', 'i1', 'gone', 'blocks'),
        rel('c', 'gone', 'i2', 'blocked_by'),
        rel('d', 'i1', 'i2', 'relates_to'),
      ],
    )
    expect(g.edges.map((e) => e.key)).toEqual(['d'])
    expect(g.nodes.has('gone')).toBe(false)
  })

  it('puts unlinked items apart, keeping a parent linked by its rollup', () => {
    const g = build(
      [item(1), item(2, { sub_item_summary: { total: 2, completed: 0 } }), item(3), item(4)],
      [rel('r', 'i3', 'i4', 'blocks')],
    )
    expect(g.unlinked).toEqual(new Set(['i1']))
    expect(g.linked).toEqual(new Set(['i2', 'i3', 'i4']))
  })

  it('counts a stand-in as linked', () => {
    const g = build([item(1, { parent: parentOf('p9') })])
    expect(g.linked).toEqual(new Set(['i1', 'p9']))
    expect(g.unlinked.size).toBe(0)
  })

  it('keeps two items with one display id apart', () => {
    const g = build([
      item(1, { id: 'a', display_id: 'OPS-1', namespace_slug: 'one' }),
      item(2, { id: 'b', display_id: 'OPS-1', namespace_slug: 'two' }),
    ])
    expect(g.nodes.size).toBe(2)
    expect(g.nodes.get('a')?.namespaceSlug).toBe('one')
    expect(g.nodes.get('b')?.namespaceSlug).toBe('two')
    expect(findGraphNodes(g, 'ops-1').map((n) => n.id)).toEqual(['a', 'b'])
  })
})

describe('findGraphNodes', () => {
  const g = build([
    item(1, { title: 'Alpha' }),
    item(12, { title: 'Beta' }),
    item(3, { title: 'Fix p-1 crash' }),
    item(4, { title: 'Delta' }),
  ])

  it('matches a display id by case-insensitive prefix, before title matches', () => {
    expect(findGraphNodes(g, 'p-1').map((n) => n.displayId)).toEqual(['P-1', 'P-12', 'P-3'])
    expect(findGraphNodes(g, 'P-1').map((n) => n.displayId)).toEqual(['P-1', 'P-12', 'P-3'])
  })

  it('matches a title by case-insensitive substring', () => {
    expect(findGraphNodes(g, 'ALPH').map((n) => n.displayId)).toEqual(['P-1'])
    expect(findGraphNodes(g, '  crash ').map((n) => n.displayId)).toEqual(['P-3'])
  })

  it('searches hidden unlinked nodes too', () => {
    const linked = build([item(1, { title: 'Lonely' }), item(2), item(3)], [rel('r', 'i2', 'i3', 'blocks')])
    expect(linked.unlinked.has('i1')).toBe(true)
    expect(findGraphNodes(linked, 'lonely').map((n) => n.id)).toEqual(['i1'])
  })

  it('finds nothing for a blank query', () => {
    expect(findGraphNodes(g, '  ')).toEqual([])
    expect(findGraphNodes(g, '')).toEqual([])
  })

  it('stops at the limit', () => {
    const many = build(Array.from({ length: 12 }, (_, i) => item(i + 1)))
    expect(findGraphNodes(many, 'p-')).toHaveLength(8)
    expect(findGraphNodes(many, 'p-', 3).map((n) => n.id)).toEqual(['i1', 'i2', 'i3'])
  })

  it('lists a node once when both its display id and title match', () => {
    const both = build([item(1, { title: 'p-1 again' })])
    expect(findGraphNodes(both, 'p-1')).toHaveLength(1)
  })
})

describe('nodeLinks', () => {
  it("lists a node's links by kind", () => {
    const g = build(
      [
        item(1),
        item(2, { parent: parentOf('i1', { display_id: 'P-1' }) }),
        item(3),
        item(4),
        item(5),
        item(6),
        item(7),
      ],
      [
        rel('a', 'i3', 'i2', 'blocks'),
        rel('b', 'i2', 'i4', 'blocks'),
        rel('c', 'i5', 'i2', 'relates_to'),
        rel('d', 'i2', 'i6', 'duplicates'),
        rel('e', 'i7', 'i2', 'caused_by'),
      ],
    )
    const links = nodeLinks(g, 'i2')
    expect(links.parent?.id).toBe('i1')
    expect(links.subItems).toEqual([])
    expect(links.blockedBy.map((n) => n.id)).toEqual(['i3'])
    expect(links.blocks.map((n) => n.id)).toEqual(['i4'])
    expect(links.relatesTo.map((n) => n.id)).toEqual(['i5'])
    expect(links.duplicates.map((n) => n.id)).toEqual(['i6'])
    expect(links.duplicatedBy).toEqual([])
    expect(links.causedBy).toEqual([])
    expect(links.causes.map((n) => n.id)).toEqual(['i7'])
  })

  it('lists sub-items, the reverse sides, and relates to in either direction', () => {
    const g = build(
      [
        item(1),
        item(2, { parent: parentOf('i1', { display_id: 'P-1' }) }),
        item(3, { parent: parentOf('i1', { display_id: 'P-1' }) }),
        item(4),
        item(5),
        item(6),
      ],
      [
        rel('a', 'i1', 'i4', 'relates_to'),
        rel('b', 'i5', 'i1', 'relates_to'),
        rel('c', 'i4', 'i1', 'duplicates'),
        rel('d', 'i1', 'i6', 'caused_by'),
      ],
    )
    const links = nodeLinks(g, 'i1')
    expect(links.parent).toBeNull()
    expect(links.subItems.map((n) => n.id)).toEqual(['i2', 'i3'])
    expect(links.relatesTo.map((n) => n.id)).toEqual(['i4', 'i5'])
    expect(links.duplicatedBy.map((n) => n.id)).toEqual(['i4'])
    expect(links.causedBy.map((n) => n.id)).toEqual(['i6'])
  })

  it('lists a sub-item that also blocks its parent under both Parent and Blocks', () => {
    const g = build(
      [item(1), item(2, { parent: parentOf('i1', { display_id: 'P-1' }) })],
      [rel('b', 'i2', 'i1', 'blocks')],
    )
    const links = nodeLinks(g, 'i2')
    expect(links.parent?.id).toBe('i1')
    expect(links.blocks.map((n) => n.id)).toEqual(['i1'])
  })

  it('lists no repeats and nothing for an unknown id', () => {
    const g = build(
      [item(1), item(2)],
      [rel('a', 'i1', 'i2', 'relates_to'), rel('b', 'i2', 'i1', 'relates_to')],
    )
    expect(nodeLinks(g, 'i1').relatesTo.map((n) => n.id)).toEqual(['i2'])
    const none = nodeLinks(g, 'nope')
    expect(none.parent).toBeNull()
    expect(none.relatesTo).toEqual([])
  })
})

describe('graphViewState', () => {
  const linkedGraph = build([item(1), item(2)], [rel('r', 'i1', 'i2', 'blocks')])
  const onlyUnlinked = build([item(1), item(2)])

  it('loads until the first data, and errors if that failed', () => {
    expect(graphViewState({ graph: null, isError: false, showUnlinked: false })).toBe('loading')
    expect(graphViewState({ graph: null, isError: true, showUnlinked: false })).toBe('error')
  })

  it('is empty with no items', () => {
    expect(graphViewState({ graph: build([]), isError: false, showUnlinked: false })).toBe('empty')
    expect(graphViewState({ graph: build([]), isError: false, showUnlinked: true })).toBe('empty')
  })

  it('says nothing is linked only while unlinked items are hidden', () => {
    expect(graphViewState({ graph: onlyUnlinked, isError: false, showUnlinked: false })).toBe('nothingLinked')
    expect(graphViewState({ graph: onlyUnlinked, isError: false, showUnlinked: true })).toBe('graph')
    expect(graphViewState({ graph: linkedGraph, isError: false, showUnlinked: false })).toBe('graph')
  })

  it('keeps the graph when a refetch fails', () => {
    expect(graphViewState({ graph: linkedGraph, isError: true, showUnlinked: false })).toBe('graph')
  })
})
