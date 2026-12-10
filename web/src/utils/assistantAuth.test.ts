import { describe, expect, it } from 'vitest'
import { ASSISTANT_API_KEY_VAR, apiKeyToggleEnabled, authNotice, selectedAuth } from './assistantAuth'

describe('selectedAuth', () => {
  it('is the subscription when the setting is unset', () => {
    expect(selectedAuth({})).toBe('subscription')
  })

  it('is the setting when set', () => {
    expect(selectedAuth({ auth_setting: 'api_key' })).toBe('api_key')
    expect(selectedAuth({ auth_setting: 'subscription' })).toBe('subscription')
  })
})

describe('apiKeyToggleEnabled', () => {
  it('stays disabled with no key while on the subscription', () => {
    expect(apiKeyToggleEnabled({ api_key_set: false })).toBe(false)
    expect(apiKeyToggleEnabled({})).toBe(false)
  })

  it('can be switched off in key mode even when the key is gone', () => {
    expect(apiKeyToggleEnabled({ auth_setting: 'api_key', api_key_set: false })).toBe(true)
  })

  it('can be switched on once a key is set', () => {
    expect(apiKeyToggleEnabled({ api_key_set: true })).toBe(true)
  })
})

describe('authNotice', () => {
  it('says nothing while the runner is unreachable', () => {
    expect(authNotice({ reachable: false, signed_in: false })).toBeNull()
    expect(authNotice({ reachable: false, signed_in: false, auth_setting: 'api_key', api_key_set: false })).toBeNull()
  })

  it('asks for the sign-in on the subscription when signed out', () => {
    expect(authNotice({ reachable: true, signed_in: false })).toBe('sign_in')
    expect(authNotice({ reachable: true, signed_in: false, auth_setting: 'subscription', api_key_set: true })).toBe('sign_in')
  })

  it('says nothing on the subscription when signed in', () => {
    expect(authNotice({ reachable: true, signed_in: true, api_key_set: false })).toBeNull()
  })

  it('warns in key mode with no key, signed in or not', () => {
    expect(authNotice({ reachable: true, signed_in: false, auth_setting: 'api_key', api_key_set: false })).toBe('key_missing')
    expect(authNotice({ reachable: true, signed_in: true, auth_setting: 'api_key' })).toBe('key_missing')
  })

  it('says nothing in key mode with a key, even when the subscription is signed out', () => {
    expect(authNotice({ reachable: true, signed_in: false, auth_setting: 'api_key', api_key_set: true })).toBeNull()
  })
})

describe('ASSISTANT_API_KEY_VAR', () => {
  it('names the variable the assistant container reads', () => {
    expect(ASSISTANT_API_KEY_VAR).toBe('ASSISTANT_ANTHROPIC_API_KEY')
  })
})
