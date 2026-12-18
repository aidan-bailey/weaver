import { describe, expect, it } from 'vitest'
import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import type { AssistantAgentRef, AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import type { Session } from '@/api/loomTypes'
import { initialTabState, itemKey, type TabState } from './assistantTabs'
import {
  activeAgentRow,
  afterAgentClose,
  agentFallback,
  agentFallbackDue,
  agentsAnswered,
  closeAskKept,
  dockDisplay,
  dockHalves,
  dockItemOf,
  dockLabelKeys,
  dockPrefs,
  dockRendered,
  dockWho,
  draftShown,
  followNeeded,
  keepRecordOf,
  keepToggleShown,
  parseKeep,
  serializeKeep,
  pinFoldedLabelKey,
  pinQuestion,
  pageMismatch,
  pinShown,
  refOfAgentRow,
  refOfDockItem,
  shownPullRequest,
  type DockDisplay,
  type DockHalves,
  type SavedDockPrefs,
} from './dock'

function ref(number: number, namespace = 'acme'): AssistantItemRef {
  return { namespace, project_key: 'PROJ', number }
}

function chat(id: string, r: AssistantItemRef): AssistantTab {
  return {
    id,
    kind: 'item',
    agent: { key: 'assistant', name: 'Assistant', icon: 'sparkles' },
    item: { ...r, display_id: `${r.project_key}-${r.number}`, title: `Chat ${r.number}` },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
  }
}

function agent(r: AssistantItemRef, group: MyAgentSession['session_group'], extra: Partial<MyAgentSession> = {}): MyAgentSession {
  return {
    id: `s${r.number}`,
    namespace_slug: r.namespace,
    project_key: r.project_key,
    item_number: r.number,
    item_title: `Agent ${r.number}`,
    status: 'running',
    session_group: group,
    verdict: group === 'needs_you' ? 'needs_you' : null,
    ended_at: null,
    ...extra,
  } as unknown as MyAgentSession
}

function st(over: Partial<TabState> = {}): TabState {
  return { ...initialTabState, ...over }
}

const BOTH: DockHalves = { assistant: true, agents: true }
const ASSISTANT: DockHalves = { assistant: true, agents: false }
const AGENTS: DockHalves = { assistant: false, agents: true }
const tabs = [chat('c1', ref(1))]

describe('dockHalves: who gets what', () => {
  const admin = { global_role: 'admin', total_project_count: 3 }
  const member = { global_role: 'user', portal_projects: [], total_project_count: 2 }
  const customer = { global_role: 'user', portal_projects: [{ project_key: 'A' }], total_project_count: 1 }

  it('gives an admin with the assistant on and loom on both halves', () => {
    expect(dockHalves(admin, true, true)).toEqual({ assistant: true, agents: true })
  })
  it('gives an admin with loom off the assistant alone', () => {
    expect(dockHalves(admin, true, false)).toEqual({ assistant: true, agents: false })
  })
  it('gives an admin with the assistant setting off the agents alone', () => {
    expect(dockHalves(admin, false, true)).toEqual({ assistant: false, agents: true })
  })
  it('gives a member the agents alone, whatever the assistant setting', () => {
    expect(dockHalves(member, true, true)).toEqual({ assistant: false, agents: true })
    expect(dockHalves(member, false, true)).toEqual({ assistant: false, agents: true })
  })
  it('gives a customer-only user nothing', () => {
    expect(dockHalves(customer, true, true)).toEqual({ assistant: false, agents: false })
  })
  it('gives anyone nothing with both off, and no user nothing at all', () => {
    expect(dockHalves(admin, false, false)).toEqual({ assistant: false, agents: false })
    expect(dockHalves(null, true, true)).toEqual({ assistant: false, agents: false })
  })
})

describe('draftShown: the assistant view shows a draft', () => {
  it('holds for a draft on the assistant view, by the kept view or an override', () => {
    expect(draftShown(BOTH, 'assistant', st({ draft: { item: ref(2), agent: 'assistant' } }))).toBe(true)
    expect(draftShown(BOTH, 'agent', st({ draft: { item: ref(2), agent: 'assistant' }, override: 'assistant' }))).toBe(true)
    expect(draftShown(ASSISTANT, 'agent', st({ draft: { item: ref(2), agent: 'assistant' } }))).toBe(true)
  })
  it('fails on the agent view, without the assistant, and without a draft', () => {
    expect(draftShown(BOTH, 'agent', st({ draft: { item: ref(2), agent: 'assistant' } }))).toBe(false)
    expect(draftShown(AGENTS, 'assistant', st({ draft: { item: ref(2), agent: 'assistant' } }))).toBe(false)
    expect(draftShown(BOTH, 'assistant', st({ want: ref(2) }))).toBe(false)
    expect(draftShown(BOTH, 'assistant', st({ activeId: 'c1' }))).toBe(false)
  })
})

describe('dockDisplay: which view, and what it shows', () => {
  it("shows an item on the kept view, with the loom agent's tab", () => {
    expect(dockDisplay(BOTH, 'agent', st({ activeId: 'c1' }), tabs, false)).toEqual({
      view: 'agent',
      shown: { kind: 'item', item: ref(1) },
      loomTabShown: true,
    })
    expect(dockDisplay(BOTH, 'assistant', st({ bare: ref(2) }), tabs, false).view).toBe('assistant')
  })

  it('lets an override win over the kept view: a Chats row, or a closed chat moving to its agent', () => {
    expect(dockDisplay(BOTH, 'agent', st({ activeId: 'c1', override: 'assistant' }), tabs, false).view).toBe('assistant')
    expect(dockDisplay(BOTH, 'assistant', st({ bare: ref(1), override: 'agent' }), tabs, false).view).toBe('agent')
  })

  it('shows General on the assistant view when no item is shown and the kept view or an override says so', () => {
    const general = { view: 'assistant', shown: { kind: 'general' }, loomTabShown: false }
    expect(dockDisplay(BOTH, 'assistant', st(), tabs, false)).toEqual(general)
    expect(dockDisplay(BOTH, 'agent', st({ override: 'assistant' }), tabs, false)).toEqual(general)
  })

  it('shows the agent view with no item (the fallback, or the empty text) when the kept view is the agent', () => {
    expect(dockDisplay(BOTH, 'agent', st(), tabs, false)).toEqual({ view: 'agent', shown: { kind: 'agents' }, loomTabShown: false })
  })

  it("hides the loom agent's tab on the Agents workspace, where the page shows the agent", () => {
    expect(dockDisplay(BOTH, 'assistant', st({ bare: ref(2) }), tabs, true).loomTabShown).toBe(false)
  })

  it('gives a user with agents alone the agent view whatever was saved', () => {
    expect(dockDisplay(AGENTS, 'assistant', st({ bare: ref(2), override: 'assistant' }), [], false)).toEqual({
      view: 'agent',
      shown: { kind: 'item', item: ref(2) },
      loomTabShown: false,
    })
    expect(dockDisplay(AGENTS, 'assistant', st(), [], false)).toEqual({ view: 'agent', shown: { kind: 'agents' }, loomTabShown: false })
  })

  it('gives a user with the assistant alone the assistant view whatever was saved', () => {
    expect(dockDisplay(ASSISTANT, 'agent', st({ activeId: 'c1', override: 'agent' }), tabs, false)).toEqual({
      view: 'assistant',
      shown: { kind: 'item', item: ref(1) },
      loomTabShown: false,
    })
    expect(dockDisplay(ASSISTANT, 'agent', st(), tabs, false).shown).toEqual({ kind: 'general' })
  })

  it('keeps showing a bare item whose agent has ended: the pane shows the ended session, no fallback', () => {
    // dockDisplay reads no agent rows: what shows is the state's item, agent or not.
    expect(dockDisplay(BOTH, 'agent', st({ bare: ref(5) }), [], false).shown).toEqual({ kind: 'item', item: ref(5) })
  })
})

describe('dockRendered', () => {
  it('renders an open dock with a half', () => {
    expect(dockRendered(BOTH, true, 'assistant', false)).toBe(true)
    expect(dockRendered(AGENTS, true, 'agent', false)).toBe(true)
  })
  it('renders nothing closed, or with no half', () => {
    expect(dockRendered(BOTH, false, 'assistant', false)).toBe(false)
    expect(dockRendered({ assistant: false, agents: false }, true, 'assistant', false)).toBe(false)
  })
  it('renders the assistant view on the Agents workspace, never the agent view', () => {
    expect(dockRendered(BOTH, true, 'assistant', true)).toBe(true)
    expect(dockRendered(BOTH, true, 'agent', true)).toBe(false)
    expect(dockRendered(AGENTS, true, 'agent', true)).toBe(false)
  })
})

describe('agentFallbackDue: when the agent view picks an agent itself', () => {
  const generalTab: AssistantTab = { id: 'g', kind: 'general', agent: { key: 'assistant', name: 'Assistant', icon: 'sparkles' }, turn_in_flight: false, awaiting_approval: false, last_active_at: '2026-01-01T00:00:00Z', created_at: '2026-01-01T00:00:00Z' }

  it('is due when the dock holds no item: nothing yet, or General', () => {
    expect(agentFallbackDue(initialTabState, [])).toBe(true)
    expect(agentFallbackDue({ ...initialTabState, activeId: 'g' }, [generalTab])).toBe(true)
  })

  it('waits while the active chat is not listed yet, as when a lookup answers before the first chat list', () => {
    expect(agentFallbackDue({ ...initialTabState, activeId: 'c1' }, [])).toBe(false)
    expect(agentFallbackDue({ ...initialTabState, activeId: 'c1' }, [generalTab])).toBe(false)
  })

  it('is not due while an item shows', () => {
    expect(agentFallbackDue({ ...initialTabState, bare: ref(1) }, [])).toBe(false)
    expect(agentFallbackDue({ ...initialTabState, want: ref(1) }, [])).toBe(false)
    expect(agentFallbackDue({ ...initialTabState, activeId: 'c1' }, [chat('c1', ref(1))])).toBe(false)
  })
})

describe('agentFallback', () => {
  const rows = [agent(ref(1), 'working'), agent(ref(2), 'needs_you'), agent(ref(3), 'working')]

  it('keeps the last item shown while it still has an active agent', () => {
    expect(agentFallback(ref(3), rows)).toEqual(ref(3))
  })
  it('moves past a last item whose agent ended, or that never had one', () => {
    const ended = [agent(ref(3), 'working', { ended_at: '2026-12-09T10:00:00Z' }), ...rows.slice(0, 2)]
    expect(agentFallback(ref(3), ended)).toEqual(ref(2))
    expect(agentFallback(ref(9), rows)).toEqual(ref(2))
  })
  it('takes the first agent waiting on the user, else the first agent', () => {
    expect(agentFallback(null, rows)).toEqual(ref(2))
    expect(agentFallback(null, [agent(ref(4), 'paused'), agent(ref(5), 'working')])).toEqual(ref(4))
  })
  it('is null with no active agent, and while the list has not loaded', () => {
    expect(agentFallback(null, [])).toBeNull()
    expect(agentFallback(null, [agent(ref(1), 'working', { ended_at: '2026-12-09T10:00:00Z' })])).toBeNull()
    expect(agentFallback(ref(1), undefined)).toBeNull()
  })
  it('tells the same key in two namespaces apart', () => {
    expect(agentFallback(ref(1, 'other'), [agent(ref(1), 'working')])).toEqual(ref(1))
  })
})

describe('activeAgentRow and the item conversions', () => {
  it("finds an item's active row, never an ended one", () => {
    const rows = [agent(ref(1), 'working', { ended_at: '2026-12-09T10:00:00Z' }), agent(ref(2), 'working')]
    expect(activeAgentRow(rows, ref(2))?.id).toBe('s2')
    expect(activeAgentRow(rows, ref(1))).toBeUndefined()
    expect(activeAgentRow(undefined, ref(2))).toBeUndefined()
    expect(activeAgentRow(rows, null)).toBeUndefined()
  })
  it('converts between a row, a ref and a dock item', () => {
    expect(refOfAgentRow(agent(ref(7), 'working'))).toEqual(ref(7))
    expect(dockItemOf(ref(7))).toEqual({ namespace: 'acme', projectKey: 'PROJ', itemNumber: 7 })
    expect(refOfDockItem({ namespace: 'acme', projectKey: 'PROJ', itemNumber: 7 })).toEqual(ref(7))
  })
})

describe('dockPrefs: the carry-over from the two old docks', () => {
  const nothing: SavedDockPrefs = {
    open: null,
    view: null,
    width: null,
    assistantOpen: null,
    agentsOpen: null,
    assistantWidth: null,
    agentsWidth: null,
  }

  it('is closed, on the assistant view, at the default width with nothing saved', () => {
    expect(dockPrefs(nothing)).toEqual({ open: false, view: 'assistant', width: null })
  })
  it('opens on the assistant view at its width for a user who had the assistant open', () => {
    expect(dockPrefs({ ...nothing, assistantOpen: true, assistantWidth: 600, agentsWidth: 500 })).toEqual({
      open: true,
      view: 'assistant',
      width: 600,
    })
  })
  it('opens on the agent view at its width for a user who had the Agents dock open', () => {
    expect(dockPrefs({ ...nothing, agentsOpen: true, agentsWidth: 520 })).toEqual({ open: true, view: 'agent', width: 520 })
  })
  it('lets the agent view win, with its width, when both were saved open', () => {
    expect(dockPrefs({ ...nothing, assistantOpen: true, agentsOpen: true, assistantWidth: 600, agentsWidth: 500 })).toEqual({
      open: true,
      view: 'agent',
      width: 500,
    })
  })
  it("falls back to the other dock's width when the open one has none", () => {
    expect(dockPrefs({ ...nothing, agentsOpen: true, assistantWidth: 600 }).width).toBe(600)
  })
  it("reads the dock's own keys over the old ones, each on its own", () => {
    expect(dockPrefs({ ...nothing, open: false, view: 'assistant', width: 700, agentsOpen: true, agentsWidth: 500 })).toEqual({
      open: false,
      view: 'assistant',
      width: 700,
    })
    expect(dockPrefs({ ...nothing, open: true, agentsOpen: false, assistantOpen: true, assistantWidth: 610 })).toEqual({
      open: true,
      view: 'assistant',
      width: 610,
    })
  })
  it('ignores values of the wrong type', () => {
    expect(dockPrefs({ ...nothing, open: 'yes', view: 'sideways', width: 'wide', agentsOpen: 1, assistantWidth: Number.NaN })).toEqual({
      open: false,
      view: 'assistant',
      width: null,
    })
  })
})

describe('dockLabelKeys', () => {
  it('names the dock for what the user has', () => {
    expect(dockLabelKeys(BOTH)).toEqual({
      title: 'dock.title',
      hide: 'dock.hide',
      resize: 'dock.resize',
      list: 'assistant.list.label',
      filter: 'assistant.list.filter',
    })
    expect(dockLabelKeys(ASSISTANT)).toEqual({
      title: 'assistant.title',
      hide: 'assistant.hide',
      resize: 'assistant.resize',
      list: 'assistant.list.label',
      filter: 'assistant.list.filter',
    })
    expect(dockLabelKeys(AGENTS)).toEqual({
      title: 'agentDock.title',
      hide: 'agentDock.hide',
      resize: 'agentDock.resize',
      list: 'agentDock.yourAgents',
      filter: 'dock.list.filterAgents',
    })
  })
})

/** A live session view: loom's state for the session, and the stored row's ended_at. */
function liveView(loom: Record<string, unknown> | null, ended_at: string | null = null): AgentSessionView {
  return {
    session: { id: 's1', ended_at },
    loom: loom === null ? null : { wait: { reason: '', detail: '' }, gist: '', last_message: '', asks: null, ...loom },
  } as unknown as AgentSessionView
}

function loomOf(over: Record<string, unknown>): Session {
  return { wait: { reason: '', detail: '' }, gist: '', last_message: '', asks: null, ...over } as unknown as Session
}

describe('pinShown: the pin shows while the Inbox would list the agent', () => {
  const ITEM: DockDisplay = { view: 'assistant', shown: { kind: 'item', item: ref(1) }, loomTabShown: true }
  const waiting = agent(ref(1), 'needs_you')
  const done = agent(ref(1), 'your_turn', { verdict: 'done' })

  it('shows when the row and the live view both wait on the user', () => {
    expect(pinShown(ITEM, waiting, liveView({ group: 'needs_you', verdict: 'needs_you' }))).toBe(true)
    expect(pinShown(ITEM, done, liveView({ group: 'your_turn', verdict: 'done' }))).toBe(true)
  })

  it('hides when the live view has stopped waiting, though the row still waits', () => {
    expect(pinShown(ITEM, waiting, liveView({ group: 'working', verdict: null }))).toBe(false)
  })

  it('hides when only the live view waits: the row decides until the list refetches', () => {
    expect(pinShown(ITEM, agent(ref(1), 'working'), liveView({ group: 'needs_you', verdict: 'needs_you' }))).toBe(false)
  })

  it('hides once the live view shows the session ended', () => {
    expect(pinShown(ITEM, waiting, liveView({ group: 'needs_you' }, '2026-12-09T10:00:00Z'))).toBe(false)
  })

  it('shows while the live view loads, and while loom cannot be reached', () => {
    expect(pinShown(ITEM, waiting, undefined)).toBe(true)
    expect(pinShown(ITEM, waiting, liveView(null))).toBe(true)
  })

  it('never shows for an item with no agent, though a missing view counts as waiting', () => {
    expect(pinShown(ITEM, undefined, undefined)).toBe(false)
  })

  it('hides for an ended row', () => {
    expect(pinShown(ITEM, agent(ref(1), 'needs_you', { ended_at: '2026-12-09T10:00:00Z' }), undefined)).toBe(false)
  })

  it('never shows in the agent view, on General, or where the loom agent\'s tab is hidden (the Agents workspace)', () => {
    const view = liveView({ group: 'needs_you', verdict: 'needs_you' })
    expect(pinShown({ ...ITEM, view: 'agent' }, waiting, view)).toBe(false)
    expect(pinShown({ view: 'assistant', shown: { kind: 'general' }, loomTabShown: false }, waiting, view)).toBe(false)
    expect(pinShown({ ...ITEM, loomTabShown: false }, waiting, view)).toBe(false)
  })
})

describe('pinQuestion: the folded pin\'s text', () => {
  const row = agent(ref(1), 'needs_you')

  it("is the first line of the first ask's first question", () => {
    const loom = loomOf({
      wait: { reason: 'Claude asked a question', detail: '' },
      asks: [{ id: 'a1', kind: 'question', questions: [{ question: 'Which approach?\nDetails', header: '', multi: false, options: null }] }],
    })
    expect(pinQuestion(row, loom)).toBe('Which approach?')
  })

  it("is a permission ask's summary when it has no questions", () => {
    expect(pinQuestion(row, loomOf({ asks: [{ id: 'a1', kind: 'permission', summary: 'Run make test' }] }))).toBe('Run make test')
  })

  it("falls back to the entry's reason with no asks", () => {
    expect(pinQuestion(row, loomOf({ wait: { reason: 'Claude asked a question', detail: '' } }))).toBe('Claude asked a question')
  })

  it("skips blank lines of the stored reason when loom is out of reach", () => {
    expect(pinQuestion({ ...row, wait_reason: '  \nStored reason\nmore' }, null)).toBe('Stored reason')
  })

  it('is empty with nothing to say', () => {
    expect(pinQuestion(row, null)).toBe('')
  })
})

describe('pinFoldedLabelKey', () => {
  it('names a finished agent apart from one that needs you', () => {
    expect(pinFoldedLabelKey(agent(ref(1), 'your_turn', { verdict: 'done' }))).toBe('dock.pin.foldedDone')
    expect(pinFoldedLabelKey(agent(ref(1), 'needs_you'))).toBe('dock.pin.foldedNeedsYou')
  })
})

describe('pageMismatch: the dock shows an item that is not the page\'s', () => {
  const item = (r: AssistantItemRef) => ({ kind: 'item', item: r }) as const

  it('says nothing for General or the agent view with no item, whatever the page', () => {
    expect(pageMismatch({ kind: 'general' }, ref(1), false)).toEqual({ kind: 'none' })
    expect(pageMismatch({ kind: 'agents' }, ref(1), false)).toEqual({ kind: 'none' })
  })

  it('says nothing while the shown item is the page\'s', () => {
    expect(pageMismatch(item(ref(1)), ref(1), false)).toEqual({ kind: 'none' })
  })

  it('names the page\'s item when the shown one is another', () => {
    expect(pageMismatch(item(ref(1)), ref(2), false)).toEqual({ kind: 'differs', page: ref(2) })
  })

  it('marks a page with no item as elsewhere, unless the page owns what the dock shows (the Agents workspace, or the item its own selection put there)', () => {
    expect(pageMismatch(item(ref(1)), null, false)).toEqual({ kind: 'elsewhere' })
    expect(pageMismatch(item(ref(1)), null, true)).toEqual({ kind: 'none' })
  })

  it('still names a differing page item when the page owns what the dock shows', () => {
    expect(pageMismatch(item(ref(1)), ref(2), true)).toEqual({ kind: 'differs', page: ref(2) })
  })

  it('tells the same number in another project, and the same item in another namespace, apart', () => {
    expect(pageMismatch(item(ref(1)), { ...ref(1), project_key: 'OTHR' }, false)).toEqual({ kind: 'differs', page: { ...ref(1), project_key: 'OTHR' } })
    expect(pageMismatch(item(ref(1)), ref(1, 'other'), false)).toEqual({ kind: 'differs', page: ref(1, 'other') })
  })
})

describe('shownPullRequest: the pull request the top line names', () => {
  const item = (r: AssistantItemRef) => ({ kind: 'item', item: r }) as const
  const report = (r: AssistantItemRef, pullRequest: number | null) => ({
    item: { namespace: r.namespace, projectKey: r.project_key, itemNumber: r.number },
    pullRequest,
  })

  it('is the report\'s number while the dock shows the reported item and the path names none', () => {
    expect(shownPullRequest(item(ref(1)), null, report(ref(1), 4))).toBe(4)
  })

  it('is null while the dock shows another item than the reported one', () => {
    expect(shownPullRequest(item(ref(2)), null, report(ref(1), 4))).toBeNull()
    expect(shownPullRequest(item(ref(1, 'other')), null, report(ref(1), 4))).toBeNull()
  })

  it('is null for General and the agent view with no item', () => {
    expect(shownPullRequest({ kind: 'general' }, null, report(ref(1), 4))).toBeNull()
    expect(shownPullRequest({ kind: 'agents' }, null, report(ref(1), 4))).toBeNull()
  })

  it('is null while the path names an item, even the reported one', () => {
    expect(shownPullRequest(item(ref(1)), ref(1), report(ref(1), 4))).toBeNull()
    expect(shownPullRequest(item(ref(1)), ref(2), report(ref(1), 4))).toBeNull()
  })

  it('is null with no report, and when the report names no pull request', () => {
    expect(shownPullRequest(item(ref(1)), null, null)).toBeNull()
    expect(shownPullRequest(item(ref(1)), null, report(ref(1), null))).toBeNull()
  })
})

describe('afterAgentClose: where the dock goes when a session closed here has ended', () => {
  const done = (r: AssistantItemRef, extra: Partial<MyAgentSession> = {}) =>
    agent(r, 'your_turn', { verdict: 'done', ...extra })

  it('picks an agent that needs an answer over a finished one listed before it', () => {
    const rows = [done(ref(2)), agent(ref(3), 'needs_you')]
    expect(afterAgentClose(rows, ref(1), null, BOTH)).toEqual({ to: 'agent', item: ref(3) })
  })

  it('picks the first finished agent when none needs an answer', () => {
    const rows = [agent(ref(2), 'working'), done(ref(3)), done(ref(4))]
    expect(afterAgentClose(rows, ref(1), null, AGENTS)).toEqual({ to: 'agent', item: ref(3) })
  })

  it('never picks the closed item, even while its row still looks live', () => {
    const rows = [agent(ref(1), 'needs_you'), done(ref(1, 'other'))]
    expect(afterAgentClose(rows, ref(1), null, AGENTS)).toEqual({ to: 'agent', item: ref(1, 'other') })
    expect(afterAgentClose([agent(ref(1), 'needs_you')], ref(1), null, AGENTS)).toEqual({ to: 'hide' })
  })

  it('never picks a closing row', () => {
    const rows = [agent(ref(2), 'needs_you', { close_requested_at: '2026-12-17T10:00:00Z' })]
    expect(afterAgentClose(rows, ref(1), null, AGENTS)).toEqual({ to: 'hide' })
  })

  it('goes to the page item when no agent waits and the page item is another one', () => {
    expect(afterAgentClose([agent(ref(2), 'working')], ref(1), ref(5), BOTH)).toEqual({ to: 'page' })
    expect(afterAgentClose([], ref(1), ref(5), AGENTS)).toEqual({ to: 'page' })
  })

  it('prefers a waiting agent to the page item', () => {
    expect(afterAgentClose([agent(ref(2), 'needs_you')], ref(1), ref(5), BOTH)).toEqual({ to: 'agent', item: ref(2) })
  })

  it('goes to the assistant view with both halves, and hides with agents only, when the page item is the closed one', () => {
    expect(afterAgentClose([], ref(1), ref(1), BOTH)).toEqual({ to: 'assistant' })
    expect(afterAgentClose([], ref(1), ref(1), AGENTS)).toEqual({ to: 'hide' })
  })

  it('does the same with no page item', () => {
    expect(afterAgentClose([], ref(1), null, BOTH)).toEqual({ to: 'assistant' })
    expect(afterAgentClose([], ref(1), null, AGENTS)).toEqual({ to: 'hide' })
  })

  it('treats a list that has not loaded as no agents', () => {
    expect(afterAgentClose(undefined, ref(1), null, BOTH)).toEqual({ to: 'assistant' })
    expect(afterAgentClose(undefined, ref(1), ref(2), AGENTS)).toEqual({ to: 'page' })
    expect(afterAgentClose(undefined, ref(1), null, AGENTS)).toEqual({ to: 'hide' })
  })
})

describe('closeAskKept: an ask lives while the dock shows its item on the agent view', () => {
  const key = itemKey(ref(1))
  const disp = (view: DockDisplay['view'], shown: DockDisplay['shown']): DockDisplay => ({ view, shown, loomTabShown: false })

  it('is kept on the agent view showing the item', () => {
    expect(closeAskKept(key, disp('agent', { kind: 'item', item: ref(1) }))).toBe(true)
  })

  it('is not kept on the assistant view of the same item', () => {
    expect(closeAskKept(key, disp('assistant', { kind: 'item', item: ref(1) }))).toBe(false)
  })

  it('is not kept on another item, another namespace, General or the agents fallback', () => {
    expect(closeAskKept(key, disp('agent', { kind: 'item', item: ref(2) }))).toBe(false)
    expect(closeAskKept(key, disp('agent', { kind: 'item', item: ref(1, 'other') }))).toBe(false)
    expect(closeAskKept(key, disp('assistant', { kind: 'general' }))).toBe(false)
    expect(closeAskKept(key, disp('agent', { kind: 'agents' }))).toBe(false)
  })
})

describe('agentsAnswered: a close\'s end waits for the agents list', () => {
  it('is false while the list has neither rows nor an error', () => {
    expect(agentsAnswered(undefined, null)).toBe(false)
    expect(agentsAnswered(undefined, undefined)).toBe(false)
  })

  it('is true with rows, an empty list, or an error', () => {
    expect(agentsAnswered([agent(ref(1), 'working')], null)).toBe(true)
    expect(agentsAnswered([], null)).toBe(true)
    expect(agentsAnswered(undefined, new Error('down'))).toBe(true)
  })
})

describe('dockWho: who the top line says the dock is with', () => {
  const assistantRef: AssistantAgentRef = { key: 'assistant', name: 'Assistant', icon: 'sparkles' }
  const designer: AssistantAgentRef = { key: 'designer', name: 'Designer', icon: 'palette' }
  const planner: AssistantAgentRef = { key: 'planner', name: 'Planner', icon: 'clipboard-list' }
  const onItem = (view: 'assistant' | 'agent'): DockDisplay => ({ view, shown: { kind: 'item', item: ref(1) }, loomTabShown: true })
  const agents: DockDisplay = { view: 'agent', shown: { kind: 'agents' }, loomTabShown: false }
  const general: DockDisplay = { view: 'assistant', shown: { kind: 'general' }, loomTabShown: false }

  it("names the Assistant's chat, at rest, on General", () => {
    expect(dockWho(general, chat('g1', ref(1)), null, null)).toEqual({ kind: 'chat', agent: assistantRef, state: 'idle', meaning: 'idle' })
  })

  it("names a Designer's chat with a turn in flight as working", () => {
    const c = { ...chat('c2', ref(1)), agent: designer, turn_in_flight: true }
    expect(dockWho(onItem('assistant'), c, null, null)).toEqual({ kind: 'chat', agent: designer, state: 'working', meaning: 'working' })
  })

  it("names a chat that waits on an approval as needing an answer", () => {
    const c = { ...chat('c2', ref(1)), awaiting_approval: true }
    expect(dockWho(onItem('assistant'), c, null, null)).toMatchObject({ kind: 'chat', state: 'approval', meaning: 'answer' })
  })

  it("names a draft's agent, idle, when the item has no chat with it yet", () => {
    expect(dockWho(onItem('assistant'), null, planner, null)).toEqual({ kind: 'chat', agent: planner, state: 'idle', meaning: 'idle' })
  })

  it('names the shown chat over a draft agent, which only stands in for a missing chat', () => {
    expect(dockWho(onItem('assistant'), chat('c1', ref(1)), planner, null)).toMatchObject({ kind: 'chat', agent: assistantRef })
  })

  it('says nothing on the assistant view while no chat or draft shows (a lookup in flight)', () => {
    expect(dockWho(onItem('assistant'), null, null, null)).toBeNull()
  })

  it('names the session that runs as an agent, on the agent view', () => {
    const s = agent(ref(1), 'needs_you', { agent: designer })
    expect(dockWho(onItem('agent'), null, null, s)).toEqual({ kind: 'session', agent: designer, meaning: 'answer' })
  })

  it('names a plain session with no agent', () => {
    const s = agent(ref(1), 'working', { agent: null })
    expect(dockWho(onItem('agent'), null, null, s)).toEqual({ kind: 'session', agent: null, meaning: 'working' })
  })

  it("reads the session on the agent view, not the chat the assistant view's state still holds", () => {
    const s = agent(ref(1), 'working', { agent: null })
    expect(dockWho(onItem('agent'), chat('c1', ref(1)), planner, s)).toMatchObject({ kind: 'session' })
  })

  it('says nothing on the agent view of an item with no session', () => {
    expect(dockWho(onItem('agent'), null, null, null)).toBeNull()
  })

  it('says nothing on the agents-only dock with nothing picked', () => {
    expect(dockWho(agents, null, null, null)).toBeNull()
  })
})

describe('the keep record', () => {
  const ME = 'user-1'

  it('round-trips an item with its view', () => {
    const r = { item: ref(3), view: 'agent' as const }
    expect(parseKeep(serializeKeep(r, ME), ME)).toEqual(r)
  })

  it('round-trips General', () => {
    const r = { item: null, view: 'assistant' as const }
    expect(parseKeep(serializeKeep(r, ME), ME)).toEqual(r)
  })

  it("is the user's: another user's record gives null", () => {
    expect(parseKeep(serializeKeep({ item: ref(3), view: 'agent' }, 'user-2'), ME)).toBeNull()
  })

  it('is null for a record with no user', () => {
    expect(parseKeep(JSON.stringify({ item: null, view: 'assistant' }), ME)).toBeNull()
    expect(parseKeep(JSON.stringify({ item: null, view: 'assistant', user: 7 }), ME)).toBeNull()
  })

  it('is null for no user to match', () => {
    expect(parseKeep(serializeKeep({ item: null, view: 'assistant' }, ME), '')).toBeNull()
  })

  it('is null for nothing stored', () => {
    expect(parseKeep(null, ME)).toBeNull()
  })

  it('is null for text that is not JSON', () => {
    expect(parseKeep('{nope', ME)).toBeNull()
    expect(parseKeep('', ME)).toBeNull()
  })

  it('is null for JSON that is not a record', () => {
    expect(parseKeep('null', ME)).toBeNull()
    expect(parseKeep('3', ME)).toBeNull()
    expect(parseKeep('"assistant"', ME)).toBeNull()
  })

  it('is null for a view that is neither assistant nor agent', () => {
    expect(parseKeep(JSON.stringify({ user: ME, item: null, view: 'both' }), ME)).toBeNull()
    expect(parseKeep(JSON.stringify({ user: ME, item: null }), ME)).toBeNull()
  })

  it('is null for an item missing a field or holding a wrong type', () => {
    const keep = (item: unknown) => parseKeep(JSON.stringify({ user: ME, item, view: 'assistant' }), ME)
    expect(keep({ namespace: 'acme', project_key: 'PROJ' })).toBeNull()
    expect(keep({ namespace: 'acme', number: 1 })).toBeNull()
    expect(keep({ project_key: 'PROJ', number: 1 })).toBeNull()
    expect(keep({ namespace: 'acme', project_key: 'PROJ', number: '1' })).toBeNull()
  })

  it('drops fields it does not know', () => {
    const raw = JSON.stringify({ user: ME, item: { namespace: 'acme', project_key: 'PROJ', number: 1, extra: true }, view: 'agent', more: 1 })
    expect(parseKeep(raw, ME)).toEqual({ item: ref(1), view: 'agent' })
  })
})

describe('keepRecordOf', () => {
  it('records the item shown with the view', () => {
    expect(keepRecordOf({ kind: 'item', item: ref(1) }, 'agent')).toEqual({ item: ref(1), view: 'agent' })
  })

  it('records General on the assistant view', () => {
    expect(keepRecordOf({ kind: 'general' }, 'assistant')).toEqual({ item: null, view: 'assistant' })
  })

  it('records nothing for the agent view with no item', () => {
    expect(keepRecordOf({ kind: 'agents' }, 'agent')).toBeNull()
  })
})

describe('followNeeded', () => {
  it('is false on a page with no item: the dock only stops being kept', () => {
    expect(followNeeded({ kind: 'item', item: ref(1) }, null)).toBe(false)
    expect(followNeeded({ kind: 'general' }, null)).toBe(false)
  })

  it('is false while the dock already shows the page item', () => {
    expect(followNeeded({ kind: 'item', item: ref(1) }, ref(1))).toBe(false)
  })

  it('is true for another item, General or the agents fallback on a page with an item', () => {
    expect(followNeeded({ kind: 'item', item: ref(1) }, ref(2))).toBe(true)
    expect(followNeeded({ kind: 'general' }, ref(2))).toBe(true)
    expect(followNeeded({ kind: 'agents' }, ref(2))).toBe(true)
  })
})

describe('keepToggleShown', () => {
  it('shows for an item or General, kept or not', () => {
    expect(keepToggleShown('item', false)).toBe(true)
    expect(keepToggleShown('general', false)).toBe(true)
    expect(keepToggleShown('item', true)).toBe(true)
  })

  it('hides on the agents fallback while the pin is off: there is nothing to keep', () => {
    expect(keepToggleShown('agents', false)).toBe(false)
  })

  it('shows on the agents fallback while the pin is on, so it can be turned off', () => {
    expect(keepToggleShown('agents', true)).toBe(true)
  })
})
