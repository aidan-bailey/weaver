import { describe, it, expect } from 'vitest'
import { dueDateStatus, progressPercent } from './milestoneProgress'

describe('progressPercent', () => {
  it('rounds closed over total', () => {
    expect(progressPercent(1, 3)).toBe(33)
    expect(progressPercent(2, 3)).toBe(67)
    expect(progressPercent(4, 4)).toBe(100)
  })

  it('is 0 with no items', () => {
    expect(progressPercent(0, 0)).toBe(0)
  })
})

describe('dueDateStatus', () => {
  // Local noon, so the check does not depend on the time of day it runs.
  const today = new Date(2026, 11, 3, 12, 0, 0)

  it('counts overdue days', () => {
    expect(dueDateStatus('2026-12-01', false, today)).toEqual({ kind: 'overdue', tone: 'red', days: 2 })
  })

  it('is due today on the day itself', () => {
    expect(dueDateStatus('2026-12-03', false, today)).toEqual({ kind: 'dueToday', tone: 'yellow' })
  })

  it('counts down within a week, including day 7', () => {
    expect(dueDateStatus('2026-12-04', false, today)).toEqual({ kind: 'dueIn', tone: 'yellow', days: 1 })
    expect(dueDateStatus('2026-12-10', false, today)).toEqual({ kind: 'dueIn', tone: 'yellow', days: 7 })
  })

  it('shows the plain date beyond a week', () => {
    expect(dueDateStatus('2026-12-11', false, today)).toEqual({ kind: 'date', tone: 'muted' })
  })

  it('shows the plain date for a closed milestone, overdue or not', () => {
    expect(dueDateStatus('2026-11-01', true, today)).toEqual({ kind: 'date', tone: 'muted' })
    expect(dueDateStatus('2026-12-04', true, today)).toEqual({ kind: 'date', tone: 'muted' })
  })
})
