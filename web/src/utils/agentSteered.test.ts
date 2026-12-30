import { describe, expect, it } from 'vitest'
import type { Item, Turn } from '@/api/loomTypes'
import { NO_EXTRAS } from './agentMessage'
import { accept, begin, HANDED_WAIT_MS, NO_SENDS, observe, settle, type LocalSend, type SendsState } from './agentSends'
import {
  clearSteered,
  followSteered,
  forgetSteered,
  loadSteered,
  pendingSends,
  recordAfterAnswer,
  restoreSends,
  saveSteered,
  settleSteered,
  STEERED_MAX,
  STEERED_MAX_AGE_MS,
  STEERED_PREFIX,
  steeredAfter,
  stopAfter,
  type SteeredMessage,
} from './agentSteered'

const DAY = 24 * 60 * 60 * 1000
const NOW = Date.parse('2026-12-22T12:00:00Z')

class FakeStorage {
  items = new Map<string, string>()
  get length(): number {
    return this.items.size
  }
  key(i: number): string | null {
    return Array.from(this.items.keys())[i] ?? null
  }
  getItem(key: string): string | null {
    return this.items.get(key) ?? null
  }
  setItem(key: string, value: string): void {
    this.items.set(key, value)
  }
  removeItem(key: string): void {
    this.items.delete(key)
  }
}

function message(id: string, extra: Partial<SteeredMessage> = {}): SteeredMessage {
  return { id, text: `text ${id}`, queued: '2026-12-22T10:05:00Z', conversation: 'c1', read: true, savedAt: NOW, ...extra }
}

function turn(id: number, at: string, items: Item[] | null = null, text = 'prompt'): Turn {
  return { id, at, from: 'you', name: '', text, cut: false, command: false, partial: false, items }
}

const TURNS = [turn(100, '2026-12-22T10:00:00Z'), turn(200, '2026-12-22T10:10:00Z')]

function sent(extra: Partial<LocalSend> = {}): LocalSend {
  return {
    key: 'k',
    text: 'hello',
    tags: [],
    files: [],
    mode: 'next_step',
    state: 'accepted',
    id: 'a',
    error: null,
    failure: null,
    knownIds: [],
    sinceTurn: 100,
    queued: '',
    acceptedAt: NOW,
    leftAt: null,
    ...extra,
  }
}

describe('loadSteered', () => {
  it('is empty for nothing and for JSON it cannot read', () => {
    const storage = new FakeStorage()
    expect(loadSteered(storage, 's')).toEqual([])
    storage.setItem(STEERED_PREFIX + 's', 'not json')
    expect(loadSteered(storage, 's')).toEqual([])
    storage.setItem(STEERED_PREFIX + 's', '{"id":"a"}')
    expect(loadSteered(storage, 's')).toEqual([])
    storage.setItem(STEERED_PREFIX + 's', '[null,1,{"id":"a"}]')
    expect(loadSteered(storage, 's')).toEqual([])
  })

  it('is empty when the storage throws', () => {
    expect(loadSteered({ getItem: () => { throw new Error('private mode') } }, 's')).toEqual([])
  })
})

