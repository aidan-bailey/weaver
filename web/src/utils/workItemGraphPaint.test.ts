import { describe, expect, it } from 'vitest'
import type { EdgeKind, GraphNode } from './workItemGraph'
import { AGENT_GLYPH } from './workItemGraphAgents'
import {
  AGENT_MARK_BOX,
  agentInk,
  edgePaint,
  fadeColor,
  GAP_PX,
  HALO_PX,
  nodeFaded,
  nodeNeedsRestyle,
  nodePaint,
  nodeShape,
  nodeSize,
  priorityMark,
  RING_PX,
  TYPE_SHAPES,
  workItemGraphColors,
} from './workItemGraphPaint'

const colors = workItemGraphColors('light')

const node = (over: Partial<GraphNode> = {}): GraphNode => ({
  id: 'i1',
  displayId: 'P-1',
  title: 'Item 1',
  status: 'Open',
  category: 'todo',
  type: 'task',
  priority: 'medium',
  complexity: null,
  assigneeId: null,
  subItems: null,
  namespaceSlug: 'ns',
  projectKey: 'P',
  itemNumber: 1,
  standIn: false,
  detail: null,
  canStart: false,
  blocked: false,
  readyToClose: false,
  ...over,
})

describe('priorityMark', () => {
  it('marks critical and high only', () => {
    expect(['critical', 'high', 'medium', 'low', null, 'other'].map(priorityMark)).toEqual(['‼', '!', '', '', '', ''])
  })
})

describe('agentInk', () => {
  it('picks the ink that contrasts more with the fill', () => {
    expect(agentInk('#9ca3af', false)).toBe('#111827')
    expect(agentInk('#3b82f6', false)).toBe('#111827')
    expect(agentInk('#6b7280', false)).toBe('#ffffff')
    expect(agentInk('#111827', false)).toBe('#ffffff')
  })

  it('mutes halfway toward the fill', () => {
    expect(agentInk('#9ca3af', true)).toBe('#575e6b')
  })
})

describe('nodePaint agent mark', () => {
  it('draws a mark with its glyph and ink', () => {
    const paint = nodePaint(colors, node(), 'working')
    expect(paint.agentMark).toBe('working')
    expect(paint.agentGlyph).toBe(AGENT_GLYPH.working)
    expect(paint.agentInk).toBe(agentInk(colors.todo, false))
  })

  it('mutes a stalled mark', () => {
    expect(nodePaint(colors, node(), 'stalled').agentInk).toBe(agentInk(colors.todo, true))
  })

  it('inks against the faded fill of a done node', () => {
    expect(nodePaint(colors, node({ category: 'done' }), 'finished').agentInk).toBe(agentInk(fadeColor(colors, colors.done), false))
  })

  it('draws no mark without one, or on a stand-in', () => {
    const none = { agentMark: null, agentGlyph: 0, agentInk: 'transparent' }
    expect(nodePaint(colors, node())).toMatchObject(none)
    expect(nodePaint(colors, node(), null)).toMatchObject(none)
    expect(nodePaint(colors, node({ standIn: true }), 'working')).toMatchObject(none)
  })
})

describe('nodePaint label', () => {
  it('leads the display ID with the priority mark', () => {
    expect(nodePaint(colors, node({ displayId: 'ADEVT-1', priority: 'critical' })).label).toBe('‼ ADEVT-1')
    expect(nodePaint(colors, node({ displayId: 'ADEVT-1', priority: 'high' })).label).toBe('! ADEVT-1')
    expect(nodePaint(colors, node({ displayId: 'ADEVT-1', priority: 'medium' })).label).toBe('ADEVT-1')
  })
})

