import type { AssistantItemRef, AssistantPageContext, AssistantTab } from '@/api/assistantTypes'

// Pure state of the assistant panel's tab strip. The provider owns the React
// state and the network calls; every decision about which tab is active lives
// here so it can be unit-tested (design: docs/superpowers/specs/
// 2026-12-03-item-bound-assistant-chats-design.md, "Which tab is active").

export interface TabState {
  /** Conversation id of the active tab; null = General. */
  activeId: string | null
  /** An item whose page is open but that has no conversation yet. */
  draft: AssistantItemRef | null
  /** The activeId to return to when the draft goes away. */
  beforeDraft: string | null
}

export const initialTabState: TabState = { activeId: null, draft: null, beforeDraft: null }

export function itemKey(ref: AssistantItemRef): string {
  return `${ref.namespace}/${ref.project_key}-${ref.number}`
}

/** The item the route shows, or null off an item page. */
export function routeItem(pc: AssistantPageContext | null): AssistantItemRef | null {
  if (pc?.page !== 'item' || !pc.namespace || !pc.project_key || !pc.item_number) return null
  return { namespace: pc.namespace, project_key: pc.project_key, number: pc.item_number }
}

export type RouteStep = { state: TabState; lookup: AssistantItemRef | null }

/**
 * The route's item changed (the provider calls this only when its key changes).
 * An item with an open tab activates it; one without asks the caller to look
 * its chat up; leaving item pages drops a draft and returns to the prior tab.
 */
export function onRouteChange(s: TabState, item: AssistantItemRef | null, tabs: AssistantTab[]): RouteStep {
  if (!item) {
    if (!s.draft) return { state: s, lookup: null }
    return { state: { activeId: s.beforeDraft, draft: null, beforeDraft: null }, lookup: null }
  }
  const key = itemKey(item)
  const open = tabs.find((t) => t.kind === 'item' && t.item && itemKey(t.item) === key)
  if (open) return { state: { activeId: open.id, draft: null, beforeDraft: null }, lookup: null }
  return { state: s, lookup: item }
}

/**
 * The lookup for `requested` answered. Ignored when the route has moved on
 * (`current` is no longer `requested`); a found chat activates, none makes a draft.
 */
export function onLookup(
  s: TabState,
  requested: AssistantItemRef,
  current: AssistantItemRef | null,
  found: AssistantTab | null,
): TabState {
  if (!current || itemKey(current) !== itemKey(requested)) return s
  if (found) return { activeId: found.id, draft: null, beforeDraft: null }
  return { activeId: s.activeId, draft: requested, beforeDraft: s.draft ? s.beforeDraft : s.activeId }
}

/** The draft's first send created its conversation: swap the real tab in. */
export function onDraftCreated(_s: TabState, tab: AssistantTab): TabState {
  return { activeId: tab.id, draft: null, beforeDraft: null }
}

/** A tab was closed: closing the active one falls back to General. */
export function onClose(s: TabState, id: string): TabState {
  return {
    ...s,
    activeId: s.activeId === id ? null : s.activeId,
    beforeDraft: s.beforeDraft === id ? null : s.beforeDraft,
  }
}

/** The user picked a tab (null = General); this also drops a draft. */
export function onSelect(_s: TabState, id: string | null): TabState {
  return { activeId: id, draft: null, beforeDraft: null }
}

export interface StripTab {
  key: string
  /** Conversation id; null for a draft, and for General before the list has loaded. */
  id: string | null
  label: string
  title?: string
  kind: 'general' | 'item' | 'draft'
  active: boolean
  closable: boolean
  marker: 'approval' | 'busy' | 'unread' | null
}

function markerOf(tab: AssistantTab, unread: ReadonlySet<string>): StripTab['marker'] {
  if (tab.awaiting_approval) return 'approval'
  if (tab.turn_in_flight) return 'busy'
  return unread.has(tab.id) ? 'unread' : null
}

/** What the open transcript knows about one chat, fresher than the tab list. */
export interface LiveTabState {
  id: string
  turnInFlight: boolean
  awaitingApproval: boolean
}

/**
 * The strip to render: General, the open item chats in list order, then the
 * draft. `live` overrides the busy flags of the chat whose transcript is open:
 * its stream knows a reply ended before the polled list does.
 */
export function stripModel(
  tabs: AssistantTab[],
  s: TabState,
  unread: ReadonlySet<string>,
  generalLabel: string,
  live: LiveTabState | null = null,
): StripTab[] {
  if (live) {
    tabs = tabs.map((t) =>
      t.id === live.id ? { ...t, turn_in_flight: live.turnInFlight, awaiting_approval: live.awaitingApproval } : t,
    )
  }
  const generalTab = tabs.find((t) => t.kind === 'general')
  const out: StripTab[] = [
    {
      key: 'general',
      id: generalTab?.id ?? null,
      label: generalLabel,
      kind: 'general',
      active: s.draft === null && (s.activeId === null || s.activeId === generalTab?.id),
      closable: false,
      marker: generalTab ? markerOf(generalTab, unread) : null,
    },
  ]
  for (const t of tabs) {
    if (t.kind !== 'item' || !t.item) continue
    out.push({
      key: t.id,
      id: t.id,
      label: t.item.display_id,
      title: t.item.title,
      kind: 'item',
      active: s.draft === null && s.activeId === t.id,
      closable: true,
      marker: markerOf(t, unread),
    })
  }
  if (s.draft) {
    out.push({
      key: `draft:${itemKey(s.draft)}`,
      id: null,
      label: `+${s.draft.project_key}-${s.draft.number}`,
      kind: 'draft',
      active: true,
      closable: false,
      marker: null,
    })
  }
  return out
}

/** Ids of the tabs whose turn went from in flight to done between two lists. */
export function finishedTurns(prev: AssistantTab[], next: AssistantTab[]): string[] {
  const running = new Set(prev.filter((t) => t.turn_in_flight).map((t) => t.id))
  return next.filter((t) => !t.turn_in_flight && running.has(t.id)).map((t) => t.id)
}
