import type { TFunction } from 'i18next'
import { describe, expect, it } from 'vitest'
import en from '@/i18n/en.json'
import { resolveActivityValue } from './activityValues'

// A stand-in for i18next that reads en.json and, like i18next, returns
// defaultValue for a key it doesn't hold.
const strings = en as Record<string, string>
const t = ((key: string, opts?: { defaultValue?: string }) => strings[key] ?? opts?.defaultValue ?? key) as unknown as TFunction

describe('resolveActivityValue', () => {
  it('shows a complexity level by its name', () => {
    expect(resolveActivityValue('complexity', 'xhigh', undefined, t)).toBe('Extra high')
  })

  it('shows an old numeric complexity as the raw number', () => {
    expect(resolveActivityValue('complexity', '3', undefined, t)).toBe('3')
  })

  it('still translates a priority', () => {
    expect(resolveActivityValue('priority', 'high', undefined, t)).toBe('High')
  })

  it('resolves a user id to the member name', () => {
    const members = [{ user_id: 'u1', display_name: 'Ada' }] as Parameters<typeof resolveActivityValue>[2]
    expect(resolveActivityValue('assignee_id', 'u1', members, t)).toBe('Ada')
  })

  it('shows an estimate in hours and minutes', () => {
    expect(resolveActivityValue('estimated_seconds', '14400', undefined, t)).toBe('4h')
    expect(resolveActivityValue('estimated_seconds', '5400', undefined, t)).toBe('1h 30m')
    expect(resolveActivityValue('estimated_seconds', '1800', undefined, t)).toBe('30m')
    // Past a day it stays in hours, as in the Properties panel.
    expect(resolveActivityValue('estimated_seconds', '129600', undefined, t)).toBe('36h')
  })

  it('leaves an untranslated field alone', () => {
    expect(resolveActivityValue('title', 'Hello', undefined, t)).toBe('Hello')
  })
})
