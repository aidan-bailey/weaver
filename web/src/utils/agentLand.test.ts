import { describe, it, expect } from 'vitest'
import type { Landed, Notice, Patch } from '@/api/loomTypes'
import { NO_LAND, landOffered, landOutcome, landSettled, landStarted, reviewedHead, type LandOutcome, type LandState } from './agentLand'

const H40 = 'a'.repeat(39) + '1'
const H64 = 'b'.repeat(63) + '2'
const patch = (head?: string): Patch => ({ base: 'base', files: null, ...(head === undefined ? {} : { head }) })

describe('reviewedHead', () => {
  it('returns a 40-hex and a 64-hex lowercase head', () => {
    expect(reviewedHead(patch(H40))).toBe(H40)
    expect(reviewedHead(patch(H64))).toBe(H64)
  })

  it('is null without a patch or a head', () => {
    expect(reviewedHead(undefined)).toBeNull()
    expect(reviewedHead(null)).toBeNull()
    expect(reviewedHead(patch())).toBeNull()
  })

  it('is null for a head that is not 40 or 64 lowercase hex characters', () => {
    expect(reviewedHead(patch(''))).toBeNull()
    expect(reviewedHead(patch(H40.toUpperCase()))).toBeNull()
    expect(reviewedHead(patch('abc1234'))).toBeNull()
    expect(reviewedHead(patch(H40 + 'a'))).toBeNull()
    expect(reviewedHead(patch('g'.repeat(40)))).toBeNull()
  })
})

describe('landOutcome', () => {
  const notice: Notice = { text: 'n', error: false, at: 't' }
  const landed = (over: Partial<Landed> = {}): Landed => ({ base: 'b1', head: 'h1', already: false, notices: [notice], ...over })

  it('is landed when it was not already landed, with base, head and notices passed through', () => {
    expect(landOutcome(landed())).toEqual({ kind: 'landed', base: 'b1', head: 'h1', notices: [notice] })
  })

  it('is already when the change had already landed', () => {
    expect(landOutcome(landed({ already: true })).kind).toBe('already')
  })

  it('turns null notices into an empty list', () => {
    expect(landOutcome(landed({ notices: null }))).toEqual({ kind: 'landed', base: 'b1', head: 'h1', notices: [] })
  })
})

describe('landOutcome with a malformed answer', () => {
  it.each([
    ['null', null],
    ['undefined', undefined],
    ['a string', 'ok'],
    ['an array', []],
    ['an empty object', {}],
    ['a missing head', { base: 'b1', already: false, notices: null }],
    ['a missing base', { head: 'h1', already: false, notices: null }],
    ['a non-string head', { base: 'b1', head: 5, already: false, notices: null }],
  ])('is a failure for %s', (_name, answer) => {
    const outcome = landOutcome(answer)
    expect(outcome.kind).toBe('failed')
    expect(outcome.kind === 'failed' && outcome.error).toBeInstanceOf(Error)
  })

  it('reads a valid answer whose notices are missing as an empty list', () => {
    expect(landOutcome({ base: 'b1', head: 'h1', already: true })).toEqual({ kind: 'already', base: 'b1', head: 'h1', notices: [] })
  })
})

describe('land states', () => {
  const out: LandOutcome = { kind: 'landed', base: 'b', head: 'h', notices: [] }
  const failed: LandOutcome = { kind: 'failed', error: new Error('x') }

  it('NO_LAND is idle with no outcome', () => {
    expect(NO_LAND).toEqual({ running: false, outcome: null })
    expect(Object.isFrozen(NO_LAND)).toBe(true)
  })

  describe('landStarted', () => {
    it('marks an unknown agent running', () => {
      expect(landStarted({}, 'a')).toEqual({ a: { running: true, outcome: null } })
    })

    it('clears a previous outcome and leaves the others alone', () => {
      const b: LandState = { running: true, outcome: null }
      const states = { a: { running: false, outcome: failed }, b }
      const next = landStarted(states, 'a')
      expect(next.a).toEqual({ running: true, outcome: null })
      expect(next.b).toBe(b)
    })

    it('returns the same object when the agent is already running', () => {
      const states = { a: { running: true, outcome: null } }
      expect(landStarted(states, 'a')).toBe(states)
    })
  })

  describe('landSettled', () => {
    it('stops the agent with its outcome and leaves the others as they were', () => {
      const running: LandState = { running: true, outcome: null }
      const holding: LandState = { running: false, outcome: failed }
      const next = landSettled({ a: { running: true, outcome: null }, b: running, c: holding }, 'a', out)
      expect(next.a).toEqual({ running: false, outcome: out })
      expect(next.b).toBe(running)
      expect(next.c).toBe(holding)
    })
  })
})

describe('landOffered', () => {
  const ok = { files: 1, closing: false, canManage: true, roleKnown: true }

  it('is true for changed files, not closing, a manager whose role is known', () => {
    expect(landOffered(ok)).toBe(true)
  })

  it('is false when any one fact differs', () => {
    expect(landOffered({ ...ok, files: 0 })).toBe(false)
    expect(landOffered({ ...ok, closing: true })).toBe(false)
    expect(landOffered({ ...ok, canManage: false })).toBe(false)
    expect(landOffered({ ...ok, roleKnown: false })).toBe(false)
  })
})
