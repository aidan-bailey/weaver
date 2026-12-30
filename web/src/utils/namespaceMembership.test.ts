import { describe, expect, it } from 'vitest'
import { isOutsideNamespace } from './namespaceMembership'

describe('isOutsideNamespace', () => {
  it('is true for someone the search does not name the namespace for', () => {
    expect(isOutsideNamespace([], 'acme')).toBe(true)
    expect(isOutsideNamespace(['default', 'other'], 'acme')).toBe(true)
    expect(isOutsideNamespace(undefined, 'acme')).toBe(true)
  })

  it('is false for someone it does name it for', () => {
    expect(isOutsideNamespace(['other', 'acme'], 'acme')).toBe(false)
  })

  it('has nobody outside the default namespace, which has almost no members of its own', () => {
    expect(isOutsideNamespace([], 'default')).toBe(false)
    expect(isOutsideNamespace(['acme'], 'default')).toBe(false)
  })

  it('has nobody outside a namespace that is not known', () => {
    expect(isOutsideNamespace([], undefined)).toBe(false)
    expect(isOutsideNamespace([], '')).toBe(false)
  })
})
