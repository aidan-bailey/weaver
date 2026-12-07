import { describe, expect, it } from 'vitest'
import {
  NO_PENDING_MOVES,
  dropMove,
  pendingTarget,
  pruneSettledMoves,
  settleMove,
  startMove,
  statusWithPending,
} from './pendingMoves'

const item = { id: 'a', status: 'open' }

describe('startMove / settleMove / dropMove', () => {
  it('records an in-flight move without touching the input', () => {
    const next = startMove(NO_PENDING_MOVES, 'a', 'done')
    expect(next.get('a')).toEqual({ to: 'done', settled: false })
    expect(NO_PENDING_MOVES.size).toBe(0)
  })

  it('settles a move and keeps its target', () => {
    const settled = settleMove(startMove(NO_PENDING_MOVES, 'a', 'done'), 'a')
    expect(settled.get('a')).toEqual({ to: 'done', settled: true })
  })

  it('returns the same map when there is nothing to settle or drop', () => {
    const moves = startMove(NO_PENDING_MOVES, 'a', 'done')
    expect(settleMove(moves, 'b')).toBe(moves)
    expect(settleMove(settleMove(moves, 'a'), 'a').get('a')?.settled).toBe(true)
    expect(dropMove(moves, 'b')).toBe(moves)
  })

  it('drops one entry and leaves the others', () => {
    const moves = startMove(startMove(NO_PENDING_MOVES, 'a', 'done'), 'b', 'review')
    const next = dropMove(moves, 'a')
    expect([...next.keys()]).toEqual(['b'])
    expect(moves.size).toBe(2)
  })
})

describe('pendingTarget / statusWithPending', () => {
  it('places an item with no entry under its own status', () => {
    expect(pendingTarget(NO_PENDING_MOVES, item)).toBeUndefined()
    expect(statusWithPending(NO_PENDING_MOVES, item)).toBe('open')
  })

  it('places an in-flight item under its target', () => {
    const moves = startMove(NO_PENDING_MOVES, 'a', 'done')
    expect(pendingTarget(moves, item)).toBe('done')
    expect(statusWithPending(moves, item)).toBe('done')
  })

  it('keeps a settled item under its target until the items catch up', () => {
    const moves = settleMove(startMove(NO_PENDING_MOVES, 'a', 'done'), 'a')
    expect(statusWithPending(moves, item)).toBe('done')
    expect(pendingTarget(moves, { id: 'a', status: 'done' })).toBeUndefined()
  })

  it('keeps an in-flight item pending even when a refetch already shows the target', () => {
    const moves = startMove(NO_PENDING_MOVES, 'a', 'done')
    expect(pendingTarget(moves, { id: 'a', status: 'done' })).toBe('done')
  })
})

describe('pruneSettledMoves', () => {
  const settled = settleMove(startMove(NO_PENDING_MOVES, 'a', 'done'), 'a')

  it('drops a settled move whose item shows the target', () => {
    expect(pruneSettledMoves(settled, [{ id: 'a', status: 'done' }]).size).toBe(0)
  })

  it('drops a settled move whose item left the list', () => {
    expect(pruneSettledMoves(settled, [{ id: 'b', status: 'open' }]).size).toBe(0)
  })

  it('keeps a settled move until the items show the target', () => {
    expect(pruneSettledMoves(settled, [item])).toBe(settled)
  })

  it('keeps an in-flight move whatever the items show', () => {
    const inFlight = startMove(NO_PENDING_MOVES, 'a', 'done')
    expect(pruneSettledMoves(inFlight, [{ id: 'a', status: 'done' }])).toBe(inFlight)
    expect(pruneSettledMoves(inFlight, [])).toBe(inFlight)
  })

  it('does not mutate its input', () => {
    pruneSettledMoves(settled, [{ id: 'a', status: 'done' }])
    expect(settled.size).toBe(1)
  })
})
