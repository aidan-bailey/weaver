import { describe, it, expect } from 'vitest'
import {
  blocksItem,
  countNeedingStartConfirm,
  groupRelations,
  isBlocked,
  needsStartConfirm,
  parseDependency,
  statusCategory,
} from './dependencies'

describe('isBlocked', () => {
  it('is true only with at least one open blocker', () => {
    expect(isBlocked({ blocker_summary: { open: 1 } })).toBe(true)
    expect(isBlocked({ blocker_summary: { open: 0 } })).toBe(false)
    expect(isBlocked({ blocker_summary: undefined })).toBe(false)
    expect(isBlocked({ blocker_summary: null })).toBe(false)
    expect(isBlocked({})).toBe(false)
  })
})

describe('needsStartConfirm', () => {
  const blocked = { blocker_summary: { open: 2 } }
  const free = { blocker_summary: { open: 0 } }

  it('asks when a blocked item moves into an in-progress status', () => {
    expect(needsStartConfirm(blocked, 'todo', 'in_progress')).toBe(true)
    expect(needsStartConfirm(blocked, 'done', 'in_progress')).toBe(true)
  })

  it('does not ask between in-progress statuses', () => {
    expect(needsStartConfirm(blocked, 'in_progress', 'in_progress')).toBe(false)
  })

  it('does not ask for an unblocked item or a non-start move', () => {
    expect(needsStartConfirm(free, 'todo', 'in_progress')).toBe(false)
    expect(needsStartConfirm(blocked, 'todo', 'done')).toBe(false)
  })
})

describe('parseDependency', () => {
  it('accepts blocked and ready only', () => {
    expect(parseDependency('blocked')).toBe('blocked')
    expect(parseDependency('ready')).toBe('ready')
    expect(parseDependency('x')).toBeUndefined()
    expect(parseDependency('')).toBeUndefined()
    expect(parseDependency(null)).toBeUndefined()
    expect(parseDependency(undefined)).toBeUndefined()
  })
})

type Rel = Parameters<typeof blocksItem>[0]
function rel(source: string, type: string, target: string, sourceCat = 'todo', targetCat = 'todo'): Rel {
  return {
    source_display_id: source,
    target_display_id: target,
    relation_type: type,
    source_status_category: sourceCat,
    target_status_category: targetCat,
  }
}

describe('blocksItem', () => {
  it('reads both spellings of a blocking link', () => {
    expect(blocksItem(rel('P-1', 'blocks', 'P-2'), 'P-2')).toBe(true)
    expect(blocksItem(rel('P-2', 'blocked_by', 'P-1'), 'P-2')).toBe(true)
  })

  it('is false for the item doing the blocking and for other link types', () => {
    expect(blocksItem(rel('P-1', 'blocks', 'P-2'), 'P-1')).toBe(false)
    expect(blocksItem(rel('P-2', 'blocked_by', 'P-1'), 'P-1')).toBe(false)
    expect(blocksItem(rel('P-1', 'relates_to', 'P-2'), 'P-2')).toBe(false)
  })
})

describe('groupRelations', () => {
  it('puts open blockers first and leaves everything else in order', () => {
    const openBlocker = rel('P-1', 'blocks', 'P-9')
    const doneBlocker = rel('P-9', 'blocked_by', 'P-3', 'todo', 'done')
    const related = rel('P-9', 'relates_to', 'P-4')
    const blocking = rel('P-9', 'blocks', 'P-5')
    const cancelledSpelled = rel('P-9', 'blocked_by', 'P-6', 'todo', 'cancelled')
    const openSpelled = rel('P-9', 'blocked_by', 'Q-7')

    const { openBlockers, others } = groupRelations(
      [related, openBlocker, doneBlocker, blocking, cancelledSpelled, openSpelled],
      'P-9',
    )
    expect(openBlockers).toEqual([openBlocker, openSpelled])
    expect(others).toEqual([related, doneBlocker, blocking, cancelledSpelled])
  })
})

const statuses = [
  { name: 'open', category: 'todo' },
  { name: 'doing', category: 'in_progress' },
  { name: 'review', category: 'in_progress' },
  { name: 'done', category: 'done' },
]

describe('statusCategory', () => {
  it('maps a status name to its category, or empty when unknown', () => {
    expect(statusCategory(statuses, 'doing')).toBe('in_progress')
    expect(statusCategory(statuses, 'nope')).toBe('')
    expect(statusCategory(undefined, 'doing')).toBe('')
  })
})

describe('countNeedingStartConfirm', () => {
  const items = [
    { status: 'open', blocker_summary: { open: 1 } },
    { status: 'open', blocker_summary: { open: 0 } },
    { status: 'review', blocker_summary: { open: 2 } },
    { status: 'done', blocker_summary: { open: 3 } },
  ]

  it('counts blocked items that would enter an in-progress status', () => {
    expect(countNeedingStartConfirm(items, statuses, 'doing')).toBe(2)
  })

  it('is zero for a target outside in-progress', () => {
    expect(countNeedingStartConfirm(items, statuses, 'done')).toBe(0)
    expect(countNeedingStartConfirm(items, statuses, 'open')).toBe(0)
  })
})
