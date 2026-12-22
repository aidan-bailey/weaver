/** The modes a chat can send a message in (the API's `mode`). */
export type ChatSendMode = 'next_step' | 'now' | 'when_finished'

/** The modes in the order a menu lists them. */
export const CHAT_SEND_MODES: ChatSendMode[] = ['next_step', 'now', 'when_finished']
