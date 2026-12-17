import { ASSISTANT_AGENT_KEY, type AssistantItemRef, type AssistantPageContext, type AssistantTab } from '@/api/assistantTypes'

// Pure state of the dock: which item (or General) it shows, and how its chat
// stands. The provider owns the React state and the network calls; every
// decision about what shows lives here so it can be unit-tested (designs:
// docs/superpowers/specs/2026-12-03-item-bound-assistant-chats-design.md,
// "Which tab is active", and 2026-12-09-assistant-and-agents-dock-design.md,
// "The list" and "Which item the dock shows").

/** How the dock came to an item: a visit to its page, or a pick in the list. */
export type Origin = 'route' | 'pick'

/** The dock's two views of an item: its assistant chat, or its agent. */
export type DockView = 'assistant' | 'agent'

/** A chat not created yet: an item and the agent it will talk to. */
export interface ChatDraft {
  item: AssistantItemRef
  agent: string
}

export interface TabState {
  /** Conversation id of the active tab; null = General. */
  activeId: string | null
  /** An item and agent with no conversation yet, shown with an empty chat. */
  draft: ChatDraft | null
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
  /**
   * An item the dock shows without its chat asked for: the agent view asks for nothing, so a pick
   * or a visit there shows the item bare until the assistant view shows it. Never set together
   * with a draft or a want.
   */
  bare: AssistantItemRef | null
  /**
   * The view this state shows whatever the kept view: 'assistant' after a Chats row or General,
   * 'agent' after closing the shown chat of an item with an active agent. Null follows the kept
   * view; the tab row, the buttons, the shortcuts, the ways in and a move to another item clear it.
   */
  override: DockView | null
}

export const initialTabState: TabState = {
  activeId: null,
  draft: null,
  draftFrom: 'route',
  beforeDraft: null,
  want: null,
  wantFrom: 'route',
  bare: null,
  override: null,
}

export function itemKey(ref: AssistantItemRef): string {
  return `${ref.namespace}/${ref.project_key}-${ref.number}`
}

/** The key of an item's chat with an agent: an item holds one chat per agent. */
export function chatKey(item: AssistantItemRef, agent: string): string {
  return `${itemKey(item)}#${agent}`
}

/** The open chat of `item` with the agent whose key is `agent`. */
export function findChat(tabs: AssistantTab[], item: AssistantItemRef, agent: string): AssistantTab | undefined {
  const key = chatKey(item, agent)
  return tabs.find((t) => t.kind === 'item' && !!t.item && chatKey(t.item, t.agent.key) === key)
}

function sameItem(a: AssistantItemRef | null, b: AssistantItemRef | null): boolean {
  return !!a && !!b && itemKey(a) === itemKey(b)
}

/** The item the route shows, or null off an item page. */
export function routeItem(pc: AssistantPageContext | null): AssistantItemRef | null {
  if (pc?.page !== 'item' || !pc.namespace || !pc.project_key || !pc.item_number) return null
  return { namespace: pc.namespace, project_key: pc.project_key, number: pc.item_number }
}

/** Whether the state still waits on `requested`'s chat: false once the user left it (an answer, a failure or a server call for it is then dropped). */
export function stillWanted(s: TabState, requested: AssistantItemRef): boolean {
  return sameItem(s.want, requested)
}

/** shownRef: the item the state shows (a want, a draft, a bare item, else the active chat's item); null for none. */
export function shownRef(s: TabState, tabs: AssistantTab[]): AssistantItemRef | null {
  const ref = s.want ?? s.draft?.item ?? s.bare
  if (ref) return ref
  const tab = s.activeId === null ? undefined : tabs.find((t) => t.id === s.activeId)
  return tab?.kind === 'item' && tab.item ? { namespace: tab.item.namespace, project_key: tab.item.project_key, number: tab.item.number } : null
}

/**
 * The conversation the dock shows: none while a draft, a pending lookup or a bare item shows (nothing is
 * loaded for them), else the active tab's, or General's (`generalId`; null before it is known).
 */