describe('nodePaint', () => {
  it('fills by status category, and an unknown category is to-do gray', () => {
    // done and cancelled are faded, so those two are checked against the faded fill.
    expect(nodePaint(colors, node({ category: 'todo' })).color).toBe(colors.todo)
    expect(nodePaint(colors, node({ category: 'in_progress' })).color).toBe(colors.inProgress)
    expect(nodePaint(colors, node({ category: 'done' })).color).toBe(fadeColor(colors, colors.done))
    expect(nodePaint(colors, node({ category: 'cancelled' })).color).toBe(fadeColor(colors, colors.cancelled))
    // An unknown category: to-do gray, no ring, no halo, nothing throws.
    const unknown = nodePaint(colors, node({ category: '' }))
    expect(unknown.color).toBe(colors.todo)
    expect(unknown.ringColor).toBe('transparent')
    expect(unknown.haloColor).toBe('transparent')
    // The four fills are four different colours.
    expect(new Set([colors.todo, colors.inProgress, colors.done, colors.cancelled]).size).toBe(4)
  })

  it('fades done, cancelled and stand-in nodes, and leaves open ones as they are', () => {
    expect(nodePaint(colors, node({ category: 'done' })).color).not.toBe(colors.done)
    expect(nodePaint(colors, node({ category: 'cancelled' })).color).not.toBe(colors.cancelled)
    expect(nodePaint(colors, node({ category: 'todo', standIn: true })).color).toBe(fadeColor(colors, colors.todo))
    expect(nodePaint(colors, node({ category: 'in_progress', standIn: true })).color).toBe(
      fadeColor(colors, colors.inProgress),
    )
    expect(nodePaint(colors, node({ category: 'todo' })).color).toBe(colors.todo)
    expect(nodePaint(colors, node({ category: 'in_progress' })).color).toBe(colors.inProgress)
    // Faded once: a done stand-in is no fainter than a done item.
    expect(nodePaint(colors, node({ category: 'done', standIn: true })).color).toBe(
      nodePaint(colors, node({ category: 'done' })).color,
    )
  })

  it('rings can-start green and blocked red, and leaves the others bare', () => {
    expect(nodePaint(colors, node({ canStart: true })).ringColor).toBe(colors.canStart)
    expect(nodePaint(colors, node({ blocked: true })).ringColor).toBe(colors.blocked)
    expect(nodePaint(colors, node()).ringColor).toBe('transparent')
    expect(nodePaint(colors, node({ readyToClose: true })).ringColor).toBe('transparent')
    expect(colors.canStart).not.toBe(colors.blocked)
  })

  it('halos a ready-to-close node with a gap in the canvas colour', () => {
    const ready = nodePaint(colors, node({ readyToClose: true }))
    expect(ready.haloColor).toBe(colors.halo)
    expect(ready.gapColor).toBe(colors.background)
    const other = nodePaint(colors, node())
    expect(other.haloColor).toBe('transparent')
    expect(other.gapColor).toBe('transparent')
  })

  it('halos a node the merged rule makes ready, and never a stand-in', () => {
    const merged = nodePaint(colors, node(), 'finished', true)
    expect(merged.readyRule).toBe('merged')
    expect(merged.haloColor).toBe(colors.halo)
    expect(merged.gapColor).toBe(colors.background)
    const notMerged = nodePaint(colors, node(), 'finished', false)
    expect(notMerged.readyRule).toBeNull()
    expect(notMerged.haloColor).toBe('transparent')
    expect(nodePaint(colors, node({ standIn: true }), null, true).readyRule).toBeNull()
  })

  it('keeps the sub-items rule ahead of the merged one', () => {
    expect(nodePaint(colors, node({ readyToClose: true }), null, true).readyRule).toBe('subItems')
    expect(nodePaint(colors, node({ readyToClose: true })).readyRule).toBe('subItems')
  })

  it('labels a node with its display id', () => {
    const paint = nodePaint(colors, node({ displayId: 'PROJ-23' }))
    expect(paint.label).toBe('PROJ-23')
    expect(paint.labelColor).toBe(colors.label)
  })

  it('takes its size from nodeSize, by the sub-item count', () => {
    expect(nodePaint(colors, node({ subItems: { total: 16, completed: 0 } })).size).toBeGreaterThan(
      nodePaint(colors, node()).size,
    )
    expect(nodePaint(colors, node()).size).toBe(nodeSize(0))
  })
})

describe('nodePaint shape', () => {
  it('gives each type its shape, and anything else a circle', () => {
    expect(nodeShape('task')).toBe('circle')
    expect(nodeShape('bug')).toBe('diamond')
    expect(nodeShape('epic')).toBe('hexagon')
    expect(nodeShape('ticket')).toBe('square')
    expect(nodeShape('feedback')).toBe('rectangle')
    expect(nodeShape(null)).toBe('circle')
    expect(nodeShape('story')).toBe('circle')
  })

  it('scales size so every shape is as deep as the circle', () => {
    const sub = { total: 4, completed: 0 }
    expect(nodePaint(colors, node({ type: 'task', subItems: sub })).size).toBe(nodeSize(4))
    expect(nodePaint(colors, node({ type: 'bug', subItems: sub })).size).toBeCloseTo(nodeSize(4) * Math.SQRT2)
    expect(nodePaint(colors, node({ type: 'epic', subItems: sub })).size).toBeCloseTo((nodeSize(4) * 2) / Math.sqrt(3))
    expect(nodePaint(colors, node({ type: 'ticket', subItems: sub })).size).toBe(nodeSize(4))
    expect(nodePaint(colors, node({ type: 'feedback', subItems: sub })).size).toBeCloseTo(nodeSize(4) * 1.6)
    const standIn = nodePaint(colors, node({ type: null, standIn: true }))
    expect(standIn.shape).toBe('circle')
    expect(standIn.size).toBe(nodeSize(0))
  })

  it('shrinks the agent box by the same scale, so the glyph keeps its pixel size', () => {
    for (const type of ['task', 'bug', 'epic', 'ticket', 'feedback']) {
      const p = nodePaint(colors, node({ type }), 'working')
      expect(p.agentBox * p.size).toBeCloseTo(AGENT_MARK_BOX * nodeSize(0))
    }
  })

  it('lists the five types in legend order', () => {
    expect(TYPE_SHAPES.map((t) => t.type)).toEqual(['task', 'bug', 'epic', 'ticket', 'feedback'])
  })
})

