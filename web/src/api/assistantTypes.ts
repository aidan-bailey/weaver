// Wire types of the AI assistant API (api/internal/assistant and
// api/internal/service/assistant.go). Kept free of '@/api/client' so pure
// modules and their unit tests can import them.

import type { ChatSendMode } from '@/utils/sendMode'
import type { AssistantSkillScope } from './assistantSkillTypes'

export type AssistantEventType =
  | 'session'
  | 'text_delta'
  | 'text_done'
  | 'tool_started'
  | 'tool_finished'
  | 'approval_requested'
  | 'approval_resolved'
  | 'turn_done'
  | 'error'
  | 'process_exited'
  | 'line'
  | 'idle'
  | 'user_message'
  | 'waiting'

/** 'allowed' | 'denied' | 'timed_out' | 'cancelled' */
export type AssistantOutcome = string

/** 'not_signed_in' | 'usage_limit' | 'claude_crashed' | 'mcp_unavailable' | 'turn_failed' */
export type AssistantErrorCode = string

export interface AssistantEvent {
  /** 0 on user_message and waiting: snapshots the API publishes outside the runner's sequence, safe to apply twice. */
  seq: number
  type: AssistantEventType
  at: string
  session_id?: string
  text?: string
  tool_use_id?: string
  tool?: string
  summary?: string
  is_error?: boolean
  approval_id?: string
  outcome?: AssistantOutcome
  code?: AssistantErrorCode
  /** On line: the message line whose life `state` tells ('queued', 'started' or 'cancelled'). */
  line_id?: string
  state?: string
  /** On text_done and turn_done: the turn was stopped. */
  stopped?: boolean
  /** On turn_done, idle and waiting: the process is not free yet. */
  busy?: boolean
  /** On user_message: the stored message. */
  message?: AssistantMessage
  /** On user_message: the waiting message it was; absent when it never waited. */
  waiting_id?: string
  /** On waiting: the whole list, in order. */
  waiting?: AssistantWaitingMessage[]
  /** The tool call's input, on approval_requested only; absent when the runner left it out as too large. */
  input?: unknown
  /** Set by the API on a run's approval: the unattended rule answered it, so nobody is asked. */
  auto?: boolean
  /** Why the rule refused the call, a translation key (api/internal/assistant/unattended.go's RunRefused*); absent when allowed. */
  reason?: string
  reason_params?: Record<string, string>
}

export type AssistantRole = 'user' | 'assistant' | 'tool' | 'approval' | 'error'

export interface AssistantMessageContent {
  text?: string
  /** On an assistant message: the reply was stopped. Its text is what came so far, maybe none. */
  interrupted?: boolean
  tool?: string
  summary?: string
  is_error?: boolean
  approval_id?: string
  outcome?: AssistantOutcome
  code?: AssistantErrorCode
  /** The tool call's input, on an approval message. */
  input?: unknown
  /** Set by the API on a run's approval: the unattended rule answered it, so nobody is asked. */
  auto?: boolean
  /** Why the rule refused the call, a translation key (api/internal/assistant/unattended.go's RunRefused*); absent when allowed. */
  reason?: string
  reason_params?: Record<string, string>
  /** The skill a user message invoked, as it was when sent. */
  skill?: AssistantInvokedSkill
  /** The @ tags a user message carried, as they were when sent. */
  tags?: AssistantStoredTag[]
  /** The screen picks a user message carried, as they were when sent. */
  picks?: AssistantStoredPick[]
  /** The run a user message started, for a transition action's unattended turn. */
  run?: AssistantRunRef
  /** On a user message that waited and then left the list as a turn of its own (a Retry, a `now` after a kill): the waiting message it was. */
  waiting_id?: string
}

/**
 * A screen an agent showed beside its chat (GET /assistant/conversations/:id/screens). `html` comes only with
 * the one screen's read, never in the list.
 */
export interface AssistantScreen {
  id: string
  number: number
  title: string
  created_at: string
  bytes: number
  html?: string
}

/** A pick as the send request names it: `screen` is a screen's ID. */
export interface AssistantPickRef {
  screen: string
  choice: string
  text: string
  id?: string
}

/** A pick as a stored user message keeps it (api/internal/model/assistant.go), for the transcript's chips. */
export interface AssistantStoredPick {
  screen_number: number
  title: string
  choice: string
  text: string
  id?: string
}

/** Ties a run's user message to the run and the move that queued it (api/internal/model/assistant.go's AssistantRunRef). */
export interface AssistantRunRef {
  id: string
  action_id?: string
  from: string
  to: string
  from_name: string
  to_name: string
}

export type AssistantTagKind = 'work_item' | 'project' | 'namespace' | 'milestone' | 'repository' | 'memories'

/** Identifies one tagged entity: the send body's tags[] (api/internal/model/assistant_tag.go). */
export interface AssistantTagRef {
  kind: AssistantTagKind
  namespace?: string
  project_key?: string
  number?: number
  milestone_id?: string
  repository_id?: string
}

/** One row of the @ popup, from GET /assistant/tags. */
export interface AssistantTagResult {
  kind: AssistantTagKind
  label: string
  title: string
  subtitle?: string
  path?: string
  ref: AssistantTagRef
}

/** A resolved tag as the transcript stores it. */
export interface AssistantStoredTag {
  kind: AssistantTagKind
  label: string
  path?: string
  ref: AssistantTagRef
}

export interface AssistantInvokedSkill {
  id: string
  scope: AssistantSkillScope
  name: string
  version: number
}

