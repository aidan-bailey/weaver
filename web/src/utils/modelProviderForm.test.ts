import { describe, it, expect } from 'vitest'
import type { ModelProviderConfig } from '@/api/systemSettings'
import { API_KEY_MASK, canSave, draftFrom, isDirty, keyStored, toPayload } from './modelProviderForm'

const none: ModelProviderConfig = { provider: 'anthropic', model: 'claude-haiku-5-5', base_url: '', api_key: '' }
const saved: ModelProviderConfig = { ...none, api_key: API_KEY_MASK }
const unreadable: ModelProviderConfig = { ...none, key_unreadable: true }

describe('modelProviderForm', () => {
  it('starts a draft from the saved config with an empty key field', () => {
    expect(draftFrom(saved)).toEqual({ model: 'claude-haiku-5-5', baseUrl: '', apiKey: '', keyTouched: false })
  })

  it('knows when a readable key is stored', () => {
    expect(keyStored(saved)).toBe(true)
    expect(keyStored(none)).toBe(false)
    expect(keyStored(unreadable)).toBe(false)
  })

  it('needs a key before Save when nothing is stored', () => {
    expect(canSave(draftFrom(none), none)).toBe(false)
    expect(canSave({ ...draftFrom(none), apiKey: ' sk-ant-1 ', keyTouched: true }, none)).toBe(true)
    expect(canSave({ ...draftFrom(none), apiKey: '   ', keyTouched: true }, none)).toBe(false)
  })

  it('needs a change to Save when a key is stored, and the key can stay as it is', () => {
    expect(canSave(draftFrom(saved), saved)).toBe(false)
    expect(canSave({ ...draftFrom(saved), model: 'claude-sonnet-5-5' }, saved)).toBe(true)
    expect(canSave({ ...draftFrom(saved), model: '  ' }, saved)).toBe(false)
  })

  it('does not treat a cleared key field as removing the key', () => {
    expect(canSave({ ...draftFrom(saved), apiKey: '', keyTouched: true }, saved)).toBe(false)
  })

  it('needs the key entered again when the stored key is unreadable', () => {
    expect(canSave({ ...draftFrom(unreadable), model: 'x' }, unreadable)).toBe(false)
  })

  it('builds a payload with trimmed fields and the mask for an untouched key', () => {
    expect(toPayload({ ...draftFrom(saved), model: ' claude-sonnet-5-5 ', baseUrl: ' http://gw/ ' }, saved))
      .toEqual({ provider: 'anthropic', model: 'claude-sonnet-5-5', base_url: 'http://gw/', api_key: API_KEY_MASK })
    expect(toPayload({ ...draftFrom(none), apiKey: ' sk-ant-1\n', keyTouched: true }, none).api_key).toBe('sk-ant-1')
  })

  it('never sends the mask without a readable key behind it', () => {
    expect(toPayload(draftFrom(none), none).api_key).toBe('')
    expect(toPayload({ ...draftFrom(unreadable), model: 'x' }, unreadable).api_key).toBe('')
  })

  it('sends the mask for a stored key whose field was touched but left blank', () => {
    expect(toPayload({ ...draftFrom(saved), model: 'x', apiKey: '  ', keyTouched: true }, saved).api_key).toBe(API_KEY_MASK)
  })

  it('reports a draft as dirty only when it differs from what is saved', () => {
    expect(isDirty(draftFrom(saved), saved)).toBe(false)
    expect(isDirty({ ...draftFrom(saved), baseUrl: 'http://gw/' }, saved)).toBe(true)
  })
})
