import { describe, expect, it } from 'vitest'
import type { AgentSession } from '@/api/agentSessions'
import type { AgentMeaning } from './agentStatus'
import { buildWorkItemGraph } from './workItemGraph'
import type { GraphItem } from './workItemGraphData'
import {
  AGENT_MARKS,
  agentMark,
  agentMarkImage,
  branchLine,
  marksByNode,
  mergedReadyNodes,
  mergeState,
  nodeAgents,
  readyLine,
  readyRule,
  type NodeAgent,
} from './workItemGraphAgents'

const session = (workItemId: string, over: Partial<AgentSession> = {}): AgentSession => ({
  id: `s-${workItemId}`, work_item_id: workItemId, source_repository_id: 'r', loom_workspace: 'weaver', loom_session_id: 7,
  title: 't', started_by: 'u', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null,
  close_skip_wrap_up: false, archived_at: null, model: null, effort: null, usage: null,
  branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null, agent: null,
  ...over,
})

const item = (n: number, over: Partial<GraphItem> = {}): GraphItem => ({
  id: `i${n}`,
  display_id: `P-${n}`,
  project_key: 'P',
  item_number: n,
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

describe('agentMark', () => {
  it('maps every meaning as the spec groups them', () => {
    const meanings: AgentMeaning[] = ['working', 'waiting', 'closing', 'answer', 'finished', 'idle', 'stalled', 'unreachable', 'ended']
    expect(meanings.map(agentMark)).toEqual(['working', 'working', 'working', 'waiting', 'finished', 'stalled', 'stalled', 'stalled', null])
  })
})

describe('nodeAgents', () => {
  // A and B are loaded; P is their parent, which the list didn't load, so it is a stand-in.
  const parent = { id: 'iP', project_key: 'P', item_number: 99, display_id: 'P-99', title: 'Parent', status: 'Open', status_category: 'todo' }
  const graph = buildWorkItemGraph(
    { items: [item(1, { parent }), item(2, { parent })], relations: [], relatedItems: [] },
    { namespaceSlug: 'default' },
  )
  const a = session('i1')
  const b = session('i2', { ended_at: '2026-12-01T00:00:00Z' })
  const sessions = new Map([
    ['i1', a],
    ['i2', b],
    ['iP', session('iP')],
    ['elsewhere', session('elsewhere')],
  ])

  it('joins sessions to loaded nodes by ID', () => {
    expect(graph.nodes.get('iP')?.standIn).toBe(true)
    const agents = nodeAgents(graph, sessions)
    expect([...agents.keys()].sort()).toEqual(['i1', 'i2'])
    expect(agents.get('i1')).toEqual({ session: a, badge: 'working', mark: 'working' })
    expect(agents.get('i1')?.session).toBe(a)
    expect(agents.get('i2')).toEqual({ session: b, badge: 'ended', mark: null })
  })

  it('gives an idle session the stalled mark and one waiting on a job the working mark', () => {
    const idle = session('i1', { session_group: 'your_turn', verdict: null })
    const onAJob = session('i2', { session_group: 'working', verdict: 'waiting' })
    const asks = session('i1', { session_group: 'needs_you' })
    const agents = nodeAgents(graph, new Map([['i1', idle], ['i2', onAJob]]))
    expect(agents.get('i1')?.mark).toBe('stalled')
    expect(agents.get('i2')?.mark).toBe('working')
    expect(nodeAgents(graph, new Map([['i1', asks]])).get('i1')?.mark).toBe('waiting')
  })

  it('keeps the nodes with a mark (marksByNode)', () => {
    expect([...marksByNode(nodeAgents(graph, sessions))]).toEqual([['i1', 'working']])
  })
})

describe('agentMarkImage', () => {
  it('gives each mark its own SVG', () => {
    const images = AGENT_MARKS.map((mark) => agentMarkImage(mark))
    expect(new Set(images).size).toBe(4)
    for (const image of images) {
      expect(image.startsWith('data:image/svg+xml;base64,')).toBe(true)
      const svg = atob(image.slice('data:image/svg+xml;base64,'.length))
      expect(svg).toContain('width="64"')
      expect(svg).toContain('height="64"')
    }
  })

  it('draws in the given colour', () => {
    expect(atob(agentMarkImage('working', '#123456').split(',')[1])).toContain('#123456')
  })
})

// A `t` that echoes its key and options, so a test sees what the line asked for.
const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key} ${JSON.stringify(opts)}` : key)
const formatDate = (iso: string) => `D:${iso}`
const MERGED = '2026-12-10T00:00:00Z'

describe('the ready-to-close rules', () => {
  const graphOf = (...items: GraphItem[]) =>
    buildWorkItemGraph({ items, relations: [], relatedItems: [] }, { namespaceSlug: 'default' })
  const nodeOf = (over: Partial<GraphItem> = {}) => {
    const graph = graphOf(item(1, over))
    return { graph, node: graph.nodes.get('i1')! }
  }
  const agentOf = (over: Partial<AgentSession> = {}): NodeAgent => nodeAgents(graphOf(item(1)), new Map([['i1', session('i1', over)]])).get('i1')!
  const done = { session_group: 'your_turn', verdict: 'done', branch: 'agent/7', merged_at: MERGED } as const
  const leaf = { sub_item_summary: { total: 0, completed: 0 } }

  it('keeps the sub-items rule first, even with a merged, done agent', () => {
    const { node } = nodeOf({ sub_item_summary: { total: 3, completed: 3 } })
    expect(readyRule(node, undefined)).toBe('subItems')
    expect(readyRule(node, agentOf(done))).toBe('subItems')
  })

  it('is merged for an open item with a merged branch and a done or ended agent', () => {
    const { node } = nodeOf(leaf)
    expect(readyRule(node, agentOf(done))).toBe('merged')
    expect(readyRule(node, agentOf({ merged_at: MERGED, ended_at: '2026-12-11T00:00:00Z' }))).toBe('merged')
    expect(readyRule(node, agentOf({ merged_at: MERGED, session_group: 'working' }))).toBeNull()
  })

  it('survives a close in progress or a sync error on a done agent, but not on a working one', () => {
    const { node } = nodeOf(leaf)
    const closing = { close_requested_at: '2026-12-11T00:00:00Z' }
    expect(agentOf({ ...done, ...closing }).badge).toBe('closing')
    expect(readyRule(node, agentOf({ ...done, ...closing }))).toBe('merged')
    expect(agentOf({ ...done, sync_error: 'loom unreachable' }).badge).toBe('sync_error')
    expect(readyRule(node, agentOf({ ...done, sync_error: 'loom unreachable' }))).toBe('merged')
    expect(readyRule(node, agentOf({ ...done, ...closing, session_group: 'working', verdict: null }))).toBeNull()
  })

  it('also holds for an item with no sub-items summary', () => {
    expect(readyRule(nodeOf().node, agentOf(done))).toBe('merged')
  })

  it('needs every sub-item done', () => {
    const { node } = nodeOf({ sub_item_summary: { total: 3, completed: 2 } })
    expect(readyRule(node, agentOf(done))).toBeNull()
  })

  it('needs a merged branch', () => {
    expect(readyRule(nodeOf(leaf).node, agentOf({ ...done, merged_at: null }))).toBeNull()
  })

  it('needs an open item', () => {
    expect(readyRule(nodeOf({ ...leaf, status_category: 'done' }).node, agentOf(done))).toBeNull()
    expect(readyRule(nodeOf({ ...leaf, status_category: 'in_progress' }).node, agentOf(done))).toBe('merged')
  })

  it('gives a stand-in neither rule', () => {
    const parent = { id: 'iP', project_key: 'P', item_number: 99, display_id: 'P-99', title: 'Parent', status: 'Open', status_category: 'todo' }
    const graph = graphOf(item(1, { parent }))
    const standIn = graph.nodes.get('iP')!
    expect(standIn.standIn).toBe(true)
    const agent = { session: session('iP', done), badge: 'done', mark: 'finished' } as NodeAgent
    expect(readyRule(standIn, agent)).toBeNull()
    expect(mergedReadyNodes(graph, new Map([['iP', agent]])).size).toBe(0)
  })

  it('lists only the nodes the merged rule alone makes ready', () => {
    const graph = graphOf(
      item(1, leaf),
      item(2, { sub_item_summary: { total: 2, completed: 2 } }),
      item(3, leaf),
    )
    const agents = nodeAgents(
      graph,
      new Map([
        ['i1', session('i1', done)],
        ['i2', session('i2', done)],
        ['i3', session('i3', { ...done, session_group: 'working', verdict: null })],
      ]),
    )
    expect([...mergedReadyNodes(graph, agents)]).toEqual(['i1'])
  })
})

describe('the ready and branch words', () => {
  it('says which rule fired', () => {
    expect(readyLine('merged', t)).toBe('workitems.graph.ready.merged')
    expect(readyLine('subItems', t)).toBe('workitems.graph.ready.subItems')
  })

  it('branchLine gives the branch and its merge state', () => {
    expect(branchLine(session('i1'), t, formatDate)).toBeNull()
    expect(branchLine(session('i1', { branch: 'agent/7' }), t, formatDate)).toBe(t('workitems.graph.branch.notMerged', { branch: 'agent/7' }))
    expect(branchLine(session('i1', { branch: 'agent/7', merged_at: MERGED }), t, formatDate)).toBe(
      t('workitems.graph.branch.merged', { branch: 'agent/7', date: `D:${MERGED}` }),
    )
  })

  it('mergeState gives the short form, without the branch', () => {
    expect(mergeState(session('i1'), t, formatDate)).toBeNull()
    expect(mergeState(session('i1', { branch: 'agent/7' }), t, formatDate)).toBe(t('workitems.graph.mergeState.notMerged'))
    expect(mergeState(session('i1', { branch: 'agent/7', merged_at: MERGED }), t, formatDate)).toBe(
      t('workitems.graph.mergeState.merged', { date: `D:${MERGED}` }),
    )
  })
})