describe('saveSteered', () => {
  it('keeps the newest of too many', () => {
    const storage = new FakeStorage()
    const list = Array.from({ length: STEERED_MAX + 1 }, (_, i) => message(`m${i}`, { savedAt: NOW - STEERED_MAX + i }))
    saveSteered(storage, 's', list, NOW)
    const held = loadSteered(storage, 's')
    expect(held).toHaveLength(STEERED_MAX)
    expect(held[0].id).toBe('m1')
    expect(held[held.length - 1].id).toBe(`m${STEERED_MAX}`)
  })

  it('removes the key of an empty list', () => {
    const storage = new FakeStorage()
    saveSteered(storage, 's', [message('a')], NOW)
    saveSteered(storage, 's', [], NOW)
    expect(storage.getItem(STEERED_PREFIX + 's')).toBeNull()
  })

  it("removes another session's record once its newest message is too old", () => {
    expect(STEERED_MAX_AGE_MS).toBe(30 * DAY)
    for (const [days, kept] of [[31, false], [29, true]] as const) {
      const storage = new FakeStorage()
      storage.setItem('weaver_other', 'x')
      saveSteered(storage, 'b', [message('old', { savedAt: NOW - 90 * DAY }), message('b', { savedAt: NOW - days * DAY })], NOW - days * DAY)
      saveSteered(storage, 'a', [message('a')], NOW)
      expect(storage.getItem(STEERED_PREFIX + 'b') !== null).toBe(kept)
      expect(storage.getItem(STEERED_PREFIX + 'a')).not.toBeNull()
      expect(storage.getItem('weaver_other')).toBe('x')
    }
  })

  it('ignores a storage that throws', () => {
    const storage = new FakeStorage()
    storage.setItem = () => { throw new Error('quota') }
    expect(() => saveSteered(storage, 's', [message('a')], NOW)).not.toThrow()
  })
})

describe('clearSteered', () => {
  it('removes every record and nothing else', () => {
    const storage = new FakeStorage()
    saveSteered(storage, 'a', [message('a')], NOW)
    saveSteered(storage, 'b', [message('b')], NOW)
    storage.setItem('weaver_other', 'x')
    clearSteered(storage)
    expect(Array.from(storage.items.keys())).toEqual(['weaver_other'])
  })
})

describe('steeredAfter', () => {
  it('puts a read message after the last turn that began before it was queued', () => {
    const map = steeredAfter([message('a')], TURNS, 'c1', null)
    expect(Array.from(map)).toEqual([[100, [message('a')]]])
  })

  it('leaves out an unread message and one of another conversation', () => {
    expect(steeredAfter([message('a', { read: false })], TURNS, 'c1', null).size).toBe(0)
    expect(steeredAfter([message('a', { conversation: 'c0' })], TURNS, 'c1', null).size).toBe(0)
  })

  it('leaves out a message queued before every loaded turn while earlier turns are not loaded', () => {
    const early = message('a', { queued: '2026-12-22T09:00:00Z' })
    expect(steeredAfter([early], TURNS, 'c1', 5).size).toBe(0)
    expect(Array.from(steeredAfter([early], TURNS, 'c1', null))).toEqual([[100, [early]]])
    expect(steeredAfter([early], [], 'c1', null).size).toBe(0)
  })

  it('orders the messages of one turn by when they were queued', () => {
    const later = message('b', { queued: '2026-12-22T10:06:00Z' })
    expect(steeredAfter([later, message('a')], TURNS, 'c1', null).get(100)?.map((m) => m.id)).toEqual(['a', 'b'])
  })

  it('places a message loom never listed by when it was saved', () => {
    const unseen = message('a', { queued: '', savedAt: Date.parse('2026-12-22T10:11:00Z') })
    expect(Array.from(steeredAfter([unseen], TURNS, 'c1', null).keys())).toEqual([200])
  })
})

describe('stopAfter', () => {
  const interrupted: Item = { kind: 'note', at: '2026-12-22T10:11:00Z', text: 'interrupted' }

  it('is null without a stop', () => {
    expect(stopAfter(undefined, TURNS)).toBeNull()
  })

  it('names the last turn that began at or before the stop', () => {
    expect(stopAfter('2026-12-22T10:12:00Z', TURNS)).toBe(200)
    expect(stopAfter('2026-12-22T10:10:00Z', TURNS)).toBe(200)
    expect(stopAfter('2026-12-22T10:05:00Z', TURNS)).toBe(100)
  })

  it("is null where the turn already ends in loom's note", () => {
    const turns = [TURNS[0], turn(200, '2026-12-22T10:10:00Z', [interrupted])]
    expect(stopAfter('2026-12-22T10:12:00Z', turns)).toBeNull()
    const carriedOn = [TURNS[0], turn(200, '2026-12-22T10:10:00Z', [interrupted, { kind: 'text', at: '' }])]
    expect(stopAfter('2026-12-22T10:12:00Z', carriedOn)).toBe(200)
  })

  it('is null for a stop before every turn', () => {
    expect(stopAfter('2026-12-22T09:00:00Z', TURNS)).toBeNull()
  })
})

