import { describe, expect, it } from 'vitest'
import { MAX_HELD_PICKS, createInFlightPicks, dropPick, dropRepeatsOfSent, dropSent, holdPick, pickLabel, picksForSend, storedPicks, type HeldPick } from '@/utils/screenPicks'

function pick(choice: string, over: Partial<HeldPick> = {}): HeldPick {
  return { screen: 'id-3', screenNumber: 3, title: 'Where?', choice, text: `Text ${choice}`, id: null, ...over }
}

describe('holdPick', () => {
  it('adds in click order', () => {
    const held = holdPick(holdPick([], pick('a')), pick('b'))
    expect(held.map((p) => p.choice)).toEqual(['a', 'b'])
  })

  it('does not add a pick equal to the last held', () => {
    const held = [pick('a'), pick('b')]
    expect(holdPick(held, pick('b'))).toBe(held)
  })

  it('adds a pick equal to an earlier one', () => {
    const held = [pick('a'), pick('b')]
    expect(holdPick(held, pick('a')).map((p) => p.choice)).toEqual(['a', 'b', 'a'])
  })

  it('treats a different id or screen as a different pick', () => {
    const held = [pick('a', { id: 'x' })]
    expect(holdPick(held, pick('a', { id: 'y' }))).toHaveLength(2)
    expect(holdPick(held, pick('a', { id: 'x', screen: 'id-4', screenNumber: 4 }))).toHaveLength(2)
  })

  it('holds a re-click of the last pick while that pick is in flight in a send', () => {
    const inFlight = pick('b')
    const held = [pick('a'), inFlight]
    const next = holdPick(held, pick('b'), [inFlight])
    expect(next.map((p) => p.choice)).toEqual(['a', 'b', 'b'])
    // Once the send is accepted only the re-click is left: it was not lost.
    expect(dropSent(next, [inFlight]).map((p) => p.choice)).toEqual(['a', 'b'])
  })

  it("compares with the last held pick that is not in flight, so a second re-click is still not added", () => {
    const inFlight = pick('b')
    const reclick = pick('b')
    const held = [pick('a'), inFlight, reclick]
    expect(holdPick(held, pick('b'), [inFlight])).toBe(held)
  })

  it('holds a pick equal to an in-flight one even when the in-flight pick is the only one held', () => {
    const inFlight = pick('a')
    expect(holdPick([inFlight], pick('a'), [inFlight]).map((p) => p.choice)).toEqual(['a', 'a'])
  })

  it('still skips a pick equal to the last held when that one is not in flight', () => {
    const held = [pick('a'), pick('b')]
    expect(holdPick(held, pick('b'), [held[0]])).toBe(held)
  })

  it('drops the oldest when the 21st is held', () => {
    let held: HeldPick[] = []
    for (let i = 0; i < MAX_HELD_PICKS + 1; i++) held = holdPick(held, pick(`c${i}`))
    expect(held).toHaveLength(MAX_HELD_PICKS)
    expect(held[0].choice).toBe('c1')
    expect(held[MAX_HELD_PICKS - 1].choice).toBe(`c${MAX_HELD_PICKS}`)
  })
})

describe('dropSent', () => {
  it('keeps a pick clicked after the send began', () => {
    const a = pick('a')
    const b = pick('b')
    const sent = [a, b]
    const late = pick('c')
    expect(dropSent([a, b, late], sent)).toEqual([late])
    expect(dropSent([a, b, late], sent)[0]).toBe(late)
  })

  it('removes each sent pick once, by identity: a duplicate value clicked later stays', () => {
    const first = pick('a')
    const middle = pick('b')
    const later = pick('a') // an equal value, another click
    const kept = dropSent([first, middle, later], [first, middle])
    expect(kept).toHaveLength(1)
    expect(kept[0]).toBe(later)
  })

  it('keeps the order of the rest and leaves the list when nothing matches', () => {
    const [a, b, c] = [pick('a'), pick('b'), pick('c')]
    expect(dropSent([a, b, c], [b])).toEqual([a, c])
    const held = [a, b]
    expect(dropSent(held, [c])).toBe(held)
    expect(dropSent(held, [])).toBe(held)
  })
})