export interface AssistantMessage {
  id: string
  role: AssistantRole
  content: AssistantMessageContent
  created_at: string
}

/** A tool call that has started and not finished (api/internal/service/assistant_turn_state.go). */
export interface AssistantRunningTool {
  tool_use_id: string
  tool: string
  summary: string
}

/** A message the API keeps until Claude Code takes it in. */
export interface AssistantWaitingMessage {
  id: string
  text: string
  mode: ChatSendMode
  /** `held`: in the API's list only; `handed`: given to Claude Code, not read yet; `failed`: the process ended first. */
  state: 'held' | 'handed' | 'failed'
  skill?: AssistantInvokedSkill
  tags?: AssistantStoredTag[]
  picks?: AssistantStoredPick[]
}

/** What a send, or a retry, answers: the stored message (201), or one that waits, since a turn runs (202). */
export type AssistantSendAnswer = { message: AssistantMessage } | { waiting: AssistantWaitingMessage }

export interface AssistantConversationView {
  messages: AssistantMessage[]
  next_cursor?: string
  turn_in_flight: boolean
  partial_text: string
  pending_approvals: AssistantEvent[]
  /** In start order. An older API omits this and the two below. */
  running_tools?: AssistantRunningTool[]
  waiting?: AssistantWaitingMessage[]
  /** Whether the chat takes a message, or a stop, while a turn runs. */
  can_steer?: boolean
  last_seq: number
}

export interface AssistantStatusView {
  configured: boolean
  enabled: boolean
  reachable: boolean
  signed_in: boolean
  version?: string
  error?: string
  /** The runner's defaults (ASSISTANT_MODEL, ASSISTANT_EFFORT). */
  model?: string
  effort?: string
  /** The admin's assistant_model and assistant_effort settings, which override model and effort for new chats; absent when unset. */
  model_setting?: string
  effort_setting?: string
  /** The admin's assistant_temp_model and assistant_temp_effort settings for temp chats; absent when unset (sonnet at high). */
  temp_model_setting?: string
  temp_effort_setting?: string
  /** The admin's assistant_auth setting: which credential chats run on ('subscription' when unset; absent when unreadable). */
  auth_setting?: 'subscription' | 'api_key'
  /** Whether the runner has an Anthropic API key (ASSISTANT_ANTHROPIC_API_KEY); says nothing about whether it works. */
  api_key_set?: boolean
  /** The admin's assistant_context7 setting: whether new chats get Context7's library docs lookups. */
  context7_setting?: boolean
  /** Whether the runner has a Context7 key (ASSISTANT_CONTEXT7_API_KEY); says nothing about whether it works. */
  context7_key_set?: boolean
  /** The admin's assistant_max_chats setting: live chats per user; absent when unset. */
  max_chats_setting?: number
  /** The live chat limit when assistant_max_chats is unset (4). */
  max_chats_default?: number
  /** The admin's assistant_run_concurrency setting: unattended runs at once, across all users; absent when unset. */
  run_concurrency_setting?: number
  /** The run limit when assistant_run_concurrency is unset: ASSISTANT_RUN_CONCURRENCY, else 2. */
  run_concurrency_default?: number
  /** Weaver's configured BASE_URL, which the assistant's links are built from. */
  web_url?: string
}

export type AssistantPage =
  | 'overview'
  | 'items'
  | 'item'
  | 'board'
  | 'milestones'
  | 'milestone'
  | 'queues'
  | 'queue'
  | 'settings'
  | 'workflow_actions'
  | 'other'

export interface AssistantPageContext {
  namespace?: string
  project_key?: string
  page?: AssistantPage
  item_number?: number
  milestone_id?: string
  queue_id?: string
  saved_search_id?: string
  workflow_id?: string
  filters?: Record<string, string[]>
  path?: string
}

/** The work item an assistant chat is bound to (also the lookup body's source). */
export interface AssistantItemRef {
  namespace: string
  project_key: string
  number: number
}

/** What the judge made of an item chat's last turn; `at` is when it ended (UTC). */
export interface AssistantTabAttention {
  verdict: 'needs_you' | 'done' | 'stopped'
  gist: string
  at: string
}

/** The built-in Assistant's key (api/internal/assistant/agents.go AgentKeyAssistant). */
export const ASSISTANT_AGENT_KEY = 'assistant'

/** An agent as a tab shows it (model.AssistantAgentRef); icon is absent when the server has none. */
export interface AssistantAgentRef {
  key: string
  name: string
  icon?: string
}

/** One agent a chat can talk to (GET /assistant/agents). */
export interface AssistantAgent {
  key: string
  name: string
  description: string
  icon: string
  builtin: boolean
  /** Whether the agent's tool set has show_screen, so its chats can have screens. */
  screens?: boolean
}

/**
 * One open chat tab (GET /assistant/conversations; api/internal/service/assistant.go AssistantTabView),
 * or the temp chat POST /assistant/conversations/temp returns (kind 'temp', never listed).
 */
export interface AssistantTab {
  id: string
  kind: 'general' | 'item' | 'temp'
  /** The agent the chat talks to; General and temp chats are the Assistant's. */
  agent: AssistantAgentRef
  item?: AssistantItemRef & { display_id: string; title: string }
  turn_in_flight: boolean
  awaiting_approval: boolean
  last_active_at: string
  /** When the conversation was created (UTC). */
  created_at: string
  /** The judged verdict of the last turn; null or absent for none, and always for General and temp chats. */
  attention?: AssistantTabAttention | null
}