describe('nodeSize', () => {
  it('grows with sub-items, up to a cap', () => {
    expect(nodeSize(0)).toBeLessThan(nodeSize(4))
    expect(nodeSize(4)).toBeLessThan(nodeSize(16))
    expect(nodeSize(400)).toBe(nodeSize(4000))
    expect(nodeSize(0)).toBeGreaterThan(HALO_PX + GAP_PX + RING_PX)
  })
})

describe('edgePaint', () => {
  it('draws each line kind as the legend says', () => {
    const table: { kind: EdgeKind; color: string; dashed: boolean; head: 'arrow' | 'none' }[] = [
      { kind: 'subItem', color: colors.subItemEdge, dashed: false, head: 'none' },
      { kind: 'blocks', color: colors.blocksEdge, dashed: false, head: 'arrow' },
      { kind: 'relatesTo', color: colors.relatedEdge, dashed: true, head: 'none' },
      { kind: 'duplicates', color: colors.relatedEdge, dashed: true, head: 'arrow' },
      { kind: 'causedBy', color: colors.relatedEdge, dashed: true, head: 'arrow' },
    ]
    for (const row of table) {
      const paint = edgePaint(colors, row.kind)
      expect(paint.color, row.kind).toBe(row.color)
      expect(paint.dashSize > 0, row.kind).toBe(row.dashed)
      expect(paint.head, row.kind).toBe(row.head)
    }
    // A sub-item line is thinner than a blocks line.
    expect(edgePaint(colors, 'subItem').size).toBeLessThan(edgePaint(colors, 'blocks').size)
  })
})

describe('workItemGraphColors', () => {
  it('has dark colours of its own', () => {
    const dark = workItemGraphColors('dark')
    expect(dark.background).not.toBe(colors.background)
    expect(dark.label).not.toBe(colors.label)
    expect(dark.todo).not.toBe(colors.todo)
  })

  it('draws related lines in a gray of their own, apart from sub-item lines', () => {
    for (const theme of ['light', 'dark'] as const) {
      const c = workItemGraphColors(theme)
      expect(c.relatedEdge).not.toBe(c.subItemEdge)
      // A gray: a hex colour whose three channels sit close together, whatever the palette's exact shade.
      expect(c.relatedEdge).toMatch(/^#[0-9a-f]{6}$/)
      const channels = [1, 3, 5].map((at) => parseInt(c.relatedEdge.slice(at, at + 2), 16))
      expect(Math.max(...channels) - Math.min(...channels)).toBeLessThanOrEqual(32)
    }
  })
})

describe('fadeColor', () => {
  it('mixes toward the background', () => {
    expect(fadeColor({ ...colors, background: '#ffffff' }, '#000000')).toBe('#8c8c8c')
    expect(fadeColor(colors, colors.background)).toBe(colors.background)
  })
})

describe('nodeFaded', () => {
  it('marks stand-ins, done and cancelled', () => {
    expect(nodeFaded(node({ standIn: true }))).toBe(true)
    expect(nodeFaded(node({ category: 'done' }))).toBe(true)
    expect(nodeFaded(node({ category: 'cancelled' }))).toBe(true)
    expect(nodeFaded(node({ category: 'todo' }))).toBe(false)
    expect(nodeFaded(node({ category: 'in_progress' }))).toBe(false)
    expect(nodeFaded(node({ category: '' }))).toBe(false)
  })
})

describe('nodeNeedsRestyle', () => {
  it('restyles when the merged flag or the mark changed', () => {
    expect(nodeNeedsRestyle({ agentMark: 'finished', readyRule: null }, 'finished', true)).toBe(true)
    expect(nodeNeedsRestyle({ agentMark: null, readyRule: null }, 'working', false)).toBe(true)
    expect(nodeNeedsRestyle({ agentMark: 'finished', readyRule: 'merged' }, 'finished', false)).toBe(true)
  })

  it('leaves a node alone when neither changed', () => {
    expect(nodeNeedsRestyle({ agentMark: 'finished', readyRule: 'merged' }, 'finished', true)).toBe(false)
    expect(nodeNeedsRestyle({ agentMark: 'finished', readyRule: null }, 'finished', false)).toBe(false)
  })

  it('does not treat the sub-items rule as the merged flag', () => {
    expect(nodeNeedsRestyle({ agentMark: 'finished', readyRule: 'subItems' }, 'finished', false)).toBe(false)
  })
})
