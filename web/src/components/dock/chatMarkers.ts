import type { ChatMarker } from '@/utils/assistantList'

/** The dot of a chat's marker, in the list's rows and the tab row's tabs. */
export const MARKER_CLASS: Record<ChatMarker, string> = {
  approval: 'bg-amber-500',
  waiting: 'bg-yellow-500',
  busy: 'animate-pulse bg-indigo-500',
  unread: 'bg-indigo-500',
}

/** The i18n key of a marker's screen-reader text. */
export const MARKER_LABEL = {
  approval: 'assistant.list.awaitingApproval',
  waiting: 'assistant.list.waiting',
  busy: 'assistant.list.working',
  unread: 'assistant.list.unread',
} as const
