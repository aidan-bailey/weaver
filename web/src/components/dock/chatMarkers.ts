import { AGENT_DOT } from '@/components/agent/styles'
import { CHAT_WORD_KEY, MEANING_COLOR } from '@/utils/agentStatus'
import type { ChatMarker } from '@/utils/assistantList'

/**
 * The dot of a chat's marker, in the list's rows and the tab row's tabs: the colour of the meaning the
 * marker shares with a session (an answer asked yellow, a reply under way blue and pulsing). The unread
 * dot is not a status and stays indigo.
 */
export const MARKER_CLASS: Record<ChatMarker, string> = {
  approval: AGENT_DOT[MEANING_COLOR.answer],
  waiting: AGENT_DOT[MEANING_COLOR.answer],
  busy: `animate-pulse ${AGENT_DOT[MEANING_COLOR.working]}`,
  unread: 'bg-indigo-500',
}

/** The i18n key of a marker's screen-reader text: a chat state's word, but for the unread dot. */
export const MARKER_LABEL = {
  approval: CHAT_WORD_KEY.approval,
  waiting: CHAT_WORD_KEY.needs_you,
  busy: CHAT_WORD_KEY.working,
  unread: 'assistant.list.unread',
} as const
