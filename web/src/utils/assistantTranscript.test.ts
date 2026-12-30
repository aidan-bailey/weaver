import { describe, expect, it } from 'vitest'
import type {
  AssistantConversationView,
  AssistantEvent,
  AssistantMessage,
  AssistantSendAnswer,
  AssistantStoredPick,
  AssistantStoredTag,
  AssistantWaitingMessage,
} from '@/api/assistantTypes'
import {
  acceptAnswer,
  adoptUserMessage,
  answeredSends,
  applyAssistantEvent,
  answerSend,
  drawSend,
  keepOlder,
  lastUserTurn,
  loadTranscript,
  newestStoredId,
  newSendKey,
  prependOlder,
  receiveEvent,
  rereadAfter,
  startSend,
  transcriptFromView,
  unloadedTranscript,
  waitsForApproval,
  withUnconfirmed,
  type AcceptedSend,
  type PendingSend,
  type TranscriptState,
} from './assistantTranscript'
import { assistantBox } from './assistantBox'
import { assistantWaitingRows } from './assistantWaiting'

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

const userMessage = (id: string, text: string): AssistantMessage => ({ id, role: 'user', content: { text }, created_at: '2026-12-30T10:00:00Z' })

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

  it("leaves out a drawn send, which the load draws again", () => {
    // Another tab's message was stored first, so the page starts on it.
    const out: PendingSend = { key: 'send-1', chat: 'c', text: 'mine', tags: [], after: '' }
    const drawn = drawSend(transcriptFromView(page([])), out)
    const both = receiveEvent(drawn, [out], 'c', ev({ seq: 0, type: 'user_message', message: userMessage('m1', 'theirs') }))
    expect(both.state.items.map((i) => i.key)).toEqual(['send-1', 'm1'])
    const again = loadTranscript(both.state, page(['m1']), both.sends, 'c', [])
    expect(again.state.items.map((i) => i.key)).toEqual(['m1', 'send-1'])
    const stored = loadTranscript(both.state, page(['m1', 'm2']), [{ ...out, id: 'm2' }], 'c', [])
    expect(stored.state.items.map((i) => i.key)).toEqual(['m1', 'm2'])
    // With nothing else before the page, what comes before it is the page's to say.
    expect(loadTranscript(both.state, page(['m1'], 'm1'), both.sends, 'c', []).state.olderCursor).toBe('m1')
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
  it('reads stored tags from a user message and puts them on a drawn send', () => {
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

    const next = drawSend(s, { key: 'send-a', text: '@ADEVT-22 again', tags: [tag] })
    expect(next.items.at(-1)?.tags).toEqual([tag])
    expect(drawSend(s, { key: 'send-b', text: 'x', tags: [] }).items.at(-1)?.tags).toBeUndefined()
  })
})

describe('transcript picks', () => {
  const pick: AssistantStoredPick = { screen_number: 2, title: 'Layouts', choice: 'B', text: 'Over the page' }

  it('reads stored picks from a user message', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        { id: 'u1', role: 'user', content: { text: '', picks: [pick] }, created_at: '2026-12-02T10:00:00Z' },
        { id: 'u2', role: 'user', content: { text: 'plain' }, created_at: '2026-12-02T10:00:01Z' },
        { id: 'u3', role: 'user', content: { text: 'empty', picks: [] }, created_at: '2026-12-02T10:00:02Z' },
      ],
    })
    expect(s.items[0].picks).toEqual([pick])
    expect(s.items[1].picks).toBeUndefined()
    expect(s.items[2].picks).toBeUndefined()
  })

  it('puts picks on a drawn send, and none when it had none', () => {
    const s = transcriptFromView({ ...view, pending_approvals: [] })
    expect(drawSend(s, { key: 'send-a', text: '', tags: [], picks: [pick] }).items.at(-1)?.picks).toEqual([pick])
    expect(drawSend(s, { key: 'send-b', text: 'x', tags: [] }).items.at(-1)?.picks).toBeUndefined()
    expect(drawSend(s, { key: 'send-c', text: 'x', tags: [], picks: [] }).items.at(-1)?.picks).toBeUndefined()
  })

  it('draws an unconfirmed send with its picks', () => {
    const sent: PendingSend = { key: 'send-1', chat: 'c', text: '', tags: [], picks: [pick], after: 'm2' }
    const { state } = withUnconfirmed(transcriptFromView({ ...view, pending_approvals: [] }), [sent])
    expect(state.items.at(-1)?.picks).toEqual([pick])
  })

  it('keeps the tool and summary of a stored show_screen message', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        { id: 't1', role: 'tool', content: { tool: 'mcp__weaver__show_screen', summary: 'Layouts' }, created_at: '2026-12-02T10:00:00Z' },
      ],
    })
    expect(s.items[0]).toMatchObject({ role: 'tool', tool: 'mcp__weaver__show_screen', summary: 'Layouts', isError: false })
  })
})

describe('transcript runs', () => {
  const run = { id: 'r1', action_id: 'act1', from: 'todo', to: 'done', from_name: 'To Do', to_name: 'Done' }

  it('gives a stored auto approval no buttons and its decided outcome', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        {
          id: 'a1',
          role: 'approval',
          content: { approval_id: 'x1', tool: 'update_items', summary: 's', auto: true, reason: 'fields', reason_params: { fields: 'status' }, outcome: '' },
          created_at: '2026-12-02T10:00:00Z',
        },
        { id: 'a2', role: 'approval', content: { approval_id: 'x2', tool: 'update_items', summary: 's', auto: true, outcome: '' }, created_at: '2026-12-02T10:00:01Z' },
      ],
    })
    expect(s.items[0]).toMatchObject({ pending: false, auto: true, outcome: 'denied', reason: 'fields', reasonParams: { fields: 'status' } })
    expect(s.items[1]).toMatchObject({ pending: false, auto: true, outcome: 'allowed' })
    expect(s.items[1].reason).toBeUndefined()
  })

  it('keeps a stored auto approval\'s own outcome when it has one', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [{ id: 'a1', role: 'approval', content: { approval_id: 'x1', auto: true, reason: 'tool', outcome: 'denied' }, created_at: '2026-12-02T10:00:00Z' }],
    })
    expect(s.items[0].outcome).toBe('denied')
  })

  it('decides a live auto approval at once, and the resolved event keeps or sets its outcome', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [], partial_text: '' })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'x1', tool: 'update_items', summary: 's', auto: true }))
    expect(s.items[0]).toMatchObject({ pending: false, auto: true, outcome: 'allowed' })
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'approval_resolved', approval_id: 'x1' }))
    expect(s.items[0]).toMatchObject({ pending: false, outcome: 'allowed' })

    s = applyAssistantEvent(s, ev({ seq: 7, type: 'approval_requested', approval_id: 'x2', tool: 'update_items', auto: true, reason: 'tool', reason_params: { tool: 'x' } }))
    expect(s.items[1]).toMatchObject({ pending: false, outcome: 'denied', reason: 'tool', reasonParams: { tool: 'x' } })
    s = applyAssistantEvent(s, ev({ seq: 8, type: 'approval_resolved', approval_id: 'x2', outcome: 'denied' }))
    expect(s.items[1].outcome).toBe('denied')
  })

  it('leaves an approval that is not auto pending', () => {
    let s = transcriptFromView({ ...view, messages: [], pending_approvals: [], partial_text: '' })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'x1', tool: 'update_items', summary: 's' }))
    expect(s.items[0]).toMatchObject({ pending: true, outcome: '' })
    expect(s.items[0].auto).toBeUndefined()
  })

  it('carries a user message\'s run onto its item', () => {
    const s = transcriptFromView({
      ...view,
      pending_approvals: [],
      messages: [
        { id: 'u1', role: 'user', content: { text: 'go', run }, created_at: '2026-12-02T10:00:00Z' },
        { id: 'u2', role: 'user', content: { text: 'plain' }, created_at: '2026-12-02T10:00:01Z' },
      ],
    })
    expect(s.items[0].run).toEqual(run)
    expect(s.items[1].run).toBeUndefined()
  })
})

