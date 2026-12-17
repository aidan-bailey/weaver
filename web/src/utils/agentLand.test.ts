import { describe, it, expect } from 'vitest'
import type { Landed, Notice, Patch, Session } from '@/api/loomTypes'
import { landable, landBlock, landOffered, landOutcome, landWaitsFor, reviewedHead } from './agentLand'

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

describe('landOffered', () => {
  const ok = { landable: true, closing: false, canManage: true, roleKnown: true }

  it('is true for a branch with work to land, not closing, a manager whose role is known', () => {
    expect(landOffered(ok)).toBe(true)
  })

  it('is false when any one fact differs', () => {
    expect(landOffered({ ...ok, landable: false })).toBe(false)
    expect(landOffered({ ...ok, closing: true })).toBe(false)
    expect(landOffered({ ...ok, canManage: false })).toBe(false)
    expect(landOffered({ ...ok, roleKnown: false })).toBe(false)
  })
})

describe('landable', () => {
  const file = { path: 'a.go', old_path: '', status: 'M', binary: false, added: 1, removed: 0, hunks: null, omitted: '' }
  const uncommitted = (files: Patch['files']): Patch => ({ base: 'base', head: H40, against: 'head', files })
  const full = (files: Patch['files']): Patch => ({ base: 'base', files })

  it('in the uncommitted view, follows the commits ahead of the base, not the files', () => {
    expect(landable(uncommitted([]), 2)).toBe(true)
    expect(landable(uncommitted(null), 2)).toBe(true)
    expect(landable(uncommitted([file]), 0)).toBe(false)
  })

  it("in the uncommitted view, offers Land while loom can't tell (paused)", () => {
    expect(landable(uncommitted([]), null)).toBe(true)
  })

  it("in an older loom's full diff, follows the files whatever ahead says", () => {
    expect(landable(full([]), 2)).toBe(false)
    expect(landable(full(null), null)).toBe(false)
    expect(landable(full([file]), 0)).toBe(true)
    expect(landable({ ...full([file]), against: 'base' }, 0)).toBe(true)
  })
})

describe('landWaitsFor', () => {
  const file = (path: string) => ({ path, old_path: '', status: 'M', binary: false, added: 1, removed: 0, hunks: null, omitted: '' })
  const uncommitted = (files: Patch['files']): Patch => ({ base: 'base', head: H40, against: 'head', files })

  it('in the uncommitted view, is the files listed: loom refuses a land while the worktree has any', () => {
    expect(landWaitsFor(uncommitted([file('a.go'), file('b.go')]))).toBe(2)
    expect(landWaitsFor(uncommitted([]))).toBe(0)
    expect(landWaitsFor(uncommitted(null))).toBe(0)
  })

  it("in an older loom's full diff, is 0: its files mix commits with the worktree, so loom's answer decides", () => {
    expect(landWaitsFor({ base: 'base', files: [file('a.go')] })).toBe(0)
    expect(landWaitsFor({ base: 'base', against: 'base', files: [file('a.go')] })).toBe(0)
  })
})

describe('landBlock', () => {
  const session = (group: Session['group'], status: Session['status'] = 'Ready') => ({ group, status }) as Session

  it('is paused for a paused session, by its group or its status', () => {
    expect(landBlock(session('paused', 'Paused'))).toBe('paused')
    expect(landBlock(session('paused'))).toBe('paused')
    expect(landBlock(session('your_turn', 'Paused'))).toBe('paused')
  })

  it("is turn while the agent's turn is on, as Push's gate reads it", () => {
    expect(landBlock(session('working', 'Running'))).toBe('turn')
    expect(landBlock(session('needs_you', 'Prompting'))).toBe('turn')
  })

  it('is null between turns, and when the page holds no session', () => {
    expect(landBlock(session('your_turn'))).toBeNull()
    expect(landBlock(session('needs_you', 'Ready'))).toBeNull()
    expect(landBlock(null)).toBeNull()
  })
})
