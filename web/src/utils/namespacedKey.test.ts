import { describe, expect, it } from 'vitest'
import { namespacedKey } from './namespacedKey'

describe('namespacedKey', () => {
  it('leaves the key alone without a namespace', () => {
    expect(namespacedKey(['projects', 'P', 'items', 3])).toEqual(['projects', 'P', 'items', 3])
    expect(namespacedKey(['projects', 'P'], '')).toEqual(['projects', 'P'])
  })
  it('puts the key under the namespace', () => {
    expect(namespacedKey(['projects', 'P', 'items', 3], 'acme')).toEqual(['namespaces', 'acme', 'projects', 'P', 'items', 3])
  })
  it('returns a new array either way', () => {
    const key = ['projects', 'P']
    expect(namespacedKey(key)).not.toBe(key)
  })
})
