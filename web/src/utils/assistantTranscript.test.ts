import { describe, expect, it } from 'vitest'
import type { AssistantConversationView, AssistantEvent, AssistantStoredTag } from '@/api/assistantTypes'
import { addOptimisticUser, applyAssistantEvent, keepOlder, lastUserTurn, prependOlder, transcriptFromView } from './assistantTranscript'

const view: AssistantConversationView = {
  messages: [
    { id: 'm1', role: 'user', content: { text: 'hi' }, created_at: '2026-12-02T10:00:00Z' },
    { id: 'm2', role: 'approval', content: { approval_id: 'a0', tool: 'update_items', summary: 's', outcome: '' }, created_at: '2026-12-02T10:00:01Z' },
  ],
  turn_in_flight: true,
  partial_text: 'Work',
  pending_approvals: [{ seq: 3, type: 'approval_requested', at: '', approval_id: 'a0', tool: 'update_items', summary: 's' }],
  last_seq: 4,
}

const ev = (e: Partial<AssistantEvent> & { seq: number; type: AssistantEvent['type'] }): AssistantEvent => ({ at: '', ...e })

describe('transcript', () => {
  it('starts from the view, pending approvals included', () => {
    const s = transcriptFromView(view)
    expect(s.lastSeq).toBe(4)
    expect(s.partial).toBe('Work')
    expect(s.turnInFlight).toBe(true)
    expect(s.items.map((i) => i.role)).toEqual(['user', 'approval'])
    expect(s.items[1]).toMatchObject({ approvalId: 'a0', pending: true })
  })

  it('copies the invoked skill of a user message onto its item', () => {
    const skill = { id: 's1', scope: 'project' as const, name: 'triage', version: 3 }
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        { id: 'u1', role: 'user', content: { text: '/triage this', skill }, created_at: '2026-12-02T10:00:00Z' },
        { id: 'u2', role: 'user', content: { text: 'plain' }, created_at: '2026-12-02T10:00:01Z' },
      ],
    })
    expect(s.items[0].skill).toEqual(skill)
    expect(s.items[1].skill).toBeUndefined()
  })

  it('accumulates deltas and moves them into an assistant item on text_done', () => {
    let s = transcriptFromView({ ...view, partial_text: '', messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'text_delta', text: 'Hel' }))
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'text_delta', text: 'lo' }))
    expect(s.partial).toBe('Hello')
    s = applyAssistantEvent(s, ev({ seq: 7, type: 'text_done', text: 'Hello' }))
    expect(s.partial).toBe('')
    expect(s.items.at(-1)).toMatchObject({ role: 'assistant', text: 'Hello' })
    expect(s.lastSeq).toBe(7)
  })

  it('adds a tool item with the started summary on tool_finished', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_started', tool_use_id: 't1', tool: 'get_items', summary: 'get_items: 1 item' }))
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'tool_finished', tool_use_id: 't1', tool: 'get_items', is_error: true }))
    expect(s.items.at(-1)).toMatchObject({ role: 'tool', tool: 'get_items', summary: 'get_items: 1 item', isError: true })
  })

  it('carries a tool call input on approval items, live and stored', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'a1', tool: 'create_transition_action', summary: 's', input: { action_id: 'a' } }))
    expect(s.items.at(-1)?.input).toEqual({ action_id: 'a' })
    const stored = transcriptFromView({
      ...view,
      messages: [{ id: 'm', role: 'approval', content: { approval_id: 'a2', tool: 't', summary: 's', outcome: '', input: { action_id: 'a' } }, created_at: '' }],
      pending_approvals: [],
    })
    expect(stored.items[0].input).toEqual({ action_id: 'a' })
  })

  it('leaves input undefined on an approval without one', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'a1', tool: 't', summary: 's' }))
    expect(s.items.at(-1)?.input).toBeUndefined()
    expect(transcriptFromView(view).items[1].input).toBeUndefined()
  })

  it('adds a pending approval and resolves it', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'a1', tool: 'create_items', summary: 'create' }))
    expect(s.items.at(-1)).toMatchObject({ role: 'approval', approvalId: 'a1', pending: true, outcome: '' })
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'approval_resolved', approval_id: 'a1', outcome: 'denied' }))
    expect(s.items.at(-1)).toMatchObject({ approvalId: 'a1', pending: false, outcome: 'denied' })
  })

  it('adds an error item and clears the turn on turn_done', () => {
    let s = transcriptFromView(view)
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'error', code: 'usage_limit' }))
    expect(s.items.at(-1)).toMatchObject({ role: 'error', code: 'usage_limit' })
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'turn_done' }))
    expect(s.turnInFlight).toBe(false)
    expect(s.partial).toBe('')
  })

  it('ignores events at or before lastSeq', () => {
    const s = transcriptFromView(view)
    expect(applyAssistantEvent(s, ev({ seq: 4, type: 'text_delta', text: 'again' }))).toBe(s)
  })

  it('adds the optimistic user message and marks the turn in flight', () => {
    const s = addOptimisticUser(transcriptFromView({ ...view, turn_in_flight: false }), 'close this')
    expect(s.turnInFlight).toBe(true)
    expect(s.items.at(-1)).toMatchObject({ role: 'user', text: 'close this' })
  })
})

