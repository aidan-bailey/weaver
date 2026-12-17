import { describe, expect, it } from 'vitest'
import type { ModelProviderConfig } from '@/api/systemSettings'
import { providerReady, toggleFailures } from './systemFeatures'

const saved: ModelProviderConfig = {
  provider: 'anthropic',
  model: 'claude-haiku-5-5',
  base_url: '',
  api_key: '••••••••',
}

describe('providerReady', () => {
  it('is not ready while no provider is loaded', () => {
    expect(providerReady(undefined)).toBe(false)
  })

  it('is not ready with an empty key', () => {
    expect(providerReady({ ...saved, api_key: '' })).toBe(false)
  })

  it('is not ready when the saved key cannot be read', () => {
    expect(providerReady({ ...saved, key_unreadable: true })).toBe(false)
  })

  it('is ready with a saved, readable key', () => {
    expect(providerReady(saved)).toBe(true)
    expect(providerReady({ ...saved, key_unreadable: false })).toBe(true)
  })
})

describe('toggleFailures', () => {
  const refusedA = new Error('a refused')
  const refusedB = new Error('b refused')

  it('keeps a refusal for each switch, so two refusals in flight each keep their reason', () => {
    let failures = toggleFailures({}, { kind: 'toggled', key: 'a' })
    failures = toggleFailures(failures, { kind: 'toggled', key: 'b' })
    failures = toggleFailures(failures, { kind: 'refused', key: 'a', error: refusedA })
    failures = toggleFailures(failures, { kind: 'refused', key: 'b', error: refusedB })
    expect(failures).toEqual({ a: refusedA, b: refusedB })
  })

  it('clears only the switch toggled again', () => {
    const failures = toggleFailures({ a: refusedA, b: refusedB }, { kind: 'toggled', key: 'a' })
    expect(failures).toEqual({ b: refusedB })
  })

  it('replaces an older refusal of the same switch', () => {
    expect(toggleFailures({ a: refusedA }, { kind: 'refused', key: 'a', error: refusedB })).toEqual({ a: refusedB })
  })

  it('leaves the failures as they are when the switch toggled had none', () => {
    const failures = { b: refusedB }
    expect(toggleFailures(failures, { kind: 'toggled', key: 'a' })).toBe(failures)
  })

  it('never changes the failures it is given', () => {
    const failures = { a: refusedA }
    toggleFailures(failures, { kind: 'toggled', key: 'a' })
    toggleFailures(failures, { kind: 'refused', key: 'b', error: refusedB })
    expect(failures).toEqual({ a: refusedA })
  })
})
