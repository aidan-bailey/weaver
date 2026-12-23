import { describe, expect, it } from 'vitest'
import type { LoomSendMode, Turn, TurnFrom, Undelivered } from '@/api/loomTypes'
import type { ChatSendMode } from './sendMode'
import {
  accept,
  adopt,
  anchor,
  begin,
  cancelled,
  carries,
  drop,
  fail,
  HANDED_WAIT_MS,
  hasSendModes,
  hide,
  inConversation,
  nextRead,
  NO_SENDS,
  noticeStands,
  observe,
  reachesBack,
  rows,
  sendFailure,
  settle,
  type SendsState,
} from './agentSends'

const AT = '2026-12-22T10:00:00Z'
const BEFORE = '2026-12-22T09:59:59Z'
const AFTER = '2026-12-22T10:00:01Z'

interface SendOpts {
  key?: string
  text?: string
  mode?: ChatSendMode | null
  knownIds?: string[]
  sinceTurn?: number
}

function send(opts: SendOpts = {}, state: SendsState = NO_SENDS): SendsState {
  const { key = 'k', text = 'hello', mode = 'when_finished', knownIds = [], sinceTurn = -1 } = opts
  return begin(state, { key, text, mode, knownIds, sinceTurn })
}

/** A send loom took under `id`. */
function accepted(opts: SendOpts = {}, id = 'a', modes = true): SendsState {
  return accept(send(opts), opts.key ?? 'k', { id, command: false }, { follow: true, modes }, 500)
}

/** `observe` with a view read just now. */
function look(state: SendsState, list: Undelivered[] | null | undefined, now: number): SendsState {
  return observe(state, list, now, now)
}

function turn(id: number, at: string, text: string, from: TurnFrom = 'you', cut = false): Turn {
  return { id, at, from, name: '', text, cut, command: false, partial: false, items: null }
}

function entry(id: string, extra: Partial<Undelivered> = {}): Undelivered {
  return { id, text: 'hello', mode: 'when_finished' as LoomSendMode, queued: AT, held: true, ...extra }
}

const httpError = (status: number) => ({ response: { status } })

describe('hasSendModes', () => {
  it('is whether the session has the undelivered key', () => {
    expect(hasSendModes({})).toBe(false)
    expect(hasSendModes({ undelivered: null })).toBe(true)
    expect(hasSendModes({ undelivered: [] })).toBe(true)
  })
})

describe('sendFailure', () => {
  it('tells a refusal from an unanswered POST', () => {
    expect(sendFailure(httpError(409))).toBe('refused')
    expect(sendFailure(httpError(500))).toBe('unanswered')
    expect(sendFailure(httpError(503))).toBe('unanswered')
    expect(sendFailure(new Error('timeout'))).toBe('unanswered')
    expect(sendFailure(null)).toBe('unanswered')
    expect(sendFailure(httpError(400))).toBe('other')
    expect(sendFailure(httpError(403))).toBe('other')
  })
})

describe('a send before loom answers', () => {
  it('is one sending row of this browser', () => {
    expect(rows(send({ mode: 'next_step' }), null, [])).toEqual([
      {
        key: 'k',
        kind: 'sending',
        text: 'hello',
        mode: 'next_step',
        id: '',
        held: false,
        error: null,
        why: '',
        retry: null,
        mine: true,
        pending: true,
      },
    ])
  })

  it('keeps the order sent', () => {
    const state = send({ key: 'two', text: 'second' }, send({ key: 'one', text: 'first' }))
    expect(rows(state, null, []).map((r) => r.text)).toEqual(['first', 'second'])
  })

  it('is gone once dropped', () => {
    expect(rows(drop(send(), 'k'), null, [])).toEqual([])
    const state = send()
    expect(drop(state, 'other')).toBe(state)
  })
})

