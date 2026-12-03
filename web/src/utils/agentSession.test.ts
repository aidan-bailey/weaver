import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionView } from '@/api/agentSessions'
import type { WorkItemRepo } from '@/api/repositories'
import type { Session } from '@/api/loomTypes'
import {
  AGENT_BADGE_COLOR,
  AGENT_POLL_IDLE_MS,
  AGENT_POLL_OPEN_MS,
  agentBadge,
  agentIndicatorTooltip,
  agentPollMs,
  agentSessionQueryKey,
  agentRepoChoices,
  canReply,
  agentStartBlocked,
  defaultSplitTitle,
  repoDisplayName,
  isLive,
  loomSessionUrl,
  sessionsByItem,
} from './agentSession'

const row = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  ...over,
})

const repo = (id: string, ws: string | null): WorkItemRepo => ({
  id, namespace_id: 'n', name: id, url: `https://github.com/a/${id}`, provider: 'github', has_token: false,
  full_name: `a/${id}`, description: null, default_branch: 'main', visibility: null, archived: null, stars: null,
  sync_status: 'ok', sync_error: null, last_synced_at: null, loom_workspace: ws, created_at: '', updated_at: '',
  assigned: true, linked_by: 'u', linked_at: '',
})

const loom = (over: Partial<Session> = {}): Session => ({
  id: 7, title: 't', branch: 'b', group: 'working', status: 'Running', since: '',
  wait: { reason: '', detail: '' }, last_message: '', remote_url: '', asks: null, ...over,
})

describe('agentBadge', () => {
  it('maps a session to its badge', () => {
    expect(agentBadge(row({ ended_at: '2026-11-30T00:00:00Z' }))).toBe('ended')
    expect(agentBadge(row({ sync_error: 'loom_unreachable' }))).toBe('sync_error')
    expect(agentBadge(row({ status: 'starting', session_group: null }))).toBe('starting')
    expect(agentBadge(row({ session_group: 'needs_you' }))).toBe('needs_you')
    expect(agentBadge(row({ session_group: 'your_turn' }))).toBe('your_turn')
    expect(agentBadge(row({ session_group: 'your_turn', verdict: 'done' }))).toBe('done')
    expect(agentBadge(row({ session_group: 'paused' }))).toBe('paused')
    expect(agentBadge(row())).toBe('working')
  })
  it('ends before it errors', () => {
    expect(agentBadge(row({ ended_at: 'x', sync_error: 'loom_unreachable' }))).toBe('ended')
  })
  it('has a colour for every badge', () => {
    for (const b of ['starting', 'working', 'needs_you', 'your_turn', 'done', 'paused', 'ended', 'sync_error'] as const) {
      expect(AGENT_BADGE_COLOR[b]).toBeTruthy()
    }
  })
})

describe('isLive and agentPollMs', () => {
  const view = (s: AgentSession): AgentSessionView => ({ session: s, loom: null })
  it('polls a live session fast while the tab is open', () => {
    expect(isLive(row())).toBe(true)
    expect(agentPollMs(view(row()), true)).toBe(AGENT_POLL_OPEN_MS)
    expect(agentPollMs(view(row()), false)).toBe(AGENT_POLL_IDLE_MS)
  })
  it('stops polling an ended or absent session', () => {
    expect(isLive(row({ ended_at: 'x' }))).toBe(false)
    expect(isLive(null)).toBe(false)
    expect(agentPollMs(view(row({ ended_at: 'x' })), true)).toBe(false)
    expect(agentPollMs(null, true)).toBe(false)
    expect(agentPollMs(undefined, false)).toBe(false)
  })
})

describe('agentRepoChoices', () => {
  it('splits repositories by workspace and preselects a single usable one', () => {
    const c = agentRepoChoices([repo('a', 'weaver'), repo('b', null)])
    expect(c.usable.map((r) => r.id)).toEqual(['a'])
    expect(c.unusable.map((r) => r.id)).toEqual(['b'])
    expect(c.preselect).toBe('a')
  })
  it('preselects nothing with two usable repositories', () => {
    expect(agentRepoChoices([repo('a', 'x'), repo('b', 'y')]).preselect).toBe('')
  })
  it('treats a blank workspace as unmapped', () => {
    expect(agentRepoChoices([repo('a', '')]).usable).toEqual([])
  })
})

describe('canReply', () => {
  it('follows loom: no reply while busy or paused', () => {
    expect(canReply(loom())).toBe(true)
    expect(canReply(loom({ status: 'Loading' }))).toBe(false)
    expect(canReply(loom({ status: 'Deleting' }))).toBe(false)
    expect(canReply(loom({ group: 'paused', status: 'Paused' }))).toBe(false)
    expect(canReply(loom({ group: 'needs_you', status: 'Prompting' }))).toBe(true)
  })
})

