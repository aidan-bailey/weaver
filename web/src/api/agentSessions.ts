import { isAxiosError } from 'axios'
import { api, getToken, nsPrefix } from './client'
import { AGENT_STREAM_IDLE_MS } from '@/utils/agentLive'
import { createSSEParser, type SSEFrame } from '@/utils/sseParser'
import type { AnswerBody, JobLog, Landed, LoomCommands, MdNode, Patch, Pushed, Session, Turn, Turns, TurnsParams } from './loomTypes'
import type { DocumentKind } from '@/utils/agentDocuments'
import type { AgentEnvOption } from './agentEnvTypes'
import type { AssistantAgentRef, AssistantTagRef, AssistantTagResult } from './assistantTypes'
import type { PullRequestState } from './pullRequests'
import type { ChatSendMode } from '@/utils/sendMode'

interface DataResponse<T> {
  data: T
}

/** A work item's loom agent session, as Weaver stores it. */
export interface AgentSession {
  id: string
  work_item_id: string
  source_repository_id: string | null
  loom_workspace: string
  loom_session_id: number | null
  title: string
  started_by: string | null
  /** 'starting', else loom's SessionStatus as last seen. */
  status: string
  session_group: 'needs_you' | 'your_turn' | 'working' | 'paused' | null
  verdict: 'needs_you' | 'done' | 'waiting' | 'stopped' | null
  wait_reason: string | null
  /** Loom's `since` for the status, as last synced; absent from an older API, null before loom sent one. */
  status_since?: string | null
  /** Loom's own word for the status ("Asks you", "Working"), as last synced; absent from an older API, null from a loom that sends none. */
  status_label?: string | null
  synced_at: string | null
  /** An error key (translate as `errors.<key>`) when loom could not be read. */
  sync_error: string | null
  ended_at: string | null
  created_at: string
  updated_at: string
  close_requested_at: string | null
  close_step: CloseStep | null
  /** An error key (translate as `errors.<key>`) when the last close attempt failed. */
  close_error: string | null
  close_skip_jobs: boolean
  close_wrap_up_sent_at: string | null
  close_skip_wrap_up: boolean
  archived_at: string | null
  /** The model the start asked loom for; null when Weaver sent none (loom's session reports none). */
  model: string | null
  /** The effort the start asked loom for; null when Weaver sent none. */
  effort: string | null
  /** What the session has used, as loom last reported it; null when loom reported no figures. */
  usage: AgentSessionUsage | null
  /** The session's branch; null when it has none (or the API predates the field). */
  branch: string | null
  /** When the branch's tip reached the default branch (UTC); null while unmerged or unknown. */
  merged_at: string | null
  /** The merge commit's SHA, null with `merged_at`. */
  merge_commit: string | null
  /** The full SHA of the branch's head when last read; null when never read. */
  head: string | null
  /** Commits on the branch not on the base branch, null unless counted at `head`. */
  ahead: number | null
  pr: AgentSessionPR | null
  /** The last Land through Weaver; null when there was none. */
  landed: AgentSessionLanded | null
  /** The last Push through Weaver; its `head` is null until the push's head is read. */
  pushed: AgentSessionPushed | null
  /** The session agent the session runs as; null for a plain session. An API older than agents sends none: read it as null. */
  agent: AssistantAgentRef | null
}

/** The session's pull request; `url` is null when loom sent none. */
export interface AgentSessionPR {
  number: number
  url: string | null
}

/** What a Land through Weaver put on the base branch, with the time (UTC). */
export interface AgentSessionLanded {
  base: string
  head: string
  at: string
}

/** A Push through Weaver: the time (UTC) and the head it pushed, null when not yet known. */
export interface AgentSessionPushed {
  at: string
  head: string | null
}

/** Tokens by kind, as loom counts them; `thinking` is estimated. */
export interface AgentTokenCounts {
  input: number
  output: number
  cache_read: number
  cache_write: number
  thinking: number
}

/** One model's share of a session's usage; `usd` is null when the model has no list price. */
export interface AgentModelUsage extends AgentTokenCounts {
  model: string
  usd: number | null
  usd_thinking: number | null
}

/** What a session has used, as loom last reported it. Dollars are at API list prices. */
export interface AgentSessionUsage {
  account: string
  usd: number
  usd_thinking: number
  /** The models loom has no list price for. */
  unpriced: string[]
  tokens: AgentTokenCounts
  by_model: AgentModelUsage[]
  /** The plan shares (0 to 100, may exceed it) this session's usage is estimated to be; null when loom reported none. */
  plan: { five_hour: number | null; seven_day: number | null } | null
  /** When loom last reported the figures (RFC 3339). */
  at: string
}

