import type { AssistantStatusView } from '@/api/assistantTypes'

/** The credential the assistant's chats run on: the assistant_auth setting's values. */
export type AssistantAuth = 'subscription' | 'api_key'

/** The variable the assistant container reads the Anthropic API key from. */
export const ASSISTANT_API_KEY_VAR = 'ASSISTANT_ANTHROPIC_API_KEY'

/** The credential chats use: the assistant_auth setting, the subscription when unset. */
export function selectedAuth(st: Pick<AssistantStatusView, 'auth_setting'>): AssistantAuth {
  return st.auth_setting === 'api_key' ? 'api_key' : 'subscription'
}

/**
 * Whether the "Use the API key" toggle can be clicked: a key is set, or key
 * mode is on (so it can be switched back off after the key went away).
 */
export function apiKeyToggleEnabled(st: Pick<AssistantStatusView, 'auth_setting' | 'api_key_set'>): boolean {
  return Boolean(st.api_key_set) || selectedAuth(st) === 'api_key'
}

/**
 * What the card must tell the admin about the selected credential: 'sign_in'
 * when the subscription is selected and signed out (show the sign-in command),
 * 'key_missing' when the API key is selected and the container has none, null
 * otherwise or while the runner can't be reached.
 */
export function authNotice(
  st: Pick<AssistantStatusView, 'reachable' | 'signed_in' | 'auth_setting' | 'api_key_set'>,
): 'sign_in' | 'key_missing' | null {
  if (!st.reachable) return null
  if (selectedAuth(st) === 'api_key') return st.api_key_set ? null : 'key_missing'
  return st.signed_in ? null : 'sign_in'
}