describe('loomSessionUrl', () => {
  it('links to the session in loom’s web app', () => {
    expect(loomSessionUrl('http://loom.localhost:7420', 7)).toBe('http://loom.localhost:7420/#/s/7')
    expect(loomSessionUrl('http://loom.localhost:7420/', 7)).toBe('http://loom.localhost:7420/#/s/7')
  })
  it('has no link without a web URL or a session', () => {
    expect(loomSessionUrl('', 7)).toBe('')
    expect(loomSessionUrl('http://x', null)).toBe('')
  })
})

describe('agentStartBlocked', () => {
  it('blocks a start with more than one linked repository, whatever their workspaces', () => {
    expect(agentStartBlocked([])).toBe(false)
    expect(agentStartBlocked([repo('a', 'weaver')])).toBe(false)
    expect(agentStartBlocked([repo('a', 'weaver'), repo('b', 'weaver')])).toBe(true)
    expect(agentStartBlocked([repo('a', 'weaver'), repo('b', null)])).toBe(true)
  })
})

describe('repoDisplayName', () => {
  it('prefers a non-empty full name', () => {
    expect(repoDisplayName({ name: 'api', full_name: null })).toBe('api')
    expect(repoDisplayName({ name: 'api', full_name: '' })).toBe('api')
    expect(repoDisplayName({ name: 'api', full_name: 'acme/api' })).toBe('acme/api')
  })
})

describe('defaultSplitTitle', () => {
  const bytes = (s: string) => new TextEncoder().encode(s).length
  it('appends the repository', () => {
    expect(defaultSplitTitle('Fix it', 'acme/api')).toBe('Fix it (acme/api)')
  })
  it('cuts a long title to 500 bytes, keeping the suffix', () => {
    const t = defaultSplitTitle('a'.repeat(498), 'acme/api')
    expect(bytes(t)).toBe(500)
    expect(t.endsWith(' (acme/api)')).toBe(true)
  })
  it('never splits a multibyte character', () => {
    const t = defaultSplitTitle('é'.repeat(300), 'acme/api')
    expect(bytes(t)).toBeLessThanOrEqual(500)
    expect(new TextDecoder().decode(new TextEncoder().encode(t))).not.toContain('�')
    expect(t.endsWith(' (acme/api)')).toBe(true)
  })
})

describe('sessionsByItem', () => {
  it('indexes sessions by work item ID', () => {
    const m = sessionsByItem([row({ id: 'a', work_item_id: 'w1' }), row({ id: 'b', work_item_id: 'w2' })])
    expect(m.get('w1')?.id).toBe('a')
    expect(m.get('w2')?.id).toBe('b')
    expect(m.has('w3')).toBe(false)
  })
  it('is empty without data', () => {
    expect(sessionsByItem(undefined).size).toBe(0)
  })
})

describe('agentIndicatorTooltip', () => {
  const t = (key: string, opts?: Record<string, unknown>) => (opts ? `${key}${JSON.stringify(opts)}` : key)
  const fmt = (iso: string) => `<${iso}>`

  it('shows the status, wait reason and last sync of a live session', () => {
    const s = row({ session_group: 'needs_you', wait_reason: 'permission', synced_at: '2026-12-01T10:00:00Z', updated_at: 'u' })
    expect(agentIndicatorTooltip(s, t, fmt).split('\n')).toEqual([
      'agent.indicator.label{"status":"agent.status.needs_you"}',
      'agent.indicator.waiting{"reason":"permission"}',
      'agent.indicator.updated{"when":"<2026-12-01T10:00:00Z>"}',
    ])
  })

  it('falls back to updated_at before the first sync', () => {
    const s = row({ status: 'starting', session_group: null, updated_at: '2026-12-01T09:00:00Z' })
    expect(agentIndicatorTooltip(s, t, fmt)).toContain('agent.indicator.updated{"when":"<2026-12-01T09:00:00Z>"}')
  })

  it('shows when an ended session ended, and no stale wait reason', () => {
    const s = row({ ended_at: '2026-12-02T00:00:00Z', wait_reason: 'permission' })
    expect(agentIndicatorTooltip(s, t, fmt).split('\n')).toEqual([
      'agent.indicator.label{"status":"agent.status.ended"}',
      'agent.indicator.endedAt{"when":"<2026-12-02T00:00:00Z>"}',
    ])
  })
})

describe('agentSessionQueryKey', () => {
  it('keeps the un-namespaced key', () => {
    expect(agentSessionQueryKey('WEB', 1)).toEqual(['projects', 'WEB', 'items', 1, 'agent-session'])
  })
  it('separates namespaces from each other and from the un-namespaced key', () => {
    const acme = agentSessionQueryKey('WEB', 1, 'acme')
    const beta = agentSessionQueryKey('WEB', 1, 'beta')
    expect(acme).toEqual(['namespaces', 'acme', 'projects', 'WEB', 'items', 1, 'agent-session'])
    expect(acme).not.toEqual(beta)
    expect(acme).not.toEqual(agentSessionQueryKey('WEB', 1))
  })
})
