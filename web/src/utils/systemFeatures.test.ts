import { describe, expect, it } from 'vitest'
import type { ModelProviderConfig } from '@/api/systemSettings'
import { providerReady } from './systemFeatures'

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