describe('a send loom lists before the POST answers', () => {
  it('is drawn once, as waiting', () => {
    const drawn = rows(send(), [entry('n')], [])
    expect(drawn).toHaveLength(1)
    expect(drawn[0]).toMatchObject({ key: 'k', kind: 'waiting', id: 'n', mine: true, mode: 'when_finished' })
  })

  it('keeps the mode of a now send', () => {
    expect(rows(send({ mode: 'now' }), [entry('n')], [])).toMatchObject([{ kind: 'waiting', mode: 'now', mine: true }])
  })

  it('takes an entry of no mode or when_finished for a send without a mode', () => {
    for (const mode of ['', 'when_finished'] as const) {
      expect(rows(send({ mode: null }), [entry('n', { mode })], [])).toMatchObject([{ kind: 'waiting', mine: true }])
    }
  })

  it('leaves an entry listed before the send', () => {
    const drawn = rows(send({ knownIds: ['n'] }), [entry('n')], [])
    expect(drawn.map((r) => [r.kind, r.mine])).toEqual([
      ['waiting', false],
      ['sending', true],
    ])
  })

  it('leaves an entry another send has, or one with another text or mode', () => {
    const state = send({ key: 'two' }, accepted({ key: 'one' }, 'n'))
    expect(rows(state, [entry('n')], []).map((r) => [r.key, r.kind])).toEqual([
      ['one', 'waiting'],
      ['two', 'sending'],
    ])
    const list = [entry('m', { text: 'something else' }), entry('o', { mode: 'next_step' })]
    expect(rows(send(), list, []).map((r) => r.kind)).toEqual(['waiting', 'waiting', 'sending'])
  })

  it('gives one entry to one send, and one send one entry', () => {
    const two = send({ key: 'two' }, send({ key: 'one' }))
    expect(rows(two, [entry('n')], []).map((r) => [r.key, r.kind])).toEqual([
      ['one', 'waiting'],
      ['two', 'sending'],
    ])
    expect(rows(send(), [entry('n'), entry('m')], []).map((r) => [r.id, r.mine])).toEqual([
      ['n', true],
      ['m', false],
    ])
  })
})

describe('a row whose POST is unanswered', () => {
  it('is pending, also once it is drawn as the entry loom lists', () => {
    expect(rows(send(), [entry('n')], [])).toMatchObject([{ kind: 'waiting', id: 'n', pending: true }])
  })

  it('is no other row', () => {
    for (const state of [accepted(), NO_SENDS]) {
      expect(rows(state, [entry('a')], [])).toMatchObject([{ kind: 'waiting', pending: false }])
    }
    expect(rows(accepted(), [], [])).toMatchObject([{ kind: 'handed', pending: false }])
    expect(rows(fail(send(), 'k', httpError(409)), [], [])).toMatchObject([{ kind: 'failed', pending: false }])
  })
})

describe('a failed send', () => {
  it('offers the same send again', () => {
    const error = httpError(503)
    const [row] = rows(fail(send(), 'k', error), null, [])
    expect(row).toMatchObject({ kind: 'failed', retry: 'same', error, mine: true })
  })

  it('offers when_finished after a refusal of another mode', () => {
    const [row] = rows(fail(send({ mode: 'next_step' }), 'k', httpError(409)), null, [])
    expect(row.retry).toBe('when_finished')
  })

  it('offers the same after a refusal of when_finished or of no mode', () => {
    for (const mode of ['when_finished', null] as const) {
      const [row] = rows(fail(send({ mode }), 'k', httpError(409)), null, [])
      expect(row.retry).toBe('same')
    }
  })
})

