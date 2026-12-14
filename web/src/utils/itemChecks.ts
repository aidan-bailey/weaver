// Pure logic for the Item checks card on System Settings → Features.

export type ItemChecksBlocker = 'semantic_search' | 'model_key'

/**
 * What stops the switch from being turned on: semantic search is named first
 * when both prerequisites are missing; null when neither is.
 */
export function itemChecksBlocker(semanticSearchOn: boolean, keySaved: boolean): ItemChecksBlocker | null {
  if (!semanticSearchOn) return 'semantic_search'
  if (!keySaved) return 'model_key'
  return null
}

// The reasons the worker writes into the paused state: the model provider's
// failure kinds, plus the two it finds before making a call.
export const PAUSED_REASONS: readonly string[] = [
  'key_rejected',
  'billing',
  'no_such_model',
  'rate_limited',
  'unavailable',
  'not_configured',
  'key_unreadable',
]

/** The i18n key for a paused reason; a reason this build doesn't know reads as unavailable. */
export function pausedReasonKey(reason: string): string {
  const known = PAUSED_REASONS.includes(reason) ? reason : 'unavailable'
  return `admin.features.itemChecks.paused.${known}`
}

const MESSAGE_LIMIT = 300

/** The provider's message cut to a readable length, with an ellipsis when it was longer. */
export function clipPausedMessage(message: string): string {
  const chars = Array.from(message.trim())
  if (chars.length <= MESSAGE_LIMIT) return chars.join('')
  return `${chars.slice(0, MESSAGE_LIMIT).join('').trimEnd()}…`
}
