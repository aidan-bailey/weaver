import type { MyAgentSession } from '@/api/agentSessions'
import { ASSISTANT_AGENT_KEY, type AssistantAgent, type AssistantAgentRef, type AssistantItemRef, type AssistantTab } from '@/api/assistantTypes'
import { agentBadge, canCloseAgent, type AgentBadge } from '@/utils/agentSession'
import { itemKey, shownRef, type TabState } from '@/utils/assistantTabs'
import { chatWait, chatWaitKind, chatWaitsOnYou, sessionWait, waitKind, type Wait, type WaitKind } from '@/utils/needsYou'

// The dock's list of chats and agents, pure so Vitest can run it
// without a DOM (design: docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md,
// "The list"). Keep this module free of `@/api/client`: type imports only from `@/api/*`.

/** The list's groups, in the order they show: asking for an answer, finished and awaiting review, other agents, other chats. */
export type ListGroup = 'answer' | 'review' | 'agents' | 'chats'

/** A chat's ✦ marker: waiting for an approval, waiting on you, replying, or a reply not seen yet. */
export type ChatMarker = 'approval' | 'waiting' | 'busy' | 'unread'

/** What the open transcript knows about one chat, fresher than the polled chat list. */
export interface LiveTabState {
  id: string
  turnInFlight: boolean
  awaitingApproval: boolean
}

/** One open chat of a list row's item. */
export interface RowChat {
  id: string
  agent: AssistantAgentRef
  marker: ChatMarker | null
}

/** One item of the list: its open chats, its active agent, or both. */
export interface ListRow {
  /** itemKey: namespace slug, project key and number. */
  key: string
  item: AssistantItemRef
  displayId: string
  title: string
  /** The agent row's namespace name; null for a row with no agent, whose caller names it from the slug. */
  namespaceName: string | null
  /** The item's open chats, in compareAgents order; empty for an agent's item with none. */
  chats: RowChat[]
  /** The agent's status; null with no active agent. */
  badge: AgentBadge | null
  /** The item's active session, whose word and meaning the row prints (sessionWord, sessionMeaning); null with no active agent. */
  session: MyAgentSession | null
  /** The agent the item's active session runs as; null for a plain session and with no active session. */
  agent: AssistantAgentRef | null
  /** The dock shows this item. */
  active: boolean
  /** Why and since when the row waits on the user, of the kind of its group; null in the agents and chats groups. */
  wait: Wait | null
  /** The row's agent may be closed from the list: it is live, not closing, with no failed close, and the viewer may manage it. */
  closable: boolean
}

export interface GeneralRow {
  /** General's conversation id; null before the chat list has loaded. */
  id: string | null
  active: boolean
  marker: ChatMarker | null
}

export interface ListModel {
  /** Null without the assistant, or when a filter leaves it out. */
  general: GeneralRow | null
  /** Only the groups that have rows, in ListGroup order. */
  groups: { group: ListGroup; rows: ListRow[] }[]
  /** The rows span more than one namespace, so each names its own. */
  labelled: boolean
}

/** A chat's marker: an approval it waits on, else a question or a verdict that waits on you, else a reply under way, else a reply not seen yet. */
export function markerOf(tab: AssistantTab, unread: ReadonlySet<string>): ChatMarker | null {
  if (tab.awaiting_approval) return 'approval'
  if (chatWaitsOnYou(tab)) return 'waiting'
  if (tab.turn_in_flight) return 'busy'
  return unread.has(tab.id) ? 'unread' : null
}

/** Orders agents as the agents list does: the Assistant first, then the list's order, then any agent the list lacks, by name. */
export function compareAgents(agents: AssistantAgent[] | undefined): (a: AssistantAgentRef, b: AssistantAgentRef) => number {
  const rank = (key: string): number => {
    if (key === ASSISTANT_AGENT_KEY) return -1
    const i = agents?.findIndex((x) => x.key === key) ?? -1
    return i < 0 ? Number.POSITIVE_INFINITY : i
  }
  return (a, b) => {
    const ra = rank(a.key)
    const rb = rank(b.key)
    if (ra !== rb) return ra < rb ? -1 : 1
    return ra === Number.POSITIVE_INFINITY ? a.name.localeCompare(b.name) : 0
  }
}