describe('accept', () => {
  it('draws the message from the list, once', () => {
    const state = accepted()
    const list = [entry('a')]
    const drawn = rows(state, list, [])
    expect(drawn).toHaveLength(1)
    expect(drawn[0]).toMatchObject({ key: 'k', kind: 'waiting', id: 'a', held: true, mine: true, retry: null, why: '' })
  })

  it("draws another sender's entry as not this browser's", () => {
    const drawn = rows(NO_SENDS, [entry('a')], [])
    expect(drawn).toHaveLength(1)
    expect(drawn[0]).toMatchObject({ key: 'a', kind: 'waiting', mine: false, mode: 'when_finished' })
  })

  it('keeps the mode of a now send that loom lists as when_finished', () => {
    const [row] = rows(accepted({ mode: 'now' }), [entry('a')], [])
    expect(row.mode).toBe('now')
  })

  it('keeps nothing of a command', () => {
    const state = accept(send(), 'k', { id: '', command: true }, { follow: true, modes: true }, 500)
    expect(rows(state, null, [])).toEqual([])
  })

  it('keeps nothing where there is no transcript to follow it in', () => {
    const state = accept(send(), 'k', { id: 'a', command: false }, { follow: false, modes: true }, 500)
    expect(rows(state, [], [])).toEqual([])
  })

  it('keeps nothing of a message loom with modes answered no id for', () => {
    const state = accept(send(), 'k', { id: '', command: false }, { follow: true, modes: true }, 500)
    expect(state.sends).toEqual([])
  })

  it('follows a message of a loom without modes by its text alone', () => {
    const state = accepted({ mode: null }, '', false)
    expect(rows(state, undefined, [])).toMatchObject([{ kind: 'handed', text: 'hello', id: '' }])
  })
})

describe('observe', () => {
  it('copies when loom queued the message', () => {
    const state = look(accepted(), [entry('a')], 1000)
    expect(state.sends[0]).toMatchObject({ queued: AT, leftAt: null })
  })

  it('notes when the message left the list, once, and clears it if it is back', () => {
    const listed = look(accepted(), [entry('a')], 1000)
    const left = look(listed, null, 2000)
    expect(left.sends[0].leftAt).toBe(2000)
    expect(look(left, [], 3000)).toBe(left)
    expect(look(left, [entry('a')], 3000).sends[0].leftAt).toBeNull()
  })

  it('returns the state it was given when nothing changes', () => {
    const state = look(accepted(), [entry('a')], 1000)
    expect(look(state, [entry('a')], 2000)).toBe(state)
    const sending = send()
    expect(look(sending, [], 1000)).toBe(sending)
  })

  it('draws a message that left the list until its turn is read, never twice', () => {
    const state = look(look(accepted(), [entry('a')], 1000), [], 2000)
    expect(rows(state, [], [])).toMatchObject([{ kind: 'handed', text: 'hello', mine: true }])
    expect(rows(state, [], [turn(1, AFTER, 'hello')])).toEqual([])
  })

  it("leaves no row when another sender's entry leaves", () => {
    const state = look(NO_SENDS, [entry('b')], 1000)
    expect(rows(look(state, [], 2000), [], [])).toEqual([])
  })

  it('shows loom reason for a failed entry, with a retry only for this browser', () => {
    const list = [entry('a', { failed: 'the session ended' })]
    expect(rows(look(accepted(), list, 1000), list, [])).toMatchObject([
      { kind: 'waiting', why: 'the session ended', retry: 'same' },
    ])
    expect(rows(NO_SENDS, list, [])).toMatchObject([{ why: 'the session ended', retry: null }])
  })

  it('never takes a failed message for one Claude read', () => {
    const list = [entry('a', { mode: 'next_step', failed: 'the session ended' })]
    const failed = look(accepted({ mode: 'next_step' }), list, 1000)
    // loom drops a failed entry after 10 minutes
    const gone = look(failed, [], 2000)
    expect(rows(gone, [], [])).toEqual([])
    expect(settle(gone, [], 2000 + HANDED_WAIT_MS, true).steered).toEqual([])
  })
})

