import type { AgentSessionPullRequest, AgentSessionView } from '@/api/agentSessions'
import type { Job, Mockup, Session } from '@/api/loomTypes'
import { documentsOfKind, sessionDocuments, type DocumentKind, type SessionDocument } from '@/utils/agentDocuments'
import { mockupOf } from '@/utils/agentMockup'
import { isClosing, isLive, liveJobCount } from '@/utils/agentSession'

/**
 * The state rules of the Agents workspace's side panel (its Mockup, Design, Plan, Changes and Jobs tabs). Pure and client-free:
 * the hook that holds the state applies these.
 */

/** PanelTab is one tab of the side panel. */
export type PanelTab = 'mockup' | DocumentKind | 'changes' | 'jobs'

/** HeldView is the last view of the shown item that the panel's rules read, with the item it belongs to. */
export interface HeldView {
  itemKey: string
  view: AgentSessionView
}

/**
 * holdView is the view the panel's rules read: the last view of the shown item that carried `loom`, or one of
 * an ended session, not the view of the moment. A view without `loom` (a blip, a read error) and a view still
 * loading change nothing, so the mockup and the counts last seen stay. Another item's held view is never kept.
 * The same view object returns `prev` itself, so a caller can compare by identity.
 */
export function holdView(prev: HeldView | null, itemKey: string | null, view: AgentSessionView | null | undefined): HeldView | null {
  if (itemKey === null) return null
  const kept = prev !== null && prev.itemKey === itemKey ? prev : null
  if (!view) return kept
  if (kept !== null && kept.view === view) return kept
  if (!view.loom && isLive(view.session)) return kept
  return { itemKey, view }
}

/** PanelFacts is what the panel's rules need to know of the held view. */
export interface PanelFacts {
  /** The live session loom reported; null when the session has ended or nothing has been held. */
  loom: Session | null
  mockup: Mockup | null
  added: number
  removed: number
  /** The session's jobs, `[]` for none or from an older loom (whose `jobs` is null). */
  jobs: Job[]
  /** How many of the jobs are still held, queued or running. */
  liveJobs: number
  /** The lowest running job's ID as loom reports it (0 when none); undefined from an older loom. */
  focus: number | undefined
  /** A close was requested and the session has not ended: nothing more may land. */
  closing: boolean
  /** The documents of the live session's flows; [] when the session has ended or nothing has been held. */
  documents: SessionDocument[]
  /** The held view's session row ID; null when nothing has been held or the item has no session row. */
  sessionId: string | null
  /** The session's pull request (its open one, else its newest); null for none. */
  pullRequest: AgentSessionPullRequest | null
}

/**
 * panelFacts reads the held view: loom's session while the session is live, its mockup, its counts (0 when loom
 * sent no `diff`), its jobs (none from an older loom), whether it is closing, and its flows' documents.
 */
export function panelFacts(held: HeldView | null): PanelFacts {
  if (!held) return { loom: null, mockup: null, added: 0, removed: 0, jobs: [], liveJobs: 0, focus: undefined, closing: false, documents: [], sessionId: null, pullRequest: null }
  const loom = isLive(held.view.session) ? held.view.loom : null
  return {
    loom,
    mockup: mockupOf(held.view),
    added: loom?.diff?.added ?? 0,
    removed: loom?.diff?.removed ?? 0,
    jobs: loom?.jobs ?? [],
    liveJobs: liveJobCount(loom),
    focus: loom?.jobs_focus,
    closing: isClosing(held.view.session),
    documents: sessionDocuments(loom),
    sessionId: held.view.session?.id ?? null,
    pullRequest: held.view.pull_request ?? null,
  }
}

/**
 * mockupAppeared: a mockup "appears" between two views of the same item, both carrying `loom`, seen while that
 * item is shown, the earlier with no mockup and the later with one. The first view of an item after the page
 * loads or the agent is switched to (`prev` null, or another item's) is not an appearance, so coming back to an
 * agent never reopens a panel that was hidden or moves a picked tab. A mockup that only changes is not one.
 */
export function mockupAppeared(prev: HeldView | null, next: HeldView | null): boolean {
  if (!prev || !next || prev.itemKey !== next.itemKey) return false
  const before = panelFacts(prev)
  const after = panelFacts(next)
  return before.loom !== null && after.loom !== null && before.mockup === null && after.mockup !== null
}

