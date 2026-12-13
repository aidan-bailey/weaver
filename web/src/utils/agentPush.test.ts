import { describe, it, expect } from 'vitest'
import type { Notice, Session } from '@/api/loomTypes'
import { NO_PUSH, pushOutcome, pushWaitsForTurn, pushedText } from './agentPush'

const notice: Notice = { text: 'pushed', error: false, at: 't' }

describe('NO_PUSH', () => {
  it('is idle with no outcome', () => {
    expect(NO_PUSH).toEqual({ running: false, outcome: null })
  })
})

describe('pushOutcome', () => {
  it('is pushed with the notices passed through', () => {
    expect(pushOutcome({ notices: [notice] })).toEqual({ kind: 'pushed', notices: [notice] })
  })

  it('turns null and missing notices into an empty list', () => {
    expect(pushOutcome({ notices: null })).toEqual({ kind: 'pushed', notices: [] })
    expect(pushOutcome({})).toEqual({ kind: 'pushed', notices: [] })
  })

  it.each([
    ['null', null],
    ['a string', 'x'],
    ['an array', []],
  ])('is a failure for %s', (_name, answer) => {
    const outcome = pushOutcome(answer)
    expect(outcome.kind).toBe('failed')
    expect(outcome.kind === 'failed' && outcome.error).toBeInstanceOf(Error)
  })
})

describe('pushWaitsForTurn', () => {
  const session = (group: Session['group'], status: Session['status'] = 'Ready') => ({ group, status }) as Session

  it('is true while the agent is working', () => {
    expect(pushWaitsForTurn(session('working', 'Running'))).toBe(true)
  })

  it('is true while a question or permission dialog is open mid-turn', () => {
    expect(pushWaitsForTurn(session('needs_you', 'Prompting'))).toBe(true)
  })

  it('is false for every other group and for no session', () => {
    expect(pushWaitsForTurn(session('your_turn'))).toBe(false)
    expect(pushWaitsForTurn(session('needs_you', 'Ready'))).toBe(false)
    expect(pushWaitsForTurn(session('paused'))).toBe(false)
    expect(pushWaitsForTurn(null)).toBe(false)
  })
})

describe('pushedText', () => {
  it('names the branch when there is one', () => {
    expect(pushedText('agent/7')).toEqual({ key: 'agentPush.pushed', params: { branch: 'agent/7' } })
  })

  it('has a form without a branch', () => {
    expect(pushedText('')).toEqual({ key: 'agentPush.pushedNoBranch', params: {} })
    expect(pushedText(undefined as unknown as string)).toEqual({ key: 'agentPush.pushedNoBranch', params: {} })
  })
})
