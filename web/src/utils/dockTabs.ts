import {
  ASSISTANT_AGENT_KEY,
  type AssistantAgent,
  type AssistantAgentRef,
  type AssistantItemRef,
  type AssistantTab,
} from '@/api/assistantTypes'
import { compareAgents, markerOf, type ChatMarker, type LiveTabState } from '@/utils/assistantList'
import { itemKey, type DockView, type TabState } from '@/utils/assistantTabs'

// The dock's tab row: one tab per assistant-agent chat on the shown item, which chat shows,
// and what shows after a close. Pure so Vitest can run it without a DOM (design:
// docs/superpowers/specs/2026-12-13-assistant-agents-groundwork-design.md, section 5, "The dock"). Keep this module free of
// `@/api/client`: type imports only from `@/api/*`.

/** The sessionStorage key holding the agent last chosen on each item: a JSON object of itemKey → agent key. */
export const DOCK_CHOSEN_CHATS_KEY = 'weaver.dock.chosenChats'

/** Reads the remembered choices; garbage, a non-object, or non-string values give an empty map or skip those entries. Never throws. */
export function parseChosenChats(raw: string | null): Map<string, string> {
  const chosen = new Map<string, string>()
  if (!raw) return chosen
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return chosen
  }
  if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return chosen
  for (const [key, agent] of Object.entries(parsed)) {
    if (typeof agent === 'string') chosen.set(key, agent)
  }
  return chosen
}

export function serializeChosenChats(chosen: ReadonlyMap<string, string>): string {
  return JSON.stringify(Object.fromEntries(chosen))
}

/** The open item chats on `item`, in `tabs`' order. */
function chatsOn(item: AssistantItemRef, tabs: AssistantTab[]): AssistantTab[] {
  const key = itemKey(item)
  return tabs.filter((t) => t.kind === 'item' && !!t.item && itemKey(t.item) === key)
}

function activeAt(tab: AssistantTab): number {
  const at = Date.parse(tab.last_active_at)
  return Number.isNaN(at) ? Number.NEGATIVE_INFINITY : at
}

/** The most recently active of `chats`; a tie goes to the Assistant's, then to the first in order. */
function mostRecent(chats: AssistantTab[]): AssistantTab | undefined {
  let best: AssistantTab | undefined
  for (const t of chats) {
    if (!best) {
      best = t
      continue
    }
    const [at, bt] = [activeAt(t), activeAt(best)]
    if (at > bt || (at === bt && t.agent.key === ASSISTANT_AGENT_KEY && best.agent.key !== ASSISTANT_AGENT_KEY)) best = t
  }
  return best
}

/**
 * Which chat shows on the chat side: the open chat with the chosen agent, else the item's most
 * recently active open chat (last_active_at; a tie goes to the Assistant's, then the list's order),
 * else null: ask for the Assistant's. A chosen Assistant with no open chat is null too.
 */
export function chatToShow(item: AssistantItemRef, tabs: AssistantTab[], chosen: string | undefined): string | null {
  const chats = chatsOn(item, tabs)
  const picked = chosen === undefined ? undefined : chats.find((t) => t.agent.key === chosen)
  // The Assistant chosen with no open chat of its own asks for its chat, as the choice says, and
  // doesn't fall to another agent's; another agent's missing chat falls to the most recent.
  if (!picked && chosen === ASSISTANT_AGENT_KEY) return null
  return (picked ?? mostRecent(chats))?.id ?? null
}

/** What shows after the chat `closedId` closes: the item's most recently active other open chat, else null (today's fallback). */
export function chatAfterClose(item: AssistantItemRef | null, tabs: AssistantTab[], closedId: string): string | null {
  if (!item) return null
  return mostRecent(chatsOn(item, tabs).filter((t) => t.id !== closedId))?.id ?? null
}

export interface ChatTab {
  agent: AssistantAgentRef
  /** The open chat; null for a draft, and for the Assistant's tab while the item has no open chat with it. */
  chatId: string | null
  marker: ChatMarker | null
  selected: boolean
}

export interface DockTabsModel {
  chats: ChatTab[]
  /** The agents `+` offers, in the agents list's order; empty hides `+`. */
  plus: AssistantAgent[]
  /** The loom agent's tab shows. */
  loom: boolean
  loomSelected: boolean
  /** The agent the loom tab names, for a session that runs as one; null for a plain session and when the loom tab doesn't show. */
  loomAgent: AssistantAgentRef | null
  /** False when the row would hold the Assistant's tab alone. */
  shown: boolean
}

