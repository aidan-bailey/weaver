import type { AgentSession, AgentSessionView, MyAgentSession, NeedsYouSession } from '@/api/agentSessions'
import type { AssistantAgentRef, AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import type { PageItemReport } from '@/contexts/dockContext'
import type { Session } from '@/api/loomTypes'
import { dockAvailable, type DockItem } from '@/utils/agentDock'
import { agentBadge } from '@/utils/agentSession'
import { chatMeaning, chatState, sessionMeaning, type AgentMeaning, type ChatState } from '@/utils/agentStatus'
import { itemKey, shownRef, type DockView, type TabState } from '@/utils/assistantTabs'
import { entryReason, isWaitingOnUser, stillWaiting, waitKind } from '@/utils/needsYou'
import { isSystemAdmin, type NavUser } from '@/utils/sidebarNav'

// The one dock's rules (design: docs/superpowers/specs/2026-12-09-assistant-and-agents-dock-design.md,
// "The dock", "The item view" and "Which item the dock shows"), pure so Vitest can run them without
// a DOM. Keep this module free of `@/api/client`: type imports only from `@/api/*`.

/** The preference keys holding the dock's open state, its view and its width ("The dock"). */
export const DOCK_OPEN_PREF = 'dock_open'
export const DOCK_VIEW_PREF = 'dock_view'
export const DOCK_WIDTH_PREF = 'dock_width'
/** Whether the pin is folded: one preference for every item ("Folding the pin"). */
export const DOCK_PIN_FOLDED_PREF = 'dock_pin_folded'
/** The two old docks' keys, read until the dock saves its own ("Carry-over from today's keys"). */
export const ASSISTANT_OPEN_PREF = 'assistant_open'
export const ASSISTANT_WIDTH_PREF = 'assistant_width'
export const AGENT_DOCK_OPEN_PREF = 'agent_dock_open'
export const AGENT_DOCK_WIDTH_PREF = 'agent_dock_width'

/** What the user has of the dock: the assistant (system admins, while it is available) and their agents (loom on, not customer-only). */
export interface DockHalves {
  assistant: boolean
  agents: boolean
}

/** dockHalves: the table of what each user gets ("The dock"). */
export function dockHalves(user: NavUser | null | undefined, assistantAvailable: boolean, loomEnabled: boolean): DockHalves {
  return { assistant: isSystemAdmin(user) && assistantAvailable, agents: dockAvailable(loomEnabled, user) }
}

/** What the dock shows: General, an item, or the agent view with no item (its fallback, or the empty text). */
export type DockShown = { kind: 'general' } | { kind: 'item'; item: AssistantItemRef } | { kind: 'agents' }

export interface DockDisplay {
  view: DockView
  shown: DockShown
  /** The loom agent's tab shows: the user has both halves, the dock shows an item, and the page isn't the Agents workspace. */
  loomTabShown: boolean
}

/**
 * dockDisplay: which view shows and what it shows ("Which view shows"). A user with one half sees
 * that half. With both, an item shows on the state's override, else the kept view; with no item,
 * the assistant view shows General and the agent view its fallback.
 */
export function dockDisplay(halves: DockHalves, kept: DockView, s: TabState, tabs: AssistantTab[], onWorkspace: boolean): DockDisplay {
  const item = shownRef(s, tabs)
  if (!halves.assistant) return { view: 'agent', shown: item ? { kind: 'item', item } : { kind: 'agents' }, loomTabShown: false }
  if (!halves.agents) return { view: 'assistant', shown: item ? { kind: 'item', item } : { kind: 'general' }, loomTabShown: false }
  const view = s.override ?? kept
  if (item) return { view, shown: { kind: 'item', item }, loomTabShown: !onWorkspace }
  return view === 'assistant'
    ? { view, shown: { kind: 'general' }, loomTabShown: false }
    : { view, shown: { kind: 'agents' }, loomTabShown: false }
}

/**
 * draftShown: the assistant view shows a draft, an item with no chat yet. A run can make the item's
 * chat at any time, so the dock polls the chat list while this holds. A draft is the item shown
 * whatever the list holds, so the view is read without it.
 */
export function draftShown(halves: DockHalves, kept: DockView, s: TabState): boolean {
  return !!s.draft && halves.assistant && dockDisplay(halves, kept, s, [], false).view === 'assistant'
}

/**
 * agentFallbackDue: the agent view picks an agent itself only while the dock holds no item: nothing
 * yet, or General. An active chat the list does not hold yet (a lookup that answered before the first
 * chat list arrived) is an item still to come, so the view waits for the list rather than jump to
 * another agent.
 */
export function agentFallbackDue(s: TabState, tabs: AssistantTab[]): boolean {
  if (shownRef(s, tabs)) return false
  return s.activeId === null || tabs.some((t) => t.id === s.activeId)
}

/** dockRendered: the dock shows when open, with a half, and never its agent view on the Agents workspace, which shows the agent itself. */
export function dockRendered(halves: DockHalves, open: boolean, view: DockView, onWorkspace: boolean): boolean {
  return open && (halves.assistant || halves.agents) && !(onWorkspace && view === 'agent')
}

/** refOfAgentRow: the item an agent row belongs to. */
export function refOfAgentRow(row: Pick<MyAgentSession, 'namespace_slug' | 'project_key' | 'item_number'>): AssistantItemRef {
  return { namespace: row.namespace_slug, project_key: row.project_key, number: row.item_number }
}

/** dockItemOf: the agent pane's shape of an item. */
export function dockItemOf(ref: AssistantItemRef): DockItem {
  return { namespace: ref.namespace, projectKey: ref.project_key, itemNumber: ref.number }
}

/** refOfDockItem: the dock state's shape of an item. */
export function refOfDockItem(item: DockItem): AssistantItemRef {
  return { namespace: item.namespace, project_key: item.projectKey, number: item.itemNumber }
}

/** activeAgentRow: the item's row in the agents list while its agent is active. */
export function activeAgentRow(rows: MyAgentSession[] | undefined, ref: AssistantItemRef | null): MyAgentSession | undefined {
  if (!ref) return undefined
  const key = itemKey(ref)
  return rows?.find((r) => !r.ended_at && itemKey(refOfAgentRow(r)) === key)
}

/**
 * agentFallback: the item the agent view shows with none chosen ("The agent button where there's no
 * agent view to show"): the last item shown while it still has an active agent, else the first agent
 * waiting on the user, else the first agent; null with none, or before the list loads.
 */
export function agentFallback(last: AssistantItemRef | null, rows: MyAgentSession[] | undefined): AssistantItemRef | null {
  if (!rows) return null
  if (activeAgentRow(rows, last)) return last
  const active = rows.filter((r) => !r.ended_at)
  const pick = active.find((r) => isWaitingOnUser(r)) ?? active[0]
  return pick ? refOfAgentRow(pick) : null
}

/** Where the dock goes when a session closed from it has ended ("The dock moves on after a close the user asked for"). */
export type AfterClose = { to: 'agent'; item: AssistantItemRef } | { to: 'page' } | { to: 'assistant' } | { to: 'hide' }

/**
 * afterAgentClose: where the dock goes once the session of `closed` has ended: the first of the user's
 * agents that needs an answer, else the first that finished and awaits review (the closed item never,
 * even while its row still looks live; another item's closing row waits on nobody, by `waitKind`, unless its close waits on a question), else the page's
 * item when it is another than the closed one, else the assistant view with that half, else the dock hides.
 */
export function afterAgentClose(
  rows: MyAgentSession[] | undefined,
  closed: AssistantItemRef,
  pageItem: AssistantItemRef | null,
  halves: DockHalves,
): AfterClose {
  const closedKey = itemKey(closed)
  const others = (rows ?? []).filter((r) => itemKey(refOfAgentRow(r)) !== closedKey)
  const pick = others.find((r) => waitKind(r) === 'answer') ?? others.find((r) => waitKind(r) === 'review')
  if (pick) return { to: 'agent', item: refOfAgentRow(pick) }
  if (pageItem && itemKey(pageItem) !== closedKey) return { to: 'page' }
  return halves.assistant ? { to: 'assistant' } : { to: 'hide' }
}

/**
 * agentsAnswered: the user's agents list has answered, with rows or an error. A close's end is acted on only
 * then: `afterAgentClose` picks the next agent from the list, and a dock just shown has not loaded it yet,
 * where "no rows" would read as "no agents waiting".
 */
export function agentsAnswered(rows: MyAgentSession[] | undefined, error: unknown): boolean {
  return rows !== undefined || !!error
}

/** closeAskKept: a close asked here stays remembered only while the dock shows its item (by key) on the agent view. */
export function closeAskKept(askKey: string, display: DockDisplay): boolean {
  return display.view === 'agent' && display.shown.kind === 'item' && itemKey(display.shown.item) === askKey
}

/** The saved values the dock reads, as the preference store holds them (any JSON). */
export interface SavedDockPrefs {
  open: unknown
  view: unknown
  width: unknown
  assistantOpen: unknown
  agentsOpen: unknown
  assistantWidth: unknown
  agentsWidth: unknown
}

export interface DockPrefs {
  open: boolean
  view: DockView
  /** Null: the default width. */
  width: number | null
}

function widthOf(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

/**
 * dockPrefs: the dock's open state, view and width, each read from the dock's own key, else carried
 * over from the two old docks' keys: open if either was, on the view of the one that was open (the
 * agent view when both were, as the old load rule picked the Agents dock), at that one's width.
 */
export function dockPrefs(saved: SavedDockPrefs): DockPrefs {
  const agentsOpen = saved.agentsOpen === true
  const view: DockView =
    saved.view === 'assistant' || saved.view === 'agent' ? saved.view : agentsOpen ? 'agent' : 'assistant'
  const open = typeof saved.open === 'boolean' ? saved.open : agentsOpen || saved.assistantOpen === true
  const [mine, other] = view === 'agent' ? [saved.agentsWidth, saved.assistantWidth] : [saved.assistantWidth, saved.agentsWidth]
  return { open, view, width: widthOf(saved.width) ?? widthOf(mine) ?? widthOf(other) }
}

/** The i18n keys naming the dock and its list, for what the user has. */
export interface DockLabelKeys {
  title: string
  hide: string
  resize: string
  list: string
  filter: string
}

/** dockLabelKeys: a user with one half keeps that dock's names; one with both gets the one dock's. */
export function dockLabelKeys(halves: DockHalves): DockLabelKeys {
  if (!halves.assistant) {
    return { title: 'agentDock.title', hide: 'agentDock.hide', resize: 'agentDock.resize', list: 'agentDock.yourAgents', filter: 'dock.list.filterAgents' }
  }
  const list = { list: 'assistant.list.label', filter: 'assistant.list.filter' }
  if (!halves.agents) return { title: 'assistant.title', hide: 'assistant.hide', resize: 'assistant.resize', ...list }
  return { title: 'dock.title', hide: 'dock.hide', resize: 'dock.resize', ...list }
}

/**
 * pinShown: the assistant view pins the item's agent's question while the Inbox would list the agent
 * ("The pin"): where the loom agent's tab shows (both halves, an item, not the Agents workspace),
 * the agent's row waits on the user, and its live view hasn't stopped waiting. The row is needed as
 * well, since stillWaiting counts a missing view as waiting.
 */
export function pinShown(display: DockDisplay, row: MyAgentSession | undefined, view: AgentSessionView | null | undefined): boolean {
  return display.view === 'assistant' && display.loomTabShown && !!row && isWaitingOnUser(row) && stillWaiting(view)
}

/**
 * pinQuestion: what a folded pin says after its label ("Folding the pin"): the first line of the first
 * ask's first question, else of a permission ask's summary, else of the entry's reason; '' with none.
 */
export function pinQuestion(row: NeedsYouSession, loom: Session | null): string {
  const ask = loom?.asks?.[0]
  const text = ask?.questions?.[0]?.question || ask?.summary || entryReason(row, loom)
  return text.split('\n').map((line) => line.trim()).find((line) => line !== '') ?? ''
}

/** pinFoldedLabelKey: the folded pin's label, which tells a finished agent from one that needs you. */
export function pinFoldedLabelKey(session: AgentSession): 'dock.pin.foldedDone' | 'dock.pin.foldedNeedsYou' {
  return agentBadge(session) === 'done' ? 'dock.pin.foldedDone' : 'dock.pin.foldedNeedsYou'
}

/**
 * What the dock says about the page: nothing, that it shows another item than the page's (`page`),
 * or that the page has no item at all.
 */
export type PageMismatch = { kind: 'none' } | { kind: 'differs'; page: AssistantItemRef } | { kind: 'elsewhere' }

/**
 * pageMismatch: the dock follows the page's item, but a pick in its list can show another. Only an
 * item shown can disagree with the page (General and the agent view with no item are not "of" any page).
 * With no page item the dock is elsewhere, unless the page owns what the dock shows (`pageOwnsShown`):
 * the Agents workspace, where the shown item is the page's subject by design, or a page whose own
 * selection (the graph's) put the item there. A page item that differs from the shown item is named
 * whether or not the page owns what is shown.
 */
export function pageMismatch(shown: DockShown, pageItem: AssistantItemRef | null, pageOwnsShown: boolean): PageMismatch {
  if (shown.kind !== 'item') return { kind: 'none' }
  if (!pageItem) return pageOwnsShown ? { kind: 'none' } : { kind: 'elsewhere' }
  return itemKey(shown.item) === itemKey(pageItem) ? { kind: 'none' } : { kind: 'differs', page: pageItem }
}

/**
 * shownPullRequest: the pull request the top line names: the report's, while the path names no item
 * (`pathItem`) and the dock shows the reported item. Any other item shown, or an item page, is not the
 * pull request's page.
 */
export function shownPullRequest(shown: DockShown, pathItem: AssistantItemRef | null, report: PageItemReport | null): number | null {
  if (!report || report.pullRequest === null || pathItem !== null || shown.kind !== 'item') return null
  return itemKey(shown.item) === itemKey(refOfDockItem(report.item)) ? report.pullRequest : null
}

/** Who the dock's top line says the dock is with, and what they are doing; null when the view shows neither a chat nor a session. */
export type DockWho =
  | { kind: 'chat'; agent: AssistantAgentRef; state: ChatState; meaning: AgentMeaning }
  | { kind: 'session'; agent: AssistantAgentRef | null; meaning: AgentMeaning }
  | null

/**
 * dockWho: on the assistant view, the shown chat, or for a draft with no chat yet the draft's agent
 * at rest; on the agent view, the shown item's active session, with its agent when it runs as one.
 * Null when the view has neither: a lookup still in flight, the agents-only dock with nothing
 * picked, the agent view of an item with no session.
 */
export function dockWho(
  display: DockDisplay,
  chat: AssistantTab | null,
  draftAgent: AssistantAgentRef | null,
  session: AgentSession | null,
): DockWho {
  if (display.view === 'agent') return session ? { kind: 'session', agent: session.agent ?? null, meaning: sessionMeaning(session) } : null
  if (chat) return { kind: 'chat', agent: chat.agent, state: chatState(chat), meaning: chatMeaning(chat) }
  return draftAgent ? { kind: 'chat', agent: draftAgent, state: 'idle', meaning: 'idle' } : null
}

/** The sessionStorage key holding the kept chat for the browser tab ("Keep this chat"); removed when the pin turns off. */
export const DOCK_KEEP_KEY = 'weaver.dock.keep'

/** The chat the pin keeps: an item (null is General) and the view it showed. */
export interface KeepRecord {
  item: AssistantItemRef | null
  view: DockView
}

/** serializeKeep: the record as sessionStorage holds it, with the id of the user who kept the chat: a tab outlives a sign-out, and the next user must not inherit it. */
export function serializeKeep(r: KeepRecord, userId: string): string {
  return JSON.stringify({
    user: userId,
    item: r.item ? { namespace: r.item.namespace, project_key: r.item.project_key, number: r.item.number } : null,
    view: r.view,
  })
}

/** parseKeep: the stored record of `userId`; null for nothing stored, another user's record or one with no user, and anything malformed (not JSON, an unknown view, an item missing a field). */
export function parseKeep(raw: string | null, userId: string): KeepRecord | null {
  if (raw === null || userId === '') return null
  let v: unknown
  try {
    v = JSON.parse(raw)
  } catch {
    return null
  }
  if (typeof v !== 'object' || v === null) return null
  const { user, item, view } = v as { user?: unknown; item?: unknown; view?: unknown }
  if (user !== userId) return null
  if (view !== 'assistant' && view !== 'agent') return null
  if (item === null) return { item: null, view }
  if (typeof item !== 'object' || item === undefined) return null
  const { namespace, project_key, number } = item as { namespace?: unknown; project_key?: unknown; number?: unknown }
  if (typeof namespace !== 'string' || typeof project_key !== 'string' || typeof number !== 'number' || !Number.isFinite(number)) return null
  return { item: { namespace, project_key, number }, view }
}

/** keepRecordOf: what the pin keeps while the dock shows `shown` on `view`; null for the agent view with no item, which has nothing to keep. */
export function keepRecordOf(shown: DockShown, view: DockView): KeepRecord | null {
  if (shown.kind === 'item') return { item: shown.item, view }
  if (shown.kind === 'general') return { item: null, view: 'assistant' }
  return null
}

/**
 * followNeeded: turning the pin off shows the page's item, as "Show this page's chat" does, unless the
 * page has none (the pin only goes off) or the dock already shows it (nothing to move, and the step would
 * re-ask for a chat the user may have left on another tab).
 */
export function followNeeded(shown: DockShown, pageItem: AssistantItemRef | null): boolean {
  if (!pageItem) return false
  return shown.kind !== 'item' || itemKey(shown.item) !== itemKey(pageItem)
}

/**
 * keepToggleShown: the pin's toggle draws for an item or General, and for any view while the pin is on: a pin on
 * the agents fallback (General kept, then the agent view with no agents) must still be able to turn itself off.
 */
export function keepToggleShown(kind: DockShown['kind'], keep: boolean): boolean {
  return keep || kind !== 'agents'
}
