import { describe, it, expect } from 'vitest'
import { isBlocked, needsStartConfirm, parseDependency } from './dependencies'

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
