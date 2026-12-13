import { describe, expect, it } from 'vitest'
import { assignToMeAction, cardMoves, markDoneMove, moveNeedsStartConfirm } from './workItemGraphActions'

const statuses = [
  { name: 'open', category: 'todo' },
  { name: 'in_progress', category: 'in_progress' },
  { name: 'done', category: 'done' },
  { name: 'released', category: 'done' },
  { name: 'cancelled', category: 'cancelled' },
]
const node = (over = {}) => ({ status: 'in_progress', subItems: { total: 0, completed: 0 }, ...over })

describe('cardMoves', () => {
  it('offers the transitions from the node status, in order, without repeats or itself', () => {
    const t = { in_progress: [{ to_status: 'done' }, { to_status: 'open' }, { to_status: 'done' }, { to_status: 'in_progress' }] }
    expect(cardMoves(node(), statuses, t).map((m) => m.status)).toEqual(['done', 'open'])
  })

  it('offers nothing before the workflow loads, or from a status with no transitions', () => {
    expect(cardMoves(node(), statuses, undefined)).toEqual([])
    expect(cardMoves(node({ status: 'done' }), statuses, { in_progress: [{ to_status: 'done' }] })).toEqual([])
  })

  it('marks done targets while sub-items are unfinished, and only those', () => {
    const t = { in_progress: [{ to_status: 'done' }, { to_status: 'cancelled' }] }
    const moves = cardMoves(node({ subItems: { total: 3, completed: 2 } }), statuses, t)
    expect(moves.map((m) => m.blockedBySubItems)).toEqual([true, false])
    expect(cardMoves(node({ subItems: null }), statuses, t)[0].blockedBySubItems).toBe(false)
  })

  it('gives an unknown status an empty category', () => {
    expect(cardMoves(node(), statuses, { in_progress: [{ to_status: 'gone' }] })[0].category).toBe('')
  })
})

describe('markDoneMove', () => {
  it('has a Mark done move only with exactly one done target', () => {
    const one = cardMoves(node(), statuses, { in_progress: [{ to_status: 'open' }, { to_status: 'done' }] })
    expect(markDoneMove(one)?.status).toBe('done')
    const two = cardMoves(node(), statuses, { in_progress: [{ to_status: 'done' }, { to_status: 'released' }] })
    expect(markDoneMove(two)).toBeNull()
    expect(markDoneMove(cardMoves(node(), statuses, { in_progress: [{ to_status: 'cancelled' }] }))).toBeNull()
  })
})

describe('moveNeedsStartConfirm', () => {
  it('asks before a blocked item starts, and not otherwise', () => {
    const start = { status: 'in_progress', category: 'in_progress', blockedBySubItems: false }
    expect(moveNeedsStartConfirm({ blocked: true, category: 'todo' }, start)).toBe(true)
    expect(moveNeedsStartConfirm({ blocked: false, category: 'todo' }, start)).toBe(false)
    expect(moveNeedsStartConfirm({ blocked: true, category: 'in_progress' }, start)).toBe(false)
    expect(moveNeedsStartConfirm({ blocked: true, category: 'todo' }, { ...start, status: 'done', category: 'done' })).toBe(false)
  })
})

describe('assignToMeAction', () => {
  it('offers nothing without a role that may be assigned', () => {
    for (const role of [undefined, 'viewer', 'customer']) expect(assignToMeAction(null, 'me', role)).toBe('none')
  })

  it('offers nothing without a user, or on their own item', () => {
    expect(assignToMeAction(null, undefined, 'member')).toBe('none')
    expect(assignToMeAction('me', 'me', 'member')).toBe('none')
  })

  it('assigns an unassigned item at once, for an owner, an admin or a member', () => {
    for (const role of ['owner', 'admin', 'member']) expect(assignToMeAction(null, 'me', role)).toBe('assign')
  })

  it("takes over someone else's item", () => {
    expect(assignToMeAction('sam', 'me', 'member')).toBe('takeOver')
  })
})
