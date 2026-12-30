import { describe, expect, it } from 'vitest'
import type { AssistantConversationView, AssistantEvent, AssistantMessage, AssistantWaitingMessage } from '@/api/assistantTypes'
import { assistantBox, escapeAction, noticeOver, rowNotice, stopEnded, stopMark } from './assistantBox'
import { applyAssistantEvent, EMPTY_TRANSCRIPT, loadTranscript, type TranscriptState } from './assistantTranscript'

describe('assistantBox', () => {
  const chat = (canSteer: boolean, turnInFlight: boolean) => ({ canSteer, turnInFlight })

  it('is open with the modes and no Stop when no turn runs', () => {
    expect(assistantBox(chat(true, false), false)).toEqual({ busy: false, menu: { idle: true }, stop: null })
  })

  it('stays open while a turn runs, with Stop', () => {
    expect(assistantBox(chat(true, true), false)).toEqual({ busy: false, menu: { idle: false }, stop: { busy: false } })
    expect(assistantBox(chat(true, true), true)).toEqual({ busy: false, menu: { idle: false }, stop: { busy: true } })
  })

  it('offers no Stop once the turn is over, though a stop is still out', () => {
    expect(assistantBox(chat(true, false), true).stop).toBeNull()
  })

  it('is as it was where the chat cannot be steered: locked while a turn runs, no modes, no Stop', () => {
    for (const stopping of [false, true]) {
      expect(assistantBox(chat(false, true), stopping)).toEqual({ busy: true, menu: null, stop: null })
      expect(assistantBox(chat(false, false), stopping)).toEqual({ busy: false, menu: null, stop: null })
    }
    expect(assistantBox(null, false)).toEqual({ busy: false, menu: null, stop: null })
  })

  it('is locked while the chat is being made', () => {
    expect(assistantBox(chat(false, false), false, true).busy).toBe(true)
    expect(assistantBox(chat(true, false), false, true).busy).toBe(true)
    expect(assistantBox(null, false, true).busy).toBe(true)
  })
})

describe('the end of a stop', () => {
  let seq = 0
  const event = (over: Partial<AssistantEvent> & Pick<AssistantEvent, 'type'>): AssistantEvent => {
    seq += 1
    return { seq, at: `2026-12-30T10:00:${String(seq).padStart(2, '0')}Z`, ...over }
  }
  // Ids that sort before a streamed item's key, as the server's do.
  const user = (id: string): AssistantMessage => ({ id, role: 'user', content: { text: id }, created_at: '' })
  const stopped = (id: string): AssistantMessage => ({ id, role: 'assistant', content: { text: '', interrupted: true }, created_at: '' })
  const load = (prev: TranscriptState | null, messages: AssistantMessage[], turn_in_flight = true): TranscriptState =>
    loadTranscript(
      prev,
      { messages, turn_in_flight, partial_text: '', pending_approvals: [], can_steer: true, last_seq: seq } satisfies AssistantConversationView,
      [],
      'c',
      [],
    ).state
  const after = (s: TranscriptState, ...events: AssistantEvent[]) => events.reduce(applyAssistantEvent, s)
  const running = () => load(null, [user('0-1')])

  it('is not there while the turn goes on', () => {
    const s = running()
    const mark = stopMark(s)
    expect(stopEnded(mark, s)).toBe(false)
    expect(stopEnded(mark, after(s, event({ type: 'text_delta', text: 'a' })))).toBe(false)
    // The stopped reply comes just before the end.
    expect(stopEnded(mark, after(s, event({ type: 'text_done', text: 'a', stopped: true })))).toBe(false)
  })

  it('is the end of the turn, also when the next one has begun', () => {
    const s = running()
    const mark = stopMark(s)
    expect(stopEnded(mark, after(s, event({ type: 'turn_done', stopped: true })))).toBe(true)
    const next = after(s, event({ type: 'turn_done', stopped: true, busy: true }), event({ type: 'text_delta', text: 'b' }))
    expect(next.turnInFlight).toBe(true)
    expect(stopEnded(mark, next)).toBe(true)
  })

  it('stays known through a load, for an interrupt that is answered after it', () => {
    const s = running()
    const mark = stopMark(s)
    const next = after(s, event({ type: 'turn_done', busy: true }))
    expect(stopEnded(mark, load(next, [user('0-1'), user('0-2')]))).toBe(true)
  })

  it("is not an earlier turn's end", () => {
    const s = after(running(), event({ type: 'turn_done', busy: true }))
    const mark = stopMark(s)
    expect(stopEnded(mark, s)).toBe(false)
    expect(stopEnded(mark, load(s, [user('0-1')]))).toBe(false)
    expect(stopEnded(mark, after(s, event({ type: 'turn_done', busy: true })))).toBe(true)
  })

  it("is not an earlier turn's end that is streamed again after a load", () => {
    const before = running()
    const end = event({ type: 'turn_done', busy: true })
    const s = after(before, end)
    const mark = stopMark(s)
    // Read afresh, as after a visit to another chat, from before that end.
    const again = after({ ...load(null, [user('0-1')]), lastSeq: 0 }, end)
    expect(again.lastEnd).toBe(s.lastEnd)
    expect(stopEnded(mark, again)).toBe(false)
  })

  it('is known from a load that passed it, by the stopped reply', () => {
    const s = running()
    const mark = stopMark(s)
    expect(stopEnded(mark, load(null, [user('0-1')], false))).toBe(true)
    expect(stopEnded(mark, load(null, [user('0-1'), stopped('0-2'), user('0-3')]))).toBe(true)
    expect(stopEnded(mark, load(s, [user('0-1'), stopped('0-2'), user('0-3')]))).toBe(true)
  })

  it("is not taken from an earlier stop's reply", () => {
    // Loaded with one, then a second streamed: the load that follows gives that one a stored id.
    const s = after(
      load(null, [user('0-1'), stopped('0-2'), user('0-3')]),
      event({ type: 'text_done', text: '', stopped: true }),
      event({ type: 'turn_done', stopped: true, busy: true }),
    )
    const mark = stopMark(s)
    const messages = [user('0-1'), stopped('0-2'), user('0-3'), stopped('0-4')]
    expect(stopEnded(mark, load(null, messages))).toBe(false)
    expect(stopEnded(mark, load(null, [...messages, stopped('0-5')]))).toBe(true)
  })
})