export type CloseStep = 'wrapping_up' | 'pausing' | 'waiting_jobs' | 'copying' | 'archiving' | 'killing' | 'closed' | 'failed'

/** One chat Weaver archived from a closed session: a conversation or a subagent's chat. */
export interface AgentChat {
  id: string
  kind: 'conversation' | 'agent'
  loom_chat_id: string
  conversation_id: string
  entrypoint: string | null
  agent_type: string | null
  description: string | null
  is_current: boolean
  started_at: string | null
  updated_at: string | null
  bytes: number
  turn_count: number
}

/** A closed session with its archived chats and, once stored, the chats zip. */
export interface AgentArchive {
  session: AgentSession
  chats: AgentChat[]
  zip: { bytes: number } | null
}

/** An archived chat file: GET …/archives/{sessionId}/chats/{chatId} sends it without a data envelope. */
export interface ArchivedChatFile {
  conversation: string
  agent: string | null
  remote_url: string | null
  turns: Turn[]
}

/** A row of the project's Agents page: an active session with its work item and repository. */
export interface ActiveAgentSession extends AgentSession {
  item_number: number
  item_title: string
  /** The repository's full name, else its name; null when the repository was deleted. */
  repository_name: string | null
}

/** A row of the user's Feed: an active session with where it lives and whether the user may answer it. */
export interface NeedsYouSession extends ActiveAgentSession {
  project_key: string
  project_name: string
  namespace_slug: string
  namespace_name: string
  can_answer: boolean
}

/** A start waiting for the item's closing session to close, or one that failed since (the API hides a stale failure). */
export interface AgentQueuedStart {
  state: 'queued' | 'starting' | 'failed'
  to_status: string
  /** When the move queued it (UTC). */
  requested_at: string
  /** An `errors.*` key, set when the state is `failed`. */
  error: string | null
  /** The params of `error`'s placeholders; absent when it has none, or from an older API. */
  error_params?: Record<string, string>
  /**
   * What a pending start waits for: the session to close, the session to be ready, loom to be
   * reachable again (a retry), or an answer on whether the create reached loom. Absent from an older API.
   */
  waiting_for?: 'closed' | 'ready' | 'loom' | 'confirm'
  /** An `errors.*` key: why the last try failed. Meaningful while the start is pending; stale on a failed one. */
  reason: string | null
  /** When Weaver tries again (UTC); null when a try is due now. Stale on a failed start. */
  next_attempt_at: string | null
  /** When Weaver gives up (UTC); null before a try has failed. Stale on a failed start. */
  retry_until: string | null
}

/** The session's pull request: its open one, else its newest of any state. */
export interface AgentSessionPullRequest {
  repository_id: string
  repository_name: string
  number: number
  state: PullRequestState
  title: string
}

/** GET …/agent-session: Weaver's row and, for an active session, loom's Session. */
export interface AgentSessionView {
  /** Null when the item has no session but a pending start (a queued start waiting for loom, or its first try). */
  session: AgentSession | null
  loom: Session | null
  /** An error key when loom could not be read; the row then holds the last known state. */
  loom_error?: string
  /** The next session's start, when a status move queued one. Absent from the close responses. */
  queued_start?: AgentQueuedStart | null
  /** The session's pull request; null when it has none. Absent from an older API. */
  pull_request?: AgentSessionPullRequest | null
}

export interface LoomWorkspace {
  name: string
  label: string
}

export interface LoomStatus {
  configured: boolean
  reachable: boolean
  agent_user: { email: string; found: boolean; active: boolean }
  /** An error key when loom could not be reached. */
  error?: string
}

export interface StartAgentInput {
  source_repository_id?: string
  instructions?: string
  /** Loom's name for the account to run on; left out, loom uses the workspace's default. */
  account?: string
  /** Loom's model alias; left out, loom uses the workspace's setting. */
  model?: string
  /** Loom's effort level; left out, loom uses the workspace's setting. */
  effort?: string
  /** The variable names to give the session; left out, the repository's defaults. An empty list gives none. */
  env?: string[]
  /** A session agent's key: the start runs as that agent. Left out (not sent), a plain session. */
  agent?: string
}

/** One plan window: the share used, 0 to 100, and when it resets (RFC 3339, '' when loom gave none). */
export interface AgentUsageWindow {
  pct: number
  resets_at: string
}