export interface DockTabsInput {
  item: AssistantItemRef
  tabs: AssistantTab[]
  /** GET /assistant/agents; undefined while it loads. */
  agents: AssistantAgent[] | undefined
  state: TabState
  /** The view that shows (DockDisplay.view). */
  view: DockView
  /** DockDisplay.loomTabShown. */
  loom: boolean
  /** The shown item's active session's agent; null for a plain session. */
  loomAgent: AssistantAgentRef | null
  unread: ReadonlySet<string>
  live: LiveTabState | null
}

// One object for every model, so it is frozen: a caller that changed it would change them all.
const DEFAULT_ASSISTANT: Readonly<AssistantAgentRef> = Object.freeze({ key: ASSISTANT_AGENT_KEY, name: 'Assistant', icon: 'sparkles' })

function refOf(a: AssistantAgent): AssistantAgentRef {
  return { key: a.key, name: a.name, icon: a.icon }
}

/**
 * dockTabs is the tab row of `item`: the Assistant's tab first (always), then one tab per other
 * agent with an open chat on the item or a draft for it, in the agents list's order (compareAgents).
 * Only the chat side selects a tab: the draft's, the Assistant's for a want or a bare item, else the
 * one whose chat is the active one.
 */
export function dockTabs(input: DockTabsInput): DockTabsModel {
  const { item, agents, state, view, loom, loomAgent, unread, live } = input
  const tabs = live
    ? input.tabs.map((t) =>
        t.id === live.id ? { ...t, turn_in_flight: live.turnInFlight, awaiting_approval: live.awaitingApproval } : t,
      )
    : input.tabs
  const key = itemKey(item)
  const draft = state.draft && itemKey(state.draft.item) === key ? state.draft : null

  const open = new Map<string, AssistantTab>()
  for (const t of chatsOn(item, tabs)) if (!open.has(t.agent.key)) open.set(t.agent.key, t)

  const assistantChat = open.get(ASSISTANT_AGENT_KEY)
  const assistantRef =
    assistantChat?.agent ?? refOfKey(agents, ASSISTANT_AGENT_KEY) ?? DEFAULT_ASSISTANT

  const others = new Map<string, AssistantAgentRef>()
  for (const [agentKey, t] of open) if (agentKey !== ASSISTANT_AGENT_KEY) others.set(agentKey, t.agent)
  if (draft && draft.agent !== ASSISTANT_AGENT_KEY && !others.has(draft.agent)) {
    others.set(draft.agent, refOfKey(agents, draft.agent) ?? { key: draft.agent, name: draft.agent })
  }
  const refs = [assistantRef, ...[...others.values()].sort(compareAgents(agents))]

  // Only the chat side selects. The state shows one thing, in the order shownRef reads it: a want, else
  // a draft, else a bare item, else the active chat; a lesser field alongside a greater one is ignored.
  const selectedKey = (() => {
    if (view !== 'assistant') return null
    if (state.want) return itemKey(state.want) === key ? ASSISTANT_AGENT_KEY : null
    if (state.draft) return draft ? draft.agent : null
    if (state.bare) return itemKey(state.bare) === key ? ASSISTANT_AGENT_KEY : null
    const active = state.activeId === null ? undefined : [...open.values()].find((t) => t.id === state.activeId)
    return active?.agent.key ?? null
  })()

  const chats: ChatTab[] = refs.map((agent) => {
    const tab = open.get(agent.key)
    return { agent, chatId: tab?.id ?? null, marker: tab ? markerOf(tab, unread) : null, selected: agent.key === selectedKey }
  })

  const have = new Set(refs.map((r) => r.key))
  const plus = (agents ?? []).filter((a) => a.key !== ASSISTANT_AGENT_KEY && !have.has(a.key))
  return { chats, plus, loom, loomSelected: view === 'agent', loomAgent: loom ? (loomAgent ?? null) : null, shown: chats.length > 1 || plus.length > 0 || loom }
}

function refOfKey(agents: AssistantAgent[] | undefined, key: string): AssistantAgentRef | undefined {
  const a = agents?.find((x) => x.key === key)
  return a ? refOf(a) : undefined
}