describe('unconfirmed sends', () => {
  const page = (ids: string[], cursor?: string): AssistantConversationView => ({
    messages: ids.map((id) => ({ id, role: 'user', content: { text: id }, created_at: '2026-12-02T10:00:00Z' })),
    turn_in_flight: false,
    partial_text: '',
    pending_approvals: [],
    last_seq: 9,
    next_cursor: cursor,
  })
  const send = (over: Partial<PendingSend> = {}): PendingSend => ({ key: 'send-1', chat: 'c', text: 'next', tags: [], after: '', ...over })
  const keys = (s: { items: { key: string }[] }) => s.items.map((i) => i.key)

  it('draws a send at the end and marks the turn in flight', () => {
    const s = drawSend(transcriptFromView({ ...view, turn_in_flight: false }), { key: 'send-1', text: 'close this', tags: [] })
    expect(s.turnInFlight).toBe(true)
    expect(s.items.at(-1)).toEqual({ key: 'send-1', role: 'user', text: 'close this' })
    const tagged = drawSend(transcriptFromView(view), { key: 'send-2', text: '@ADEVT-22 again', tags: [tag] })
    expect(tagged.items.at(-1)?.tags).toEqual([tag])
  })

  it('a load keeps the sends it does not hold, after its own messages', () => {
    const { state, held } = withUnconfirmed(transcriptFromView({ ...view, turn_in_flight: false }), [send()])
    expect(keys(state)).toEqual(['m1', 'm2', 'send-1'])
    expect(state.turnInFlight).toBe(true)
    expect(held).toEqual([])
  })

  it('a load that holds a confirmed send drops it', () => {
    const loaded = transcriptFromView(view)
    const { state, held } = withUnconfirmed(loaded, [send({ text: 'hi', id: 'm1' })])
    expect(state).toBe(loaded)
    expect(held).toEqual(['send-1'])
  })

  it('a send with no id is not matched by the text of a message from before it', () => {
    const { state, held } = withUnconfirmed(transcriptFromView(view), [send({ key: 'send-2', text: 'hi', after: 'm2' })])
    expect(keys(state)).toEqual(['m1', 'm2', 'send-2'])
    expect(held).toEqual([])
  })

  it('a load that read the stored message while its send is still out draws it once, and keeps the send', () => {
    const out = send({ text: ' next ', after: 'm1' })
    const loaded = transcriptFromView({ ...page(['m1']), messages: [...page(['m1']).messages, userMessage('m2', 'next')], turn_in_flight: true })
    const { state, held } = withUnconfirmed(loaded, [out])
    expect(keys(state)).toEqual(['m1', 'm2'])
    expect(held).toEqual([])
    // The answer then settles it with nothing drawn to take out.
    const answered = answerSend(state, [out], 'send-1', 'm2')
    expect(keys(answered.state!)).toEqual(['m1', 'm2'])
    expect(answered.sends).toEqual([])
  })

  it('one stored message stands for one send only', () => {
    const loaded = transcriptFromView({ ...page([]), messages: [userMessage('m2', 'next')] })
    expect(keys(withUnconfirmed(loaded, [send(), send({ key: 'send-2' })]).state)).toEqual(['m2', 'send-2'])
    expect(keys(withUnconfirmed(loaded, [send(), send({ key: 'send-2', id: 'm2' })]).state)).toEqual(['m2', 'send-1'])
  })

  it('a message that was streamed, not loaded, does not make a confirmed send look passed', () => {
    const loaded = applyAssistantEvent(transcriptFromView(page(['m1'])), ev({ seq: 10, type: 'text_done', text: 'live' }))
    expect(keys(withUnconfirmed(loaded, [send({ id: 'm2' })]).state)).toEqual(['m1', 'ev-10', 'send-1'])
  })

  it('newestStoredId skips the keys made here', () => {
    const live = applyAssistantEvent(transcriptFromView(page(['m1', 'm2'])), ev({ seq: 10, type: 'text_done', text: 'live' }))
    expect(newestStoredId(drawSend(live, { key: 'send-1', text: 'x', tags: [] }).items)).toBe('m2')
    expect(newestStoredId([])).toBe('')
  })

  it('a confirmed send the load lacks is drawn again', () => {
    const { state, held } = withUnconfirmed(transcriptFromView(view), [send({ id: 'm9' })])
    expect(keys(state).at(-1)).toBe('send-1')
    expect(held).toEqual([])
  })

  it('a confirmed send older than every message of a truncated load is held: it fell off the newest page', () => {
    // UUIDv7 ids sort by time, and a load is the newest page by id.
    const loaded = transcriptFromView(page(['0193a000-0000-7000-8000-000000000002', '0193a000-0000-7000-8000-000000000003'], 'c1'))
    const { state, held } = withUnconfirmed(loaded, [send({ id: '0193a000-0000-7000-8000-000000000001' })])
    expect(state).toBe(loaded)
    expect(held).toEqual(['send-1'])
  })

  it('a confirmed send newer than every message of the load is still drawn', () => {
    const loaded = transcriptFromView(page(['0193a000-0000-7000-8000-000000000002'], 'c1'))
    const { state, held } = withUnconfirmed(loaded, [send({ id: '0193a000-0000-7000-8000-000000000003' })])
    expect(keys(state)).toEqual(['0193a000-0000-7000-8000-000000000002', 'send-1'])
    expect(held).toEqual([])
  })

  it('an answer to a send whose message the transcript already holds takes the drawn copy out and settles it', () => {
    const out = send({ text: 'close this' })
    const { state, sends } = answerSend(drawSend(transcriptFromView(page(['m1', 'm2'])), out), [out], 'send-1', 'm2')
    expect(keys(state!)).toEqual(['m1', 'm2'])
    expect(sends).toEqual([])
  })

  it('an answer to a drawn send keeps it, now with its id', () => {
    const out = send()
    const drawn = drawSend(transcriptFromView(page(['m1'])), out)
    const next = answerSend(drawn, [out, send({ key: 'send-2' })], 'send-1', 'm2')
    expect(next.state).toBe(drawn)
    expect(next.sends.map((x) => [x.key, x.id])).toEqual([['send-1', 'm2'], ['send-2', undefined]])
  })

  it('an answer draws a send that an older message with its text had hidden, and its announcement takes its place', () => {
    // A draft that reopens a chat: nothing was loaded at the send, so `after` is empty.
    const old: AssistantConversationView = { ...page([]), messages: [userMessage('m1', 'next')] }
    const out = send({ after: '' })
    const { state } = withUnconfirmed(transcriptFromView(old), [out])
    expect(keys(state)).toEqual(['m1'])
    const answered = answerSend(state, [out], 'send-1', 'm5')
    expect(keys(answered.state!)).toEqual(['m1', 'send-1'])
    expect(answered.state!.turnInFlight).toBe(true)
    const adopted = adoptUserMessage(answered.state!, answered.sends, 'c', userMessage('m5', 'next'))
    expect(keys(adopted.state)).toEqual(['m1', 'm5'])
    expect(adopted.sends).toEqual([])
  })

  it('an answer to a send of a chat that is not loaded only gives it its id; one already settled changes nothing', () => {
    expect(answerSend(null, [send()], 'send-1', 'm2')).toEqual({ state: null, sends: [send({ id: 'm2' })] })
    const s = transcriptFromView(page(['m1']))
    const others = [send({ key: 'send-2' })]
    const next = answerSend(s, others, 'send-1', 'm2')
    expect(next.state).toBe(s)
    expect(next.sends).toBe(others)
  })

  it('a reload that keeps the earlier messages draws an unconfirmed send after them, once', () => {
    const prev = drawSend(prependOlder(transcriptFromView(page(['m3', 'm4'], 'm3')), page(['m1', 'm2'])), { key: 'send-1', text: 'next', tags: [] })
    const fresh = transcriptFromView(page(['m3', 'm4', 'm5'], 'm3'))
    expect(keys(withUnconfirmed(keepOlder(prev, fresh), [send()]).state)).toEqual(['m1', 'm2', 'm3', 'm4', 'm5', 'send-1'])
  })

  it('a reload of an emptied chat brings back none of the old messages around a drawn send', () => {
    const prev = drawSend(transcriptFromView(page(['m1'])), { key: 'send-1', text: 'next', tags: [] })
    expect(keys(withUnconfirmed(keepOlder(prev, transcriptFromView(page([]))), [send()]).state)).toEqual(['send-1'])
  })

  it('older messages go in above a drawn send', () => {
    const s = drawSend(transcriptFromView(page(['m3'], 'c1')), { key: 'send-1', text: 'x', tags: [] })
    expect(keys(prependOlder(s, page(['m1', 'm2'])))).toEqual(['m1', 'm2', 'm3', 'send-1'])
  })

  it('send keys are unique', () => {
    const a = newSendKey()
    const b = newSendKey()
    expect(a).not.toBe(b)
    expect(a.startsWith('send-')).toBe(true)
    expect(b.startsWith('send-')).toBe(true)
  })
})

