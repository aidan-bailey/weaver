import { describe, expect, it } from 'vitest'
import { autoReason, autoRefusalReason, stringParams } from './autoApproval'

describe('autoReason', () => {
  it('keeps a reason the card has a line for', () => {
    expect(autoReason('fields')).toBe('fields')
    expect(autoReason('other_item')).toBe('other_item')
    expect(autoReason('malformed')).toBe('malformed')
  })

  it("gives '' for a reason it does not know, or one that is no string", () => {
    expect(autoReason('brand_new_reason')).toBe('')
    expect(autoReason('')).toBe('')
    expect(autoReason(undefined)).toBe('')
    expect(autoReason(7)).toBe('')
    expect(autoReason({ toString: () => 'fields' })).toBe('')
  })
})

describe('autoRefusalReason', () => {
  it("shows a denied approval's reason", () => {
    expect(autoRefusalReason('denied', 'fields')).toBe('fields')
    expect(autoRefusalReason('', 'tool')).toBe('tool')
    expect(autoRefusalReason(undefined, 'tool')).toBe('tool')
    expect(autoRefusalReason('denied', 'brand_new_reason')).toBe('')
  })

  it('shows none for an approval that timed out, was cancelled or was allowed', () => {
    expect(autoRefusalReason('timed_out', 'fields')).toBe('')
    expect(autoRefusalReason('cancelled', 'fields')).toBe('')
    expect(autoRefusalReason('allowed', 'fields')).toBe('')
  })
})

describe('stringParams', () => {
  it('keeps string values and blanks the rest', () => {
    expect(stringParams({ tool: 'update_items', fields: ['status'], count: 2, none: null })).toEqual({
      tool: 'update_items',
      fields: '',
      count: '',
      none: '',
    })
  })

  it('gives no params for anything but an object', () => {
    expect(stringParams(undefined)).toEqual({})
    expect(stringParams(null)).toEqual({})
    expect(stringParams('tool')).toEqual({})
    expect(stringParams(3)).toEqual({})
  })
})