describe('a view read before loom had the message', () => {
  const at2000 = () => accept(send(), 'k', { id: 'a', command: false }, { follow: true, modes: true }, 2000)

  it('never says it left', () => {
    const state = at2000()
    expect(state.sends[0].acceptedAt).toBe(2000)
    expect(observe(state, [], 3000, 1999)).toBe(state)
    expect(observe(state, [], 3000, 2000)).toBe(state)
    expect(observe(state, [], 3000, 2001).sends[0].leftAt).toBe(3000)
  })

  it('still says it is listed', () => {
    const left = observe(at2000(), [], 3000, 3000)
    expect(observe(left, [entry('a')], 4000, 100).sends[0]).toMatchObject({ leftAt: null, queued: AT })
  })

  it('never ends a message loom reported failed', () => {
    const failed = observe(at2000(), [entry('a', { failed: 'the session ended' })], 3000, 3000)
    expect(observe(failed, [], 4000, 100)).toBe(failed)
  })

  it('is any view read before an adoption', () => {
    const adopted = observe(fail(send(), 'k', httpError(503)), [entry('n')], 4000, 1000)
    expect(adopted.sends[0].acceptedAt).toBe(4000)
    expect(observe(adopted, [], 5000, 3000)).toBe(adopted)
  })
})

describe('adopt', () => {
  it('takes the entry of a send that got no answer', () => {
    const state = adopt(fail(send(), 'k', httpError(503)), [entry('n')], 1000)
    expect(state.sends[0]).toMatchObject({ state: 'accepted', id: 'n', queued: AT, acceptedAt: 1000, leftAt: null })
  })

  it('writes nothing of an accepted send, listed or not', () => {
    const state = accepted()
    expect(adopt(state, [], 1000)).toBe(state)
    expect(adopt(state, [entry('a')], 1000)).toBe(state)
  })
})

describe('inConversation', () => {
  const later = () => inConversation(accepted({ sinceTurn: 5000, mode: null }, '', false), 'first')

  it('keeps sinceTurn in the conversation first seen', () => {
    const state = later()
    expect(state.sends[0].sinceTurn).toBe(5000)
    expect(inConversation(state, 'first')).toBe(state)
    expect(inConversation(state, '')).toBe(state)
  })

  it('lets any turn of another conversation carry the message, whose turn ids start again', () => {
    const own = [turn(10, AFTER, 'hello')]
    expect(rows(later(), undefined, own)).toMatchObject([{ kind: 'handed' }])
    const state = inConversation(later(), 'second')
    expect(state.sends[0].sinceTurn).toBe(-1)
    expect(rows(state, undefined, own)).toEqual([])
    expect(settle(state, own, 0, false).state.sends).toEqual([])
  })
})

describe('adoption of a send that got no answer', () => {
  const unanswered = (opts: SendOpts = {}) => fail(send(opts), opts.key ?? 'k', httpError(503))

  it('takes a new entry with the same text and mode, and drops the retry', () => {
    const list = [entry('n')]
    const state = look(unanswered(), list, 1000)
    expect(state.sends[0]).toMatchObject({ state: 'accepted', id: 'n', queued: AT, failure: null, error: null })
    expect(rows(state, list, [])).toMatchObject([{ kind: 'waiting', id: 'n', mine: true, retry: null }])
  })

  it('takes a when_finished entry for a now send', () => {
    const state = look(unanswered({ mode: 'now' }), [entry('n')], 1000)
    expect(state.sends[0].id).toBe('n')
  })

  it('leaves an entry that was listed before the send', () => {
    const state = look(unanswered({ knownIds: ['n'] }), [entry('n')], 1000)
    expect(state.sends[0].state).toBe('failed')
  })

  it('leaves an entry with another text or mode', () => {
    const list = [entry('n', { text: 'something else' }), entry('m', { mode: 'next_step' })]
    expect(look(unanswered(), list, 1000).sends[0].state).toBe('failed')
  })

  it('leaves an entry another send has', () => {
    const first = accepted({ key: 'one' }, 'n')
    const state = fail(send({ key: 'two' }, first), 'two', httpError(503))
    expect(look(state, [entry('n')], 1000).sends[1].state).toBe('failed')
  })

  it('takes an entry that a later send saw listed', () => {
    const state = send({ key: 'b', text: 'second', knownIds: ['n'] }, send({ key: 'a' }))
    const adopted = look(fail(state, 'a', httpError(503)), [entry('n')], 1000)
    expect(adopted.sends[0]).toMatchObject({ state: 'accepted', id: 'n' })
  })

  it('takes an entry of no mode for a send without one', () => {
    const state = look(unanswered({ mode: null }), [entry('n', { mode: '' })], 1000)
    expect(state.sends[0].id).toBe('n')
  })

  it('gives one entry to one send only', () => {
    const two = send({ key: 'two' }, send({ key: 'one' }))
    const state = fail(fail(two, 'one', httpError(503)), 'two', httpError(503))
    expect(look(state, [entry('n')], 1000).sends.map((s) => s.state)).toEqual(['accepted', 'failed'])
  })

  it('leaves a refused send', () => {
    const state = look(fail(send(), 'k', httpError(409)), [entry('n')], 1000)
    expect(state.sends[0].state).toBe('failed')
  })
})