describe('a user message announced to every tab', () => {
  const idle: AssistantConversationView = { messages: [userMessage('m1', 'hi')], turn_in_flight: false, partial_text: '', pending_approvals: [], last_seq: 9 }
  const start = transcriptFromView(idle)
  const send = (over: Partial<PendingSend> = {}): PendingSend => ({ key: 'send-1', chat: 'c', text: 'next', tags: [], after: 'm1', ...over })
  const keys = (s: { items: { key: string }[] }) => s.items.map((i) => i.key)

  it('shows a second tab the question and marks the turn running, whatever sequence number it is at', () => {
    const s = receiveEvent(start, [], 'c', ev({ seq: 0, type: 'user_message', message: userMessage('m2', 'next') })).state
    expect(s.items.at(-1)).toEqual({ key: 'm2', role: 'user', text: 'next' })
    expect(s.turnInFlight).toBe(true)
    expect(s.lastSeq).toBe(9)
    expect(receiveEvent(start, [], 'c', ev({ seq: 0, type: 'user_message' })).state).toBe(start)
  })

  it("takes the place of the sender's drawn message when it comes before the answer", () => {
    const out = send()
    const drawn = applyAssistantEvent(drawSend(start, out), ev({ seq: 10, type: 'text_delta', text: 'W' }))
    const { state, sends } = adoptUserMessage(drawn, [out], 'c', userMessage('m2', 'next'))
    expect(keys(state)).toEqual(['m1', 'm2'])
    expect(state.partial).toBe('W')
    expect(sends).toEqual([])
    expect(keys(answerSend(state, sends, 'send-1', 'm2').state!)).toEqual(['m1', 'm2'])
  })

  it("takes the place of the sender's drawn message when it comes after the answer", () => {
    const out = send()
    const drawn = drawSend(start, out)
    const answered = answerSend(drawn, [out], 'send-1', 'm2')
    const { state, sends } = adoptUserMessage(answered.state!, answered.sends, 'c', userMessage('m2', 'next'))
    expect(keys(state)).toEqual(['m1', 'm2'])
    expect(sends).toEqual([])
  })

  it('settles an answered send once when the end of the turn before it comes in between', () => {
    const out = send()
    const late = applyAssistantEvent(drawSend(start, out), ev({ seq: 10, type: 'turn_done' }))
    expect(late.turnInFlight).toBe(false)
    const { state, sends } = adoptUserMessage(late, [{ ...out, id: 'm2' }], 'c', userMessage('m2', 'next'))
    expect(keys(state)).toEqual(['m1', 'm2'])
    expect(state.turnInFlight).toBe(true)
    expect(sends).toEqual([])
  })

  it('carries what the server stored, not what was drawn', () => {
    const out = send({ text: '/triage it' })
    const skill = { id: 's1', scope: 'project' as const, name: 'triage', version: 3 }
    const m = userMessage('m2', '/triage it')
    const { state } = adoptUserMessage(drawSend(start, out), [out], 'c', { ...m, content: { ...m.content, skill } })
    expect(state.items.at(-1)).toEqual({ key: 'm2', role: 'user', text: '/triage it', skill })
  })

  it('leaves two items for the same text sent from two tabs', () => {
    const out = send()
    // The other tab's message comes first and takes the drawn one's place; this tab's own then goes in after it.
    const other = adoptUserMessage(drawSend(start, out), [out], 'c', userMessage('m2', 'next'))
    const own = adoptUserMessage(other.state, other.sends, 'c', userMessage('m3', 'next'))
    expect(keys(own.state)).toEqual(['m1', 'm2', 'm3'])
    expect(own.sends).toEqual([])
  })

  it('takes the send with its id before one with only its text', () => {
    const sends = [send(), send({ key: 'send-2', id: 'm2' })]
    const drawn = sends.reduce((s, x) => drawSend(s, x), start)
    const next = adoptUserMessage(drawn, sends, 'c', userMessage('m2', 'next'))
    expect(keys(next.state)).toEqual(['m1', 'send-1', 'm2'])
    expect(next.sends.map((x) => x.key)).toEqual(['send-1'])
  })

  it("leaves another chat's send and one confirmed as another message", () => {
    const sends = [send({ chat: 'other' }), send({ key: 'send-2', id: 'm9' })]
    const next = adoptUserMessage(start, sends, 'c', userMessage('m2', 'next'))
    expect(keys(next.state)).toEqual(['m1', 'm2'])
    expect(next.sends).toBe(sends)
  })

  it('changes nothing the second time, a newer send included', () => {
    const s = adoptUserMessage(start, [], 'c', userMessage('m2', 'next')).state
    const sends = [send({ after: 'm2' })]
    const again = adoptUserMessage(s, sends, 'c', userMessage('m2', 'next'))
    expect(again.state).toEqual(s)
    expect(again.sends).toBe(sends)
  })

  // The hub replays an announcement only when the tab has no numbered event after it, so the turn's end is never among
  // what the tab has: it comes later in the replay. No E2E does this, since the order needs a page that loads in the
  // moment between a send and its process's first event.
  it('marks the turn running for a message the load holds, after a list from before it', () => {
    const loaded = transcriptFromView({ ...idle, messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')], turn_in_flight: true, can_steer: true })
    const replay = (...events: AssistantEvent[]) => events.reduce((s, e) => receiveEvent(s, [], 'c', e).state, loaded)
    const list = ev({ seq: 0, type: 'waiting', waiting: [] })
    expect(replay(list).turnInFlight).toBe(false)
    for (const waiting_id of [undefined, 'w1']) {
      const announced = ev({ seq: 0, type: 'user_message', message: userMessage('m2', 'next'), waiting_id })
      expect(replay(list, announced)).toEqual(loaded)
      expect(replay(list, announced, ev({ seq: 10, type: 'turn_done' })).turnInFlight).toBe(false)
    }
  })

  it("locks a chat that is open when the message is a run's, until the read at the end of its turn", () => {
    const run = { id: 'r1', from: 'todo', to: 'done', from_name: 'To Do', to_name: 'Done' }
    const open = transcriptFromView({ ...idle, can_steer: true })
    const message: AssistantMessage = { ...userMessage('m2', 'go'), content: { text: 'go', run } }
    const announced = ev({ seq: 0, type: 'user_message', message })
    const s = receiveEvent(open, [], 'c', announced).state
    expect(assistantBox(s, false)).toEqual({ busy: true, menu: null, stop: null })
    expect(rereadAfter(s, 'c', ev({ seq: 10, type: 'turn_done' }), [])).toHaveLength(1)
    // The view can hold the message and still have asked whether it can be steered before the run began.
    const raced = transcriptFromView({ ...idle, messages: [message], turn_in_flight: true, can_steer: true })
    expect(assistantBox(receiveEvent(raced, [], 'c', announced).state, false)).toEqual({ busy: true, menu: null, stop: null })
    // A person's message leaves it open.
    expect(receiveEvent(open, [], 'c', ev({ seq: 0, type: 'user_message', message: userMessage('m2', 'next') })).state.canSteer).toBe(true)
  })
})

describe('what the assistant is doing', () => {
  const running: AssistantConversationView = { messages: [], turn_in_flight: true, partial_text: '', pending_approvals: [], last_seq: 4 }
  const held: AssistantWaitingMessage = { id: 'w1', text: 'then this', mode: 'when_finished', state: 'held' }

  it('reads the running tools, the waiting list and whether it can steer from the view', () => {
    const tools = [{ tool_use_id: 't1', tool: 'get_items', summary: 'Reading ADEVT-12' }]
    const s = transcriptFromView({ ...running, running_tools: tools, waiting: [held], can_steer: true })
    expect(s).toMatchObject({ tools, waiting: [held], canSteer: true })
    // A tool that began before the load still gives its card the summary.
    const done = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_finished', tool_use_id: 't1', tool: 'get_items' }))
    expect(done.tools).toEqual([])
    expect(done.items.at(-1)).toMatchObject({ role: 'tool', summary: 'Reading ADEVT-12' })
  })

  it('has empty lists and cannot steer with a view from an older API', () => {
    expect(transcriptFromView(running)).toMatchObject({ tools: [], waiting: [], canSteer: false })
  })

  it('lists the running tools in start order, and drops only the one that finished', () => {
    let s = transcriptFromView(running)
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_started', tool_use_id: 't1', tool: 'get_items', summary: 'one' }))
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'tool_started', tool_use_id: 't2', tool: 'read_code' }))
    expect(s.tools).toEqual([
      { tool_use_id: 't1', tool: 'get_items', summary: 'one' },
      { tool_use_id: 't2', tool: 'read_code', summary: '' },
    ])
    s = applyAssistantEvent(s, ev({ seq: 7, type: 'tool_finished', tool_use_id: 't1', tool: 'get_items' }))
    expect(s.tools.map((x) => x.tool_use_id)).toEqual(['t2'])
  })

  it.each(['turn_done', 'idle'] as const)('%s ends the turn, unless the process is still busy', (type) => {
    let s = transcriptFromView({ ...running, partial_text: 'Wor' })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_started', tool_use_id: 't1', tool: 'get_items' }))
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'approval_requested', approval_id: 'a1', tool: 'update_items' }))
    const more = applyAssistantEvent(s, ev({ seq: 7, type, busy: true }))
    expect(more).toMatchObject({ turnInFlight: true, tools: [], partial: '' })
    expect(waitsForApproval(more)).toBe(false)
    expect(applyAssistantEvent(more, ev({ seq: 8, type })).turnInFlight).toBe(false)
  })

  it('empties the running tools when the process ends', () => {
    let s = transcriptFromView(running)
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'tool_started', tool_use_id: 't1', tool: 'get_items' }))
    expect(applyAssistantEvent(s, ev({ seq: 6, type: 'process_exited' }))).toMatchObject({ tools: [], turnInFlight: false })
  })

  it('knows an approval that waits from one that was answered', () => {
    let s = transcriptFromView(running)
    expect(waitsForApproval(s)).toBe(false)
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'approval_requested', approval_id: 'a1', tool: 'update_items' }))
    expect(waitsForApproval(s)).toBe(true)
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'approval_resolved', approval_id: 'a1', outcome: 'allowed' }))
    expect(waitsForApproval(s)).toBe(false)
  })

  it('replaces the waiting list, whatever sequence number it is at, and follows whether the process is busy', () => {
    let s = receiveEvent(transcriptFromView(running), [], 'c', ev({ seq: 0, type: 'waiting', waiting: [held], busy: true })).state
    expect(s).toMatchObject({ waiting: [held], turnInFlight: true, lastSeq: 4 })
    s = receiveEvent(s, [], 'c', ev({ seq: 0, type: 'waiting', waiting: [] })).state
    expect(s).toMatchObject({ waiting: [], turnInFlight: false, lastSeq: 4 })
  })

  it('passes over a line event but for its sequence number', () => {
    const s = transcriptFromView(running)
    expect(applyAssistantEvent(s, ev({ seq: 5, type: 'line', line_id: 'l1', state: 'started' }))).toEqual({ ...s, lastSeq: 5 })
  })

  it('marks a stopped reply, with text and without, live and stored', () => {
    let s = transcriptFromView({ ...running, partial_text: 'Hal' })
    s = applyAssistantEvent(s, ev({ seq: 5, type: 'text_done', text: 'Half', stopped: true }))
    expect(s.items.at(-1)).toEqual({ key: 'ev-5', role: 'assistant', text: 'Half', stopped: true })
    s = applyAssistantEvent(s, ev({ seq: 6, type: 'text_done', stopped: true }))
    expect(s.items.at(-1)).toEqual({ key: 'ev-6', role: 'assistant', text: '', stopped: true })
    s = applyAssistantEvent(s, ev({ seq: 7, type: 'text_done', text: 'Whole' }))
    expect(s.items.at(-1)?.stopped).toBeUndefined()

    const stored = transcriptFromView({
      ...running,
      messages: [
        { id: 'r1', role: 'assistant', content: { text: 'Half', interrupted: true }, created_at: '' },
        { id: 'r2', role: 'assistant', content: { text: '', interrupted: true }, created_at: '' },
        { id: 'r3', role: 'assistant', content: { text: 'Whole' }, created_at: '' },
      ],
    })
    expect(stored.items).toEqual([
      { key: 'r1', role: 'assistant', text: 'Half', stopped: true },
      { key: 'r2', role: 'assistant', text: '', stopped: true },
      { key: 'r3', role: 'assistant', text: 'Whole' },
    ])
  })

  describe('reading the view again', () => {
    const cannot = transcriptFromView(running)
    const end = ev({ seq: 5, type: 'turn_done', at: '2026-12-30T10:00:00Z' })

    it('follows the process becoming free when the chat could not be steered', () => {
      const can = transcriptFromView({ ...running, can_steer: true })
      expect(rereadAfter(cannot, 'c', end, [])).toHaveLength(1)
      expect(rereadAfter(cannot, 'c', { ...end, type: 'idle' }, [])).toHaveLength(1)
      expect(rereadAfter(cannot, 'c', { ...end, busy: true }, [])).toBeNull()
      expect(rereadAfter(can, 'c', end, [])).toBeNull()
      expect(rereadAfter(cannot, 'c', { ...end, type: 'text_done' }, [])).toBeNull()
    })

    it('happens once for a turn end that every reload streams again', () => {
      // A crash's turn_done is past the view's last_seq, so the stream after each reload repeats it.
      const done = rereadAfter(cannot, 'c', end, [])!
      expect(rereadAfter(cannot, 'c', end, done)).toBeNull()
      // Two ends that both repeat do not take turns either.
      const both = rereadAfter(cannot, 'c', { ...end, seq: 6, type: 'idle' }, done)!
      expect(rereadAfter(cannot, 'c', end, both)).toBeNull()
      expect(rereadAfter(cannot, 'c', { ...end, seq: 6, type: 'idle' }, both)).toBeNull()
    })

    it("still follows another chat's end, and one with the same number from a restarted runner", () => {
      const done = rereadAfter(cannot, 'c', end, [])!
      expect(rereadAfter(cannot, 'other', end, done)).not.toBeNull()
      expect(rereadAfter(cannot, 'c', { ...end, at: '2026-12-30T11:00:00Z' }, done)).not.toBeNull()
    })
  })
})