describe('older pages', () => {
  const page = (ids: string[], cursor?: string): AssistantConversationView => ({
    messages: ids.map((id) => ({ id, role: 'user', content: { text: id }, created_at: '2026-12-02T10:00:00Z' })),
    turn_in_flight: false,
    partial_text: '',
    pending_approvals: [],
    last_seq: 9,
    next_cursor: cursor,
  })

  it('keeps the cursor to the older messages from the view', () => {
    expect(transcriptFromView(page(['m3', 'm4'], 'm3')).olderCursor).toBe('m3')
    expect(transcriptFromView(page(['m3', 'm4'])).olderCursor).toBeUndefined()
  })

  it('puts an older page before the transcript and moves the cursor on', () => {
    let s = transcriptFromView(page(['m3', 'm4'], 'm3'))
    s = applyAssistantEvent(s, ev({ seq: 10, type: 'text_done', text: 'live' }))
    s = prependOlder(s, page(['m1', 'm2'], 'm1'))
    expect(s.items.map((i) => i.text)).toEqual(['m1', 'm2', 'm3', 'm4', 'live'])
    expect(s.olderCursor).toBe('m1')
    expect(s.lastSeq).toBe(10)
    s = prependOlder(s, page(['m0']))
    expect(s.items[0].text).toBe('m0')
    expect(s.olderCursor).toBeUndefined()
  })

  it('skips messages it already has', () => {
    const s = prependOlder(transcriptFromView(page(['m2', 'm3'], 'm2')), page(['m1', 'm2']))
    expect(s.items.map((i) => i.key)).toEqual(['m1', 'm2', 'm3'])
  })

  it('never offers an old approval as answerable', () => {
    const older: AssistantConversationView = {
      ...page([]),
      messages: [{ id: 'a', role: 'approval', content: { approval_id: 'x', tool: 't', summary: 's', outcome: '' }, created_at: '' }],
    }
    expect(prependOlder(transcriptFromView(page(['m2'])), older).items[0]).toMatchObject({ pending: false })
  })
})