describe('carries', () => {
  const queued = { text: ' hello \n', sinceTurn: -1, queued: AT }

  it("is a turn of the person's after the message that holds its text", () => {
    expect(carries(turn(1, AFTER, 'hello'), queued)).toBe(true)
    expect(carries(turn(1, AT, 'well, hello there'), queued)).toBe(true)
  })

  it("is no one else's turn", () => {
    expect(carries(turn(1, AFTER, 'hello', 'plugin'), queued)).toBe(false)
  })

  it('is no turn that began before the message', () => {
    expect(carries(turn(1, BEFORE, 'hello'), queued)).toBe(false)
  })

  it('compares times, not their spelling', () => {
    expect(carries(turn(1, '2026-12-22T10:00:00.5Z', 'hello'), queued)).toBe(true)
  })

  it('goes by the newest turn held at the send until loom says when it queued', () => {
    const unqueued = { text: 'hello', sinceTurn: 300, queued: '' }
    expect(carries(turn(300, AFTER, 'hello'), unqueued)).toBe(false)
    expect(carries(turn(400, AFTER, 'hello'), unqueued)).toBe(true)
  })

  it('matches the start of a turn loom cut', () => {
    const long = { text: 'a long message', sinceTurn: -1, queued: AT }
    expect(carries(turn(1, AFTER, 'a long', 'you', true), long)).toBe(true)
    expect(carries(turn(1, AFTER, 'a long'), long)).toBe(false)
  })

  it('carries each of several messages in one turn', () => {
    const both = turn(1, AFTER, 'first\n\nsecond')
    expect(carries(both, { text: 'first', sinceTurn: -1, queued: AT })).toBe(true)
    expect(carries(both, { text: 'second', sinceTurn: -1, queued: AT })).toBe(true)
  })
})

describe('settle', () => {
  const left = (mode: ChatSendMode) => look(look(accepted({ mode }), [entry('a')], 1000), [], 2000)

  it('waits 5 seconds after the message left for its turn', () => {
    const state = left('next_step')
    const settled = settle(state, [], 2000 + 4999, true)
    expect(settled.state).toBe(state)
    expect(settled.steered).toEqual([])
  })

  it('takes a next_step message with no turn as read mid-turn', () => {
    const settled = settle(left('next_step'), [], 2000 + 5000, true)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered).toMatchObject([{ key: 'k', id: 'a', text: 'hello', queued: AT }])
  })

  it('drops another message with no turn', () => {
    const settled = settle(left('when_finished'), [], 2000 + 5000, true)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered).toEqual([])
  })

  it('drops a message its turn carries at any time', () => {
    for (const readAt of [0, 2000, 2000 + 60_000]) {
      const settled = settle(left('next_step'), [turn(1, AFTER, 'hello')], readAt, true)
      expect(settled.state.sends).toEqual([])
      expect(settled.steered).toEqual([])
    }
  })

  it('keeps a message loom still lists', () => {
    const state = look(accepted(), [entry('a')], 1000)
    expect(settle(state, [turn(1, AFTER, 'hello')], 1_000_000, true).state).toBe(state)
  })

  it('keeps an uncarried message of a loom without modes', () => {
    const state = look(accepted({ mode: null }, '', false), undefined, 2000)
    const settled = settle(state, [], 2000 + 3_600_000, false)
    expect(settled.state).toBe(state)
    expect(settled.steered).toEqual([])
  })

  it('drops a carried message of a loom without modes', () => {
    const state = accepted({ mode: null }, '', false)
    expect(settle(state, [turn(1, AFTER, 'hello')], 0, false).state.sends).toEqual([])
  })

  it('keeps a send with no answer that no turn carries', () => {
    const state = fail(send({ key: 'two' }, send()), 'two', httpError(503))
    for (const modes of [true, false]) {
      expect(settle(state, [turn(1, AFTER, 'something else')], 1_000_000, modes).state).toBe(state)
    }
  })
})

