import { describe, expect, it } from 'vitest'
import { ASSISTANT_LIMIT_MAX, ASSISTANT_LIMIT_MIN, effectiveLimit, limitSave } from './assistantLimits'

describe('limitSave', () => {
  it('sets a whole number in range that differs from the stored one', () => {
    expect(limitSave('3', undefined)).toEqual({ kind: 'set', value: 3 })
    expect(limitSave(' 16 ', 4)).toEqual({ kind: 'set', value: 16 })
    expect(limitSave('1', 2)).toEqual({ kind: 'set', value: 1 })
    expect(limitSave('07', 4)).toEqual({ kind: 'set', value: 7 })
  })

  it('does nothing for the stored value, or an empty field with nothing stored', () => {
    expect(limitSave('4', 4)).toEqual({ kind: 'none' })
    expect(limitSave(' 4 ', 4)).toEqual({ kind: 'none' })
    expect(limitSave('', undefined)).toEqual({ kind: 'none' })
    expect(limitSave('  ', undefined)).toEqual({ kind: 'none' })
  })

  it('deletes the setting when the field is emptied, returning to the default', () => {
    expect(limitSave('', 6)).toEqual({ kind: 'delete' })
    expect(limitSave('   ', 6)).toEqual({ kind: 'delete' })
  })

  it('refuses anything but a whole number from 1 to 16', () => {
    for (const text of ['0', '17', '-1', '2.5', '1e1', 'four', '+3', '0x4']) {
      expect(limitSave(text, undefined), text).toEqual({ kind: 'invalid' })
    }
  })

  it('matches the API range', () => {
    expect([ASSISTANT_LIMIT_MIN, ASSISTANT_LIMIT_MAX]).toEqual([1, 16])
  })
})

describe('effectiveLimit', () => {
  it('prefers the setting over the default', () => {
    expect(effectiveLimit(6, 4)).toBe(6)
    expect(effectiveLimit(undefined, 4)).toBe(4)
    expect(effectiveLimit(undefined, undefined)).toBeUndefined()
  })
})
