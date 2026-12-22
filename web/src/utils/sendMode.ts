/** The modes a chat can send a message in (the API's `mode`). */
export type ChatSendMode = 'next_step' | 'now' | 'when_finished'

/** The modes in the order a menu lists them. */
export const CHAT_SEND_MODES: ChatSendMode[] = ['next_step', 'now', 'when_finished']

/** The user preference holding the mode Enter sends in. */
export const SEND_MODE_PREFERENCE = 'chat_send_mode'

/** A saved value as a mode: `next_step` when it is unset or unreadable. */
export function parseSendMode(value: unknown): ChatSendMode {
  return CHAT_SEND_MODES.find((mode) => mode === value) ?? 'next_step'
}

/** The mode Send and Enter use in a chat offering `offered`: the saved one, else `next_step`, else the first. */
export function defaultSendMode(stored: unknown, offered: ChatSendMode[]): ChatSendMode {
  const saved = parseSendMode(stored)
  if (offered.includes(saved)) return saved
  return offered.includes('next_step') ? 'next_step' : offered[0]
}

/** The mode a key press sends in: Enter in `fallback`, Ctrl+Enter or Cmd+Enter in `now`; null for any other key. */
export function sendModeForKey(
  e: { key: string; shiftKey: boolean; ctrlKey: boolean; metaKey: boolean },
  fallback: ChatSendMode,
  offered: ChatSendMode[],
): ChatSendMode | null {
  if (e.key !== 'Enter' || e.shiftKey) return null
  return (e.ctrlKey || e.metaKey) && offered.includes('now') ? 'now' : fallback
}