/** One loom account's plan usage; a window loom did not report is null. `at` is when the sample was taken. */
export interface AgentAccountUsage {
  account: string
  plan: string
  five_hour: AgentUsageWindow | null
  seven_day: AgentUsageWindow | null
  at: string
}

/** Every loom account's plan usage, and how long a sample stays fresh. */
export interface AgentAccounts {
  accounts: AgentAccountUsage[]
  usage_stale_after_s: number
}

/** The repository a hand start would run in; `home` marks the project's home repository. `full_name` is '' when it has none. */
export interface AgentLaunchRepo {
  id: string
  name: string
  full_name: string | null
  home: boolean
}

/** A session agent the Start dialog offers; model, effort, account and permission_mode are null where it sets none. */
export interface AgentLaunchAgent {
  key: string
  name: string
  description: string
  icon: string
  model: string | null
  effort: string | null
  account: string | null
  permission_mode: string | null
}

/**
 * What the Start dialog's account, model and effort pickers offer: loom's default account, its accounts and
 * their usage, and its default model and effort with the values it takes for each.
 */
export interface AgentLaunchOptions {
  account: string
  accounts: string[]
  model: string
  models: string[]
  effort: string
  efforts: string[]
  usage: AgentAccountUsage[]
  /** The age in seconds past which a usage sample is stale. */
  usage_stale_after_s: number
  /** The variables in reach of the repository, sorted by name. */
  env: AgentEnvOption[]
  /** The repository a start would run in: the one asked for, else the one the item resolves to (the home repository). */
  repository: AgentLaunchRepo
  /** The session agents a start may run as; an API older than agents leaves it out, so read it as `[]`. */
  agents: AgentLaunchAgent[]
}

const sessionPath = (projectKey: string, itemNumber: number, namespace?: string) =>
  `${nsPrefix(namespace)}/projects/${projectKey}/items/${itemNumber}/agent-session`

/** The item's agent session, or null when it never had one. */
export async function getAgentSession(
  projectKey: string,
  itemNumber: number,
  namespace?: string,
): Promise<AgentSessionView | null> {
  try {
    const res = await api.get<DataResponse<AgentSessionView>>(sessionPath(projectKey, itemNumber, namespace))
    return res.data.data
  } catch (err) {
    if (isAxiosError(err) && err.response?.status === 404 && err.response.data?.error?.error_key === 'agent_session_not_found') {
      return null
    }
    throw err
  }
}

/** Each of the project's work items' latest agent session (items that never had one are absent). */
export async function listProjectAgentSessions(projectKey: string): Promise<AgentSession[]> {
  const res = await api.get<DataResponse<AgentSession[]>>(`${nsPrefix()}/projects/${projectKey}/agent-sessions`)
  return res.data.data ?? []
}

/** The project's active agent sessions, newest first. */
export async function listActiveAgentSessions(projectKey: string): Promise<ActiveAgentSession[]> {
  const res = await api.get<DataResponse<ActiveAgentSession[]>>(`${nsPrefix()}/projects/${projectKey}/agent-sessions/active`)
  return res.data.data ?? []
}

/** The agent sessions waiting on the user across their projects (needs-you first, then done). Not namespaced. */
export async function listNeedsYou(): Promise<NeedsYouSession[]> {
  const res = await api.get<DataResponse<NeedsYouSession[]>>('/user/agent-sessions/needs-you')
  return res.data.data ?? []
}

/** A row of the Agents dock: the user's active session, in the order the dock's strip shows them. */
export type MyAgentSession = NeedsYouSession

/** The user's active agent sessions across their projects, sorted for the Agents dock. Not namespaced. */
export async function listMyAgentSessions(): Promise<MyAgentSession[]> {
  const res = await api.get<DataResponse<MyAgentSession[]>>('/user/agent-sessions')
  return res.data.data ?? []
}

/** Loom's accounts and their usage for the workspace of the item's repository. */
export async function getAgentLaunchOptions(projectKey: string, itemNumber: number, repoId: string, namespace?: string) {
  const res = await api.get<DataResponse<AgentLaunchOptions>>(`${sessionPath(projectKey, itemNumber, namespace)}/launch-options`, {
    // No repository asks the API to resolve one (the home repository, for an item with none or several).
    params: repoId === '' ? {} : { source_repository_id: repoId },
  })
  return res.data.data
}

