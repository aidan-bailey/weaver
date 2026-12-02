import { describe, expect, it } from 'vitest'
import type { AssistantConversationView, AssistantEvent } from '@/api/assistantTypes'
import { addOptimisticUser, applyAssistantEvent, transcriptFromView } from './assistantTranscript'

const view: AssistantConversationView = {
  messages: [
    { id: 'm1', role: 'user', content: { text: 'hi' }, created_at: '2026-12-02T10:00:00Z' },
    { id: 'm2', role: 'approval', content: { approval_id: 'a0', tool: 'update_work_item', summary: 's', outcome: '' }, created_at: '2026-12-02T10:00:01Z' },
  ],
  turn_in_flight: true,
  partial_text: 'Work',
  pending_approvals: [{ seq: 3, type: 'approval_requested', at: '', approval_id: 'a0', tool: 'update_work_item', summary: 's' }],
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
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_started', tool_use_id: 't1', tool: 'get_work_item', summary: 'get_work_item TF-1' }))
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'tool_finished', tool_use_id: 't1', tool: 'get_work_item', is_error: true }))
    expect(s.items.at(-1)).toMatchObject({ role: 'tool', tool: 'get_work_item', summary: 'get_work_item TF-1', isError: true })
  })

  it('adds a pending approval and resolves it', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [] })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'a1', tool: 'create_work_item', summary: 'create' }))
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
