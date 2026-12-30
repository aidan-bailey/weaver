import { isAxiosError, type AxiosResponse } from 'axios'
import { api, getToken } from './client'
import type {
  AssistantAgent,
  AssistantConversationView,
  AssistantEvent,
  AssistantItemRef,
  AssistantMessage,
  AssistantPageContext,
  AssistantPickRef,
  AssistantSendAnswer,
  AssistantStatusView,
  AssistantTab,
  AssistantTagRef,
  AssistantTagResult,
  AssistantWaitingMessage,
} from './assistantTypes'
import type { ChatSendMode } from '@/utils/sendMode'
import { createSSEParser } from '@/utils/sseParser'

export type { AssistantSendAnswer }

interface DataResponse<T> {
  data: T
}

/** GET /assistant/status: runner reachable, Claude signed in, version. */
export async function getAssistantStatus(): Promise<AssistantStatusView> {
  const res = await api.get<DataResponse<AssistantStatusView>>('/assistant/status')
  return res.data.data
}

function conversationPath(id: string): string {
  return `/assistant/conversations/${encodeURIComponent(id)}`
}

/** GET /assistant/conversations/:id: the stored transcript and the live turn's state. */
export async function getAssistantConversation(id: string, before?: string): Promise<AssistantConversationView> {
  const res = await api.get<DataResponse<AssistantConversationView>>(conversationPath(id), {
    params: before ? { before } : undefined,
  })
  return res.data.data
}

function sendAnswer(res: AxiosResponse<DataResponse<AssistantMessage | AssistantWaitingMessage>>): AssistantSendAnswer {
  return res.status === 202
    ? { waiting: res.data.data as AssistantWaitingMessage }
    : { message: res.data.data as AssistantMessage }
}

/**
 * POST /assistant/conversations/:id/messages: sends one message (with the page context, in General, its @ tags and its
 * screen picks). With a `mode` it waits while a turn runs; without one it is refused then.
 */
export async function sendAssistantMessage(
  id: string,
  text: string,
  context: AssistantPageContext | null,
  tags: AssistantTagRef[] = [],
  picks: AssistantPickRef[] = [],
  mode: ChatSendMode | null = null,
): Promise<AssistantSendAnswer> {
  const res = await api.post<DataResponse<AssistantMessage | AssistantWaitingMessage>>(`${conversationPath(id)}/messages`, {
    text,
    context: context ?? undefined,
    tags: tags.length > 0 ? tags : undefined,
    picks: picks.length > 0 ? picks : undefined,
    mode: mode ?? undefined,
  })
  return sendAnswer(res)
}

/** POST /assistant/conversations/:id/interrupt: stops the turn; false when none runs. */
export async function interruptAssistant(id: string): Promise<boolean> {
  const res = await api.post<DataResponse<{ interrupted: boolean }>>(`${conversationPath(id)}/interrupt`)
  return res.data.data.interrupted
}

function waitingPath(id: string, waitingId: string): string {
  return `${conversationPath(id)}/waiting/${encodeURIComponent(waitingId)}`
}

/** POST /assistant/conversations/:id/waiting/:waitingId/cancel: takes back a held message, or forgets a failed one. */
export async function cancelWaitingMessage(id: string, waitingId: string): Promise<void> {
  await api.post(`${waitingPath(id, waitingId)}/cancel`)
}

/** POST /assistant/conversations/:id/waiting/:waitingId/now: stops the turn, and the message goes in first. */
export async function sendWaitingNow(id: string, waitingId: string): Promise<void> {
  await api.post(`${waitingPath(id, waitingId)}/now`)
}

/** POST /assistant/conversations/:id/waiting/:waitingId/retry: sends a failed message again. */
export async function retryWaitingMessage(id: string, waitingId: string): Promise<AssistantSendAnswer> {
  return sendAnswer(
    await api.post<DataResponse<AssistantMessage | AssistantWaitingMessage>>(`${waitingPath(id, waitingId)}/retry`),
  )
}

/** GET /assistant/tags: what the @ popup offers for `q`, scoped to the page's namespace and project. */
export async function searchAssistantTags(
  q: string,
  ctx: { namespace?: string; projectKey?: string },
  signal?: AbortSignal,
): Promise<AssistantTagResult[]> {
  const res = await api.get<DataResponse<AssistantTagResult[]>>('/assistant/tags', {
    params: { q, namespace: ctx.namespace, project: ctx.projectKey },
    signal,
  })
  return res.data.data
}

/** POST /assistant/conversations/:id/approvals/:approvalId: allow or deny one change. */
export async function answerAssistantApproval(
  id: string,
  approvalId: string,
  allow: boolean,
  forChat: boolean,
): Promise<void> {
  await api.post(`${conversationPath(id)}/approvals/${encodeURIComponent(approvalId)}`, { allow, for_chat: forChat })
}

/** DELETE /assistant/conversations/:id: new chat. */
export async function newAssistantChat(id: string): Promise<void> {
  await api.delete(conversationPath(id))
}

/** GET /assistant/conversations: the caller's open chat tabs. */
export async function listAssistantTabs(): Promise<AssistantTab[]> {
  const res = await api.get<DataResponse<AssistantTab[]>>('/assistant/conversations')
  return res.data.data
}

/** GET /assistant/agents: the agents a chat can talk to, the Assistant first and the rest by name. */
export async function listAssistantAgents(): Promise<AssistantAgent[]> {
  const res = await api.get<DataResponse<AssistantAgent[]>>('/assistant/agents')
  return res.data.data
}

/** The lookup body; `agent` is sent only when given, and without it the API means the Assistant. */
function itemLookupBody(ref: AssistantItemRef, agent?: string) {
  return {
    namespace: ref.namespace,
    project_key: ref.project_key,
    item_number: ref.number,
    ...(agent ? { agent } : {}),
  }
}

/** POST /assistant/conversations/items/open: the item's open chat with the agent, or null when it has none (404). */
export async function openItemConversation(ref: AssistantItemRef, agent?: string): Promise<AssistantTab | null> {
  try {
    const res = await api.post<DataResponse<AssistantTab>>(
      '/assistant/conversations/items/open',
      itemLookupBody(ref, agent),
    )
    return res.data.data
  } catch (err) {
    if (isAxiosError(err) && err.response?.status === 404) return null
    throw err
  }
}

/** POST /assistant/conversations/items: the item's chat with the agent, created (or reopened) now. */
export async function createItemConversation(ref: AssistantItemRef, agent?: string): Promise<AssistantTab> {
  const res = await api.post<DataResponse<AssistantTab>>('/assistant/conversations/items', itemLookupBody(ref, agent))
  return res.data.data
}

/** POST /assistant/conversations/temp: a new temp chat (never a tab; closing deletes it). */
export async function createTempConversation(): Promise<AssistantTab> {
  const res = await api.post<DataResponse<AssistantTab>>('/assistant/conversations/temp')
  return res.data.data
}

/** POST /assistant/conversations/:id/close: closes an item chat's tab (the transcript is kept), or deletes a temp chat. */
export async function closeAssistantConversation(id: string): Promise<void> {
  await api.post(`${conversationPath(id)}/close`)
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
 * Streams the conversation's events after `after` until the server ends the stream
 * (a new chat or a runner restart: reload the conversation, then reconnect) or
 * `signal` aborts. Uses fetch, since EventSource cannot send the bearer token.
 */
export async function streamAssistantEvents(
  id: string,
  after: number,
  onEvent: (e: AssistantEvent) => void,
  signal: AbortSignal,
): Promise<void> {
  const res = await fetch(`/api/v1${conversationPath(id)}/stream?after=${after}`, {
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
