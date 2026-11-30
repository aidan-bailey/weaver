import { describe, it, expect } from 'vitest'
import type { Turn, Turns } from '@/api/loomTypes'
import { clock, mergeTurns, turnLabel, turnsQuery, type HeldTurns } from './loomTurns'

const turn = (id: number, over: Partial<Turn> = {}): Turn => ({
  id, at: '', from: 'you', name: '', text: `t${id}`, cut: false, command: false, partial: false, items: null, ...over,
})

const page = (ids: number[], over: Partial<Turns> = {}): Turns => ({
  conversation: 'c1', turns: ids.map((id) => turn(id)), earlier: null, reset: false, skipped: 0, ...over,
})

const ids = (h: HeldTurns) => h.turns.map((t) => t.id)

describe('mergeTurns', () => {
  it('takes the first page whole', () => {
    const h = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
    expect(ids(h)).toEqual([10, 20])
    expect(h.earlier).toBe(5)
    expect(h.conversation).toBe('c1')
  })
  it('prepends an earlier page, dropping overlap', () => {
    const held = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
    const h = mergeTurns(held, page([1, 5, 10], { earlier: null }), 'earlier')
    expect(ids(h)).toEqual([1, 5, 10, 20])
    expect(h.earlier).toBeNull()
  })
  it('replaces from the first refreshed turn on', () => {
    const held = mergeTurns(undefined, page([10, 20]), 'newest')
    expect(ids(mergeTurns(held, page([20, 30]), 'refresh'))).toEqual([10, 20, 30])
    expect(ids(mergeTurns(held, page([]), 'refresh'))).toEqual([10, 20])
  })
  it('starts over on a reset page', () => {
    const held = mergeTurns(undefined, page([10, 20]), 'newest')
    expect(ids(mergeTurns(held, page([1], { reset: true }), 'refresh'))).toEqual([1])
  })
  it('keeps the highest skipped count', () => {
    const held = mergeTurns(undefined, page([10], { skipped: 2 }), 'newest')
    expect(mergeTurns(held, page([10], { skipped: 0 }), 'refresh').skipped).toBe(2)
  })
  it('treats earlier 0 as none', () => {
    expect(mergeTurns(undefined, page([1], { earlier: 0 }), 'newest').earlier).toBeNull()
  })
})

describe('turnsQuery', () => {
  const held = mergeTurns(undefined, page([10, 20], { earlier: 5 }), 'newest')
  it('reads the newest page first', () => {
    expect(turnsQuery(undefined, 'refresh')).toEqual({ kind: 'newest', query: {} })
  })
  it('asks for the page before, or the turns after', () => {
    expect(turnsQuery(held, 'earlier')).toEqual({ kind: 'earlier', query: { conversation: 'c1', before: '5' } })
    expect(turnsQuery(held, 'refresh')).toEqual({ kind: 'refresh', query: { conversation: 'c1', after: '20' } })
  })
  it('refreshes an empty conversation as newest', () => {
    const empty = mergeTurns(undefined, page([]), 'newest')
    expect(turnsQuery(empty, 'refresh').kind).toBe('newest')
  })
})

describe('turnLabel', () => {
  it('labels a turn by who it came from', () => {
    expect(turnLabel(turn(1))).toEqual({ key: 'agent.turns.you' })
    expect(turnLabel(turn(1, { from: 'plugin' }))).toEqual({ key: 'agent.turns.plugin' })
    expect(turnLabel(turn(1, { from: 'plugin', name: 'flow' }))).toEqual({ text: 'flow' })
    expect(turnLabel(turn(1, { from: 'peer' }))).toEqual({ key: 'agent.turns.peer' })
    expect(turnLabel(turn(1, { from: 'peer', name: 'api' }))).toEqual({ key: 'agent.turns.peerNamed', params: { name: 'api' } })
    expect(turnLabel(turn(1, { from: 'task' }))).toEqual({ key: 'agent.turns.task' })
    expect(turnLabel(turn(1, { from: 'brief' }))).toEqual({ text: 'brief' })
  })
})

describe('clock', () => {
  it('formats hh:mm and gives up on bad input', () => {
    expect(clock('')).toBe('')
    expect(clock('not a date')).toBe('')
    expect(clock('2026-11-30T09:05:00')).toBe('09:05')
  })
})