describe('loading a view while sends are listed', () => {
  const page = (messages: AssistantMessage[], over: Partial<AssistantConversationView> = {}): AssistantConversationView => ({
    messages, turn_in_flight: false, partial_text: '', pending_approvals: [], last_seq: 9, can_steer: true, ...over,
  })
  const send = (over: Partial<PendingSend> = {}): PendingSend => ({ key: 'send-1', chat: 'c', text: 'next', tags: [], after: 'm1', ...over })
  const keys = (s: TranscriptState) => s.items.map((i) => i.key)

  it('does not bring an answered message back into a chat emptied since', () => {
    // Sent, then away and back before the answer: the load holds the message, the send stays listed.
    const back = loadTranscript(null, page([userMessage('m1', 'hi'), userMessage('m2', 'next')]), [send()], 'c', [])
    expect(keys(back.state)).toEqual(['m1', 'm2'])
    expect(back.sends).toHaveLength(1)
    // The answer comes while yet another chat is loaded, then New chat empties this one.
    const { sends } = answerSend(null, back.sends, 'send-1', 'm2')
    const empty = loadTranscript(back.state, page([]), sends, 'c', answeredSends(sends, 'c'))
    expect(empty.state).toMatchObject({ items: [], turnInFlight: false })
    expect(empty.sends).toEqual([])
  })

  it('names only the answered sends of the chat', () => {
    const sends = [send({ id: 'm2' }), send({ key: 'send-2' }), send({ key: 'send-3', chat: 'other', id: 'm3' })]
    expect(answeredSends(sends, 'c')).toEqual(['send-1'])
  })

  it('keeps a send answered while the view was read, and draws it when the view lacks it', () => {
    const answered = [send({ id: 'm2' }), send({ key: 'send-2', chat: 'other' })]
    const lacks = loadTranscript(null, page([userMessage('m1', 'hi')]), answered, 'c', [])
    expect(keys(lacks.state)).toEqual(['m1', 'send-1'])
    expect(lacks.sends).toBe(answered)
    const holds = loadTranscript(null, page([userMessage('m2', 'next')]), answered, 'c', [])
    expect(keys(holds.state)).toEqual(['m2'])
    expect(holds.sends.map((x) => x.key)).toEqual(['send-2'])
  })

  it('puts the earlier messages back, then the page, then the send', () => {
    const prev = transcriptFromView(page([userMessage('m0', 'a'), userMessage('m1', 'hi')]))
    expect(keys(loadTranscript(prev, page([userMessage('m1', 'hi')]), [send()], 'c', []).state)).toEqual(['m0', 'm1', 'send-1'])
  })
})