describe('keepOlder', () => {
  const page = (ids: string[], cursor?: string): AssistantConversationView => ({
    messages: ids.map((id) => ({ id, role: 'user', content: { text: id }, created_at: '2026-12-02T10:00:00Z' })),
    turn_in_flight: false,
    partial_text: '',
    pending_approvals: [],
    last_seq: 12,
    next_cursor: cursor,
  })
  // The transcript before the reload: the newest page m3-m4, a page of earlier messages, and a reply streamed since.
  const before = applyAssistantEvent(
    prependOlder(transcriptFromView({ ...page(['m3', 'm4'], 'm3'), last_seq: 9 }), page(['m1', 'm2'], 'm1')),
    ev({ seq: 10, type: 'text_done', text: 'live' }),
  )

  it('puts back the earlier messages the transcript had loaded when the reloaded page starts on one of them', () => {
    const s = keepOlder(before, transcriptFromView(page(['m3', 'm4', 'm5'], 'm3')))
    expect(s.items.map((i) => i.key)).toEqual(['m1', 'm2', 'm3', 'm4', 'm5'])
    expect(s.olderCursor).toBe('m1')
    expect(s.lastSeq).toBe(12)
  })

  it('keeps the reloaded page as it is when it shares no message with the transcript, or starts where the transcript does', () => {
    const gap = transcriptFromView(page(['m7', 'm8'], 'm7'))
    expect(keepOlder(before, gap)).toBe(gap)
    const same = transcriptFromView(page(['m1', 'm2', 'm3'], 'm1'))
    expect(keepOlder(before, same)).toBe(same)
    const empty = transcriptFromView(page([]))
    expect(keepOlder(before, empty)).toBe(empty)
    expect(keepOlder(null, gap)).toBe(gap)
  })

  it('never offers a kept approval as answerable', () => {
    const withApproval: AssistantConversationView = {
      ...page(['m2'], 'm2'),
      messages: [
        { id: 'a', role: 'approval', content: { approval_id: 'x', tool: 't', summary: 's', outcome: '' }, created_at: '' },
        { id: 'm2', role: 'user', content: { text: 'm2' }, created_at: '' },
      ],
      pending_approvals: [{ seq: 1, type: 'approval_requested', at: '', approval_id: 'x', tool: 't', summary: 's' }],
    }
    const s = keepOlder(transcriptFromView(withApproval), transcriptFromView(page(['m2', 'm3'], 'm2')))
    expect(s.items[0]).toMatchObject({ key: 'a', pending: false })
  })
})

const tag: AssistantStoredTag = {
  kind: 'work_item',
  label: '@ADEVT-22',
  path: '/p/projects/ADEVT/items/22',
  ref: { kind: 'work_item', namespace: 'p', project_key: 'ADEVT', number: 22 },
}

describe('lastUserTurn', () => {
  it('returns the last user message with its tags, or null', () => {
    expect(lastUserTurn([])).toBeNull()
    expect(
      lastUserTurn([
        { key: '1', role: 'user', text: 'old' },
        { key: '2', role: 'user', text: '@ADEVT-22 go', tags: [tag] },
        { key: '3', role: 'assistant', text: 'ok' },
      ]),
    ).toEqual({ text: '@ADEVT-22 go', tags: [tag] })
  })

  it('gives no tags for a message that had none', () => {
    expect(lastUserTurn([{ key: '1', role: 'user', text: 'plain' }])).toEqual({ text: 'plain', tags: [] })
  })
})

describe('transcript tags', () => {
  it('reads stored tags from a user message and puts them on the optimistic item', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        { id: 'u1', role: 'user', content: { text: '@ADEVT-22 go', tags: [tag] }, created_at: '2026-12-02T10:00:00Z' },
        { id: 'u2', role: 'user', content: { text: 'plain' }, created_at: '2026-12-02T10:00:01Z' },
        { id: 'u3', role: 'user', content: { text: 'empty', tags: [] }, created_at: '2026-12-02T10:00:02Z' },
      ],
    })
    expect(s.items[0].tags).toEqual([tag])
    expect(s.items[1].tags).toBeUndefined()
    expect(s.items[2].tags).toBeUndefined()

    const next = addOptimisticUser(s, '@ADEVT-22 again', [tag])
    expect(next.items.at(-1)?.tags).toEqual([tag])
    expect(addOptimisticUser(s, 'x').items.at(-1)?.tags).toBeUndefined()
  })
})
