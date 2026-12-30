import { describe, expect, it } from 'vitest'
import type { LoomSendMode, Turn, TurnFrom, Undelivered } from '@/api/loomTypes'
import { NO_EXTRAS, type MessageFile, type SendExtras } from './agentMessage'
import type { ChatSendMode } from './sendMode'
import {
  accept,
  adopt,
  anchor,
  begin,
  cancelled,
  carries,
  commandWaits,
  drop,
  endCommands,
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

interface SendOpts extends Partial<SendExtras> {
  key?: string
  text?: string
  mode?: ChatSendMode | null
  knownIds?: string[]
  sinceTurn?: number
}

function send(opts: SendOpts = {}, state: SendsState = NO_SENDS): SendsState {
  const { key = 'k', text = 'hello', mode = 'when_finished', knownIds = [], sinceTurn = -1, tags = [], files = [] } = opts
  return begin(state, { key, text, tags, files, mode, knownIds, sinceTurn })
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
        parts: [{ said: 'hello', files: [], tags: [], details: '', cut: false }],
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
  const queued = { ...NO_EXTRAS, text: ' hello \n', sinceTurn: -1, queued: AT }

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
    const unqueued = { ...NO_EXTRAS, text: 'hello', sinceTurn: 300, queued: '' }
    expect(carries(turn(300, AFTER, 'hello'), unqueued)).toBe(false)
    expect(carries(turn(400, AFTER, 'hello'), unqueued)).toBe(true)
  })

  it('matches the start of a turn loom cut', () => {
    const long = { ...NO_EXTRAS, text: 'a long message', sinceTurn: -1, queued: AT }
    expect(carries(turn(1, AFTER, 'a long', 'you', true), long)).toBe(true)
    expect(carries(turn(1, AFTER, 'a long'), long)).toBe(false)
  })

  it('carries each of several messages in one turn', () => {
    const both = turn(1, AFTER, 'first\n\nsecond')
    expect(carries(both, { ...NO_EXTRAS, text: 'first', sinceTurn: -1, queued: AT })).toBe(true)
    expect(carries(both, { ...NO_EXTRAS, text: 'second', sinceTurn: -1, queued: AT })).toBe(true)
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
  const unanchored = { ...NO_EXTRAS, text: 'hello', sinceTurn: -1, queued: '', sentAt }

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

const file = (n: number): MessageFile => ({ id: `01a2b3c4-0000-7000-8000-00000000000${n}`, name: `${n}.png`, contentType: 'image/png', size: 7 })
const tag = { kind: 'project' as const, label: '@WEB', path: '/d/projects/WEB', ref: { kind: 'project' as const, project_key: 'WEB' } }

/** A message as the API composes it. */
function composed(text: string, { files = [], tags = [] }: Partial<SendExtras>, details = 'Status: open'): string {
  const blocks = [text]
  if (files.length > 0) {
    const lines = files.map((f) => `- ${f.name} (${f.contentType}, ${f.size} bytes) attachment_id ${f.id}`)
    const opening =
      '[Weaver attachments: files on WEB-1 sent with this message. Fetch one with the weaver MCP tool download_attachment (item, attachment_id, file_path).]'
    blocks.push([opening, ...lines, '[End attachments]'].join('\n'))
  }
  if (tags.length > 0) {
    const opening = '[Weaver tagged context: entities the user tagged in this message]'
    blocks.push([opening, `Tags: ${JSON.stringify(tags)}`, '### Project WEB', details, '[End tagged context]'].join('\n'))
  }
  return blocks.filter((block) => block !== '').join('\n\n')
}

/** `text` up to and with the first `end` in it. */
const upTo = (text: string, end: string) => text.slice(0, text.indexOf(end) + end.length)

describe('a listed entry with blocks', () => {
  const extras = { files: [file(1), file(2)], tags: [tag] }
  const text = composed('Look at @WEB', extras)

  it('is adopted by its unanswered send, and drawn once', () => {
    const state = fail(send({ text: 'Look at @WEB\n', ...extras }), 'k', httpError(503))
    const list = [entry('n', { text })]
    const adopted = look(state, list, 1000)
    expect(adopted.sends[0]).toMatchObject({ state: 'accepted', id: 'n', ...extras })
    expect(rows(adopted, list, [])).toMatchObject([{ kind: 'waiting', id: 'n', mine: true, retry: null }])
  })

  it("is claimed by a send still out, with the files' ids in any order", () => {
    const state = send({ text: 'Look at @WEB', files: [file(2), file(1)], tags: [tag] })
    expect(rows(state, [entry('n', { text })], [])).toMatchObject([{ kind: 'waiting', id: 'n', mine: true }])
  })

  it('is no entry of a send with other files, fewer or none', () => {
    for (const files of [[file(1), file(3)], [file(1)], []]) {
      const state = send({ text: 'Look at @WEB', files, tags: [tag] })
      expect(rows(state, [entry('n', { text })], []).map((r) => r.kind)).toEqual(['waiting', 'sending'])
    }
  })

  it('goes to the send with its files, of two with the same words', () => {
    const two = send({ key: 'two', files: [file(2)] }, send({ key: 'one', files: [file(1)] }))
    const list = [
      entry('second', { text: composed('hello', { files: [file(2)] }) }),
      entry('first', { text: composed('hello', { files: [file(1)] }) }),
    ]
    expect(rows(two, list, []).map((r) => [r.key, r.id])).toEqual([
      ['two', 'second'],
      ['one', 'first'],
    ])
    const failed = fail(fail(two, 'one', httpError(503)), 'two', httpError(503))
    expect(look(failed, list, 1000).sends.map((s) => [s.key, s.id])).toEqual([
      ['one', 'first'],
      ['two', 'second'],
    ])
  })

  it('goes to the send that has tags or none as it does, of two with the same words', () => {
    const two = send({ key: 'tagged', tags: [tag] }, send({ key: 'plain' }))
    const list = [entry('second', { text: composed('hello', { tags: [tag] }) }), entry('first')]
    expect(rows(two, list, []).map((r) => [r.key, r.id])).toEqual([
      ['tagged', 'second'],
      ['plain', 'first'],
    ])
    const failed = fail(fail(two, 'plain', httpError(503)), 'tagged', httpError(503))
    expect(look(failed, list, 1000).sends.map((s) => [s.key, s.id])).toEqual([
      ['plain', 'first'],
      ['tagged', 'second'],
    ])
  })

  it('leaves the retry of a plain send where loom has only the tagged one of the same words', () => {
    const two = send({ key: 'tagged', tags: [tag] }, send({ key: 'plain' }))
    const failed = fail(fail(two, 'plain', httpError(503)), 'tagged', httpError(503))
    const list = [entry('n', { text: composed('hello', { tags: [tag] }) })]
    expect(rows(look(failed, list, 1000), list, []).map((r) => [r.key, r.kind, r.retry])).toEqual([
      ['tagged', 'waiting', null],
      ['plain', 'failed', 'same'],
    ])
  })

  it('is its send\'s whatever the API made of the labels', () => {
    const renamed = { ...tag, label: '@WEB (Website)' }
    const state = send({ text: 'Look at @WEB', tags: [tag] })
    const list = [entry('n', { text: composed('Look at @WEB', { tags: [renamed] }) })]
    expect(rows(state, list, [])).toMatchObject([{ id: 'n', mine: true }])
  })

  it('is found by its files alone when it has no words', () => {
    const list = [entry('n', { text: composed('', { files: [file(1)] }) })]
    expect(rows(send({ text: '', files: [file(1)] }), list, [])).toMatchObject([{ id: 'n', mine: true }])
    expect(rows(send({ text: '', files: [file(2)] }), list, []).map((r) => r.mine)).toEqual([false, true])
    expect(rows(send({ text: '', files: [file(1)] }), [entry('m')], []).map((r) => r.mine)).toEqual([false, true])
  })

  it('is found though the words hold a whole block themselves', () => {
    const pasted = `Why did this say\n\n${text}`
    for (const own of [{}, { files: [file(3)] }, { files: [file(3)], tags: [tag] }]) {
      const list = [entry('n', { text: composed(pasted, own) })]
      expect(rows(send({ text: pasted, ...own }), list, [])).toMatchObject([{ id: 'n', mine: true }])
    }
  })
})

describe('what a row draws', () => {
  const extras = { files: [file(1)], tags: [tag] }

  it("is a listed entry's words, with its blocks apart", () => {
    const [row] = rows(NO_SENDS, [entry('n', { text: composed('Look at @WEB', extras) })], [])
    expect(row.text).toBe('Look at @WEB')
    expect(row.parts).toEqual([{ said: 'Look at @WEB', ...extras, details: '### Project WEB\nStatus: open', cut: false }])
  })

  it('is no words for an entry of files alone, and the words of each part of one with several', () => {
    const only = composed('', { files: [file(1)] })
    expect(rows(NO_SENDS, [entry('n', { text: only })], [])[0].text).toBe('')
    const several = `${composed('One', extras)}\n${only}\nTwo`
    expect(rows(NO_SENDS, [entry('n', { text: several })], [])[0].text).toBe('One\n\nTwo')
  })

  it("is the typed words, the tags and the files of this browser's own", () => {
    const [row] = rows(send({ text: 'Look at @WEB', ...extras }), [], [])
    expect(row.text).toBe('Look at @WEB')
    expect(row.parts).toEqual([{ said: 'Look at @WEB', ...extras, details: '', cut: false }])
  })
})

describe('a turn with blocks', () => {
  const message = (text: string, extras: Partial<SendExtras> = {}) => ({ ...NO_EXTRAS, ...extras, text, sinceTurn: -1, queued: AT })
  const yours = (text: string, cut = false) => turn(1, AFTER, text, 'you', cut)

  it('carries each of the messages Claude merged into it', () => {
    const sends = [
      message('First.'),
      message('Look at @WEB', { files: [file(1)], tags: [tag] }),
      message('', { files: [file(2)] }),
      message('Third.'),
    ]
    const merged = yours(sends.map((s) => composed(s.text, s)).join('\n'))
    for (const s of sends) expect(carries(merged, s), s.text).toBe(true)
    expect(carries(merged, message('', { files: [file(3)] }))).toBe(false)
  })

  it('carries a message of files alone by their ids and by nothing else', () => {
    const only = message('', { files: [file(1), file(2)] })
    expect(carries(yours(composed('', { files: [file(2), file(1)] })), only)).toBe(true)
    expect(carries(yours(composed('', { files: [file(1)] })), only)).toBe(false)
    for (const cut of [true, false]) expect(carries(yours('hello', cut), only)).toBe(false)
  })

  it('carries no message by an empty text', () => {
    for (const cut of [true, false]) expect(carries(yours('hello', cut), message(' '))).toBe(false)
  })

  it('carries, of two messages with the same words, the one with its files', () => {
    const first = yours(composed('Look', { files: [file(1)] }))
    expect(carries(first, message('Look', { files: [file(1)] }))).toBe(true)
    expect(carries(first, message('Look', { files: [file(2)] }))).toBe(false)
    expect(carries(yours('Look'), message('Look', { files: [file(2)] }))).toBe(false)
  })

  it('carries no message by the details of a tag', () => {
    expect(carries(yours(composed('Look at @WEB', { tags: [tag] })), message('open'))).toBe(false)
  })

  it('carries a message whose words hold a whole block themselves', () => {
    const pasted = composed('Why did this say', { files: [file(1)], tags: [tag] })
    expect(carries(yours(`First.\n${pasted}\nThird.`), message(pasted))).toBe(true)
    expect(carries(yours('Why did this say'), message(pasted))).toBe(false)
  })
})

describe('a turn loom cut', () => {
  const extras = { files: [file(1), file(2)], tags: [tag] }
  const text = composed('Look at @WEB', extras)
  const message = (words: string, own: Partial<SendExtras> = {}) => ({ ...NO_EXTRAS, ...own, text: words, sinceTurn: -1, queued: AT })
  const cutAt = (whole: string) => turn(1, AFTER, whole, 'you', true)

  it('carries its message wherever it was cut', () => {
    for (let n = 1; n <= text.length; n++) {
      expect(carries(cutAt(text.slice(0, n)), message('Look at @WEB', extras)), `cut at ${n}`).toBe(true)
    }
    const tagged = composed('Look at @WEB', { tags: [tag] })
    for (let n = 1; n <= tagged.length; n++) {
      expect(carries(cutAt(tagged.slice(0, n)), message('Look at @WEB', { tags: [tag] })), `cut at ${n}`).toBe(true)
    }
  })

  it('carries a message of files alone by the ids that are left', () => {
    const only = composed('', { files: extras.files })
    expect(carries(cutAt(upTo(only, file(1).id)), message('', { files: extras.files }))).toBe(true)
    expect(carries(cutAt(upTo(only, '- 1.png')), message('', { files: extras.files }))).toBe(false)
  })

  it('carries no longer message that its words start, once it was cut behind them', () => {
    const whole = composed('Look', { tags: [tag] })
    const longer = [message('Look at this too'), message('Look at this too', { files: [file(3)] })]
    for (let n = 'Look\n'.length; n <= whole.length; n++) {
      expect(carries(cutAt(whole.slice(0, n)), message('Look')), `cut at ${n}`).toBe(true)
      for (const other of longer) expect(carries(cutAt(whole.slice(0, n)), other), `cut at ${n}`).toBe(false)
    }
    for (const other of longer) expect(carries(cutAt('Look at '), other)).toBe(true)
  })

  it('takes no start of a block for the end of the words', () => {
    // Both the words and what is left of the opening line end in "W".
    expect(carries(cutAt('W\n\n[W'), message('What now'))).toBe(false)
  })

  it('carries no other message when its last part is files alone', () => {
    const only = composed('', { files: [file(1)] })
    for (const cut of [only.slice(0, 40), upTo(only, file(1).id), only]) {
      expect(carries(cutAt(cut), message('Look at this too')), cut).toBe(false)
      expect(carries(cutAt(cut), message('Look', { files: [file(2)] })), cut).toBe(false)
    }
  })

  it('carries no message by its words when what is left shows the files of another', () => {
    const left = upTo(composed('Look', { files: [file(1)] }), file(1).id)
    expect(carries(cutAt(left), message('Look', { files: [file(1), file(2)] }))).toBe(true)
    expect(carries(cutAt(left), message('Look', { files: [file(2)] }))).toBe(false)
  })

  it('carries no message with files once it shows that its own message had none', () => {
    const others = [message('Look', { files: [file(3)] }), message('too', { files: [file(3)] })]
    for (const words of ['Look', 'Look at this too', 'Look\n[1] a list']) {
      const whole = composed(words, { tags: [tag] })
      // A shorter cut may be of a file block: both blocks open with "[Weaver ".
      for (let n = `${words}\n\n[Weaver t`.length; n <= whole.length; n++) {
        for (const other of others) expect(carries(cutAt(whole.slice(0, n)), other), `${words} cut at ${n}`).toBe(false)
      }
    }
  })

  it('carries a message with files only where its words start a line', () => {
    const whole = composed('Look at this too', { tags: [tag] })
    for (let n = 1; n <= whole.length; n++) {
      expect(carries(cutAt(whole.slice(0, n)), message('too', { files: [file(3)] })), `cut at ${n}`).toBe(false)
    }
    const merged = `First.\n${composed('too', { files: [file(3)] })}`
    for (let n = 'First.\ntoo'.length; n <= merged.length; n++) {
      expect(carries(cutAt(merged.slice(0, n)), message('too', { files: [file(3)] })), `cut at ${n}`).toBe(true)
    }
  })

  it("carries no message with files whose words start a line of a tag's details", () => {
    const others = ['Look', 'Look at the login page', 'Look\n[1] a list', 'Status: open']
    const details = ['Look at the login page', '', ...others, '', 'Done'].join('\n')
    const tagged = composed('Please do this', { tags: [tag] }, details)
    const only = composed('', { files: [file(1)], tags: [tag] }, details)
    for (const whole of [tagged, only, `First.\n${tagged}`, `${tagged}\n${tagged}`]) {
      for (let n = whole.lastIndexOf('[Weaver tagged') + '[Weaver t'.length; n <= whole.length; n++) {
        for (const other of others) {
          expect(carries(cutAt(whole.slice(0, n)), message(other, { files: [file(3)] })), `${other} cut at ${n}`).toBe(false)
        }
      }
    }
  })

  it('carries a message with files behind one whose tag details hold its words', () => {
    const before = composed('Please do this', { tags: [tag] }, 'Look at the login page\nLook')
    const pasted = `Why this?\n\n${before}`
    for (const words of ['Look', pasted]) {
      const whole = `${before}\n${composed(words, { files: [file(3)] })}`
      for (let n = `${before}\n${words}`.length; n <= whole.length; n++) {
        expect(carries(cutAt(whole.slice(0, n)), message(words, { files: [file(3)] })), `cut at ${n}`).toBe(true)
      }
    }
  })

  it('carries, of two messages with the same words, not the one whose file the cut line does not name', () => {
    const whole = composed('Look', { files: [file(1)] })
    for (let n = whole.indexOf('- 1.') + '- 1'.length; n <= whole.length; n++) {
      expect(carries(cutAt(whole.slice(0, n)), message('Look', { files: [file(1)] })), `cut at ${n}`).toBe(true)
      expect(carries(cutAt(whole.slice(0, n)), message('Look', { files: [file(3)] })), `cut at ${n}`).toBe(false)
    }
  })

  it('goes by the id where the cut line names a file of the same name', () => {
    const whole = composed('Look', { files: [file(1)] })
    const same = message('Look', { files: [{ ...file(3), name: '1.png' }] })
    expect(carries(cutAt(whole.slice(0, whole.indexOf(' attachment_id'))), same)).toBe(true)
    expect(carries(cutAt(upTo(whole, file(1).id)), same)).toBe(false)
    const other = message('Look', { files: [{ ...file(3), name: '1.png', id: `ff${file(3).id.slice(2)}` }] })
    expect(carries(cutAt(upTo(whole, 'attachment_id 0')), other)).toBe(false)
  })

  it('finds a file by the name the API writes for it', () => {
    const typed = message('Look', { files: [{ ...file(1), name: 'a\n\tb.png' }] })
    expect(carries(cutAt(upTo(composed('Look', { files: [{ ...file(1), name: 'a b.png' }] }), 'a b.p')), typed)).toBe(true)
    const separated = message('Look', { files: [{ ...file(1), name: 'a\u2028\u2029b.png' }] })
    expect(carries(cutAt(upTo(composed('Look', { files: [{ ...file(1), name: 'a b.png' }] }), 'a b.p')), separated)).toBe(true)
    const blank = message('Look', { files: [{ ...file(1), name: ' ' }] })
    expect(carries(cutAt(upTo(composed('Look', { files: [{ ...file(1), name: 'file' }] }), '- file (')), blank)).toBe(true)
  })

  it('carries a plain message wherever it was cut, also in a line that begins as a marker does', () => {
    for (const words of ['Look\n[1] a list', 'Look\n[Weaver is down', 'Look\n[Weaver tagged me\n[', '[1] a list']) {
      for (let n = 1; n <= words.length; n++) {
        expect(carries(cutAt(words.slice(0, n)), message(words)), `${words} cut at ${n}`).toBe(true)
      }
      const merged = `${composed('First.', { tags: [tag] })}\n${words}`
      for (let n = merged.length - words.length + 1; n <= merged.length; n++) {
        expect(carries(cutAt(merged.slice(0, n)), message(words)), `${words} cut at ${n}`).toBe(true)
      }
    }
  })

  it('carries a plain message that ends as a marker begins', () => {
    expect(carries(cutAt('First.\nLook\n['), message('Look\n['))).toBe(true)
  })

  it('tells the next block of a message from a next message that begins as one', () => {
    const files = composed('Look', { files: [file(1)] })
    expect(carries(cutAt(`${files}\n\n[`), message('[1] a list'))).toBe(false)
    expect(carries(cutAt(`${files}\n[`), message('[1] a list'))).toBe(true)
  })

  it('carries a message whose pasted block was cut', () => {
    const pasted = `Why did this say\n\n${text}`
    for (let n = 1; n <= pasted.length; n++) {
      expect(carries(cutAt(pasted.slice(0, n)), message(pasted)), `cut at ${n}`).toBe(true)
    }
  })

  it('leaves the row of the send whose words its own start', () => {
    const two = send({ key: 'two', text: 'Look at this too' }, send({ key: 'one', text: 'Look', tags: [tag] }))
    const state = fail(fail(two, 'one', httpError(503)), 'two', httpError(503))
    const turns = [cutAt(upTo(composed('Look', { tags: [tag] }), 'Tags: [{'))]
    expect(rows(state, [], turns).map((r) => r.key)).toEqual(['two'])
    expect(settle(state, turns, 1000, true).state.sends.map((s) => s.key)).toEqual(['two'])
  })
})

describe("a message that loom's cut may have taken", () => {
  const A = { key: 'a', text: 'Look at @WEB', tags: [tag] }
  const B = { key: 'b', text: 'And this too' }
  const merged = `${composed(A.text, { tags: [tag] })}\n${B.text}`
  /** The turn both were merged into, cut inside the details of the first. */
  const cutTurn = turn(300, AFTER, upTo(merged, '### Project WEB\nSta'), 'you', true)
  const running = turn(200, BEFORE, 'the running turn')
  const late = 1000 + HANDED_WAIT_MS

  /** A and B taken by loom and listed with `queued` AT, B in `mode`. */
  function listed(mode: ChatSendMode): { state: SendsState; list: Undelivered[] } {
    const sent = send({ ...B, mode, sinceTurn: 200 }, send({ ...A, sinceTurn: 200 }))
    const state = ['a', 'b'].reduce((s, key) => accept(s, key, { id: key, command: false }, { follow: true, modes: true }, 500), sent)
    const list = [entry('a', { text: composed(A.text, A) }), entry('b', { text: B.text, mode: mode === 'now' ? 'when_finished' : mode })]
    return { state: look(state, list, 600), list }
  }
  const left = (mode: ChatSendMode) => look(listed(mode).state, [], 1000)
  const ids = (sends: { id: string }[]) => sends.map((s) => s.id)

  it.each(['when_finished', 'now', 'next_step'] as const)('is taken as read, sent as %s', (mode) => {
    const early = settle(left(mode), [running, cutTurn], late - 1, true)
    expect(ids(early.state.sends)).toEqual(['b'])
    expect(early.steered).toEqual([])
    const settled = settle(early.state, [running, cutTurn], late, true)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered).toMatchObject([{ id: 'b', text: B.text, mode }])
  })

  it('ends with no mark where no cut turn began after it', () => {
    const others = [
      [running, turn(300, AFTER, composed(A.text, A))],
      [{ ...running, cut: true }, turn(300, AFTER, composed(A.text, A))],
      [running, { ...cutTurn, from: 'plugin' as const }],
    ]
    for (const turns of others) {
      const settled = settle(left('when_finished'), turns, late, true)
      expect(settled.state.sends.map((s) => s.id)).not.toContain('b')
      expect(settled.steered.map((s) => s.id)).not.toContain('b')
    }
  })

  it('ends with no mark once a turn shows it, also beside cut ones', () => {
    const own = turn(400, AFTER, B.text)
    for (const turns of [[running, cutTurn, own], [running, cutTurn, { ...cutTurn, id: 350 }, own]]) {
      const settled = settle(left('when_finished'), turns, late, true)
      expect(settled.state.sends).toEqual([])
      expect(settled.steered).toEqual([])
    }
  })

  it('goes on waiting while loom lists it', () => {
    const { state, list } = listed('when_finished')
    const settled = settle(look(state, [list[1]], 1000), [running, cutTurn], 1_000_000, true)
    expect(ids(settled.state.sends)).toEqual(['b'])
    expect(settled.steered).toEqual([])
    expect(rows(settled.state, [list[1]], [running, cutTurn])).toMatchObject([{ kind: 'waiting', id: 'b' }])
  })

  it('goes on waiting on a loom that has no list', () => {
    const state = accepted({ ...B, mode: null }, '', false)
    expect(settle(state, [cutTurn], 1_000_000, false).state).toBe(state)
  })

  it('keeps the retry of one that got no answer', () => {
    const state = fail(send({ ...B, sinceTurn: 200 }), 'b', httpError(503))
    const settled = settle(state, [running, cutTurn], 1_000_000, true)
    expect(settled).toEqual({ state, steered: [] })
    expect(rows(state, [], [running, cutTurn])).toMatchObject([{ kind: 'failed', retry: 'same' }])
  })

  it('is no command', () => {
    const sent = send({ key: 'c', text: '/compact', mode: null, sinceTurn: 200 })
    const state = accept(sent, 'c', { id: 'c', command: true }, { follow: true, modes: true, waits: true }, 500)
    expect(settle(state, [running, cutTurn], 1_000_000, true)).toEqual({ state, steered: [] })
  })

  it('waits for the page that may hold its own turn, and draws no row meanwhile', () => {
    // The transcript was opened anew, on a page that begins after the message was sent.
    const state = left('when_finished')
    const newest = settle(state, [cutTurn], late, true, 5)
    expect(ids(newest.state.sends)).toEqual(['b'])
    expect(newest.steered).toEqual([])
    expect(rows(newest.state, [], [cutTurn], 5)).toEqual([])
    const own = settle(newest.state, [running, turn(250, AFTER, B.text), cutTurn], late, true, 5)
    expect(own.state.sends).toEqual([])
    expect(own.steered).toEqual([])
    expect(ids(settle(newest.state, [running, cutTurn], late, true, 5).steered)).toEqual(['b'])
  })
})

describe('a refusal the person must fix', () => {
  const refusal = (status: number, key: string) => ({ isAxiosError: true, response: { status, data: { error: { error_key: key } } } })

  it.each([
    'agent_message_too_long',
    'assistant_tag_unavailable',
    'assistant_tag_invalid',
    'assistant_tags_too_many',
    'agent_attachment_unavailable',
    'agent_command_takes_no_extras',
  ])('offers an edit and no retry for %s', (key) => {
    const error = refusal(400, key)
    expect(rows(fail(send(), 'k', error), [], [])).toMatchObject([{ kind: 'failed', edit: true, retry: null, error }])
  })

  it('is no other failure', () => {
    const drawn = (error: unknown) => rows(fail(send({ mode: 'next_step' }), 'k', error), [], [])[0]
    expect(drawn(refusal(400, 'agent_send_mode_invalid'))).toMatchObject({ retry: 'same' })
    expect(drawn(refusal(409, 'agent_session_starting'))).toMatchObject({ retry: 'when_finished' })
    expect(drawn(httpError(503))).toMatchObject({ retry: 'same' })
    for (const error of [refusal(400, 'agent_send_mode_invalid'), httpError(503)]) expect(drawn(error).edit).toBeUndefined()
  })
})

describe('a command sent while the agent works', () => {
  const RAN = { command: true }
  const ran = (id: number, text = '/compact', extra: Partial<Turn> = {}): Turn => ({ ...turn(id, AFTER, text), ...RAN, ...extra })
  const answer = (state: SendsState, key: string, opts: { waits?: boolean; follow?: boolean } = {}) =>
    accept(state, key, { id: `id-${key}`, command: true }, { follow: true, modes: true, waits: true, ...opts }, 1000)
  const command = (key = 'k', text = '/compact', state: SendsState = NO_SENDS, sinceTurn = 5) =>
    send({ key, text, mode: null, sinceTurn }, state)
  const keys = (state: SendsState) => state.sends.map((s) => s.key)
  const drawn = (state: SendsState, turns: Turn[] = []) => rows(state, [], turns).map((r) => `${r.key} ${r.kind}`)

  it('keeps a row that takes no action', () => {
    expect(rows(answer(command(), 'k'), [], [])).toMatchObject([
      { key: 'k', kind: 'command', text: '/compact', mode: null, held: false, retry: null, pending: false },
    ])
  })

  it('keeps none when no turn runs, or where there is no transcript to end it', () => {
    expect(answer(command(), 'k', { waits: false }).sends).toEqual([])
    expect(answer(command(), 'k', { follow: false }).sends).toEqual([])
  })

  it('waits only for a turn that was under way when it was sent and still is', () => {
    expect(commandWaits('Running', 'Running')).toBe(true)
    expect(commandWaits('Prompting', 'Running')).toBe(true)
    expect(commandWaits('Running', 'Prompting')).toBe(true)
    // Sent to an idle agent: the turn under way since may be its own.
    expect(commandWaits('Ready', 'Running')).toBe(false)
    expect(commandWaits('Running', 'Ready')).toBe(false)
    expect(commandWaits('Running', undefined)).toBe(false)
  })

  it('goes once its turn arrives', () => {
    const state = answer(command('k', '/review  the\n diff'), 'k')
    const turns = [ran(6, '/review the diff')]
    expect(drawn(state, turns)).toEqual([])
    expect(settle(state, turns, 0, true)).toMatchObject({ state: { sends: [] }, steered: [] })
  })

  it('goes with a turn loom cut', () => {
    const state = answer(command('k', '/review the long diff'), 'k')
    expect(settle(state, [ran(6, '/review the lo', { cut: true })], 0, true).state.sends).toEqual([])
    expect(settle(state, [ran(6, '/review the lo')], 0, true).state).toBe(state)
  })

  it('stays for any other turn', () => {
    const state = answer(command(), 'k')
    const others = [
      ran(5),
      ran(6, '/compact now'),
      ran(7, '/compact', { command: false }),
      ran(8, '/compact', { from: 'plugin' }),
      ran(9, 'then /compact', { command: false }),
    ]
    expect(settle(state, others, 1e9, true).state).toBe(state)
    expect(drawn(state, others)).toEqual(['k command'])
  })

  it('goes when a view read after it was accepted shows the agent idle, or gone', () => {
    const state = answer(command(), 'k')
    for (const status of ['Ready', 'Paused', 'Recoverable'] as const) expect(endCommands(state, status, 1001).sends).toEqual([])
    expect(endCommands(state, 'Ready', 1000)).toBe(state)
    expect(endCommands(state, 'Ready', 900)).toBe(state)
  })

  it('stays while a turn runs or waits at a dialog', () => {
    const state = answer(command(), 'k')
    expect(endCommands(state, 'Running', 2000)).toBe(state)
    expect(endCommands(state, 'Prompting', 2000)).toBe(state)
  })

  it('leaves the other sends to their own rules on an idle view', () => {
    const state = accepted()
    expect(endCommands(state, 'Ready', 1e9)).toBe(state)
  })

  it('is never drawn beside its turn when that arrives before the answer', () => {
    const turns = [ran(6)]
    const out = settle(command(), turns, 0, true).state
    expect(drawn(out, turns)).toEqual([])
    const state = answer(out, 'k')
    expect(drawn(state, turns)).toEqual([])
    expect(settle(state, turns, 0, true).state.sends).toEqual([])
  })

  it('gives one turn to one of two equal commands, the first', () => {
    const state = answer(answer(command('b', '/compact', command('a')), 'a'), 'b')
    const first = [ran(6)]
    expect(drawn(state, first)).toEqual(['b command'])
    const after = settle(state, first, 0, true).state
    expect(keys(after)).toEqual(['b'])
    // The turn that was the first's is still loaded.
    expect(drawn(after, first)).toEqual(['b command'])
    expect(settle(after, first, 0, true).state).toBe(after)
    expect(settle(after, [...first, ran(9)], 0, true).state.sends).toEqual([])
  })

  it('leaves the turn of a command still out to it, also once that one is gone', () => {
    const state = answer(command('b', '/compact', command('a')), 'b')
    const turns = [ran(6)]
    const after = answer(settle(state, turns, 0, true).state, 'a', { waits: false })
    expect(keys(after)).toEqual(['b'])
    expect(drawn(after, turns)).toEqual(['b command'])
  })

  it('goes with its turn in the conversation that /clear begins, whose turn ids start again', () => {
    const state = inConversation(answer(inConversation(command('k', '/clear'), 'one'), 'k'), 'two')
    expect(settle(state, [ran(0, '/clear')], 0, true).state.sends).toEqual([])
  })

  it('keeps the row of a refusal, with the same again and no other mode', () => {
    expect(rows(fail(command(), 'k', httpError(409)), [], [])).toMatchObject([{ kind: 'failed', retry: 'same' }])
  })

  it('has no retry once the turn of one that got no answer shows', () => {
    const state = fail(command(), 'k', httpError(503))
    expect(drawn(state)).toEqual(['k failed'])
    expect(drawn(state, [ran(6)])).toEqual([])
    expect(settle(state, [ran(6)], 0, true).state.sends).toEqual([])
    expect(drawn(state, [ran(6, '/compact', { command: false })])).toEqual([])
    expect(drawn(state, [ran(6, 'please /compact', { command: false })])).toEqual(['k failed'])
  })

  it('owes no turns read', () => {
    expect(nextRead(answer(command(), 'k').sends, 0)).toBeNull()
  })
})