export function shownConversation(s: TabState, generalId: string | null): string | null {
  return s.draft || s.want || s.bare ? null : (s.activeId ?? generalId)
}

/** A state change, and the item whose chat the caller should ask for, if any. */
export type RouteStep = { state: TabState; lookup: AssistantItemRef | null }

/** Shows `id` (null = General), dropping any draft, pending lookup, bare item and override. */
function showing(id: string | null): TabState {
  return { ...initialTabState, activeId: id }
}

/** Shows `item` bare: its chat isn't asked for. */
function bareItem(item: AssistantItemRef, override: DockView | null = null): TabState {
  return { ...initialTabState, bare: item, override }
}

/** Asks for `item`'s chat, dropping a draft: a visit's back to the tab before it, a pick's leaving the active tab as it is. */
function wanting(s: TabState, item: AssistantItemRef, from: Origin): TabState {
  const activeId = s.draft && s.draftFrom === 'route' ? s.beforeDraft : s.activeId
  return { ...initialTabState, activeId, want: item, wantFrom: from }
}

/**
 * The route's item changed (the provider calls this only when its key changes).
 * `chatId` is the chat to show for it (the caller resolves which one); an item
 * with one activates it, one without asks the caller to look the Assistant's
 * chat up when `ask` holds (an item page while the user has the assistant),
 * else shows it bare. Either way the kept view applies again.
 *
 * Leaving item pages on the assistant view drops a visit's draft and pending
 * lookup and returns to the prior tab; a pick's stay. On the agent view the
 * visit's item stays shown, bare, as "the item last shown".
 */
export function onRouteChange(
  s: TabState,
  item: AssistantItemRef | null,
  chatId: string | null,
  opts: { ask: boolean; view: DockView },
): RouteStep {
  if (!item) {
    const visit = s.want && s.wantFrom === 'route' ? s.want : s.draft && s.draftFrom === 'route' ? s.draft.item : null
    if (!visit) return { state: s, lookup: null }
    if (opts.view === 'agent') return { state: bareItem(visit, s.override), lookup: null }
    if (s.want) return { state: { ...s, want: null, wantFrom: 'route' }, lookup: null }
    return { state: showing(s.beforeDraft), lookup: null }
  }
  if (chatId !== null) return { state: showing(chatId), lookup: null }
  if (!opts.ask) return { state: bareItem(item), lookup: null }
  return { state: wanting(s, item, 'route'), lookup: item }
}

/**
 * The user asked for the page's item back (the dock's "Show this page's chat"): onRouteChange's step
 * for `item`, on the view the dock shows now (`view`) rather than the kept one (`kept`), so the view
 * does not change under the user's eyes.
 */
export function onReturn(
  s: TabState,
  item: AssistantItemRef,
  chatId: string | null,
  opts: { ask: boolean; view: DockView; kept: DockView },
): RouteStep {
  const step = onRouteChange(s, item, chatId, { ask: opts.ask, view: opts.view })
  return { state: { ...step.state, override: opts.view === opts.kept ? null : opts.view }, lookup: step.lookup }
}

/**
 * The user picked a row of the list, or a way in named an item: `chatId` is
 * its open chat, null for an agent's item with none. An open chat shows at
 * once; otherwise, with `ask`, the caller asks for the item's chat, which
 * reopens a closed one or answers with a draft, and without it the item shows
 * bare. The result carries `override`.
 */
export function onPick(
  s: TabState,
  item: AssistantItemRef,
  chatId: string | null,
  opts: { ask: boolean; override: DockView | null },
): RouteStep {
  const { override } = opts
  if (chatId !== null) return { state: { ...showing(chatId), override }, lookup: null }
  if (sameItem(s.draft?.item ?? null, item)) return { state: { ...s, draftFrom: 'pick', beforeDraft: null, override }, lookup: null }
  if (sameItem(s.want, item)) return { state: { ...s, wantFrom: 'pick', override }, lookup: null }
  if (!opts.ask) return { state: bareItem(item, override), lookup: null }
  return { state: { ...wanting(s, item, 'pick'), override }, lookup: item }
}

