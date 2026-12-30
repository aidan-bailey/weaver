import { AxiosError, type AxiosResponse } from 'axios'
import type { TFunction } from 'i18next'
import { describe, expect, it } from 'vitest'
import type { AssistantWaitingMessage } from '@/api/assistantTypes'
import type { PendingSend } from './assistantTranscript'
import { assistantWaitingRows, sendErrorText, waitingActionError } from './assistantWaiting'

const ENDED = 'ended first'

function entry(id: string, over: Partial<AssistantWaitingMessage> = {}): AssistantWaitingMessage {
  return { id, text: 'next', mode: 'next_step', state: 'held', ...over }
}

function send(key: string, over: Partial<PendingSend> = {}): PendingSend {
  return { key, chat: 'c', text: 'next', tags: [], after: '', mode: 'next_step', row: true, ...over }
}

describe('assistantWaitingRows', () => {
  const keys = (waiting: AssistantWaitingMessage[], sends: PendingSend[]) =>
    assistantWaitingRows(waiting, sends, false, ENDED).map((r) => [r.kind, r.key])

  it('makes a row of each listed message, in the order of the list', () => {
    const list = [
      entry('w1', { text: 'a', mode: 'now', state: 'handed' }),
      entry('w2', { text: 'b' }),
      entry('w3', { text: 'c', mode: 'when_finished' }),
      entry('w4', { text: 'd', state: 'failed' }),
    ]
    const base = { kind: 'waiting', error: null, mine: false, pending: false }
    expect(assistantWaitingRows(list, [], false, ENDED)).toEqual([
      { ...base, key: 'w1', id: 'w1', text: 'a', mode: 'now', held: false, why: '', retry: null },
      { ...base, key: 'w2', id: 'w2', text: 'b', mode: 'next_step', held: true, why: '', retry: null },
      { ...base, key: 'w3', id: 'w3', text: 'c', mode: 'when_finished', held: true, why: '', retry: null },
      { ...base, key: 'w4', id: 'w4', text: 'd', mode: 'next_step', held: false, why: ENDED, retry: 'same' },
    ])
  })

  it('puts a send the list does not hold after it, in the order sent', () => {
    const rows = assistantWaitingRows([entry('w1', { text: 'a' })], [send('send-1'), send('send-2', { mode: 'now' })], false, ENDED)
    expect(rows.map((r) => [r.kind, r.key, r.mode, r.pending])).toEqual([
      ['waiting', 'w1', 'next_step', false],
      ['sending', 'send-1', 'next_step', true],
      ['sending', 'send-2', 'now', true],
    ])
  })

  it('has the screen picks of a message, which may be all it holds', () => {
    const picks = [{ screen_number: 1, title: 'Layout', choice: 'a', text: 'A' }]
    const rows = assistantWaitingRows([entry('w1', { text: '', picks }), entry('w2', { text: 'b' })], [send('send-1', { text: '', mode: 'now', picks })], false, ENDED)
    expect(rows.map((r) => [r.key, r.text, r.picks])).toEqual([['w1', '', picks], ['w2', 'b', undefined], ['send-1', '', picks]])
  })

  it('leaves out the sends that are messages of the transcript', () => {
    expect(keys([], [send('send-1', { row: false }), send('send-2', { row: undefined })])).toEqual([])
  })

  it('hides a send once its entry is listed, and lets nothing act on it until the answer', () => {
    const rows = assistantWaitingRows([entry('w1')], [send('send-1', { text: ' next\n' })], false, ENDED)
    expect(rows).toHaveLength(1)
    expect(rows[0]).toMatchObject({ kind: 'waiting', key: 'w1', mine: true, pending: true })
  })

  it('hides only one of two equal sends for one entry', () => {
    const two = [send('send-1'), send('send-2')]
    expect(keys([entry('w1')], two)).toEqual([['waiting', 'w1'], ['sending', 'send-2']])
    expect(keys([entry('w1'), entry('w2')], two)).toEqual([['waiting', 'w1'], ['waiting', 'w2']])
  })

  it('keeps a send beside an entry with another text or mode, one from before it and one another send has', () => {
    const both = (w: AssistantWaitingMessage, x: PendingSend, others: PendingSend[] = []) => keys([w], [x, ...others])
    const shown = [['waiting', 'w1'], ['sending', 'send-1']]
    expect(both(entry('w1', { text: 'other' }), send('send-1'))).toEqual(shown)
    expect(both(entry('w1', { mode: 'now' }), send('send-1'))).toEqual(shown)
    expect(both(entry('w1', { state: 'failed' }), send('send-1', { known: ['w1'] }))).toEqual(shown)
    expect(both(entry('w1'), send('send-1'), [send('send-2', { waitingId: 'w1' })])).toEqual(shown)
  })

  it('never takes a failed message for a send, also when the send was made before its chat was loaded', () => {
    expect(keys([entry('w1', { state: 'failed' })], [send('send-1')])).toEqual([['waiting', 'w1'], ['sending', 'send-1']])
    expect(keys([entry('w1', { state: 'failed' })], [send('send-1', { waitingId: 'w1' })])).toEqual([['waiting', 'w1']])
  })

  it('keeps a send with its entry when Send now changed the mode of that', () => {
    expect(keys([entry('w1', { mode: 'now' })], [send('send-1', { waitingId: 'w1' })])).toEqual([['waiting', 'w1']])
  })

  it('says that a held next step waits for the approval, and nothing else does', () => {
    const list = [
      entry('w1'),
      entry('w2', { state: 'handed' }),
      entry('w3', { state: 'failed' }),
      entry('w4', { mode: 'when_finished' }),
      entry('w5', { mode: 'now' }),
    ]
    const waits = (approval: boolean) =>
      assistantWaitingRows(list, [send('send-1', { text: 'x' })], approval, ENDED).filter((r) => r.forApproval).map((r) => r.key)
    expect(waits(true)).toEqual(['w1'])
    expect(waits(false)).toEqual([])
  })
})

const refusal = (error_key: string) =>
  new AxiosError('refused', undefined, undefined, undefined, { status: 409, data: { error: { error_key } } } as AxiosResponse)

describe('sendErrorText', () => {
  const t = ((key: string) => (key.startsWith('errors.') ? `said ${key.slice(7)}` : key)) as unknown as TFunction

  it('says nothing of a turn that was running to a box that locks while one does', () => {
    expect(sendErrorText(refusal('assistant_turn_in_flight'), null, t)).toBeNull()
  })

  it('says it to a box that stays open, which would get its text back with no word', () => {
    expect(sendErrorText(refusal('assistant_turn_in_flight'), 'next_step', t)).toBe('said assistant_turn_in_flight')
  })

  it('says why any other send failed', () => {
    for (const mode of [null, 'now'] as const) {
      expect(sendErrorText(refusal('assistant_steer_unavailable'), mode, t)).toBe('said assistant_steer_unavailable')
      expect(sendErrorText(new Error('network'), mode, t)).toBe('assistant.sendFailed')
    }
  })
})

describe('waitingActionError', () => {
  const t = ((key: string) => (key === 'errors.assistant_steer_unavailable' ? 'not now' : key)) as unknown as TFunction

  it('says nothing when the message was read first', () => {
    expect(waitingActionError(refusal('assistant_message_not_held'), t)).toBeNull()
    expect(waitingActionError(refusal('assistant_message_not_waiting'), t)).toBeNull()
  })

  it('says why any other action failed', () => {
    expect(waitingActionError(refusal('assistant_steer_unavailable'), t)).toBe('not now')
    expect(waitingActionError(new Error('network'), t)).toBe('agent.reply.actionFailed')
  })
})