/**
 * mockupWent: the same item had a mockup in the earlier view and has none in the later one. That is also true
 * when the session ends, since an ended view has no mockup: it does not mean the agent cleared its screen.
 */
export function mockupWent(prev: HeldView | null, next: HeldView | null): boolean {
  if (!prev || !next || prev.itemKey !== next.itemKey) return false
  return panelFacts(prev).mockup !== null && panelFacts(next).mockup === null
}

/**
 * panelTabs: a live session whose view has carried `loom` has Changes and Jobs tabs, a Mockup tab while it has a
 * mockup, and a Design and a Plan tab while it has a document of that kind, in the order mockup, design, plan,
 * changes, jobs; else none.
 */
export function panelTabs(facts: PanelFacts): PanelTab[] {
  if (!facts.loom) return []
  const tabs: PanelTab[] = []
  if (facts.mockup) tabs.push('mockup')
  for (const kind of ['design', 'plan'] as const) {
    if (documentsOfKind(facts.documents, kind).length > 0) tabs.push(kind)
  }
  tabs.push('changes', 'jobs')
  return tabs
}

/** jobsButton: the header's Jobs button shows while the session has any job, finished ones included (an older loom has none). */
export function jobsButton(facts: PanelFacts): boolean {
  return facts.jobs.length > 0
}

/** PanelChoice is what the user chose for an item: whether the panel is opened or hidden (null: no choice), and the tab picked (null: none). */
export interface PanelChoice {
  open: 'opened' | 'hidden' | null
  pick: PanelTab | null
}

/** NO_CHOICE is an item the user has not touched. */
export const NO_CHOICE: PanelChoice = { open: null, pick: null }

/** selectedTab is the tab that shows: the pick while it is among the tabs; else Mockup when there is one, else Changes. No pick ever selects Jobs, so jobs pull no attention, and none selects a document tab that was not picked. */
export function selectedTab(tabs: PanelTab[], pick: PanelTab | null): PanelTab | null {
  if (tabs.length === 0) return null
  if (pick !== null && tabs.includes(pick)) return pick
  return tabs.includes('mockup') ? 'mockup' : 'changes'
}

/**
 * panelOpen: hidden keeps the panel closed whatever changes arrive, and opened keeps it open at zero counts too.
 * With no choice it is open while the session has a mockup or changed lines (either count above zero).
 */
export function panelOpen(choice: PanelChoice, facts: PanelFacts): boolean {
  if (choice.open === 'hidden') return false
  if (choice.open === 'opened') return true
  return facts.mockup !== null || facts.added > 0 || facts.removed > 0 // jobs never open the panel
}

/** afterMockupAppeared: a mockup that appears takes the tab by clearing the pick, and clears hidden back to no choice so the panel opens. */
export function afterMockupAppeared(choice: PanelChoice): PanelChoice {
  return { open: choice.open === 'hidden' ? null : choice.open, pick: null }
}

/**
 * effectiveChoice is the choice the rules read in a render: the stored one, or what an appearing mockup makes of it
 * (`prev` is the held view, `next` the view of this render). Reading it in the render that brings the mockup shows
 * the Mockup tab at once; the hook then stores the same value.
 */
export function effectiveChoice(prev: HeldView | null, next: HeldView | null, choice: PanelChoice): PanelChoice {
  return mockupAppeared(prev, next) ? afterMockupAppeared(choice) : choice
}

/** How the workspace lays the panel out: none, beside the chat, widened over it, or behind the header's buttons. */
export type PanelForm = 'none' | 'beside' | 'widened' | 'buttons'

/** panelForm: without a panel it is 'none'; then a widened one is 'widened'; else 'beside' when open from xl, and 'buttons' otherwise. */
export function panelForm(hasPanel: boolean, open: boolean, xl: boolean, widened: boolean): PanelForm {
  if (!hasPanel) return 'none'
  if (widened) return 'widened'
  return xl && open ? 'beside' : 'buttons'
}

/**
 * keepWidened is the item the panel stays widened for. It keeps the item only while that item is the one shown
 * and still has a panel, so a widened panel does not carry over to another item's session or outlive its tabs.
 */
export function keepWidened(widenedFor: string | null, itemKey: string | null, hasPanel: boolean): string | null {
  return widenedFor !== null && widenedFor === itemKey && hasPanel ? widenedFor : null
}
