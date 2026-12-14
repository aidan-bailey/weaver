import { describe, expect, it } from 'vitest'
import type { AgentSession } from '@/api/agentSessions'
import type { AgentBadge } from './agentSession'
import { buildWorkItemGraph } from './workItemGraph'
import type { GraphItem } from './workItemGraphData'
import { AGENT_MARKS, agentMark, agentMarkImage, marksByNode, nodeAgents } from './workItemGraphAgents'

const session = (workItemId: string, over: Partial<AgentSession> = {}): AgentSession => ({
  id: `s-${workItemId}`, work_item_id: workItemId, source_repository_id: 'r', loom_workspace: 'weaver', loom_session_id: 7,
  title: 't', started_by: 'u', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null,
  close_skip_wrap_up: false, archived_at: null, model: null, effort: null, usage: null,
  branch: null, head: null, ahead: null, pr: null, landed: null, pushed: null,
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
  it('maps every badge as the spec groups them', () => {
    const badges: AgentBadge[] = ['starting', 'working', 'closing', 'needs_you', 'your_turn', 'done', 'paused', 'sync_error', 'ended']
    expect(badges.map(agentMark)).toEqual(['working', 'working', 'working', 'waiting', 'waiting', 'finished', 'stalled', 'stalled', null])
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