/**
 * A selection named an item (the graph): the dock shows it on the view it shows now (`view`) and never
 * asks for its chat, since the lookup reopens a closed one. An open chat shows at once; on the
 * assistant view an item with none shows as a draft (a bare item there would trigger the lookup), and
 * on the agent view bare. The override stays, so the view shown does not flip.
 */
export function onSelect(s: TabState, item: AssistantItemRef, chatId: string | null, view: DockView): TabState {
  const { override } = s
  if (chatId !== null) return { ...showing(chatId), override }
  if (view === 'agent') return bareItem(item, override)
  if (sameItem(s.draft?.item ?? null, item)) return { ...s, draftFrom: 'pick', beforeDraft: null }
  return { ...draftOf(s, { item, agent: ASSISTANT_AGENT_KEY }), override }
}

/** Shows `draft` as a pick, keeping the tab before a visit's draft or the active tab underneath. */
function draftOf(s: TabState, draft: ChatDraft): TabState {
  const activeId = s.draft && s.draftFrom === 'route' ? s.beforeDraft : s.activeId
  return { ...initialTabState, activeId, draft, draftFrom: 'pick' }
}

/**
 * The tab row or the `+` menu chose `agent`'s chat on `item`, the one shown. An open chat (`chatId`)
 * shows at once, clearing the override. With none, a draft of the item for that agent that already
 * shows stays as it is. Otherwise the Assistant's chat is asked for, as a pick does (once for an item
 * already wanted), and any other agent's shows as an empty draft, which the first send creates:
 * opening it for another agent must not make a chat nobody wrote in.
 */
export function onChooseChat(s: TabState, item: AssistantItemRef, agent: string, chatId: string | null): RouteStep {
  if (chatId !== null) return { state: showing(chatId), lookup: null }
  // This agent's own draft of the item already shows: nothing to ask for or to draft again.
  if (s.draft && sameItem(s.draft.item, item) && s.draft.agent === agent) {
    return { state: s.override === null ? s : { ...s, override: null }, lookup: null }
  }
  if (agent === ASSISTANT_AGENT_KEY) {
    if (sameItem(s.want, item)) return { state: { ...s, wantFrom: 'pick', override: null }, lookup: null }
    return { state: wanting(s, item, 'pick'), lookup: item }
  }
  return { state: draftOf(s, { item, agent }), lookup: null }
}

/** What a link to an item's chat does: show an open chat, pick the item, or pick it and switch once the list answers. */
export type ShowChatPlan = { kind: 'open'; chatId: string } | { kind: 'pick' } | { kind: 'pickThenSwitch' }

/**
 * A link to `item`'s chat, naming `agent` or not. The agent's open chat shows at once. Without one, a
 * list that has answered (`answered`) has no such chat, so the link picks the item as a Chats row does
 * (an agent never becomes a draft); a list that has not answered can't tell, so it picks and then
 * switches to the agent's chat if the list, once it arrives, holds one.
 */
export function showChatPlan(tabs: AssistantTab[], item: AssistantItemRef, agent: string | undefined, answered: boolean): ShowChatPlan {
  if (agent === undefined) return { kind: 'pick' }
  const open = findChat(tabs, item, agent)
  if (open) return { kind: 'open', chatId: open.id }
  return answered ? { kind: 'pick' } : { kind: 'pickThenSwitch' }
}

/**
 * The assistant view shows a bare item: with its chat open (`chatId`) that chat shows, else ask for
 * the Assistant's, as a pick does. Any other state is left alone. The override stays either way.
 */
export function onAsk(s: TabState, chatId: string | null): RouteStep {
  if (!s.bare) return { state: s, lookup: null }
  if (chatId !== null) return { state: { ...showing(chatId), override: s.override }, lookup: null }
  return { state: { ...wanting(s, s.bare, 'pick'), override: s.override }, lookup: s.bare }
}