describe('pendingSends', () => {
  it('makes each unread message an accepted send', () => {
    const sends = pendingSends([message('a', { read: false }), message('b')])
    expect(sends).toEqual([
      {
        key: 'a',
        id: 'a',
        text: 'text a',
        tags: [],
        files: [],
        mode: 'next_step',
        state: 'accepted',
        error: null,
        failure: null,
        knownIds: [],
        sinceTurn: -1,
        queued: '2026-12-22T10:05:00Z',
        acceptedAt: NOW,
        leftAt: null,
        sentAt: NOW,
      },
    ])
  })
})

describe('restoreSends', () => {
  const held = (...sends: LocalSend[]): SendsState => ({ ...NO_SENDS, sends })

  it('adds the unread messages the sends do not hold', () => {
    const state = held(sent({ key: 'local-1', id: 'a' }))
    const next = restoreSends(state, [message('a', { read: false }), message('b', { read: false }), message('c')])
    expect(next.sends.map((s) => s.key)).toEqual(['local-1', 'b'])
  })

  it('is the state itself with nothing to add', () => {
    const state = held(sent())
    expect(restoreSends(state, [message('a', { read: false }), message('c')])).toBe(state)
  })
})

describe('a restored message and a view of the session older than it', () => {
  const restored = () => restoreSends(NO_SENDS, [message('a', { read: false })])

  it('is not said to have left by that view', () => {
    const state = restored()
    expect(observe(state, [], NOW + 10_000, NOW - 1)).toBe(state)
    expect(observe(state, [], NOW + 10_000, NOW)).toBe(state)
  })

  it('has left by a view read after it was stored', () => {
    expect(observe(restored(), [], NOW + 10_000, NOW + 1).sends[0].leftAt).toBe(NOW + 10_000)
  })
})

describe('a restored message loom never listed, on a newest page that does not reach back to it', () => {
  const unseen = message('a', { read: false, queued: '', savedAt: Date.parse('2026-12-22T10:05:00Z') })
  const late = 1000 + HANDED_WAIT_MS
  const newest = turn(200, '2026-12-22T10:10:00Z')
  const older = turn(100, '2026-12-22T10:00:00Z')

  /** Restored, gone from loom's list at 1000, and not decided against the newest page, with earlier pages. */
  function waiting(): SendsState {
    const state = observe(restoreSends(NO_SENDS, [unseen]), [], 1000, unseen.savedAt + 1)
    expect(settle(state, [newest], late, true, 5).state).toBe(state)
    return state
  }

  it('is read mid-turn once the earlier page lands, with pages still before it', () => {
    const settled = settle(waiting(), [older, newest], late, true, 2)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered.map((s) => s.id)).toEqual(['a'])
  })

  it('ends with no mark when that page holds its turn', () => {
    const own = turn(150, '2026-12-22T10:05:30Z', null, 'text a')
    const settled = settle(waiting(), [older, own, newest], late, true, 2)
    expect(settled.state.sends).toEqual([])
    expect(settled.steered).toEqual([])
  })

  it('is not carried by an older turn with the same words', () => {
    const old = turn(100, '2026-12-22T10:00:00Z', null, 'text a')
    const settled = settle(waiting(), [old, newest], late, true, 2)
    expect(settled.steered.map((s) => s.id)).toEqual(['a'])
  })
})