function agentItem(a: MyAgentSession): AssistantItemRef {
  return { namespace: a.namespace_slug, project_key: a.project_key, number: a.item_number }
}

export interface ListOptions {
  /** What the open transcript knows about its own chat. */
  live?: LiveTabState | null
  /** The assistant agents list, which orders a row's chats; without it the Assistant leads and the rest go by name. */
  agents?: AssistantAgent[]
  /** General's row: none for a user without the assistant, else listed, and marked when the dock shows it. */
  general: 'none' | 'listed' | 'shown'
}

/** The wait of the row's own kind: the agent's when it waits that way, else the first chat's, in the row's chat order. */
function rowWait(kind: WaitKind, agent: MyAgentSession | null, chatsInOrder: AssistantTab[]): Wait | null {
  if (agent && waitKind(agent) === kind) return sessionWait(agent)
  const tab = chatsInOrder.find((t) => chatWaitKind(t) === kind)
  return tab ? chatWait(tab) : null
}

/** When a wait began, as a time to sort by; NaN for none or an unparsable one. */
function sinceTime(row: ListRow): number {
  return row.wait?.since ? Date.parse(row.wait.since) : Number.NaN
}

/**
 * listModel merges the open chats (GET /assistant/conversations) and the user's active agents
 * (GET /user/agent-sessions) into one row per item, keyed by namespace slug, project key and number;
 * a row holds all of its item's chats, one per assistant agent, in compareAgents order.
 * A row is in Needs your answer when its agent (waitKind) or any of its chats (chatWaitKind) needs an
 * answer, else in Finished, to review when one of them finished, else in Agents with a live agent, else
 * in Chats. Answers sort by when they began to wait, oldest first, the untimed after them; every other
 * group keeps its list's order: the agents' rows, then the chats'. An ended agent counts as none.
 * `opts.live` overrides the busy flags of the chat whose transcript is open.
 */
