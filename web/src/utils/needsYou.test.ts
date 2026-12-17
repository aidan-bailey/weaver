import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import type { Session } from '@/api/loomTypes'
import {
  APPROVE_TEXT,
  chatWaitsOnYou,
  entryBody,
  entryReason,
  isWaitingOnUser,
  itemAgentTabPath,
  itemChatPath,
  needsYouBadge,
  stillWaiting,
  sumBadge,
  waitingChats,
} from './needsYou'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

const session = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'needs_you', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null, close_skip_wrap_up: false, archived_at: null,
  model: null, effort: null, usage: null, branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null,
  ...over,
})

const loomSession = (over: Record<string, unknown> = {}): Session =>
  ({ group: 'needs_you', wait: { reason: '', detail: '' }, last_message: '', asks: null, ...over }) as unknown as Session

const view = (over: Partial<AgentSessionView> = {}): AgentSessionView => ({
  session: session(),
  loom: loomSession(),
  ...over,
})

const needsYouRow = (over: Partial<NeedsYouSession> = {}): NeedsYouSession => ({
  ...session(),
  item_number: 3, item_title: 'x', repository_name: null,
  project_key: 'WEB', project_name: 'Web', namespace_slug: 'default', namespace_name: 'Default', can_answer: true,
  ...over,
})

describe('isWaitingOnUser', () => {
  it('is true for needs_you and for a done your_turn', () => {
    expect(isWaitingOnUser({ session_group: 'needs_you', verdict: null })).toBe(true)
    expect(isWaitingOnUser({ session_group: 'your_turn', verdict: 'done' })).toBe(true)
  })
  it('is false for the other states', () => {
    expect(isWaitingOnUser({ session_group: 'your_turn', verdict: 'waiting' })).toBe(false)
    expect(isWaitingOnUser({ session_group: 'your_turn', verdict: null })).toBe(false)
    expect(isWaitingOnUser({ session_group: 'working', verdict: null })).toBe(false)
    expect(isWaitingOnUser({ session_group: 'paused', verdict: null })).toBe(false)
    expect(isWaitingOnUser({ session_group: null, verdict: null })).toBe(false)
  })
  it('is false once the session ended', () => {
    expect(isWaitingOnUser({ session_group: 'needs_you', verdict: null, ended_at: '2026-12-03T00:00:00Z' })).toBe(false)
  })
})

describe('stillWaiting', () => {
  it('is true with no view yet', () => {
    expect(stillWaiting(undefined)).toBe(true)
    expect(stillWaiting(null)).toBe(true)
  })
  it('is false for a view with no session, only a pending start', () => {
    expect(stillWaiting({ session: null, loom: null })).toBe(false)
  })
  it('is true when loom was unreachable and the row waits', () => {
    expect(stillWaiting(view({ loom: null, loom_error: 'loom_unreachable' }))).toBe(true)
  })
  it('is false when loom says the session is working', () => {
    expect(stillWaiting(view({ loom: loomSession({ group: 'working' }) }))).toBe(false)
  })
  it('is true for a done your_turn session', () => {
    expect(stillWaiting(view({ loom: loomSession({ group: 'your_turn', verdict: 'done' }) }))).toBe(true)
  })
  it('is false when the row ended', () => {
    expect(stillWaiting(view({ session: session({ ended_at: '2026-12-03T00:00:00Z' }) }))).toBe(false)
  })
})

describe('entryBody', () => {
  it('is loading without a view', () => {
    expect(entryBody(undefined, true)).toBe('loading')
  })
  it('is unreachable without a view once the read failed', () => {
    expect(entryBody(undefined, true, true)).toBe('unreachable')
  })
  it('is loading without a view when the read has not failed', () => {
    expect(entryBody(undefined, true, false)).toBe('loading')
  })
  it('ignores a failed read when a view is present', () => {
    expect(entryBody(view({ loom: loomSession({ asks: null }) }), true, true)).toBe('reply')
  })
  it('is unreachable when loom could not be read', () => {
    expect(entryBody(view({ loom: null }), true)).toBe('unreachable')
  })
  it('is readOnly when the user cannot answer', () => {
    expect(entryBody(view({ loom: loomSession({ asks: [{ id: 'a' }] }) }), false)).toBe('readOnly')
  })
  it('is asks when there is an ask and the user can answer', () => {
    expect(entryBody(view({ loom: loomSession({ asks: [{ id: 'a' }] }) }), true)).toBe('asks')
  })
  it('is reply when there are no asks', () => {
    expect(entryBody(view({ loom: loomSession({ asks: null }) }), true)).toBe('reply')
  })
})

describe('entryReason', () => {
  it('prefers loom wait.reason', () => {
    const loom = loomSession({ wait: { reason: 'Claude asked a question', detail: '' }, gist: 'g', last_message: 'm' })
    expect(entryReason(needsYouRow({ wait_reason: 'stored' }), loom)).toBe('Claude asked a question')
  })
  it('falls back to the gist', () => {
    expect(entryReason(needsYouRow(), loomSession({ gist: 'Opened PR #12', last_message: 'm' }))).toBe('Opened PR #12')
  })
  it('falls back to the last message', () => {
    expect(entryReason(needsYouRow(), loomSession({ last_message: 'All done' }))).toBe('All done')
  })
  it('falls back to the stored wait_reason without loom', () => {
    expect(entryReason(needsYouRow({ wait_reason: 'stored' }), null)).toBe('stored')
  })
  it('is empty when nothing is known', () => {
    expect(entryReason(needsYouRow(), null)).toBe('')
  })
})

