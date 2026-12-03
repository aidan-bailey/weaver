import { isAxiosError } from 'axios'
import { api, getToken } from './client'
import type {
  AssistantConversationView,
  AssistantEvent,
  AssistantItemRef,
  AssistantMessage,
  AssistantPageContext,
  AssistantStatusView,
  AssistantTab,
} from './assistantTypes'
import { createSSEParser } from '@/utils/sseParser'

interface DataResponse<T> {
  data: T
}

/** GET /assistant/status: runner reachable, Claude signed in, version. */
export async function getAssistantStatus(): Promise<AssistantStatusView> {
  const res = await api.get<DataResponse<AssistantStatusView>>('/assistant/status')
  return res.data.data
}

/** GET /assistant/conversation: the stored transcript and the live turn's state. */
export async function getAssistantConversation(before?: string): Promise<AssistantConversationView> {
  const res = await api.get<DataResponse<AssistantConversationView>>('/assistant/conversation', {
    params: before ? { before } : undefined,
  })
  return res.data.data
}

/** POST /assistant/conversation/messages: sends one message with the page context. */
export async function sendAssistantMessage(text: string, context: AssistantPageContext | null): Promise<AssistantMessage> {
  const res = await api.post<DataResponse<AssistantMessage>>('/assistant/conversation/messages', {
    text,
    context: context ?? undefined,
  })
  return res.data.data
}

/** POST /assistant/conversation/approvals/:id: allow or deny one change. */
export async function answerAssistantApproval(id: string, allow: boolean, forChat: boolean): Promise<void> {
  await api.post(`/assistant/conversation/approvals/${encodeURIComponent(id)}`, { allow, for_chat: forChat })
}

/** DELETE /assistant/conversation: new chat. */
export async function newAssistantChat(): Promise<void> {
  await api.delete('/assistant/conversation')
}

/** GET /assistant/conversations: the caller's open chat tabs. */
export async function listAssistantTabs(): Promise<AssistantTab[]> {
  const res = await api.get<DataResponse<AssistantTab[]>>('/assistant/conversations')
  return res.data.data
}

function itemLookupBody(ref: AssistantItemRef) {
  return { namespace: ref.namespace, project_key: ref.project_key, item_number: ref.number }
}

/** POST /assistant/conversations/items/open: the item's open chat, or null when it has none (404). */
export async function openItemConversation(ref: AssistantItemRef): Promise<AssistantTab | null> {
  try {
    const res = await api.post<DataResponse<AssistantTab>>('/assistant/conversations/items/open', itemLookupBody(ref))
    return res.data.data
  } catch (err) {
    if (isAxiosError(err) && err.response?.status === 404) return null
    throw err
  }
}

/** POST /assistant/conversations/items: the item's chat, created (or reopened) now. */
export async function createItemConversation(ref: AssistantItemRef): Promise<AssistantTab> {
  const res = await api.post<DataResponse<AssistantTab>>('/assistant/conversations/items', itemLookupBody(ref))
  return res.data.data
}

/** POST /assistant/conversations/:id/close: closes an item chat's tab (the transcript is kept). */
export async function closeAssistantConversation(id: string): Promise<void> {
  await api.post(`/assistant/conversations/${encodeURIComponent(id)}/close`)
}

/** A stream request the API refused; status is the HTTP status. */
export class AssistantStreamError extends Error {
  status: number
  constructor(status: number) {
    super(`assistant stream failed with status ${status}`)
    this.status = status
  }
}

/**
 * Streams the caller's events after `after` until the server ends the stream
 * (a new chat or a runner restart: reload the conversation, then reconnect) or
 * `signal` aborts. Uses fetch, since EventSource cannot send the bearer token.
 */
export async function streamAssistantEvents(
  after: number,
  onEvent: (e: AssistantEvent) => void,
  signal: AbortSignal,
): Promise<void> {
  const res = await fetch(`/api/v1/assistant/conversation/stream?after=${after}`, {
    headers: { Authorization: `Bearer ${getToken() ?? ''}`, Accept: 'text/event-stream' },
    signal,
  })
  if (!res.ok || !res.body) throw new AssistantStreamError(res.status)
  const feed = createSSEParser((f) => {
    try {
      onEvent(JSON.parse(f.data) as AssistantEvent)
    } catch {
      // A frame that is not an event is skipped.
    }
  })
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  for (;;) {
    const { done, value } = await reader.read()
    if (done) return
    feed(decoder.decode(value, { stream: true }))
  }
}