export function listModel(
  tabs: AssistantTab[],
  agents: MyAgentSession[] | undefined,
  s: TabState,
  unread: ReadonlySet<string>,
  opts: ListOptions,
): ListModel {
  const live = opts.live ?? null
  if (live) {
    tabs = tabs.map((t) =>
      t.id === live.id ? { ...t, turn_in_flight: live.turnInFlight, awaiting_approval: live.awaitingApproval } : t,
    )
  }
  const shownItemRef = shownRef(s, tabs)
  const shown = shownItemRef ? itemKey(shownItemRef) : null
  const byAgent = compareAgents(opts.agents)
  // An item's chats, in the chat list's order, then sorted by compareAgents below; the first one's place orders a chat-only row.
  const chats = new Map<string, AssistantTab[]>()
  for (const t of tabs) {
    if (t.kind !== 'item' || !t.item) continue
    const key = itemKey(t.item)
    const of = chats.get(key)
    if (of) of.push(t)
    else chats.set(key, [t])
  }
  for (const [key, of] of chats) chats.set(key, [...of].sort((a, b) => byAgent(a.agent, b.agent)))
  const rowChats = (of: AssistantTab[]): RowChat[] => of.map((t) => ({ id: t.id, agent: t.agent, marker: markerOf(t, unread) }))
  // The group a row falls in: an answer beats a review.
  const groupOf = (agent: MyAgentSession | null, of: AssistantTab[]): ListGroup => {
    const kinds = [agent ? waitKind(agent) : null, ...of.map(chatWaitKind)]
    if (kinds.includes('answer')) return 'answer'
    if (kinds.includes('review')) return 'review'
    return agent ? 'agents' : 'chats'
  }

  const buckets: Record<ListGroup, ListRow[]> = { answer: [], review: [], agents: [], chats: [] }
  const withAgent = new Set<string>()
  for (const a of agents ?? []) {
    if (a.ended_at) continue
    const item = agentItem(a)
    const key = itemKey(item)
    if (withAgent.has(key)) continue
    withAgent.add(key)
    const of = chats.get(key) ?? []
    const group = groupOf(a, of)
    buckets[group].push({
      key,
      item,
      displayId: `${a.project_key}-${a.item_number}`,
      title: a.item_title,
      namespaceName: a.namespace_name,
      chats: rowChats(of),
      badge: agentBadge(a),
      session: a,
      agent: a.agent ?? null,
      active: key === shown,
      wait: group === 'answer' || group === 'review' ? rowWait(group, a, of) : null,
      closable: canCloseAgent(a, a.can_answer),
    })
  }

  for (const [key, of] of chats) {
    const first = of[0].item
    if (withAgent.has(key) || !first) continue
    const { display_id, title, namespace, project_key, number } = first
    const group = groupOf(null, of)
    buckets[group].push({
      key,
      item: { namespace, project_key, number },
      displayId: display_id,
      title,
      namespaceName: null,
      chats: rowChats(of),
      badge: null,
      session: null,
      agent: null,
      active: key === shown,
      wait: group === 'answer' || group === 'review' ? rowWait(group, null, of) : null,
      closable: false,
    })
  }

  // The oldest answer first; a row with no usable time (an approval, no status_since) after every timed one, in input order.
  buckets.answer.sort((a, b) => {
    const ta = sinceTime(a)
    const tb = sinceTime(b)
    if (Number.isNaN(ta) || Number.isNaN(tb)) return Number.isNaN(ta) === Number.isNaN(tb) ? 0 : Number.isNaN(ta) ? 1 : -1
    return ta - tb
  })

  const generalTab = tabs.find((t) => t.kind === 'general')
  const groups = (['answer', 'review', 'agents', 'chats'] as const)
    .map((group) => ({ group, rows: buckets[group] }))
    .filter((g) => g.rows.length > 0)
  const namespaces = new Set(groups.flatMap((g) => g.rows.map((r) => r.item.namespace)))
  return {
    general:
      opts.general === 'none'
        ? null
        : { id: generalTab?.id ?? null, active: opts.general === 'shown', marker: generalTab ? markerOf(generalTab, unread) : null },
    groups,
    labelled: namespaces.size > 1,
  }
}

/** filterList keeps the rows whose display ID or title holds the query (any case), and General when its label does. */
export function filterList(model: ListModel, query: string, generalLabel: string): ListModel {
  const q = query.trim().toLowerCase()
  if (q === '') return model
  const matches = (text: string) => text.toLowerCase().includes(q)
  return {
    ...model,
    general: model.general && matches(generalLabel) ? model.general : null,
    groups: model.groups
      .map((g) => ({ group: g.group, rows: g.rows.filter((r) => matches(r.displayId) || matches(r.title)) }))
      .filter((g) => g.rows.length > 0),
  }
}

/** What the dock's top line names: the shown item, or null with none. */
export interface ShownItem {
  item: AssistantItemRef
  displayId: string
  /** Null for a draft with no agent row: the caller reads the page's item. */
  title: string | null
}

/**
 * shownItem names the item the dock shows: an item chat by its chat's item, a draft, an asked-for
 * or a bare item by its active agent row when it has one. Null on General, and while the active
 * chat is missing from the list.
 */
export function shownItem(s: TabState, tabs: AssistantTab[], agents: MyAgentSession[] | undefined): ShownItem | null {
  const ref = s.want ?? s.draft?.item ?? s.bare
  if (ref) {
    const key = itemKey(ref)
    const a = agents?.find((x) => !x.ended_at && itemKey(agentItem(x)) === key)
    return { item: ref, displayId: `${ref.project_key}-${ref.number}`, title: a?.item_title ?? null }
  }
  const tab = s.activeId === null ? undefined : tabs.find((t) => t.id === s.activeId)
  if (tab?.kind !== 'item' || !tab.item) return null
  const { display_id, title, namespace, project_key, number } = tab.item
  return { item: { namespace, project_key, number }, displayId: display_id, title }
}