describe('a turn that carries a send with no answer', () => {
  const carrying = [turn(1, AFTER, 'hello')]

  it('takes the place of one unanswered, and ends it', () => {
    const state = fail(send({ mode: 'next_step' }), 'k', httpError(503))
    expect(rows(state, null, carrying)).toEqual([])
    for (const modes of [true, false]) {
      const settled = settle(state, carrying, 0, modes)
      expect(settled.state.sends).toEqual([])
      expect(settled.steered).toEqual([])
    }
  })

  it('takes the place of one still out, and keeps it for the answer', () => {
    const state = send({ mode: 'next_step' })
    expect(rows(state, null, carrying)).toEqual([])
    for (const modes of [true, false]) {
      expect(settle(state, carrying, 1_000_000, modes).state).toBe(state)
    }
  })

  it('leaves a refusal to show after a turn that only seemed to carry it', () => {
    const out = settle(send(), carrying, 1_000_000, true).state
    const refused = fail(out, 'k', httpError(409))
    expect(rows(refused, null, carrying)).toMatchObject([{ kind: 'failed', key: 'k' }])
  })

  it.each([409, 400])('leaves one loom answered %i', (status) => {
    const state = fail(send(), 'k', httpError(status))
    expect(rows(state, null, carrying)).toMatchObject([{ kind: 'failed', key: 'k' }])
    expect(settle(state, carrying, 1_000_000, true).state).toBe(state)
  })

  it('never hides an entry loom still lists', () => {
    for (const state of [send(), accepted()]) {
      expect(rows(state, [entry('a')], carrying)).toMatchObject([{ kind: 'waiting', id: 'a', mine: true }])
    }
  })
})

describe('anchor', () => {
  it('keeps an older turn with the same text from carrying a send made before the transcript', () => {
    const older = [turn(4, BEFORE, 'hello')]
    const early = send()
    expect(rows(early, null, older)).toEqual([])
    const state = anchor(early, 'k', 4)
    expect(state.sends).toMatchObject([{ key: 'k', sinceTurn: 4 }])
    expect(rows(state, null, older)).toMatchObject([{ kind: 'sending', key: 'k' }])
  })

  it('returns the record it was given when nothing changes', () => {
    const state = send({ sinceTurn: 4 })
    expect(anchor(state, 'k', 4)).toBe(state)
    expect(anchor(state, 'other', 9)).toBe(state)
  })
})

describe('one id, one send', () => {
  it('is the send loom answered it to, not one that adopted it', () => {
    const two = send({ key: 'b' }, send({ key: 'a' }))
    const adopted = look(fail(two, 'a', httpError(503)), [entry('n')], 1000)
    const state = accept(adopted, 'b', { id: 'n', command: false }, { follow: true, modes: true }, 500)
    expect(state.sends.map((s) => [s.key, s.id])).toEqual([['b', 'n']])
  })

  it('leaves the other sends of a loom that answers no id', () => {
    const first = accepted({ key: 'a' }, '', false)
    const state = accept(send({ key: 'b' }, first), 'b', { id: '', command: false }, { follow: true, modes: false }, 500)
    expect(state.sends.map((s) => s.key)).toEqual(['a', 'b'])
  })
})