/**
 * The lookup for `requested` (always the Assistant's chat) answered. Ignored unless the panel still
 * wants that item; a found chat activates, none makes the Assistant's draft of the same origin.
 */
export function onLookup(s: TabState, requested: AssistantItemRef, found: AssistantTab | null): TabState {
  if (!sameItem(s.want, requested)) return s
  if (found) return { ...showing(found.id), override: s.override }
  const from = s.wantFrom
  return {
    ...initialTabState,
    activeId: s.activeId,
    draft: { item: requested, agent: ASSISTANT_AGENT_KEY },
    draftFrom: from,
    beforeDraft: from === 'route' ? s.activeId : null,
    override: s.override,
  }
}

/**
 * The lookup for `requested` failed: stop waiting. On the assistant view the active tab shows again;
 * the agent view (`view`, the one showing) needs no chat, so it keeps the item, bare, and never falls
 * back to another agent.
 */
export function onLookupFailed(s: TabState, requested: AssistantItemRef, view: DockView): TabState {
  if (!sameItem(s.want, requested)) return s
  return view === 'agent' ? bareItem(requested, s.override) : { ...s, want: null, wantFrom: 'route' }
}

/**
 * The chat list arrived. A draft whose item and agent now have a chat in it (a run's, made after
 * the lookup answered none) shows that chat, as a visit to an item with an open chat does; a chat of
 * another agent on the item leaves it, and any other state is returned as it is, the same object.
 */
export function onTabsListed(s: TabState, tabs: AssistantTab[]): TabState {
  if (!s.draft) return s
  const open = findChat(tabs, s.draft.item, s.draft.agent)
  return open ? { ...showing(open.id), override: s.override } : s
}

/**
 * The draft's first send created its conversation: swap the real tab in, while that draft (the tab's
 * item and agent) is still the one showing. A send takes seconds to start a new agent's turn; a user
 * who has moved on meanwhile (another chat, General, another draft) is left where they are.
 */
export function onDraftCreated(s: TabState, tab: AssistantTab): TabState {
  if (!s.draft || !tab.item || chatKey(s.draft.item, s.draft.agent) !== chatKey(tab.item, tab.agent.key)) return s
  return { ...showing(tab.id), override: s.override }
}

/**
 * A chat was closed (here or elsewhere). Closing the one shown shows `next` (the chat the caller
 * chose) when given, keeping the override; otherwise it moves the dock to its item's agent view
 * when `agentItem` (the item, while it has an active agent) is given, without asking for the chat,
 * else to General. A chat underneath only stops being the one to return to.
 */
export function onClose(s: TabState, id: string, opts: { next: string | null; agentItem: AssistantItemRef | null }): TabState {
  const shown = s.activeId === id && !s.draft && !s.want && !s.bare
  const { next, agentItem } = opts
  if (shown && next !== null) return { ...showing(next), override: s.override }
  if (shown) return agentItem ? bareItem(agentItem, 'agent') : { ...showing(null), override: 'assistant' }
  return {
    ...s,
    activeId: s.activeId === id ? null : s.activeId,
    beforeDraft: s.beforeDraft === id ? null : s.beforeDraft,
  }
}

/**
 * The user picked General: whatever the state, it shows General on the assistant view, with no draft,
 * pending lookup or bare item left over, and leaves the kept view alone.
 */
export function onGeneral(): TabState {
  return { ...showing(null), override: 'assistant' }
}

/** The user chose a view (the tab row, a button, a shortcut, a way in): the kept view applies again. */
export function onViewChosen(s: TabState): TabState {
  return s.override === null ? s : { ...s, override: null }
}

/** Ids of the tabs whose turn went from in flight to done between two lists. */
export function finishedTurns(prev: AssistantTab[], next: AssistantTab[]): string[] {
  const running = new Set(prev.filter((t) => t.turn_in_flight).map((t) => t.id))
  return next.filter((t) => !t.turn_in_flight && running.has(t.id)).map((t) => t.id)
}