describe('keepOlder after a turn longer than a page', () => {
  const reply = (id: string, text: string): AssistantMessage => ({ id, role: 'assistant', content: { text }, created_at: '' })
  const tool = (id: string, name: string): AssistantMessage => ({ id, role: 'tool', content: { tool: name, summary: '', is_error: false }, created_at: '' })
  const page = (messages: AssistantMessage[], cursor?: string): AssistantConversationView => ({
    messages, turn_in_flight: false, partial_text: '', pending_approvals: [], last_seq: 14, next_cursor: cursor,
  })
  let prev = transcriptFromView({ ...page([userMessage('m1', 'hi'), userMessage('m2', 'go')], 'm1'), last_seq: 10 })
  prev = applyAssistantEvent(prev, ev({ seq: 11, type: 'text_done', text: 'one' }))
  prev = applyAssistantEvent(prev, ev({ seq: 12, type: 'tool_finished', tool: 'get_items' }))
  prev = applyAssistantEvent(prev, ev({ seq: 13, type: 'text_done', text: 'two' }))
  const keys = (s: TranscriptState) => s.items.map((i) => i.key)

  it('knows the streamed messages the page holds by what they say', () => {
    const s = keepOlder(prev, transcriptFromView(page([tool('m4', 'get_items'), reply('m5', 'two')], 'm4')))
    expect(s.items.map((i) => i.text ?? i.tool)).toEqual(['hi', 'go', 'one', 'get_items', 'two'])
    expect(keys(s).slice(3)).toEqual(['m4', 'm5'])
    expect(s.olderCursor).toBe('m1')
  })

  it('gives a kept streamed message a key no later event can have', () => {
    const s = keepOlder(prev, transcriptFromView({ ...page([tool('m4', 'get_items'), reply('m5', 'two')], 'm4'), last_seq: 0 }))
    const again = applyAssistantEvent(s, ev({ seq: 11, type: 'text_done', text: 'after a restart' }))
    expect(new Set(keys(again)).size).toBe(again.items.length)
    expect(newestStoredId(s.items)).toBe('m5')
  })

  it('takes the page as it is when the two do not line up to the end', () => {
    for (const messages of [
      [tool('m4', 'get_items'), reply('m5', 'other')],
      [tool('m5', 'get_items'), reply('m6', 'two'), reply('m7', 'three')],
      [reply('m5', 'two'), reply('m6', 'three')],
    ]) {
      const fresh = transcriptFromView(page(messages, messages[0].id))
      expect(keepOlder(prev, fresh)).toBe(fresh)
    }
  })

  describe('of many calls to one tool', () => {
    const call = (id: string, summary: string, isError = false): AssistantMessage => ({
      id, role: 'tool', content: { tool: 'get_items', summary, is_error: isError }, created_at: '',
    })
    /** A chat with one stored message, then the calls streamed, each with the summary its start gave ('' for a start not seen). */
    const streamed = (calls: { summary: string; isError?: boolean }[]) =>
      calls.reduce((s, c, n) => {
        const id = `t${n}`
        const started = c.summary ? applyAssistantEvent(s, ev({ seq: 11 + 2 * n, type: 'tool_started', tool_use_id: id, tool: 'get_items', summary: c.summary })) : s
        return applyAssistantEvent(started, ev({ seq: 12 + 2 * n, type: 'tool_finished', tool_use_id: id, tool: 'get_items', is_error: c.isError }))
      }, transcriptFromView({ ...page([userMessage('m1', 'go')], 'm1'), last_seq: 10 }))

    it('notices the calls it missed by their summary', () => {
      const before = streamed([{ summary: 'item 1' }, { summary: 'item 2' }, { summary: 'item 3' }])
      const missed = transcriptFromView(page([call('m5', 'item 4'), call('m6', 'item 5')], 'm5'))
      expect(keepOlder(before, missed)).toBe(missed)
      const none = transcriptFromView(page([call('m3', 'item 2'), call('m4', 'item 3')], 'm3'))
      expect(keepOlder(before, none).items.map((i) => i.summary)).toEqual([undefined, 'item 1', 'item 2', 'item 3'])
    })

    it('notices them by a failure', () => {
      const before = streamed([{ summary: 'item' }, { summary: 'item' }, { summary: 'item' }])
      const missed = transcriptFromView(page([call('m5', 'item'), call('m6', 'item', true)], 'm5'))
      expect(keepOlder(before, missed)).toBe(missed)
    })

    it('goes without a summary that only one side has', () => {
      const before = streamed([{ summary: '' }, { summary: '' }, { summary: 'item 3' }])
      const fresh = transcriptFromView(page([call('m3', 'item 2'), call('m4', 'item 3')], 'm3'))
      expect(keys(keepOlder(before, fresh)).slice(2)).toEqual(['m3', 'm4'])
    })
  })

  it('takes a page with nothing before it as it is', () => {
    const fresh = transcriptFromView(page([tool('m4', 'get_items'), reply('m5', 'two')]))
    expect(keepOlder(prev, fresh)).toBe(fresh)
  })
})

