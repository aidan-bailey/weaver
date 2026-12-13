import { describe, it, expect } from 'vitest'
import { IDLE_ACTION, actionSettled, actionStarted, type ActionState } from './agentAction'

type Out = { kind: 'done' } | { kind: 'failed'; error: unknown }

describe('action states', () => {
  const out: Out = { kind: 'done' }
  const failed: Out = { kind: 'failed', error: new Error('x') }

  it('IDLE_ACTION is idle with no outcome', () => {
    expect(IDLE_ACTION).toEqual({ running: false, outcome: null })
    expect(Object.isFrozen(IDLE_ACTION)).toBe(true)
  })

  describe('actionStarted', () => {
    it('marks an unknown agent running', () => {
      expect(actionStarted<Out>({}, 'a')).toEqual({ a: { running: true, outcome: null } })
    })

    it('clears a previous outcome and leaves the others alone', () => {
      const b: ActionState<Out> = { running: true, outcome: null }
      const states = { a: { running: false, outcome: failed }, b }
      const next = actionStarted<Out>(states, 'a')
      expect(next.a).toEqual({ running: true, outcome: null })
      expect(next.b).toBe(b)
    })

    it('returns the same object when the agent is already running', () => {
      const states = { a: { running: true, outcome: null } }
      expect(actionStarted<Out>(states, 'a')).toBe(states)
    })
  })

  describe('actionSettled', () => {
    it('stops the agent with its outcome and leaves the others as they were', () => {
      const running: ActionState<Out> = { running: true, outcome: null }
      const holding: ActionState<Out> = { running: false, outcome: failed }
      const next = actionSettled<Out>({ a: { running: true, outcome: null }, b: running, c: holding }, 'a', out)
      expect(next.a).toEqual({ running: false, outcome: out })
      expect(next.b).toBe(running)
      expect(next.c).toBe(holding)
    })
  })
})
