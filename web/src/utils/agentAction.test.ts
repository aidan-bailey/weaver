import { describe, it, expect } from 'vitest'
import { IDLE_ACTION, actionSettled, actionStarted, settleAction, type ActionState } from './agentAction'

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

describe('settleAction', () => {
  const out: Out = { kind: 'done' }

  it('hands the outcome of a resolved perform to onSettled', async () => {
    const settled: (Out | null)[] = []
    await settleAction(async () => out, (o) => settled.push(o))
    expect(settled).toEqual([out])
  })

  it('returns the agent to idle when perform rejects, and the promise resolves', async () => {
    const settled: (Out | null)[] = []
    await expect(
      settleAction<Out>(
        () => Promise.reject(new Error('boom')),
        (o) => settled.push(o),
      ),
    ).resolves.toBeUndefined()
    expect(settled).toEqual([null])
    expect(actionSettled<Out>({ a: { running: true, outcome: null } }, 'a', settled[0])).toEqual({ a: { running: false, outcome: null } })
  })

  it('stores the failure outcome the caller gives for a rejection', async () => {
    const error = new Error('boom')
    const settled: (Out | null)[] = []
    await settleAction<Out>(
      () => Promise.reject(error),
      (o) => settled.push(o),
      (e) => ({ kind: 'failed', error: e }),
    )
    expect(settled).toEqual([{ kind: 'failed', error }])
  })

  it('settles once when perform throws before it returns a promise', async () => {
    const settled: (Out | null)[] = []
    await settleAction<Out>(
      () => {
        throw new Error('sync')
      },
      (o) => settled.push(o),
    )
    expect(settled).toEqual([null])
  })
})