export async function startAgentSession(projectKey: string, itemNumber: number, input: StartAgentInput, namespace?: string) {
  const res = await api.post<DataResponse<{ session: AgentSession }>>(sessionPath(projectKey, itemNumber, namespace), input)
  return res.data.data.session
}

/** What a close request may ask: `skipWrapUp` closes without asking the agent for its wrap-up. */
export interface CloseOptions {
  skipWrapUp?: boolean
}

/**
 * Starts closing the item's session (202); the view then shows the close's progress. The body is
 * `{ skip_wrap_up: true }` only with `opts.skipWrapUp`, and there is none otherwise.
 */
export async function closeAgentSession(projectKey: string, itemNumber: number, namespace?: string, opts?: CloseOptions) {
  const url = `${sessionPath(projectKey, itemNumber, namespace)}/close`
  const res = await api.post<DataResponse<AgentSessionView>>(url, opts?.skipWrapUp ? { skip_wrap_up: true } : undefined)
  return res.data.data
}

/** Stops a close waiting on loom jobs from waiting any longer (202). */
export async function copyAgentNow(projectKey: string, itemNumber: number, namespace?: string) {
  const res = await api.post<DataResponse<AgentSessionView>>(`${sessionPath(projectKey, itemNumber, namespace)}/close/copy-now`)
  return res.data.data
}

/** Stops a close waiting on the agent's wrap-up from waiting any longer (202). */
export async function skipAgentWrapUp(projectKey: string, itemNumber: number, namespace?: string) {
  const res = await api.post<DataResponse<AgentSessionView>>(`${sessionPath(projectKey, itemNumber, namespace)}/close/skip-wrap-up`)
  return res.data.data
}

/** The item's closed sessions with their archived chats, newest first. */
export async function listAgentArchives(projectKey: string, itemNumber: number, namespace?: string) {
  const res = await api.get<DataResponse<AgentArchive[]>>(`${sessionPath(projectKey, itemNumber, namespace)}/archives`)
  return res.data.data ?? []
}

export async function getArchivedChat(projectKey: string, itemNumber: number, sessionId: string, chatId: string, namespace?: string) {
  const res = await api.get<ArchivedChatFile>(
    `${sessionPath(projectKey, itemNumber, namespace)}/archives/${encodeURIComponent(sessionId)}/chats/${encodeURIComponent(chatId)}`,
  )
  return res.data
}

/** The archive zip's download URL; fetch it with the bearer token, as an attachment download does. */
export function archiveZipURL(projectKey: string, itemNumber: number, sessionId: string, namespace?: string) {
  return `/api/v1${sessionPath(projectKey, itemNumber, namespace)}/archives/${encodeURIComponent(sessionId)}/zip`
}

export async function getAgentTurns(projectKey: string, itemNumber: number, params: TurnsParams, namespace?: string) {
  const res = await api.get<DataResponse<Turns>>(`${sessionPath(projectKey, itemNumber, namespace)}/turns`, { params })
  return res.data.data
}

/** A stream request that ended badly; status is the HTTP status, 0 when it went silent or the network failed. */
export class AgentStreamError extends Error {
  status: number
  constructor(status: number) {
    super(`agent stream failed with status ${status}`)
    this.status = status
  }
}

/**
 * Streams the item's agent session signals until the server ends the stream (a clean return) or
 * `signal` aborts (the abort error propagates). A stream that stays silent, pings included, for
 * `AGENT_STREAM_IDLE_MS` is dropped. Uses fetch, since EventSource cannot send the bearer token.
 * Throws `AgentStreamError`: the HTTP status of a refusal, or of a 2xx answer with no body (which the caller
 * retries, as it does a 0), else 0.
 */
export async function streamAgentSession(
  projectKey: string,
  itemNumber: number,
  namespace: string | undefined,
  onFrame: (f: SSEFrame) => void,
  signal: AbortSignal,
): Promise<void> {
  const ctl = new AbortController()
  const chain = () => ctl.abort()
  if (signal.aborted) ctl.abort()
  else signal.addEventListener('abort', chain, { once: true })
  let timer: ReturnType<typeof setTimeout> | undefined
  const arm = () => {
    clearTimeout(timer)
    timer = setTimeout(() => {
      ctl.abort()
    }, AGENT_STREAM_IDLE_MS)
  }
  try {
    arm()
    const res = await fetch(`/api/v1${sessionPath(projectKey, itemNumber, namespace)}/stream`, {
      headers: { Authorization: `Bearer ${getToken() ?? ''}`, Accept: 'text/event-stream' },
      signal: ctl.signal,
    })
    if (!res.ok || !res.body) throw new AgentStreamError(res.status)
    const feed = createSSEParser(onFrame)
    const reader = res.body.getReader()
    const decoder = new TextDecoder()
    for (;;) {
      const { done, value } = await reader.read()
      if (done) return
      arm()
      feed(decoder.decode(value, { stream: true }))
    }
  } catch (err) {
    if (signal.aborted || err instanceof AgentStreamError) throw err
    throw new AgentStreamError(0)
  } finally {
    clearTimeout(timer)
    signal.removeEventListener('abort', chain)
    if (!signal.aborted) ctl.abort()
  }
}