describe('itemAgentTabPath', () => {
  it('maps the default namespace to d', () => {
    expect(itemAgentTabPath('default', 'WEB', 3)).toBe('/d/projects/WEB/items/3?tab=agent')
  })
  it('keeps other slugs', () => {
    expect(itemAgentTabPath('acme', 'WEB', 3)).toBe('/acme/projects/WEB/items/3?tab=agent')
  })
})

describe('needsYouBadge', () => {
  it('is undefined for nothing', () => {
    expect(needsYouBadge(undefined)).toBeUndefined()
    expect(needsYouBadge([])).toBeUndefined()
  })
  it('is the count otherwise', () => {
    expect(needsYouBadge([{}, {}])).toBe(2)
  })
})

describe('APPROVE_TEXT', () => {
  it('is Approve', () => {
    expect(APPROVE_TEXT).toBe('Approve')
  })
})

const tab = (over: Partial<AssistantTab> = {}): AssistantTab => ({
  id: 'c1',
  kind: 'item',
  agent: ASSISTANT_AGENT,
  item: { namespace: 'default', project_key: 'P', number: 1, display_id: 'P-1', title: 't' },
  turn_in_flight: false,
  awaiting_approval: false,
  last_active_at: '2026-12-13T09:00:00Z',
  created_at: '2026-12-13T08:00:00Z',
  ...over,
})
const needs = (at: string) => ({ verdict: 'needs_you' as const, gist: 'g', at })

describe('chatWaitsOnYou', () => {
  it('is true for a pending approval, even with a turn in flight', () => {
    expect(chatWaitsOnYou(tab({ awaiting_approval: true }))).toBe(true)
    expect(chatWaitsOnYou(tab({ awaiting_approval: true, turn_in_flight: true }))).toBe(true)
  })
  it('is true for a needs_you verdict with no turn in flight', () => {
    expect(chatWaitsOnYou(tab({ attention: needs('2026-12-13T10:00:00Z') }))).toBe(true)
  })
  it('is false for a needs_you verdict while a turn is in flight', () => {
    expect(chatWaitsOnYou(tab({ turn_in_flight: true, attention: needs('2026-12-13T10:00:00Z') }))).toBe(false)
  })
  it('is false for done, stopped, null and a missing verdict', () => {
    expect(chatWaitsOnYou(tab({ attention: { verdict: 'done', gist: '', at: '2026-12-13T10:00:00Z' } }))).toBe(false)
    expect(chatWaitsOnYou(tab({ attention: { verdict: 'stopped', gist: '', at: '2026-12-13T10:00:00Z' } }))).toBe(false)
    expect(chatWaitsOnYou(tab({ attention: null }))).toBe(false)
    expect(chatWaitsOnYou(tab())).toBe(false)
  })
  it('is false for a General chat, whatever it carries', () => {
    expect(chatWaitsOnYou(tab({ kind: 'general', item: undefined, attention: needs('2026-12-13T10:00:00Z') }))).toBe(false)
  })
})

describe('waitingChats', () => {
  it('is empty for undefined', () => {
    expect(waitingChats(undefined)).toEqual([])
  })
  it('keeps only waiting item chats: verdicts by time, oldest first, then approvals in list order', () => {
    const tabs = [
      tab({ id: 'idle' }),
      tab({ id: 'a1', awaiting_approval: true }),
      tab({ id: 'late', attention: needs('2026-12-13T10:30:00Z') }),
      tab({ id: 'gen', kind: 'general', item: undefined, attention: needs('2026-12-13T08:00:00Z') }),
      tab({ id: 'a2', awaiting_approval: true, turn_in_flight: true }),
      tab({ id: 'early', attention: needs('2026-12-13T10:00:00Z') }),
    ]
    expect(waitingChats(tabs).map((t) => t.id)).toEqual(['early', 'late', 'a1', 'a2'])
  })
})

describe('sumBadge', () => {
  it('is undefined when nothing counts', () => {
    expect(sumBadge(undefined, undefined)).toBeUndefined()
    expect(sumBadge(0, 0)).toBeUndefined()
  })
  it('adds the counts that exist', () => {
    expect(sumBadge(2, undefined)).toBe(2)
    expect(sumBadge(1, 3)).toBe(4)
  })
})

describe('itemChatPath', () => {
  it('maps the default namespace to d and opens the assistant tab', () => {
    expect(itemChatPath('default', 'ADEVT', 7)).toBe('/d/projects/ADEVT/items/7?tab=assistant')
  })
  it('keeps other slugs', () => {
    expect(itemChatPath('acme', 'WEB', 3)).toBe('/acme/projects/WEB/items/3?tab=assistant')
  })
  it('names the agent whose chat to open', () => {
    expect(itemChatPath('default', 'ADEVT', 1375, 'designer')).toBe('/d/projects/ADEVT/items/1375?tab=assistant&agent=designer')
  })
  it('encodes the agent key', () => {
    expect(itemChatPath('acme', 'WEB', 3, 'a b')).toBe('/acme/projects/WEB/items/3?tab=assistant&agent=a%20b')
  })
})