describe('followSteered', () => {
  it('adds an accepted next_step message, unread', () => {
    expect(followSteered([], [sent()], 'c1', NOW)).toEqual([
      { id: 'a', text: 'hello', queued: '', conversation: 'c1', read: false, savedAt: NOW },
    ])
  })

  it('records a message the POST has just answered', () => {
    const state = accept(
      begin(NO_SENDS, { ...NO_EXTRAS, key: 'k', text: 'hello', mode: 'next_step', knownIds: [], sinceTurn: -1 }),
      'k',
      { id: 'a', command: false },
      { follow: true, modes: true },
      NOW,
    )
    expect(followSteered([], state.sends, '', NOW).map((m) => m.id)).toEqual(['a'])
  })

  it('is the list itself for sends it does not keep', () => {
    const list = [message('z')]
    const others = [
      sent({ mode: 'when_finished' }),
      sent({ mode: 'now' }),
      sent({ mode: null }),
      sent({ state: 'sending', id: '' }),
      sent({ state: 'failed', failure: 'unanswered', id: '' }),
      sent({ id: '' }),
      // A command: nobody may be told Claude read it.
      sent({ state: 'queued_command' }),
    ]
    expect(followSteered(list, others, 'c1', NOW)).toBe(list)
  })

  it("copies loom's queued time, keeping the rest", () => {
    const list = followSteered([], [sent()], 'c1', NOW)
    const next = followSteered(list, [sent({ queued: '2026-12-22T11:59:59Z' })], 'c2', NOW + 1000)
    expect(next).toEqual([{ ...list[0], queued: '2026-12-22T11:59:59Z' }])
    expect(followSteered(next, [sent({ queued: '2026-12-22T11:59:59Z' })], 'c2', NOW)).toBe(next)
    expect(followSteered(next, [sent()], 'c2', NOW)).toBe(next)
  })

  it('leaves a read message alone', () => {
    const list = [message('a')]
    expect(followSteered(list, [sent({ queued: '2026-12-22T11:59:59Z' })], 'c1', NOW)).toBe(list)
  })

  it('removes a message loom lists as failed', () => {
    const list = [message('a', { read: false }), message('b')]
    expect(followSteered(list, [sent({ failure: 'other' })], 'c1', NOW)).toEqual([message('b')])
  })
})

describe('settleSteered', () => {
  const unread = message('a', { read: false, conversation: '' })

  it('marks a message read mid-turn, in the conversation of the loaded turns', () => {
    const send = sent({ queued: '2026-12-22T10:05:00Z' })
    expect(settleSteered([unread], [send], [], [send], 'c1', NOW)).toEqual([{ ...unread, conversation: 'c1', read: true }])
  })

  it('keeps the conversation the message was sent in', () => {
    const send = sent()
    expect(settleSteered([message('a', { read: false })], [send], [], [send], 'c2', NOW)[0].conversation).toBe('c1')
  })

  it('records a read message the browser had lost', () => {
    const send = sent({ queued: '2026-12-22T10:05:00Z' })
    expect(settleSteered([], [send], [], [send], 'c1', NOW)).toEqual([
      { id: 'a', text: 'hello', queued: '2026-12-22T10:05:00Z', conversation: 'c1', read: true, savedAt: NOW },
    ])
  })

  it('records a message of any mode that was read, with its tags and files, and draws it from then on', () => {
    const tags = [{ kind: 'project' as const, label: '@WEB', ref: { kind: 'project' as const, project_key: 'WEB' } }]
    const files = [{ id: '01a2b3c4-0000-7000-8000-000000000001', name: '1.png', contentType: 'image/png', size: 7 }]
    const send = sent({ mode: 'when_finished', queued: '2026-12-22T10:05:00Z', tags, files })
    const list = settleSteered([], [send], [], [send], 'c1', NOW)
    expect(list).toEqual([
      { id: 'a', text: 'hello', queued: '2026-12-22T10:05:00Z', conversation: 'c1', read: true, savedAt: NOW, tags, files },
    ])
    const storage = new FakeStorage()
    saveSteered(storage, 's', list, NOW)
    const loaded = loadSteered(storage, 's')
    expect(steeredAfter(loaded, TURNS, 'c1', null).get(100)).toEqual(list)
    // After a reload it is not followed again as a waiting one.
    expect(restoreSends(NO_SENDS, loaded)).toBe(NO_SENDS)
  })

  it('removes a message that ended any other way', () => {
    expect(settleSteered([unread, message('b')], [sent()], [], [], 'c1', NOW)).toEqual([message('b')])
  })

  it('is the list itself while every send stays', () => {
    const list = [unread]
    expect(settleSteered(list, [sent()], [sent()], [], 'c1', NOW)).toBe(list)
    const unrecorded = sent({ id: 'x', mode: 'when_finished' })
    expect(settleSteered(list, [unrecorded], [], [], 'c1', NOW)).toBe(list)
  })
})