describe('the end of a notice', () => {
  const chat = (...waiting: [string, AssistantWaitingMessage['state']][]): TranscriptState => ({
    ...EMPTY_TRANSCRIPT,
    turnInFlight: true,
    waiting: waiting.map(([id, state]) => ({ id, text: id, mode: 'next_step', state })),
  })

  it("is not there while the row is as it was when its action failed, whatever becomes of the others", () => {
    const about = rowNotice(chat(['w1', 'failed'], ['w2', 'held']), 'w1')
    expect(noticeOver(about, chat(['w1', 'failed'], ['w2', 'held']))).toBe(false)
    expect(noticeOver(about, chat(['w1', 'failed']))).toBe(false)
    // The chat is not read, so nothing is known of the row.
    expect(noticeOver(about, null)).toBe(false)
  })

  it('is the row gone from the list, or in another state', () => {
    const about = rowNotice(chat(['w1', 'failed']), 'w1')
    expect(noticeOver(about, chat())).toBe(true)
    expect(noticeOver(about, chat(['w2', 'failed']))).toBe(true)
    expect(noticeOver(about, chat(['w1', 'handed']))).toBe(true)
  })

  it('has come already when the row had left before the action failed', () => {
    expect(noticeOver(rowNotice(chat(), 'w1'), chat())).toBe(true)
  })

  it("is, for a stop, the end of the turn it was about, and nothing a row does", () => {
    const s = chat(['w1', 'held'])
    const about = { stop: stopMark(s) }
    expect(noticeOver(about, s)).toBe(false)
    expect(noticeOver(about, chat())).toBe(false)
    expect(noticeOver(about, null)).toBe(false)
    expect(noticeOver(about, { ...s, turnInFlight: false })).toBe(true)
    expect(noticeOver(about, { ...s, lastEnd: '9 later' })).toBe(true)
  })
})

describe('escapeAction', () => {
  const press = { repeat: false, isComposing: false }

  it('closes the chat when no reply can be stopped', () => {
    expect(escapeAction(null, press)).toBe('close')
    expect(escapeAction(undefined, press)).toBe('close')
  })

  it('stops a running reply, once, and leaves the chat open', () => {
    expect(escapeAction({ busy: false }, press)).toBe('stop')
    expect(escapeAction({ busy: true }, press)).toBeNull()
  })

  it('does nothing for a key held on, or for one that ends a composition', () => {
    for (const stop of [null, { busy: false }, { busy: true }]) {
      expect(escapeAction(stop, { ...press, repeat: true })).toBeNull()
      expect(escapeAction(stop, { ...press, isComposing: true })).toBeNull()
    }
  })
})