/** The page of the session's brainstorm companion: the screen's file, its change stamp and its HTML. */
export interface MockupPage {
  screen: string
  changed: string
  html: string
}

/** The session's brainstorm companion page (session-written HTML: draw it only through `mockupFrameProps`). */
export async function getAgentMockup(projectKey: string, itemNumber: number, namespace?: string): Promise<MockupPage> {
  const res = await api.get<DataResponse<MockupPage>>(`${sessionPath(projectKey, itemNumber, namespace)}/mockup`)
  return res.data.data
}

/** A document as loom serves it and Weaver stores it. */
export interface LoomDocument {
  path: string
  blocks: (MdNode | null)[] | null
  cut: boolean
}

/** One stored copy of a session document, as the item's document list names it. */
export interface StoredDocument {
  id: string
  kind: DocumentKind
  path: string
  title: string
  loom_updated_at: string | null
  updated_at: string
  cut: boolean
  bytes: number
}

/** One session of the item and the documents Weaver stored for it. */
export interface AgentSessionDocuments {
  session: { id: string; title: string; created_at: string; ended_at: string | null }
  documents: StoredDocument[]
}

/** One of the live session's documents, read through its flow's plan: `doc` is `spec` for the design, `plan` for the plan. */
export async function getAgentDocument(
  projectKey: string,
  itemNumber: number,
  flowPlan: string,
  doc: 'spec' | 'plan',
  namespace?: string,
): Promise<LoomDocument> {
  const res = await api.get<DataResponse<LoomDocument>>(`${sessionPath(projectKey, itemNumber, namespace)}/document`, {
    params: { plan: flowPlan, doc },
  })
  return res.data.data
}

/** The item's sessions with the documents Weaver stored for each, newest session first. */
export async function listAgentDocuments(projectKey: string, itemNumber: number, namespace?: string): Promise<AgentSessionDocuments[]> {
  const res = await api.get<DataResponse<AgentSessionDocuments[]>>(`${sessionPath(projectKey, itemNumber, namespace)}/documents`)
  return res.data.data ?? []
}

/** One stored document; the API sends it bare, with no data envelope. */
export async function getStoredAgentDocument(
  projectKey: string,
  itemNumber: number,
  documentId: string,
  namespace?: string,
): Promise<LoomDocument> {
  const res = await api.get<LoomDocument>(`${sessionPath(projectKey, itemNumber, namespace)}/documents/${encodeURIComponent(documentId)}`)
  return res.data
}

/**
 * The session's uncommitted change, against the head it sits on, as loom reads it. A loom older than the mode ignores
 * `against` and answers its change against the base commit, with no `against` in the answer.
 */
export async function getAgentDiff(projectKey: string, itemNumber: number, namespace?: string): Promise<Patch> {
  const res = await api.get<DataResponse<Patch>>(`${sessionPath(projectKey, itemNumber, namespace)}/diff?against=head`)
  return res.data.data
}

/** One page of a session job's log, after the byte offset `after` (the tail when it is undefined); loom's `JobLog`. */
export async function getAgentJobLog(
  projectKey: string,
  itemNumber: number,
  job: number,
  after: string | undefined,
  namespace?: string,
): Promise<JobLog> {
  const res = await api.get<DataResponse<JobLog>>(`${sessionPath(projectKey, itemNumber, namespace)}/jobs/${job}/log`, {
    params: after === undefined ? undefined : { after },
  })
  return res.data.data
}

/**
 * Lands the session's change on its base. `head` is the commit the user reviewed in the diff: it is sent when
 * set, so loom refuses a change that moved since; with none, no body is sent (a loom older than the guard).
 */
export async function landAgentSession(projectKey: string, itemNumber: number, head: string | null, namespace?: string): Promise<Landed> {
  const res = await api.post<DataResponse<Landed>>(`${sessionPath(projectKey, itemNumber, namespace)}/land`, head === null ? undefined : { head })
  return res.data.data
}

