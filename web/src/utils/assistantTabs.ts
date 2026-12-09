import type { AssistantItemRef, AssistantPageContext, AssistantTab } from '@/api/assistantTypes'

// Pure state of the assistant panel: which chat it shows. The provider owns the
// React state and the network calls; every decision about what shows lives
// here so it can be unit-tested (designs: docs/superpowers/specs/
// 2026-12-03-item-bound-assistant-chats-design.md, "Which tab is active", and
// 2026-12-09-assistant-and-agents-dock-design.md, "The list").

/** How the panel came to an item: a visit to its page, or a pick in the list. */
export type Origin = 'route' | 'pick'

export interface TabState {
  /** Conversation id of the active tab; null = General. */
  activeId: string | null
  /** An item with no conversation yet, shown with an empty chat. */
  draft: AssistantItemRef | null
  /** A visit's draft goes when the user leaves the page; a pick's stays until the panel shows something else. */
  draftFrom: Origin
  /** The activeId to return to when a visit's draft goes away. */
  beforeDraft: string | null
  /**
   * The item whose chat is being asked for (POST …/items/open); the panel shows it loading, and an
   * answer for any other item is dropped. Never set together with a draft.
   */
  want: AssistantItemRef | null
  wantFrom: Origin
}

export const initialTabState: TabState = {
  activeId: null,
  draft: null,
  draftFrom: 'route',
  beforeDraft: null,
  want: null,
  wantFrom: 'route',
}

export function itemKey(ref: AssistantItemRef): string {
  return `${ref.namespace}/${ref.project_key}-${ref.number}`
}

function sameItem(a: AssistantItemRef | null, b: AssistantItemRef | null): boolean {
  return !!a && !!b && itemKey(a) === itemKey(b)
}

/** The item the route shows, or null off an item page. */
export function routeItem(pc: AssistantPageContext | null): AssistantItemRef | null {
  if (pc?.page !== 'item' || !pc.namespace || !pc.project_key || !pc.item_number) return null
  return { namespace: pc.namespace, project_key: pc.project_key, number: pc.item_number }
}

/** A state change, and the item whose chat the caller should ask for, if any. */
export type RouteStep = { state: TabState; lookup: AssistantItemRef | null }

/** Shows `id` (null = General), dropping any draft and pending lookup. */
function showing(id: string | null): TabState {
  return { ...initialTabState, activeId: id }
}

/** Asks for `item`'s chat, dropping a draft: a visit's back to the tab before it, a pick's leaving the active tab as it is. */
function wanting(s: TabState, item: AssistantItemRef, from: Origin): TabState {
  const activeId = s.draft && s.draftFrom === 'route' ? s.beforeDraft : s.activeId
  return { ...initialTabState, activeId, want: item, wantFrom: from }
}

/**
 * The route's item changed (the provider calls this only when its key changes).
 * An item with an open tab activates it; one without asks the caller to look
 * its chat up. Leaving item pages drops a visit's draft and pending lookup and
 * returns to the prior tab; a pick's stay.
 */
export function onRouteChange(s: TabState, item: AssistantItemRef | null, tabs: AssistantTab[]): RouteStep {
  if (!item) {
    let next = s
    if (next.want && next.wantFrom === 'route') next = { ...next, want: null, wantFrom: 'route' }
    if (next.draft && next.draftFrom === 'route') next = showing(next.beforeDraft)
    return { state: next, lookup: null }
  }
  const key = itemKey(item)
  const open = tabs.find((t) => t.kind === 'item' && t.item && itemKey(t.item) === key)
  if (open) return { state: showing(open.id), lookup: null }
  return { state: wanting(s, item, 'route'), lookup: item }
}

/**
 * The user picked a row of the list: `chatId` is its open chat, null for an
 * agent's item with none. An open chat shows at once; otherwise the caller asks
 * for the item's chat, which reopens a closed one or answers with a draft.
 */
export function onPick(s: TabState, item: AssistantItemRef, chatId: string | null): RouteStep {
  if (chatId !== null) return { state: showing(chatId), lookup: null }
  if (sameItem(s.draft, item)) return { state: { ...s, draftFrom: 'pick', beforeDraft: null }, lookup: null }
  if (sameItem(s.want, item)) return { state: { ...s, wantFrom: 'pick' }, lookup: null }
  return { state: wanting(s, item, 'pick'), lookup: item }
}

/**
 * The lookup for `requested` answered. Ignored unless the panel still wants
 * that item; a found chat activates, none makes a draft of the same origin.
 */
export function onLookup(s: TabState, requested: AssistantItemRef, found: AssistantTab | null): TabState {
  if (!sameItem(s.want, requested)) return s
  if (found) return showing(found.id)
  const from = s.wantFrom
  return { ...initialTabState, activeId: s.activeId, draft: requested, draftFrom: from, beforeDraft: from === 'route' ? s.activeId : null }
}

/** The lookup for `requested` failed: stop waiting, so the active tab shows again. */
export function onLookupFailed(s: TabState, requested: AssistantItemRef): TabState {
  return sameItem(s.want, requested) ? { ...s, want: null, wantFrom: 'route' } : s
}

/** The draft's first send created its conversation: swap the real tab in. */
export function onDraftCreated(_s: TabState, tab: AssistantTab): TabState {
  return showing(tab.id)
}

/** A tab was closed: closing the active one falls back to General. */
export function onClose(s: TabState, id: string): TabState {
  return {
    ...s,
    activeId: s.activeId === id ? null : s.activeId,
    beforeDraft: s.beforeDraft === id ? null : s.beforeDraft,
  }
}

/** The user picked a tab (null = General); this also drops a draft and a pending lookup. */
export function onSelect(_s: TabState, id: string | null): TabState {
  return showing(id)
}

/** Ids of the tabs whose turn went from in flight to done between two lists. */
export function finishedTurns(prev: AssistantTab[], next: AssistantTab[]): string[] {
  const running = new Set(prev.filter((t) => t.turn_in_flight).map((t) => t.id))
  return next.filter((t) => !t.turn_in_flight && running.has(t.id)).map((t) => t.id)
}
