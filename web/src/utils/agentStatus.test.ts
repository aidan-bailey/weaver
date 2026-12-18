import { describe, it, expect } from 'vitest'
import type { AgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { chatMeaning, chatState, chatWord, LOOM_LABEL_KEY, MEANING_COLOR, sessionMeaning, sessionWord, type AgentMeaning, type ChatState } from './agentStatus'

const row = (over: Partial<AgentSession> = {}): AgentSession => ({
  id: 'r1', work_item_id: 'w1', source_repository_id: 's1', loom_workspace: 'weaver', loom_session_id: 7,
  title: '[P-1] t', started_by: 'u1', status: 'Running', session_group: 'working', verdict: null,
  wait_reason: null, synced_at: null, sync_error: null, ended_at: null, created_at: '', updated_at: '',
  close_requested_at: null, close_step: null, close_error: null, close_skip_jobs: false, close_wrap_up_sent_at: null, close_skip_wrap_up: false, archived_at: null,
  model: null, effort: null, usage: null, branch: null, merged_at: null, merge_commit: null,
  head: null, ahead: null, pr: null, landed: null, pushed: null, agent: null,
  ...over,
})

// A t that returns its key, so a test reads which key a word came from.
const t = (key: string) => key

describe('sessionMeaning', () => {
  const cases: [string, Partial<AgentSession>, AgentMeaning][] = [
    ['an ended session', { ended_at: '2026-12-01T00:00:00Z' }, 'ended'],
    ['an ended session that also has a sync error', { ended_at: 'x', sync_error: 'loom_unreachable' }, 'ended'],
    ['a closing session', { close_requested_at: '2026-12-01T00:00:00Z', close_step: 'copying' }, 'closing'],
    ['a closing session that asks', { close_requested_at: 'x', session_group: 'needs_you' }, 'closing'],
    [
      'a close that waits on a question',
      { status: 'Prompting', close_requested_at: '2026-12-01T00:00:00Z', close_step: 'wrapping_up', close_wrap_up_sent_at: '2026-12-01T00:01:00Z' },
      'answer',
    ],
    [
      'a close at wrapping_up that has not sent its wrap-up',
      { status: 'Prompting', close_requested_at: '2026-12-01T00:00:00Z', close_step: 'wrapping_up' },
      'closing',
    ],
    [
      'a skipped wrap-up',
      { status: 'Prompting', close_requested_at: '2026-12-01T00:00:00Z', close_step: 'wrapping_up', close_wrap_up_sent_at: '2026-12-01T00:01:00Z', close_skip_wrap_up: true },
      'closing',
    ],
    ['a sync error', { sync_error: 'loom_unreachable' }, 'unreachable'],
    ['a session loom has not read yet', { status: 'starting', session_group: null }, 'working'],
    ['a session with no group', { session_group: null }, 'working'],
    ['group needs_you', { session_group: 'needs_you' }, 'answer'],
    ['group your_turn with verdict done', { session_group: 'your_turn', verdict: 'done' }, 'finished'],
    ['group working', { session_group: 'working' }, 'working'],
    ['group working with verdict waiting', { session_group: 'working', verdict: 'waiting' }, 'waiting'],
    ['group working with another verdict', { session_group: 'working', verdict: 'needs_you' }, 'working'],
    ['group your_turn, not done', { session_group: 'your_turn' }, 'idle'],
    ['group your_turn with verdict stopped', { session_group: 'your_turn', verdict: 'stopped' }, 'idle'],
    ['group paused', { session_group: 'paused' }, 'stalled'],
  ]
  it.each(cases)('maps %s', (_name, over, meaning) => {
    expect(sessionMeaning(row(over))).toBe(meaning)
  })
})

describe('MEANING_COLOR', () => {
  it('gives each meaning its colour', () => {
    expect(MEANING_COLOR).toEqual({
      answer: 'yellow',
      finished: 'green',
      working: 'blue',
      waiting: 'indigo',
      idle: 'gray',
      stalled: 'gray',
      unreachable: 'red',
      closing: 'gray',
      ended: 'gray',
    })
  })
})

describe('sessionWord', () => {
  const labels: [string, string][] = [
    ['Needs you', 'agent.status.needs_you'],
    ['Asks you', 'agent.label.asks_you'],
    ['Flow asks', 'agent.label.flow_asks'],
    ['Done', 'agent.status.done'],
    ['Waiting', 'agent.label.waiting'],
    ['Your turn', 'agent.status.your_turn'],
    ['Not started', 'agent.label.not_started'],
    ['Working', 'agent.status.working'],
    ['Loading', 'agent.label.loading'],
    ['Deleting', 'agent.label.deleting'],
    ['Paused', 'agent.status.paused'],
    ['Recoverable', 'agent.label.recoverable'],
  ]
  it('knows loom\'s twelve labels', () => {
    expect(Object.keys(LOOM_LABEL_KEY)).toHaveLength(12)
  })
  it.each(labels)('words loom\'s label "%s" by its key', (label, key) => {
    expect(sessionWord(row({ status_label: label }), t)).toBe(key)
  })
  it('shows a label this build does not know as loom sent it', () => {
    expect(sessionWord(row({ status_label: 'Hibernating' }), t)).toBe('Hibernating')
  })
  it('says the badge\'s word with no label, or an empty one', () => {
    expect(sessionWord(row({ session_group: 'needs_you' }), t)).toBe('agent.status.needs_you')
    expect(sessionWord(row({ session_group: 'your_turn' }), t)).toBe('agent.status.your_turn')
    expect(sessionWord(row({ session_group: 'your_turn', verdict: 'done', status_label: null }), t)).toBe('agent.status.done')
    expect(sessionWord(row({ session_group: 'paused', status_label: '' }), t)).toBe('agent.status.paused')
  })
  it('says "Waiting on a job" for verdict waiting with no label', () => {
    expect(sessionWord(row({ verdict: 'waiting' }), t)).toBe('agent.label.waiting')
  })
  it('prefers loom\'s label to the verdict-waiting word', () => {
    expect(sessionWord(row({ verdict: 'waiting', status_label: 'Working' }), t)).toBe('agent.status.working')
  })
  it('keeps Weaver\'s word for an ended, closing, starting or unreachable session, whatever label was stored', () => {
    const stored = { status_label: 'Working' }
    expect(sessionWord(row({ ...stored, ended_at: 'x' }), t)).toBe('agent.status.ended')
    expect(sessionWord(row({ ...stored, close_requested_at: 'x', close_step: 'copying' }), t)).toBe('agent.status.closing')
    expect(sessionWord(row({ ...stored, status: 'starting', session_group: null }), t)).toBe('agent.status.starting')
    expect(sessionWord(row({ ...stored, sync_error: 'loom_unreachable' }), t)).toBe('agent.status.sync_error')
  })
  it('says Closing for a close that waits on a question, though its meaning is answer', () => {
    const waiting = row({
      status: 'Prompting', status_label: 'Asks you', close_requested_at: '2026-12-01T00:00:00Z', close_step: 'wrapping_up',
      close_wrap_up_sent_at: '2026-12-01T00:01:00Z',
    })
    expect(sessionMeaning(waiting)).toBe('answer')
    expect(sessionWord(waiting, t)).toBe('agent.status.closing')
  })
})

describe('a chat', () => {
  const chat = (over: Partial<AssistantTab> = {}): AssistantTab => ({
    id: 'c1',
    kind: 'item',
    agent: { key: 'designer', name: 'Designer', icon: 'compass' },
    item: { namespace: 'default', project_key: 'ADEVT', number: 1, display_id: 'ADEVT-1', title: 't' },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-12-15T09:00:00Z',
    created_at: '2026-12-15T09:00:00Z',
    attention: null,
    ...over,
  })
  const asks = { verdict: 'needs_you', gist: 'g', at: '2026-12-15T12:40:00Z' } as const
  const done = { ...asks, verdict: 'done' } as const

  const cases: [string, Partial<AssistantTab>, ChatState, AgentMeaning, string][] = [
    ['an approval', { awaiting_approval: true }, 'approval', 'answer', 'assistant.list.awaitingApproval'],
    ['an approval with a turn in flight', { awaiting_approval: true, turn_in_flight: true }, 'approval', 'answer', 'assistant.list.awaitingApproval'],
    ['an approval beside a done verdict', { awaiting_approval: true, attention: done }, 'approval', 'answer', 'assistant.list.awaitingApproval'],
    ['a needs-you verdict', { attention: asks }, 'needs_you', 'answer', 'agent.status.needs_you'],
    ['a turn in flight', { turn_in_flight: true }, 'working', 'working', 'assistant.list.working'],
    ['a turn in flight over a needs-you verdict', { turn_in_flight: true, attention: asks }, 'working', 'working', 'assistant.list.working'],
    ['a turn in flight over a done verdict', { turn_in_flight: true, attention: done }, 'working', 'working', 'assistant.list.working'],
    ['a done verdict', { attention: done }, 'done', 'finished', 'agent.status.done'],
    ['another verdict', { attention: { ...asks, verdict: 'stopped' } }, 'idle', 'idle', 'agents.chat.idle'],
    ['no verdict', {}, 'idle', 'idle', 'agents.chat.idle'],
  ]
  it.each(cases)('reads %s', (_name, over, state, meaning, word) => {
    const tab = chat(over)
    expect(chatState(tab)).toBe(state)
    expect(chatMeaning(tab)).toBe(meaning)
    expect(chatWord(tab, t)).toBe(word)
  })
})