/**
 * Pushes the session's branch to origin. Loom first commits what is uncommitted in the session's worktree; no body
 * is sent.
 */
export async function pushAgentSession(projectKey: string, itemNumber: number, namespace?: string): Promise<Pushed> {
  const res = await api.post<DataResponse<Pushed>>(`${sessionPath(projectKey, itemNumber, namespace)}/push`)
  return res.data.data
}

/** What `…/agent-session/send` answers. */
export interface AgentSendAnswer {
  /** Loom's id for the message, '' from a loom that answers none. */
  id: string
  /** The text was a slash command: it takes no mode and is never listed as undelivered. */
  command: boolean
  /** For `now`: whether a running turn was cut. */
  interrupted?: boolean
  /** For `now`: why the turn was not cut; the message still waits. */
  refused?: { key: string; message: string }
}

/**
 * Sends a message to the agent; a `mode` of null sends none, as a loom without send modes needs. `extras` are what it
 * tags and the ids of the item's attachments that go with it.
 */
export async function sendAgentReply(
  projectKey: string,
  itemNumber: number,
  text: string,
  mode: ChatSendMode | null,
  namespace?: string,
  extras: { tags: AssistantTagRef[]; attachments: string[] } = { tags: [], attachments: [] },
): Promise<AgentSendAnswer> {
  const { tags, attachments } = extras
  const res = await api.post<DataResponse<AgentSendAnswer>>(
    `${sessionPath(projectKey, itemNumber, namespace)}/send`,
    {
      text,
      ...(mode !== null && { mode }),
      ...(tags.length > 0 && { tags }),
      ...(attachments.length > 0 && { attachments }),
    },
  )
  return res.data.data
}

/** What the agent chat's `@` picker offers for `q`, ranked for the item's namespace and project. */
export async function searchAgentTags(
  projectKey: string,
  itemNumber: number,
  q: string,
  namespace: string | undefined,
  signal: AbortSignal,
): Promise<AssistantTagResult[]> {
  const res = await api.get<DataResponse<AssistantTagResult[]>>(`${sessionPath(projectKey, itemNumber, namespace)}/tags`, {
    params: { q },
    signal,
  })
  return res.data.data
}

/** The session's slash commands; an older loom, or one that has no list now, is a 409. */
export async function getAgentCommands(
  projectKey: string,
  itemNumber: number,
  namespace: string | undefined,
  signal: AbortSignal,
): Promise<LoomCommands> {
  const res = await api.get<DataResponse<LoomCommands>>(`${sessionPath(projectKey, itemNumber, namespace)}/commands`, { signal })
  return res.data.data
}

export async function interruptAgent(projectKey: string, itemNumber: number, namespace?: string): Promise<{ interrupted: boolean }> {
  const res = await api.post<DataResponse<{ interrupted: boolean }>>(`${sessionPath(projectKey, itemNumber, namespace)}/interrupt`)
  return res.data.data
}

const messagePath = (projectKey: string, itemNumber: number, msg: string, namespace?: string) =>
  `${sessionPath(projectKey, itemNumber, namespace)}/messages/${encodeURIComponent(msg)}`

/** Cancels a message loom still holds. */
export async function cancelAgentMessage(projectKey: string, itemNumber: number, msg: string, namespace?: string): Promise<void> {
  await api.post(`${messagePath(projectKey, itemNumber, msg, namespace)}/cancel`)
}

/** Sends a waiting message now. */
export async function sendAgentMessageNow(
  projectKey: string,
  itemNumber: number,
  msg: string,
  namespace?: string,
): Promise<{ interrupted: boolean }> {
  const res = await api.post<DataResponse<{ interrupted: boolean }>>(`${messagePath(projectKey, itemNumber, msg, namespace)}/now`)
  return res.data.data
}

export async function answerAgentAsk(
  projectKey: string,
  itemNumber: number,
  ask: string,
  body: AnswerBody,
  namespace?: string,
) {
  await api.post(`${sessionPath(projectKey, itemNumber, namespace)}/asks/${encodeURIComponent(ask)}/answer`, body)
}

export async function listLoomWorkspaces(slug: string) {
  const res = await api.get<DataResponse<LoomWorkspace[]>>(`/namespaces/${slug}/loom/workspaces`)
  return res.data.data ?? []
}

export async function getLoomStatus() {
  const res = await api.get<DataResponse<LoomStatus>>('/admin/loom')
  return res.data.data
}