describe('hide', () => {
  it('stops drawing a failed entry of loom', () => {
    const list = [entry('a', { failed: 'the session ended' })]
    const state = hide(accepted(), 'a')
    expect(rows(state, list, [])).toEqual([])
    expect(hide(state, 'a')).toBe(state)
  })
})

describe('cancelled', () => {
  const answer = (id: string) => ({ id, command: false })
  const opts = { follow: true, modes: true }

  it('ends the send and stops drawing the entry a view still lists', () => {
    const state = cancelled(accepted(), 'a', 'k')
    expect(state.sends).toEqual([])
    expect(rows(state, [entry('a')], [])).toEqual([])
  })

  it('hides an entry another device sent', () => {
    expect(rows(cancelled(NO_SENDS, 'b', 'b'), [entry('b')], [])).toEqual([])
  })

  it('ends the send of the row, though its POST has given no id', () => {
    const state = cancelled(send(), 'n', 'k')
    expect(state.sends).toEqual([])
    expect(rows(state, [entry('n')], [])).toEqual([])
    // The POST answers, or fails, afterwards: neither brings the message back or offers a Retry.
    expect(accept(state, 'k', answer('n'), opts, 500)).toBe(state)
    expect(fail(state, 'k', httpError(503))).toBe(state)
  })

  it('leaves the other of two identical sends', () => {
    const two = send({ key: 'b' }, send({ key: 'a' }))
    const one = cancelled(two, 'n', 'a')
    const after = accept(accept(one, 'a', answer('n'), opts, 500), 'b', answer('m'), opts, 500)
    expect(after.sends.map((s) => [s.key, s.id])).toEqual([['b', 'm']])
  })

  it('drops a send that is answered with the id of a cancelled message', () => {
    // Cancelled from a row that was not this send's.
    const state = cancelled(send(), 'n', 'n')
    expect(accept(state, 'k', answer('n'), opts, 500).sends).toEqual([])
  })
})

describe('noticeStands', () => {
  const notice = { id: 'a', since: 1000 }

  it('stands while loom lists the message', () => {
    expect(noticeStands(notice, [entry('a')], 2000)).toBe(true)
  })

  it('stands until a view read after it was said', () => {
    expect(noticeStands(notice, [], 999)).toBe(true)
    expect(noticeStands(notice, [], 1000)).toBe(true)
  })

  it('goes once such a view no longer lists the message', () => {
    for (const list of [[], null, [entry('b')]]) expect(noticeStands(notice, list, 1001)).toBe(false)
  })

  it('stands where it is of no message', () => {
    expect(noticeStands({ id: '', since: 1000 }, [], 2000)).toBe(true)
  })
})

describe('nextRead', () => {
  /** A send that left loom's list at `leftAt`. */
  const left = (leftAt: number) => look(accepted(), [], leftAt).sends[0]

  it('is null where no send waits for its turn', () => {
    expect(nextRead([], 0)).toBeNull()
    expect(nextRead([...send().sends, ...accepted().sends], 0)).toBeNull()
  })

  it('is the end of the wait of the one that left', () => {
    expect(nextRead([left(1000)], 0)).toBe(1000 + HANDED_WAIT_MS)
  })

  it('is null once a landed read began at that end', () => {
    expect(nextRead([left(1000)], 1000 + HANDED_WAIT_MS - 1)).toBe(1000 + HANDED_WAIT_MS)
    expect(nextRead([left(1000)], 1000 + HANDED_WAIT_MS)).toBeNull()
  })

  it('is the earliest of the ends still owed', () => {
    expect(nextRead([left(3000), left(1000)], 0)).toBe(1000 + HANDED_WAIT_MS)
    expect(nextRead([left(3000), left(1000)], 1000 + HANDED_WAIT_MS)).toBe(3000 + HANDED_WAIT_MS)
  })
})