describe('recordAfterAnswer', () => {
  const out = sent({ state: 'sending', id: '' })
  const answer = { id: 'a', command: false }

  it.each(['Running', 'Prompting'])('records the message of an agent that is %s', (status) => {
    expect(recordAfterAnswer([], out, answer, status, NOW)).toEqual([
      { id: 'a', text: 'hello', queued: '', conversation: '', read: false, savedAt: NOW },
    ])
  })

  it('is the list itself where the chat has nothing to follow', () => {
    const list = [message('z')]
    // A `Ready` agent takes it as a turn at once.
    expect(recordAfterAnswer(list, out, answer, 'Ready', NOW)).toBe(list)
    expect(recordAfterAnswer(list, out, { id: 'a', command: true }, 'Running', NOW)).toBe(list)
    expect(recordAfterAnswer(list, out, { id: '', command: false }, 'Running', NOW)).toBe(list)
    // The send was dropped while its POST was out.
    expect(recordAfterAnswer(list, undefined, answer, 'Running', NOW)).toBe(list)
    expect(recordAfterAnswer(list, sent({ mode: 'when_finished' }), answer, 'Running', NOW)).toBe(list)
  })
})

describe('forgetSteered', () => {
  const list = [message('a', { read: false }), message('b')]

  it('removes the messages of those ids', () => {
    expect(forgetSteered(list, ['a', 'x'])).toEqual([message('b')])
  })

  it('is the list itself with nothing to remove', () => {
    expect(forgetSteered(list, [])).toBe(list)
    expect(forgetSteered(list, ['x'])).toBe(list)
  })
})

describe('a message with tags and files', () => {
  const tags = [{ kind: 'project' as const, label: '@WEB', ref: { kind: 'project' as const, project_key: 'WEB' } }]
  const files = [{ id: '01a2b3c4-0000-7000-8000-000000000001', name: 'shot.png', contentType: 'image/png', size: 7 }]

  it('is recorded, stored and restored with them', () => {
    const storage = new FakeStorage()
    saveSteered(storage, 's', followSteered([], [sent({ tags, files })], 'c1', NOW), NOW)
    const list = loadSteered(storage, 's')
    expect(list).toMatchObject([{ id: 'a', tags, files }])
    expect(restoreSends(NO_SENDS, list).sends).toMatchObject([{ id: 'a', text: 'hello', tags, files }])
  })

  it('keeps them once it is read mid-turn', () => {
    const send = sent({ tags, files })
    for (const list of [[], followSteered([], [send], 'c1', NOW)]) {
      expect(settleSteered(list, [send], [], [send], 'c1', NOW)).toMatchObject([{ read: true, tags, files }])
    }
  })

  it('loads a record made before messages had them', () => {
    const storage = new FakeStorage()
    storage.setItem(STEERED_PREFIX + 's', JSON.stringify([message('a', { read: false })]))
    const list = loadSteered(storage, 's')
    expect(list).toEqual([message('a', { read: false })])
    expect(restoreSends(NO_SENDS, list).sends).toMatchObject([{ id: 'a', tags: [], files: [] }])
  })

  it('is not loaded where they are no lists', () => {
    const storage = new FakeStorage()
    storage.setItem(STEERED_PREFIX + 's', JSON.stringify([{ ...message('a'), tags: 'x' }, { ...message('b'), files: {} }]))
    expect(loadSteered(storage, 's')).toEqual([])
  })
})
