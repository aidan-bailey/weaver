// Pure form logic for the Model provider card. The type import keeps the API
// client (which touches localStorage at import time) out of unit tests.
import type { ModelProviderConfig } from '@/api/systemSettings'

// What the API returns in place of a stored key, and accepts back to keep it.
export const API_KEY_MASK = '••••••••'

export interface ModelProviderDraft {
  model: string
  baseUrl: string
  apiKey: string
  keyTouched: boolean
}

export function draftFrom(saved: ModelProviderConfig): ModelProviderDraft {
  return { model: saved.model, baseUrl: saved.base_url, apiKey: '', keyTouched: false }
}

// A readable key is stored; an unreadable one has to be entered again.
export function keyStored(saved: ModelProviderConfig): boolean {
  return saved.api_key !== '' && !saved.key_unreadable
}

function hasNewKey(draft: ModelProviderDraft): boolean {
  return draft.apiKey.trim() !== ''
}

// A key field left blank shows the stored key's mask again: it is the same draft
// as one never touched, so Save sends the mask and the API keeps the stored key.
// A typed key, or a blank field with no readable key behind it, is returned as it is.
export function afterKeyBlur(draft: ModelProviderDraft, saved: ModelProviderConfig): ModelProviderDraft {
  if (!keyStored(saved) || !draft.keyTouched || hasNewKey(draft)) return draft
  return { ...draft, apiKey: '', keyTouched: false }
}

export function isDirty(draft: ModelProviderDraft, saved: ModelProviderConfig): boolean {
  return (
    draft.model.trim() !== saved.model ||
    draft.baseUrl.trim() !== saved.base_url ||
    hasNewKey(draft)
  )
}

export function canSave(draft: ModelProviderDraft, saved: ModelProviderConfig): boolean {
  if (draft.model.trim() === '') return false
  if (keyStored(saved)) return isDirty(draft, saved)
  return hasNewKey(draft)
}

export function toPayload(draft: ModelProviderDraft, saved: ModelProviderConfig): ModelProviderConfig {
  return {
    provider: saved.provider,
    model: draft.model.trim(),
    base_url: draft.baseUrl.trim(),
    api_key: hasNewKey(draft) ? draft.apiKey.trim() : keyStored(saved) ? API_KEY_MASK : '',
  }
}