describe('a next_step message whose turn may be on a page not loaded', () => {
  /** Listed with `queued` AT, then gone from the list at 1000. */
  const left = () => look(look(accepted({ mode: 'next_step' }), [entry('a', { mode: 'next_step' })], 600), [], 1000)
  const late = 1000 + HANDED_WAIT_MS
  const newest = [turn(300, AFTER, 'something else')]
  const running = turn(200, BEFORE, 'the running turn')

  it('is reached by turns that began by its queued time, or when there are none earlier', () => {
    const send = { sinceTurn: 200, queued: AT }
    expect(reachesBack(newest, 5, send)).toBe(false)
    expect(reachesBack(newest, null, send)).toBe(true)
    expect(reachesBack([running, ...newest], 5, send)).toBe(true)
    expect(reachesBack([turn(200, AT, 'x')], 5, send)).toBe(true)
    expect(reachesBack([], 5, send)).toBe(false)
  })

  it('is reached, when loom never listed it, by the turn that was newest when it was sent', () => {
    expect(reachesBack(newest, 5, { sinceTurn: 200, queued: '' })).toBe(false)
    expect(reachesBack([running, ...newest], 5, { sinceTurn: 200, queued: '' })).toBe(true)
    expect(reachesBack(newest, 5, { sinceTurn: -1, queued: '' })).toBe(false)
  })

  it('is not given up, and draws no row, while the pages do not reach back', () => {
    const state = left()
    const settled = settle(state, newest, late, true, 5)
    expect(settled.state).toBe(state)
    expect(settled.steered).toEqual([])
    expect(rows(state, [], newest, 5)).toEqual([])
  })

  it('is read mid-turn once the pages reach back and no turn carries it', () => {
    const settled = settle(left(), [running, ...newest], late, true, 5)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered.map((s) => s.id)).toEqual(['a'])
  })

  it('ends with no mark once the earlier page shows its turn', () => {
    const settled = settle(left(), [running, turn(250, AFTER, 'hello'), ...newest], late, true, 5)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered).toEqual([])
  })

  it('leaves a message of another mode as it was', () => {
    const state = look(look(accepted(), [entry('a')], 600), [], 1000)
    expect(rows(state, [], newest, 5).map((r) => r.kind)).toEqual(['handed'])
    expect(settle(state, newest, late, true, 5).state.sends).toEqual([])
  })
})

describe('an accepted message loom lists as failed', () => {
  it('is marked so on a host that only adopts', () => {
    const state = adopt(accepted({ mode: 'next_step' }), [entry('a', { mode: 'next_step', failed: 'stopped' })], 600)
    expect(state.sends[0].failure).toBe('other')
    expect(adopt(state, [entry('a', { mode: 'next_step', failed: 'stopped' })], 700)).toBe(state)
  })

  it('stays as it is while the list does not say so', () => {
    const state = accepted({ mode: 'next_step' })
    expect(adopt(state, [entry('a', { mode: 'next_step' })], 600)).toBe(state)
  })
})

describe('a message sent before the first page landed, which loom never lists', () => {
  const sentAt = Date.parse(AT)
  const unanchored = { text: 'hello', sinceTurn: -1, queued: '', sentAt }

  it("is matched by the browser's time for it, less a minute for its clock", () => {
    const old = turn(100, '2026-12-22T09:00:00Z', 'hello')
    expect(carries(old, unanchored)).toBe(false)
    expect(carries(turn(300, '2026-12-22T09:59:30Z', 'hello'), unanchored)).toBe(true)
    expect(reachesBack([old], 5, unanchored)).toBe(true)
    expect(reachesBack([turn(300, AT, 'x')], 5, unanchored)).toBe(false)
  })

  it('is matched by the turn that was newest when it was sent, once that is known', () => {
    expect(carries(turn(100, '2026-12-22T09:00:00Z', 'hello'), { ...unanchored, sinceTurn: 50 })).toBe(true)
  })
})
