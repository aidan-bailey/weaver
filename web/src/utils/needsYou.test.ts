import { describe, it, expect } from 'vitest'
import type { AgentSession, AgentSessionView, NeedsYouSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import type { Session } from '@/api/loomTypes'
import {
  APPROVE_TEXT,
  chatVerdictWaits,
  chatWait,
  chatWaitKind,
  chatWaitsOnYou,
  entryBody,
  entryReason,
  feedErrors,
  finishedChats,
  isWaitingOnUser,
  itemAgentTabPath,
  itemChatPath,
  needsYouBadge,
  stillWaiting,
  sessionWait,
  sumBadge,
  waitKind,
  waitedFor,
  waitingChats,
} from './needsYou'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

const session = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'needs_you', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null, close_skip_wrap_up: false, archived_at: null,
  model: null, effort: null, usage: null, branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null, agent: null,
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

// The one closing session that waits on a person: its wrap-up sent by this close, loom prompting.
const closeWaiting = (over: Partial<AgentSession> = {}): AgentSession => session({
  status: 'Prompting', session_group: 'needs_you', close_requested_at: '2026-12-16T08:00:00Z', close_step: 'wrapping_up',
  close_wrap_up_sent_at: '2026-12-16T08:01:00Z', ...over,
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
  it('is false while the session is closing', () => {
    expect(isWaitingOnUser({ session_group: 'needs_you', verdict: null, close_requested_at: '2026-12-16T08:00:00Z' })).toBe(false)
  })
})

describe('waitKind', () => {
  it('is answer for needs_you', () => expect(waitKind({ session_group: 'needs_you', verdict: null })).toBe('answer'))
  it('is review for your_turn judged done', () => expect(waitKind({ session_group: 'your_turn', verdict: 'done' })).toBe('review'))
  it('is null for your_turn with another verdict', () => expect(waitKind({ session_group: 'your_turn', verdict: 'stopped' })).toBeNull())
  it('is null for working and paused', () => {
    expect(waitKind({ session_group: 'working', verdict: null })).toBeNull()
    expect(waitKind({ session_group: 'paused', verdict: null })).toBeNull()
  })
  it('is null once ended', () => expect(waitKind({ session_group: 'needs_you', verdict: null, ended_at: '2026-12-16T08:00:00Z' })).toBeNull())
  it('is null while closing', () => expect(waitKind({ session_group: 'needs_you', verdict: null, close_requested_at: '2026-12-16T08:00:00Z' })).toBeNull())
  it('is answer for a close that waits on a question', () => {
    expect(waitKind(closeWaiting())).toBe('answer')
    expect(isWaitingOnUser(closeWaiting())).toBe(true)
  })
  it.each<[string, Partial<AgentSession>]>([
    ['at another step', { close_step: 'copying' }],
    ['skipped', { close_skip_wrap_up: true }],
    ['with no wrap-up sent', { close_wrap_up_sent_at: null }],
    ['with loom running', { status: 'Running' }],
    ['ended', { ended_at: '2026-12-16T08:05:00Z' }],
  ])('is null for a close %s', (_name, over) => {
    expect(waitKind(closeWaiting(over))).toBeNull()
  })
  it('is null for a session that was closing and has ended', () => {
    expect(waitKind({ session_group: 'needs_you', verdict: null, close_requested_at: '2026-12-16T08:00:00Z', ended_at: '2026-12-16T08:05:00Z' })).toBeNull()
  })
})

describe('sessionWait', () => {
  it('describes a needs_you row', () => {
    expect(sessionWait({ session_group: 'needs_you', verdict: null, wait_reason: 'Which port?', status_since: '2026-12-16T08:00:00Z' })).toEqual({
      kind: 'answer', reason: 'Which port?', approval: false, since: '2026-12-16T08:00:00Z',
    })
  })
  it('has an empty reason for a null wait_reason', () => {
    expect(sessionWait({ session_group: 'needs_you', verdict: null, wait_reason: null })?.reason).toBe('')
  })
  it('has no time when status_since is absent', () => {
    expect(sessionWait({ session_group: 'needs_you', verdict: null, wait_reason: 'x' })?.since).toBeNull()
  })
  it('is review for a done row', () => {
    expect(sessionWait({ session_group: 'your_turn', verdict: 'done', wait_reason: null })?.kind).toBe('review')
  })
  it('is null for a working row', () => {
    expect(sessionWait({ session_group: 'working', verdict: null, wait_reason: null })).toBeNull()
  })
})

describe('sessionWait for a close that waits on a question', () => {
  it('is an answer with the row\'s wait_reason and time', () => {
    expect(sessionWait({ ...closeWaiting(), wait_reason: 'Which port?', status_since: '2026-12-16T08:00:30Z' })).toEqual({
      kind: 'answer', reason: 'Which port?', approval: false, since: '2026-12-16T08:00:30Z',
    })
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
  it('is true for a close that waits on a question while loom says Prompting', () => {
    expect(stillWaiting(view({ session: closeWaiting(), loom: loomSession({ group: 'needs_you', status: 'Prompting' }) }))).toBe(true)
  })
  it('is true for such a close with no loom read yet, or an unreachable loom', () => {
    expect(stillWaiting(view({ session: closeWaiting(), loom: null }))).toBe(true)
  })
  it('drops such a close once loom is Running', () => {
    expect(stillWaiting(view({ session: closeWaiting(), loom: loomSession({ group: 'working', status: 'Running' }) }))).toBe(false)
  })
  it('drops a close whose row no longer waits, whatever loom says', () => {
    const prompting = loomSession({ group: 'needs_you', status: 'Prompting' })
    expect(stillWaiting(view({ session: closeWaiting({ close_skip_wrap_up: true }), loom: prompting }))).toBe(false)
    expect(stillWaiting(view({ session: closeWaiting({ status: 'Running' }), loom: prompting }))).toBe(false)
  })
  it('is false while the row is closing, whatever loom says', () => {
    expect(stillWaiting(view({ session: session({ close_requested_at: '2026-12-16T08:00:00Z' }) }))).toBe(false)
    expect(stillWaiting(view({ session: session({ close_requested_at: '2026-12-16T08:00:00Z' }), loom: null }))).toBe(false)
  })
})

describe('entryBody', () => {
  it('is closing for a close that waits on a question, whatever loom asks', () => {
    const waiting = closeWaiting()
    expect(entryBody(view({ session: waiting, loom: loomSession({ asks: [{ id: 'a' }] }) }), true)).toBe('closing')
    expect(entryBody(view({ session: waiting, loom: loomSession({ asks: null }) }), true)).toBe('closing')
    expect(entryBody(view({ session: waiting, loom: null }), true)).toBe('closing')
    expect(entryBody(view({ session: waiting, loom: loomSession({ asks: null }) }), false)).toBe('closing')
  })
  it('is not closing for any other closing session', () => {
    const other = closeWaiting({ close_step: 'copying' })
    expect(entryBody(view({ session: other, loom: loomSession({ asks: [{ id: 'a' }] }) }), true)).toBe('asks')
  })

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
  it('counts the rows that need an answer, not the finished or the closing ones', () => {
    const asking = needsYouRow()
    const done = needsYouRow({ session_group: 'your_turn', verdict: 'done' })
    const closing = needsYouRow({ close_requested_at: '2026-12-16T10:00:00Z' })
    expect(needsYouBadge([asking, done, closing])).toBe(1)
    expect(needsYouBadge([asking, needsYouRow()])).toBe(2)
  })
  it('counts a close that waits on a question', () => {
    const waiting = needsYouRow(closeWaiting())
    const plain = needsYouRow({ close_requested_at: '2026-12-16T10:00:00Z', status: 'Running', session_group: 'working' })
    expect(needsYouBadge([waiting, plain])).toBe(1)
  })
  it('is undefined when only finished rows wait', () => {
    expect(needsYouBadge([needsYouRow({ session_group: 'your_turn', verdict: 'done' })])).toBeUndefined()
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

describe('chatVerdictWaits', () => {
  it('is true for a needs_you verdict with no turn in flight', () => {
    expect(chatVerdictWaits(tab({ attention: needs('2026-12-13T10:00:00Z') }))).toBe(true)
  })
  it('is false while a turn is in flight, and for a pending approval alone', () => {
    expect(chatVerdictWaits(tab({ turn_in_flight: true, attention: needs('2026-12-13T10:00:00Z') }))).toBe(false)
    expect(chatVerdictWaits(tab({ awaiting_approval: true }))).toBe(false)
  })
  it('is false for done, stopped and no verdict', () => {
    expect(chatVerdictWaits(tab({ attention: { verdict: 'done', gist: '', at: '2026-12-13T10:00:00Z' } }))).toBe(false)
    expect(chatVerdictWaits(tab({ attention: { verdict: 'stopped', gist: '', at: '2026-12-13T10:00:00Z' } }))).toBe(false)
    expect(chatVerdictWaits(tab({ attention: null }))).toBe(false)
  })
})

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

describe('finishedChats', () => {
  const done = (at: string) => ({ verdict: 'done' as const, gist: 'g', at })
  it('is empty for undefined', () => {
    expect(finishedChats(undefined)).toEqual([])
  })
  it('keeps only idle item chats judged done, newest first', () => {
    const tabs = [
      tab({ id: 'idle' }),
      tab({ id: 'old', attention: done('2026-12-13T10:00:00Z') }),
      tab({ id: 'asks', attention: needs('2026-12-13T11:00:00Z') }),
      tab({ id: 'busy', turn_in_flight: true, attention: done('2026-12-13T12:00:00Z') }),
      tab({ id: 'gen', kind: 'general', item: undefined, attention: done('2026-12-13T12:30:00Z') }),
      tab({ id: 'new', attention: done('2026-12-13T12:00:00Z') }),
      tab({ id: 'stopped', attention: { verdict: 'stopped', gist: '', at: '2026-12-13T13:00:00Z' } }),
    ]
    expect(finishedChats(tabs).map((t) => t.id)).toEqual(['new', 'old'])
  })
  it('puts a chat whose time is missing or unreadable last, keeping the list order among them', () => {
    const tabs = [
      tab({ id: 'bad1', attention: done('not a date') }),
      tab({ id: 'old', attention: done('2026-12-13T10:00:00Z') }),
      tab({ id: 'empty', attention: done('') }),
      tab({ id: 'new', attention: done('2026-12-13T12:00:00Z') }),
      tab({ id: 'bad2', attention: done('soon') }),
    ]
    expect(finishedChats(tabs).map((t) => t.id)).toEqual(['new', 'old', 'bad1', 'empty', 'bad2'])
  })
  it('never holds a chat that waitingChats returns', () => {
    const tabs = [
      tab({ id: 'approval', awaiting_approval: true, attention: done('2026-12-13T10:00:00Z') }),
      tab({ id: 'asks', attention: needs('2026-12-13T11:00:00Z') }),
      tab({ id: 'fin', attention: done('2026-12-13T12:00:00Z') }),
    ]
    const waiting = new Set(waitingChats(tabs).map((t) => t.id))
    expect(finishedChats(tabs).map((t) => t.id)).toEqual(['fin'])
    for (const t of finishedChats(tabs)) expect(waiting.has(t.id)).toBe(false)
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

describe('chatWaitKind', () => {
  const done = { verdict: 'done' as const, gist: 'Opened PR', at: '2026-12-13T10:00:00Z' }
  it('is answer for a pending approval', () => {
    expect(chatWaitKind(tab({ awaiting_approval: true }))).toBe('answer')
    expect(chatWaitKind(tab({ awaiting_approval: true, turn_in_flight: true }))).toBe('answer')
  })
  it('is answer for an idle chat judged needs_you', () => {
    expect(chatWaitKind(tab({ attention: needs('2026-12-13T10:00:00Z') }))).toBe('answer')
  })
  it('is review for an idle item chat judged done', () => {
    expect(chatWaitKind(tab({ attention: done }))).toBe('review')
  })
  it('is null for a done verdict with a turn in flight', () => {
    expect(chatWaitKind(tab({ turn_in_flight: true, attention: done }))).toBeNull()
  })
  it('is null for a general chat and for no attention', () => {
    expect(chatWaitKind(tab({ kind: 'general', item: undefined, attention: done }))).toBeNull()
    expect(chatWaitKind(tab())).toBeNull()
    expect(chatWaitKind(tab({ attention: { verdict: 'stopped', gist: '', at: '2026-12-13T10:00:00Z' } }))).toBeNull()
  })
})

describe('chatWait', () => {
  it('describes a pending approval', () => {
    expect(chatWait(tab({ awaiting_approval: true }))).toEqual({ kind: 'answer', reason: '', approval: true, since: null })
  })
  it('describes a needs_you verdict by its gist and time', () => {
    expect(chatWait(tab({ attention: needs('2026-12-13T10:00:00Z') }))).toEqual({
      kind: 'answer', reason: 'g', approval: false, since: '2026-12-13T10:00:00Z',
    })
  })
  it('is review for a done verdict', () => {
    expect(chatWait(tab({ attention: { verdict: 'done', gist: 'Opened PR', at: '2026-12-13T10:00:00Z' } }))).toEqual({
      kind: 'review', reason: 'Opened PR', approval: false, since: '2026-12-13T10:00:00Z',
    })
  })
  it('is null for a busy chat', () => {
    expect(chatWait(tab({ turn_in_flight: true, attention: needs('2026-12-13T10:00:00Z') }))).toBeNull()
  })
})

describe('waitedFor', () => {
  const since = '2026-12-16T08:00:00Z'
  it('is under a minute for a short wait', () => expect(waitedFor(since, Date.parse('2026-12-16T08:00:30Z'))).toBe('< 1m'))
  it('is a bare duration for a longer wait', () => {
    expect(waitedFor(since, Date.parse('2026-12-16T09:30:00Z'))).toBe('1h 30m')
    expect(waitedFor(since, Date.parse('2026-12-16T08:05:00Z'))).toBe('5m')
  })
  it('is under a minute for a time in the future (a clock ahead)', () => {
    expect(waitedFor('2026-12-16T09:00:00Z', Date.parse('2026-12-16T08:00:00Z'))).toBe('< 1m')
  })
  it('is null with no usable time', () => {
    const now = Date.parse('2026-12-16T08:00:00Z')
    expect(waitedFor(null, now)).toBeNull()
    expect(waitedFor(undefined, now)).toBeNull()
    expect(waitedFor('not a date', now)).toBeNull()
  })
})

describe('feedErrors', () => {
  const sessions = new Error('sessions')
  const chats = new Error('chats')
  it('lists the sessions error, then the chats error, when both failed', () => {
    expect(feedErrors(sessions, chats)).toEqual([sessions, chats])
  })
  it('lists the one that failed', () => {
    expect(feedErrors(sessions, null)).toEqual([sessions])
    expect(feedErrors(null, chats)).toEqual([chats])
    expect(feedErrors(undefined, chats)).toEqual([chats])
  })
  it('is empty when neither failed', () => {
    expect(feedErrors(null, null)).toEqual([])
    expect(feedErrors(undefined, undefined)).toEqual([])
  })
  it('lists one error that both lists report', () => {
    expect(feedErrors(sessions, sessions)).toEqual([sessions])
  })
})