describe('a message sent while a turn runs', () => {
  type Both = { state: TranscriptState; sends: PendingSend[] }
  const view = (over: Partial<AssistantConversationView> = {}): AssistantConversationView => ({
    messages: [userMessage('m1', 'hi')], turn_in_flight: true, partial_text: '', pending_approvals: [], last_seq: 9, can_steer: true, ...over,
  })
  const entry = (id: string, over: Partial<AssistantWaitingMessage> = {}): AssistantWaitingMessage => ({ id, text: 'next', mode: 'next_step', state: 'held', ...over })
  const start = (over: Partial<AssistantConversationView> = {}): Both => ({ state: transcriptFromView(view(over)), sends: [] })
  const sent = (b: Both, key = 'send-1', mode: PendingSend['mode'] = 'next_step', text = 'next'): Both => {
    const next = startSend(b.state, b.sends, { key, chat: 'c', text, tags: [], mode })
    return { state: next.state!, sends: next.sends }
  }

  // What can happen to the chat, each as the hook applies it.
  type Step = (b: Both) => Both
  const listed = (...waiting: AssistantWaitingMessage[]): Step => (b) => receiveEvent(b.state, b.sends, 'c', ev({ seq: 0, type: 'waiting', waiting, busy: true }))
  const stored = (id: string, waiting_id?: string): Step => (b) =>
    receiveEvent(b.state, b.sends, 'c', ev({ seq: 0, type: 'user_message', message: userMessage(id, 'next'), waiting_id }))
  const answered = (key: string, answer: AssistantSendAnswer): Step => (b) => {
    const next = acceptAnswer(b.state, b.sends, key, answer)
    return { state: next.state!, sends: next.sends }
  }
  const read = (over: Partial<AssistantConversationView> = {}, accepted: AcceptedSend[] = []): Step => (b) =>
    loadTranscript(b.state, view(over), b.sends, 'c', [], accepted)

  /** Where the text is on screen: the keys of its bubbles and of its rows. */
  const shown = (b: Both, text = 'next') => ({
    bubbles: b.state.items.filter((i) => i.role === 'user' && i.text === text).map((i) => i.key),
    rows: assistantWaitingRows(b.state.waiting, b.sends, false, '').filter((r) => r.text === text).map((r) => r.key),
  })
  const count = (b: Both, text = 'next') => shown(b, text).bubbles.length + shown(b, text).rows.length

  /** Takes the steps in turn; the message is on screen `times` times after each. */
  const walk = (b: Both, steps: [string, Step][], times = 1): Both => {
    expect(count(b), 'sent').toBe(times)
    return steps.reduce((now, [name, step]) => {
      const next = step(now)
      expect(count(next), `after ${name}`).toBe(times)
      return next
    }, b)
  }

  it('is a row, while one the server will not keep waiting is a bubble', () => {
    const row = sent(start())
    expect(shown(row)).toEqual({ bubbles: [], rows: ['send-1'] })
    expect(row.state.items).toEqual(start().state.items)
    expect(shown(sent(start({ turn_in_flight: false })))).toEqual({ bubbles: ['send-1'], rows: [] })
    expect(shown(sent(start({ can_steer: false })))).toEqual({ bubbles: ['send-1'], rows: [] })
    // Another chat's transcript is loaded: nothing is known of its turn.
    const away = startSend(null, [], { key: 'send-1', chat: 'other', text: 'next', tags: [], mode: 'next_step' })
    expect(away.state).toBeNull()
    expect(away.sends[0]).toMatchObject({ row: false, after: '' })
  })

  it('is not drawn as a bubble by a load, nor taken for a settled message', () => {
    const [row] = sent(start()).sends
    const s = transcriptFromView(view({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')], turn_in_flight: false }))
    // The stored message stands for the bubble, not for the row before it.
    expect(withUnconfirmed(s, [row, { ...row, key: 'send-2', row: false }])).toEqual({ state: s, held: [] })
    expect(drawSend(s, row).items).toBe(s.items)
  })

  it('is on screen once when it waits, whichever of the answer, the events and a load comes first', () => {
    const waits: [string, Step] = ['the list', listed(entry('w1'))]
    const answer: [string, Step] = ['the answer', answered('send-1', { waiting: entry('w1') })]
    const load: [string, Step] = ['a load', read({ waiting: [entry('w1')] })]
    const handed: [string, Step] = ['the hand-over', listed(entry('w1', { state: 'handed' }))]
    const readLoad: [string, Step] = ['a load after it was read', read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')] })]
    const taken: [string, Step][] = [['its message', stored('m2', 'w1')], ['the list without it', listed()]]
    const orders: [string, Step][][] = [
      [waits, answer, handed, ...taken],
      [answer, waits, handed, ...taken],
      [answer, load, handed, ...taken],
      [waits, load, answer, handed, ...taken],
      [load, answer, waits, handed, ...taken],
      [load, waits, handed, answer, ...taken],
      [handed, ...taken, answer],
      [...taken, answer],
      [waits, handed, taken[0], answer, taken[1]],
      [answer, ...taken],
      [readLoad, answer, ...taken],
      [waits, readLoad, answer, ...taken],
      [answer, readLoad, ...taken],
    ]
    for (const order of orders) {
      const end = walk(sent(start()), order)
      expect(shown(end)).toEqual({ bubbles: ['m2'], rows: [] })
      expect(end.sends).toEqual([])
      expect(end.state.waiting).toEqual([])
    }
  })

  it('is on screen once when the turn ended first and it was stored', () => {
    const answer: [string, Step] = ['the answer', answered('send-1', { message: userMessage('m2', 'next') })]
    const event: [string, Step] = ['its message', stored('m2')]
    const load: [string, Step] = ['a load', read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')] })]
    const early: [string, Step] = ['a load from before it', read()]
    for (const order of [
      [answer, event], [event, answer], [load, answer, event], [load, event, answer], [answer, load, event], [early, event, answer],
      [answer, early, event], [early, answer, load],
    ]) {
      const end = walk(sent(start()), order)
      expect(shown(end)).toEqual({ bubbles: ['m2'], rows: [] })
      expect(end.sends).toEqual([])
    }
  })

  it('is on screen once when it was drawn as a bubble and waits after all', () => {
    const waits: [string, Step] = ['the list', listed(entry('w1'))]
    const answer: [string, Step] = ['the answer', answered('send-1', { waiting: entry('w1') })]
    const load: [string, Step] = ['a load', read({ waiting: [entry('w1')] })]
    for (const order of [[waits, answer], [answer, waits], [load, answer], [answer, load]]) {
      const end = walk(sent(start({ turn_in_flight: false })), order)
      expect(shown(end)).toEqual({ bubbles: [], rows: ['w1'] })
      expect(end.sends).toEqual([])
    }
  })

  it('is not lost by a load that was read before it was accepted, and not brought back by one read after it went', () => {
    const before = sent(start())
    const accepted: AcceptedSend[] = [{ send: before.sends[0], entry: entry('w1') }]
    const answer: [string, Step] = ['the answer', answered('send-1', { waiting: entry('w1') })]
    const old = walk(before, [answer, ['the old view', read({}, accepted)], ['the list', listed(entry('w1'))]])
    expect(shown(old).rows).toEqual(['w1'])
    const late = walk(before, [answer, ['the view after it was read', read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')] }, accepted)]])
    expect(shown(late).bubbles).toEqual(['m2'])
    // Listed before its answer, so a view without it was read after it was taken back.
    const claimed = listed(entry('w1'))(before)
    expect(count(read({}, [{ send: claimed.sends[0], entry: entry('w1') }])(answer[1](claimed)))).toBe(0)
    // Another chat's.
    expect(count(read({}, [{ send: { ...before.sends[0], chat: 'other' }, entry: entry('w1') }])(start()))).toBe(0)
  })

  it('stays gone when it was taken back before the answer', () => {
    const gone = listed()(listed(entry('w1'))(sent(start())))
    expect(count(gone)).toBe(0)
    expect(gone.sends).toEqual([])
    expect(count(answered('send-1', { waiting: entry('w1') })(gone))).toBe(0)
  })

  it('two equal ones are two at every moment, also when their answers come the other way round', () => {
    const a = entry('w1')
    const b = entry('w2')
    const one: [string, Step] = ["the first's answer", answered('send-1', { waiting: a })]
    const two: [string, Step] = ["the second's answer", answered('send-2', { waiting: b })]
    const swapped: [string, Step][] = [["the first's answer", answered('send-1', { waiting: b })], ["the second's answer", answered('send-2', { waiting: a })]]
    const first: [string, Step] = ['the first listed', listed(a)]
    const both: [string, Step] = ['both listed', listed(a, b)]
    for (const order of [
      [first, one, both, two], [first, one, two, both], [one, first, both, two], [both, two, one], [first, two, one, both],
      [first, swapped[1], both, swapped[0]], [swapped[1], first, swapped[0], both], [first, swapped[0], swapped[1], both],
    ]) {
      const end = walk(sent(sent(start()), 'send-2'), order, 2)
      expect(shown(end)).toEqual({ bubbles: [], rows: ['w1', 'w2'] })
      expect(end.sends).toEqual([])
    }
  })

  it('goes from the list with the message that was given to Claude Code, not with an equal one behind it', () => {
    const now = sent(sent(start()), 'send-2', 'now')
    const list = listed(entry('w2', { mode: 'now', state: 'handed' }), entry('w1'))(now)
    const next = stored('m2', 'w2')(list)
    expect(shown(next)).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    expect(next.sends.map((x) => x.key)).toEqual(['send-1'])
  })

  it("leaves this tab's send when the message is another tab's", () => {
    const b = sent(start({ waiting: [entry('w1', { state: 'handed' })] }))
    expect(shown(b).rows).toEqual(['w1', 'send-1'])
    expect(shown(stored('m2', 'w1')(b))).toEqual({ bubbles: ['m2'], rows: ['send-1'] })
  })

  it('takes the place of the failed row it is a retry of, but the same words sent anew do not', () => {
    const failed = start({ turn_in_flight: false, waiting: [entry('w1', { state: 'failed' })] })
    walk(failed, [['its message', stored('m2', 'w1')], ['the list without it', listed()]])
    // Another tab sent the same words as a message of their own.
    expect(shown(stored('m2')(failed))).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    // A load while the retry was being sent held both; its message, announced again, says which row it was.
    const both = read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')], waiting: failed.state.waiting })(failed)
    expect(shown(stored('m2', 'w1')(both))).toEqual({ bubbles: ['m2'], rows: [] })
    expect(shown(stored('m2')(sent(failed)))).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    // Sent anew while a turn runs: a row beside the failed one until the list holds both.
    const again = sent(start({ waiting: [entry('w1', { state: 'failed' })] }))
    expect(shown(again).rows).toEqual(['w1', 'send-1'])
    expect(shown(listed(entry('w1', { state: 'failed' }))(again)).rows).toEqual(['w1', 'send-1'])
  })

  it("leaves a send made before its chat was loaded when another tab retries a failed message with its words", () => {
    const { sends } = startSend(null, [], { key: 'send-1', chat: 'c', text: 'next', tags: [], mode: 'next_step' })
    const b = read({ waiting: [entry('w1', { state: 'failed' })] })({ ...start(), sends })
    expect(shown(b)).toEqual({ bubbles: ['send-1'], rows: ['w1'] })
    expect(shown(stored('m2', 'w1')(b))).toEqual({ bubbles: ['send-1', 'm2'], rows: [] })
  })

  it('a message that never waited settles the send that waits for nothing', () => {
    const waits = listed(entry('w1'))(sent(start()))
    const two = sent({ ...waits, state: { ...waits.state, turnInFlight: false } }, 'send-2')
    expect(shown(two)).toEqual({ bubbles: ['send-2'], rows: ['w1'] })
    const next = stored('m2')(two)
    expect(shown(next)).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    expect(next.sends.map((x) => x.key)).toEqual(['send-1'])
  })

  it('a now message whose stop ended the process leaves the list for its bubble', () => {
    const now = listed(entry('w1', { mode: 'now' }))(sent(start(), 'send-1', 'now'))
    const answer: [string, Step] = ['the answer', answered('send-1', { message: userMessage('m2', 'next') })]
    const event: [string, Step] = ['its message', stored('m2', 'w1')]
    const gone: [string, Step] = ['the list without it', listed()]
    const early: [string, Step] = ['a load from before it', read({ waiting: [entry('w1', { mode: 'now' })] })]
    const late: [string, Step] = ['a load', read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')] })]
    for (const order of [[answer, event, gone], [event, answer, gone], [answer, early, event, gone], [answer, late, event, gone]]) {
      const end = walk(now, order)
      expect(shown(end)).toEqual({ bubbles: ['m2'], rows: [] })
      expect(end.sends).toEqual([])
    }
    // The entry was another tab's equal message: its row stays, and this one's comes with its announcement.
    const other = stored('m2')(answer[1](now))
    expect(shown(other)).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    expect(other.sends).toEqual([])
    const held = read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')], waiting: now.state.waiting })(answer[1](now))
    expect(shown(held)).toEqual({ bubbles: ['m2'], rows: ['w1'] })
    expect(held.sends).toEqual([])
    // Or with the load or the list that shows that entry gone.
    expect(shown(read()(answer[1](now)))).toEqual({ bubbles: ['send-1'], rows: [] })
    expect(shown(gone[1](answer[1](now)))).toEqual({ bubbles: ['send-1'], rows: [] })
  })

  describe("beside another tab's equal message, which waits for the turn this one opens", () => {
    const theirs = entry('w1', { mode: 'when_finished' })
    const opened = () => sent(start({ turn_in_flight: false }), 'send-1', 'when_finished')
    const list: [string, Step] = ['theirs listed', listed(theirs)]
    const event: [string, Step] = ['its message', stored('m2')]
    const answer: [string, Step] = ['the answer', answered('send-1', { message: userMessage('m2', 'next') })]
    const load: [string, Step] = ['a load', read({ messages: [userMessage('m1', 'hi'), userMessage('m2', 'next')], waiting: [theirs] })]
    const rest: [string, Step][] = [
      ['their hand-over', listed({ ...theirs, state: 'handed' })],
      ['their message', stored('m3', 'w1')],
      ['the list without it', listed()],
    ]

    it('both stay on screen from the first word of which is which', () => {
      // The list alone does not tell: the entry may as well be this tab's message, so the two show as one until then.
      const after = list[1](opened())
      expect(shown(after)).toEqual({ bubbles: [], rows: ['w1'] })
      for (const [first, ...order] of [[event, answer, ...rest], [answer, event, ...rest], [load, answer, event, ...rest], [event, ...rest, answer], [answer, load, ...rest]]) {
        const known = first[1](after)
        expect(shown(known).rows, first[0]).toEqual(['w1'])
        const end = walk(known, order, 2)
        expect(shown(end)).toEqual({ bubbles: ['m2', 'm3'], rows: [] })
        expect(end.sends).toEqual([])
      }
    })

    it('both are there from the list on when this one was answered or announced before it', () => {
      for (const [before, ...order] of [[answer, list, event, ...rest], [event, list, answer, ...rest]]) {
        const [next, ...later] = order
        expect(shown(walk(next[1](before[1](opened())), later, 2))).toEqual({ bubbles: ['m2', 'm3'], rows: [] })
      }
    })

    it('this one comes back when theirs was taken back', () => {
      const end = walk(opened(), [list, ['the list without it', listed()], answer, event])
      expect(shown(end)).toEqual({ bubbles: ['m2'], rows: [] })
      const loaded = walk(opened(), [list, ['a load without it', read()], event, answer])
      expect(shown(loaded)).toEqual({ bubbles: ['m2'], rows: [] })
      // The entry was this one after all: its answer says so, and it does not come back.
      expect(count(answered('send-1', { waiting: theirs })(listed()(list[1](opened()))))).toBe(0)
    })

    it('a row of this tab is taken for the entry before a bubble', () => {
      const two = sent(opened(), 'send-2', 'when_finished')
      expect(shown(two)).toEqual({ bubbles: ['send-1'], rows: ['send-2'] })
      const end = walk(two, [list, event, answer, ["the row's answer", answered('send-2', { waiting: theirs })], ...rest], 2)
      expect(shown(end)).toEqual({ bubbles: ['m2', 'm3'], rows: [] })
      expect(shown(list[1](two))).toEqual({ bubbles: ['send-1'], rows: ['w1'] })
    })
  })

  it('goes on the list where the server puts it', () => {
    const b = sent(sent(start({ waiting: [entry('w0', { text: 'a' })] })), 'send-2', 'now', 'b')
    const next = answered('send-2', { waiting: entry('w2', { text: 'b', mode: 'now' }) })(answered('send-1', { waiting: entry('w1') })(b))
    expect(next.state.waiting.map((w) => w.id)).toEqual(['w2', 'w0', 'w1'])
  })

  it('is settled without its transcript, and an answer to a settled send changes nothing', () => {
    const b = sent(start())
    expect(acceptAnswer(null, b.sends, 'send-1', { waiting: entry('w1') })).toEqual({ state: null, sends: [] })
    const away = acceptAnswer(null, b.sends, 'send-1', { message: userMessage('m2', 'next') })
    expect(shown(read()({ state: b.state, sends: away.sends }))).toEqual({ bubbles: ['send-1'], rows: [] })
    expect(acceptAnswer(b.state, [], 'send-1', { waiting: entry('w1') })).toEqual({ state: b.state, sends: [] })
  })

  it("leaves another chat's sends alone", () => {
    const other: PendingSend = { key: 'send-9', chat: 'other', text: 'next', tags: [], after: '', mode: 'next_step', row: true, waitingId: 'w1' }
    const next = listed(entry('w1'))({ ...start(), sends: [other] })
    expect(next.sends).toEqual([other])
    expect(listed()(next).sends).toEqual([other])
    expect(loadTranscript(null, view(), [other], 'c', []).sends).toEqual([other])
  })

  it('shows a chat still being loaded with the bubbles of its sends, as busy', () => {
    const { sends } = sent(sent(start()), 'send-2', 'now', 'b')
    expect(unloadedTranscript([])).toBeNull()
    expect(unloadedTranscript(sends)).toMatchObject({ items: [], turnInFlight: true })
    expect(unloadedTranscript([{ ...sends[0], row: false }])?.items.map((i) => i.key)).toEqual(['send-1'])
  })
})
