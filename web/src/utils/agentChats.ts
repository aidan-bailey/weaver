import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import { ASSISTANT_AGENT_KEY } from '@/api/assistantTypes'
import type { GlobalScope } from '@/api/global'
import { AGENT_BADGE_COLOR, type AgentBadge } from '@/utils/agentSession'
import { chatWaitsOnYou } from '@/utils/needsYou'

// The Agents pages and the Agents workspace list a user's agent chats beside loom's sessions.
// Client-free, so Vitest can load it.

/** What an agent chat shows for its state. */
export type AgentChatStatus = 'needs_you' | 'working' | 'done' | 'idle'

/** A Badge colour per status: the loom badge's for the three it shares, gray for a chat at rest. */
export const AGENT_CHAT_COLOR: Record<AgentChatStatus, (typeof AGENT_BADGE_COLOR)[AgentBadge]> = {
  needs_you: AGENT_BADGE_COLOR.needs_you,
  working: AGENT_BADGE_COLOR.working,
  done: AGENT_BADGE_COLOR.done,
  idle: 'gray',
}

/** The translation key of each status's label. */
export const AGENT_CHAT_LABEL: Record<AgentChatStatus, string> = {
  needs_you: 'agent.status.needs_you',
  working: 'agent.status.working',
  done: 'agent.status.done',
  idle: 'agents.chat.idle',
}

const STATUS_ORDER: AgentChatStatus[] = ['needs_you', 'working', 'done', 'idle']

/** isAgentChat: an item chat with an agent other than the plain Assistant, matched by key, not by name. */
export function isAgentChat(tab: AssistantTab): boolean {
  return tab.kind === 'item' && !!tab.item && tab.agent.key !== ASSISTANT_AGENT_KEY
}

/** agentChatStatus: waiting on the user, else replying, else judged done, else at rest. */
export function agentChatStatus(tab: AssistantTab): AgentChatStatus {
  if (chatWaitsOnYou(tab)) return 'needs_you'
  if (tab.turn_in_flight) return 'working'
  if (tab.attention?.verdict === 'done') return 'done'
  return 'idle'
}

/** agentChats keeps the agent chats, those that need the user first, then replying, done and idle; the oldest first within each. */
export function agentChats(tabs: AssistantTab[]): AssistantTab[] {
  return tabs
    .filter(isAgentChat)
    .map((tab) => ({ tab, rank: STATUS_ORDER.indexOf(agentChatStatus(tab)), at: Date.parse(tab.created_at) }))
    .sort((a, b) => a.rank - b.rank || a.at - b.at)
    .map((x) => x.tab)
}

/** The agent chats that wait for an answer: what the workspace rail lists under "Needs your answer" beside loom's rows. Undefined when none, or before the list loads. */
export function waitingAgentChatCount(tabs: AssistantTab[] | undefined): number | undefined {
  return (tabs ?? []).filter((tab) => isAgentChat(tab) && chatWaitsOnYou(tab)).length || undefined
}

/** chatsInProject keeps the chats on items of one project. */
export function chatsInProject(chats: AssistantTab[], namespace: string, projectKey: string): AssistantTab[] {
  return chats.filter((c) => c.item?.namespace === namespace && c.item.project_key === projectKey)
}

/** chatsInScope keeps the chats a global scope covers; a list that is empty or absent filters nothing. */
export function chatsInScope(chats: AssistantTab[], scope: GlobalScope): AssistantTab[] {
  return chats.filter((c) => {
    if (!c.item) return false
    if (scope.namespace?.length && !scope.namespace.includes(c.item.namespace)) return false
    if (scope.project?.length && !scope.project.includes(`${c.item.namespace}/${c.item.project_key}`)) return false
    return true
  })
}

/** agentsInScope keeps the agents a global scope covers, as `chatsInScope` does the chats. */
export function agentsInScope(rows: MyAgentSession[], scope: GlobalScope): MyAgentSession[] {
  return rows.filter((r) => {
    if (scope.namespace?.length && !scope.namespace.includes(r.namespace_slug)) return false
    if (scope.project?.length && !scope.project.includes(`${r.namespace_slug}/${r.project_key}`)) return false
    return true
  })
}