describe('dropPick', () => {
  it('removes by index', () => {
    const held = [pick('a'), pick('b'), pick('c')]
    expect(dropPick(held, 1).map((p) => p.choice)).toEqual(['a', 'c'])
  })

  it('leaves the list for an index outside it', () => {
    const held = [pick('a')]
    expect(dropPick(held, 5)).toBe(held)
    expect(dropPick(held, -1)).toBe(held)
  })
})

describe('pickLabel', () => {
  it('names the screen and the text', () => {
    expect(pickLabel({ screenNumber: 3, text: 'B · Over the page', choice: 'b-over' })).toBe('Screen 3: B · Over the page')
  })

  it('falls back to the choice when the text is empty', () => {
    expect(pickLabel({ screenNumber: 3, text: '', choice: 'b-over' })).toBe('Screen 3: b-over')
  })

  it('reads a stored pick, whose number is screen_number', () => {
    expect(pickLabel({ screen_number: 2, text: 'A', choice: 'a' })).toBe('Screen 2: A')
  })

  it('names the screen through a given label, for a translated chip', () => {
    expect(pickLabel({ screenNumber: 3, text: 'B', choice: 'b' }, (n) => `Bildschirm ${n}`)).toBe('Bildschirm 3: B')
  })
})

describe('picksForSend', () => {
  it('maps to the request shape and leaves out a null id', () => {
    const out = picksForSend([pick('a'), pick('b', { id: 'el-1' })])
    expect(out).toEqual([
      { screen: 'id-3', choice: 'a', text: 'Text a' },
      { screen: 'id-3', choice: 'b', text: 'Text b', id: 'el-1' },
    ])
    expect('id' in out[0]).toBe(false)
  })
})

describe('storedPicks', () => {
  it('draws held picks the way the server stores them, for a message shown before it is stored', () => {
    const out = storedPicks([pick('a'), pick('b', { id: 'el-1' })])
    expect(out).toEqual([
      { screen_number: 3, title: 'Where?', choice: 'a', text: 'Text a' },
      { screen_number: 3, title: 'Where?', choice: 'b', text: 'Text b', id: 'el-1' },
    ])
    expect('id' in out[0]).toBe(false)
  })
})

describe('createInFlightPicks', () => {
  it('holds a chat\'s sending picks until its send ends, and keeps chats apart', () => {
    const f = createInFlightPicks()
    const sent = [pick('a')]
    f.begin('c1', sent)
    expect(f.of('c1')).toBe(sent)
    expect(f.of('c2')).toEqual([])
    f.end('c1', sent)
    expect(f.of('c1')).toEqual([])
  })

  it('lets only the send that began the list end it: an earlier send settling late leaves a later one in flight', () => {
    const f = createInFlightPicks()
    const first = [pick('a')]
    const second = [pick('b')]
    f.begin('c1', first)
    f.begin('c1', second)
    f.end('c1', first)
    expect(f.of('c1')).toBe(second)
    f.end('c1', second)
    expect(f.of('c1')).toEqual([])
  })

  it('begins nothing for a send that carries no picks, so a retry leaves a carrying send in flight', () => {
    const f = createInFlightPicks()
    const sent = [pick('a')]
    f.begin('c1', sent)
    f.begin('c1', [])
    expect(f.of('c1')).toBe(sent)
    f.end('c1', [])
    expect(f.of('c1')).toBe(sent)
  })

  it('clear drops a chat\'s list whatever send began it', () => {
    const f = createInFlightPicks()
    f.begin('c1', [pick('a')])
    f.clear('c1')
    expect(f.of('c1')).toEqual([])
  })
})

describe('dropRepeatsOfSent', () => {
  it('drops a pick re-clicked while a send carried it, once the send ends without being accepted', () => {
    const a = pick('a')
    const b = pick('b')
    const sent = [a, b]
    const held = holdPick(sent, pick('b'), sent)
    expect(held).toHaveLength(3)
    const left = dropRepeatsOfSent(held, sent)
    expect(left).toHaveLength(2)
    expect(left[0]).toBe(a)
    expect(left[1]).toBe(b)
  })

  it('keeps the list as it is when nothing repeats a sent pick', () => {
    const a = pick('a')
    const b = pick('b')
    const held = [a, b, pick('a')]
    expect(dropRepeatsOfSent(held, [a, b])).toBe(held)
  })

  it('keeps a repeat of a pick the send did not carry', () => {
    const a = pick('a')
    const b = pick('b')
    const held = [a, b, pick('b')]
    expect(dropRepeatsOfSent(held, [a])).toBe(held)
  })
})
