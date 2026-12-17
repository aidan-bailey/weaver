import { describe, expect, it } from 'vitest'
import type { AssistantAgentRef, AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import {
  chatKey,
  findChat,
  finishedTurns,
  initialTabState,
  itemKey,
  onChooseChat,
  onClose,
  onDraftCreated,
  onLookup,
  onAsk,
  onGeneral,
  onLookupFailed,
  onPick,
  onReturn,
  onRouteChange,
  onSelect,
  onTabsListed,
  onViewChosen,
  routeItem,
  shownConversation,
  shownRef,
  showChatPlan,
  stillWanted,
  type TabState,
} from './assistantTabs'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

const refA: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 1 }
const refB: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 2 }

function agentRef(key: string): AssistantAgentRef {
  return key === 'assistant' ? ASSISTANT_AGENT : { key, name: `Agent ${key}`, icon: 'search' }
}

/** A draft of `item` for the agent with key `agent` (the Assistant by default). */
function draftFor(item: AssistantItemRef, agent = 'assistant'): { item: AssistantItemRef; agent: string } {
  return { item, agent }
}

/** Closing with no next chat and no active agent: the dock falls back to General. */
const CLOSE = { next: null, agentItem: null } as const

function general(extra: Partial<AssistantTab> = {}): AssistantTab {
  return { id: 'g', kind: 'general', agent: ASSISTANT_AGENT, turn_in_flight: false, awaiting_approval: false, last_active_at: '2026-01-01T00:00:00Z', created_at: '2026-01-01T00:00:00Z', ...extra }
}

function itemTab(id: string, ref: AssistantItemRef, extra: Partial<AssistantTab> = {}): AssistantTab {
  return {
    id,
    kind: 'item',
    agent: ASSISTANT_AGENT,
    item: { ...ref, display_id: `${ref.project_key}-${ref.number}`, title: `Title ${ref.number}` },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
    ...extra,
  }
}

const tabA = itemTab('a', refA)
const readerA = itemTab('ra', refA, { agent: agentRef('reader') })
const tabB = itemTab('b', refB)

/** A visit on the assistant view, as today's panel had it: the route asks for the item's chat. */
const VISIT = { ask: true, view: 'assistant' } as const
/** A pick that asks for the item's chat (the assistant view), with no view override. */
const PICK = { ask: true, override: null } as const

/** A state with every field at its initial value but those given. */
function st(over: Partial<TabState> = {}): TabState {
  return { ...initialTabState, ...over }
}

describe('assistant tab state', () => {
  it('visiting an item with an open tab activates it', () => {
    const step = onRouteChange(st({ draft: draftFor(refB) }), refA, 'a', VISIT)
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(st({ activeId: 'a' }))
  })

  it('visiting an item without a tab asks for its chat and keeps the active tab underneath', () => {
    const step = onRouteChange(st({ activeId: 'b' }), refA, null, VISIT)
    expect(step.lookup).toEqual(refA)
    expect(step.state).toEqual(st({ activeId: 'b', want: refA, wantFrom: 'route' }))
  })

  it("visiting another item drops a visit's draft back to the tab before it", () => {
    const step = onRouteChange(st({ activeId: 'b', draft: draftFor(refA), beforeDraft: 'b' }), refB, null, VISIT)
    expect(step.lookup).toEqual(refB)
    expect(step.state).toEqual(st({ activeId: 'b', want: refB }))
  })

  it("visiting another item drops a pick's draft too: the page's item shows", () => {
    const step = onRouteChange(st({ activeId: 'g', draft: draftFor(refA), draftFrom: 'pick' }), refB, null, VISIT)
    expect(step.lookup).toEqual(refB)
    expect(step.state).toEqual(st({ activeId: 'g', want: refB }))
  })

  it('a lookup that finds a chat activates it', () => {
    const s = onLookup(st({ want: refA }), refA, tabA)
    expect(s).toEqual(st({ activeId: 'a' }))
  })

  it("a visit's lookup that finds nothing shows a draft and remembers the previous tab", () => {
    const s = onLookup(st({ activeId: 'b', want: refA }), refA, null)
    expect(s).toEqual(st({ activeId: 'b', draft: draftFor(refA), draftFrom: 'route', beforeDraft: 'b' }))
  })

  it("a pick's lookup that finds nothing shows a draft marked as picked", () => {
    const s = onLookup(st({ activeId: 'b', want: refA, wantFrom: 'pick' }), refA, null)
    expect(s).toEqual(st({ activeId: 'b', draft: draftFor(refA), draftFrom: 'pick' }))
  })

  it('an answer for an item the panel no longer wants is dropped', () => {
    const s = st({ activeId: 'b', want: refB })
    expect(onLookup(s, refA, null)).toBe(s)
    expect(onLookup(s, refA, tabA)).toBe(s)
    const none = st({ activeId: 'b' })
    expect(onLookup(none, refA, tabA)).toBe(none)
  })

  it('a failed lookup stops waiting and shows what was shown before', () => {
    expect(onLookupFailed(st({ activeId: 'b', want: refA }), refA, 'assistant')).toEqual(st({ activeId: 'b' }))
    const other = st({ activeId: 'b', want: refB })
    expect(onLookupFailed(other, refA, 'assistant')).toBe(other)
  })

  it('a failed lookup on the agent view keeps its item, bare, so the view never falls back to another agent', () => {
    // A fresh load's route lookup has nothing before it to go back to.
    expect(onLookupFailed(st({ want: refA }), refA, 'agent')).toEqual(st({ bare: refA }))
    expect(onLookupFailed(st({ activeId: 'b', want: refA, override: 'agent' }), refA, 'agent')).toEqual(st({ bare: refA, override: 'agent' }))
    const other = st({ want: refB })
    expect(onLookupFailed(other, refA, 'agent')).toBe(other)
  })

  it("leaving the item of a visit's draft removes it and returns to the previous tab", () => {
    const step = onRouteChange(st({ activeId: 'b', draft: draftFor(refA), beforeDraft: 'b' }), null, null, VISIT)
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(st({ activeId: 'b' }))
    const fromGeneral = onRouteChange(st({ draft: draftFor(refA) }), null, null, VISIT)
    expect(fromGeneral.state).toEqual(initialTabState)
  })

  it("leaving item pages keeps a pick's draft", () => {
    const s = st({ activeId: 'b', draft: draftFor(refA), draftFrom: 'pick' })
    expect(onRouteChange(s, null, null, VISIT)).toEqual({ state: s, lookup: null })
  })

  it("leaving item pages drops a visit's pending lookup but keeps a pick's", () => {
    expect(onRouteChange(st({ activeId: 'b', want: refA }), null, null, VISIT).state).toEqual(st({ activeId: 'b' }))
    const picked = st({ activeId: 'b', want: refA, wantFrom: 'pick' })
    expect(onRouteChange(picked, null, null, VISIT).state).toBe(picked)
  })

  it('navigating to a non-item page keeps the active item tab', () => {
    const s = st({ activeId: 'a' })
    const step = onRouteChange(s, null, null, VISIT)
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(s)
  })

  it("a draft's first send swaps in the real tab", () => {
    expect(onDraftCreated(st({ activeId: 'b', draft: draftFor(refA), beforeDraft: 'b' }), tabA)).toEqual(st({ activeId: 'a' }))
  })

  it("a draft's first send leaves the dock where it is once the user has moved on", () => {
    const readerTab = itemTab('ra', refA, { agent: agentRef('reader') })
    const drafting = st({ draft: draftFor(refA, 'reader'), beforeDraft: 'b', activeId: 'b' })
    // The draft still shows: the real tab is swapped in, as ever.
    expect(onDraftCreated(drafting, readerTab)).toEqual(st({ activeId: 'ra' }))
    // On another chat, on General, or on another agent's draft (or another item's): unchanged.
    const onChat = st({ activeId: 'b' })
    expect(onDraftCreated(onChat, readerTab)).toBe(onChat)
    const general = st({ activeId: null, override: 'assistant' })
    expect(onDraftCreated(general, readerTab)).toBe(general)
    const otherAgent = st({ draft: draftFor(refA, 'editor'), beforeDraft: 'b', activeId: 'b' })
    expect(onDraftCreated(otherAgent, readerTab)).toBe(otherAgent)
    const otherItem = st({ draft: draftFor(refB, 'reader'), beforeDraft: 'b', activeId: 'b' })
    expect(onDraftCreated(otherItem, readerTab)).toBe(otherItem)
  })

  it('closing the shown chat of an item with no agent returns to General, on the assistant view', () => {
    const s = st({ activeId: 'a' })
    expect(onClose(s, 'a', CLOSE)).toEqual(st({ override: 'assistant' }))
    expect(onClose(s, 'other', CLOSE)).toEqual(s)
  })

  it("closing the shown chat of an item with an agent shows its agent view, without asking for the chat", () => {
    expect(onClose(st({ activeId: 'a' }), 'a', { next: null, agentItem: refA })).toEqual(st({ bare: refA, override: 'agent' }))
  })

  it('closing a chat that is not the one shown changes only what lies underneath', () => {
    expect(onClose(st({ activeId: 'a', draft: draftFor(refB), beforeDraft: 'a' }), 'a', { next: null, agentItem: refA })).toEqual(st({ draft: draftFor(refB) }))
    expect(onClose(st({ bare: refB, activeId: 'a' }), 'a', CLOSE)).toEqual(st({ bare: refB }))
  })

  it('closing the tab of the current item keeps it closed until the route changes', () => {
    const closed = onClose(st({ activeId: 'a' }), 'a', CLOSE)
    // Only a fresh route change for the item asks for a lookup again.
    expect(onRouteChange(closed, refA, null, VISIT).lookup).toEqual(refA)
  })

  it('onGeneral shows General on the assistant view, with nothing pending or bare', () => {
    expect(onGeneral()).toEqual(st({ override: 'assistant' }))
  })

  it('a lookup, its failure and a draft\'s first send keep the view override', () => {
    expect(onLookup(st({ want: refA, override: 'assistant' }), refA, tabA)).toEqual(st({ activeId: 'a', override: 'assistant' }))
    expect(onLookup(st({ want: refA, wantFrom: 'pick', override: 'assistant' }), refA, null)).toEqual(
      st({ draft: draftFor(refA), draftFrom: 'pick', override: 'assistant' }),
    )
    expect(onLookupFailed(st({ want: refA, override: 'assistant' }), refA, 'assistant')).toEqual(st({ override: 'assistant' }))
    expect(onDraftCreated(st({ draft: draftFor(refA), override: 'assistant' }), tabA)).toEqual(st({ activeId: 'a', override: 'assistant' }))
  })
})

describe('chats by item and agent', () => {
  it('chatKey tells two agents\' chats on one item apart', () => {
    expect(chatKey(refA, 'assistant')).not.toBe(chatKey(refA, 'reader'))
    expect(chatKey(refA, 'assistant')).not.toBe(chatKey(refB, 'assistant'))
    const tabs = [general(), tabA, readerA]
    expect(findChat(tabs, refA, 'assistant')).toBe(tabA)
    expect(findChat(tabs, refA, 'reader')).toBe(readerA)
    expect(findChat(tabs, refB, 'reader')).toBeUndefined()
    expect(findChat(tabs, refA, 'other')).toBeUndefined()
  })

  it('onRouteChange shows the chat it is given', () => {
    expect(onRouteChange(st({ activeId: 'b' }), refA, 'ra', VISIT)).toEqual({ state: st({ activeId: 'ra' }), lookup: null })
    expect(onRouteChange(st({ bare: refB, override: 'agent' }), refA, 'ra', VISIT).state).toEqual(st({ activeId: 'ra' }))
  })

  it('onRouteChange with no chat and ask looks the item up', () => {
    expect(onRouteChange(st({ activeId: 'b' }), refA, null, VISIT)).toEqual({
      state: st({ activeId: 'b', want: refA, wantFrom: 'route' }),
      lookup: refA,
    })
  })

  it('onAsk with a chat shows it, keeping the override', () => {
    expect(onAsk(st({ bare: refA, override: 'agent' }), 'ra')).toEqual({ state: st({ activeId: 'ra', override: 'agent' }), lookup: null })
  })

  it('onChooseChat with an open chat shows it and clears the override', () => {
    expect(onChooseChat(st({ activeId: 'a', override: 'agent' }), refA, 'reader', 'ra')).toEqual({ state: st({ activeId: 'ra' }), lookup: null })
    const withDraft = st({ activeId: 'a', draft: draftFor(refA, 'reader'), draftFrom: 'pick' })
    expect(onChooseChat(withDraft, refA, 'assistant', 'a')).toEqual({ state: st({ activeId: 'a' }), lookup: null })
  })

  it('onChooseChat for the Assistant with no chat asks for it', () => {
    const step = onChooseChat(st({ activeId: 'b', override: 'agent' }), refA, 'assistant', null)
    expect(step.lookup).toEqual(refA)
    expect(step.state).toEqual(st({ activeId: 'b', want: refA, wantFrom: 'pick' }))
    const again = onChooseChat(step.state, refA, 'assistant', null)
    expect(again.lookup).toBeNull()
    expect(again.state).toEqual(step.state)
  })

  it("onChooseChat for the Assistant while its draft of the item shows only clears the override", () => {
    const shown = st({ activeId: 'a', draft: draftFor(refA), draftFrom: 'pick' })
    const step = onChooseChat(shown, refA, 'assistant', null)
    expect(step).toEqual({ state: shown, lookup: null })
    expect(step.state).toBe(shown)
    const overridden = onChooseChat({ ...shown, override: 'agent' }, refA, 'assistant', null)
    expect(overridden).toEqual({ state: shown, lookup: null })
    expect(onChooseChat(shown, refB, 'assistant', null).lookup).toEqual(refB)
  })

  it('onChooseChat for another agent with no chat shows its draft', () => {
    const step = onChooseChat(st({ activeId: 'a', override: 'assistant' }), refA, 'reader', null)
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(st({ activeId: 'a', draft: draftFor(refA, 'reader'), draftFrom: 'pick' }))
  })

  it("onChooseChat's draft replaces a visit's draft, returning to the tab before it", () => {
    const visit = st({ activeId: 'x', draft: draftFor(refA), draftFrom: 'route', beforeDraft: 'g' })
    expect(onChooseChat(visit, refA, 'reader', null).state).toEqual(st({ activeId: 'g', draft: draftFor(refA, 'reader'), draftFrom: 'pick' }))
  })

  it('onChooseChat for the draft already shown only clears the override', () => {
    const shown = st({ activeId: 'a', draft: draftFor(refA, 'reader'), draftFrom: 'pick' })
    const step = onChooseChat(shown, refA, 'reader', null)
    expect(step).toEqual({ state: shown, lookup: null })
    expect(step.state).toBe(shown)
    expect(onChooseChat({ ...shown, override: 'agent' }, refA, 'reader', null).state).toEqual(shown)
  })

  it('a lookup that answers after a + pick is dropped', () => {
    const wanted = onChooseChat(st({ activeId: 'a' }), refA, 'assistant', null).state
    const drafted = onChooseChat(wanted, refA, 'reader', null).state
    expect(drafted.want).toBeNull()
    expect(onLookup(drafted, refA, tabA)).toBe(drafted)
    expect(onLookup(drafted, refA, null)).toBe(drafted)
  })

  it('onLookup with none drafts the Assistant', () => {
    expect(onLookup(st({ want: refA }), refA, null).draft).toEqual({ item: refA, agent: 'assistant' })
  })

  it('onSelect drafts the Assistant, and keeps another agent\'s draft of the same item', () => {
    expect(onSelect(initialTabState, refA, null, 'assistant').draft).toEqual({ item: refA, agent: 'assistant' })
    const reader = st({ draft: draftFor(refA, 'reader'), draftFrom: 'route', beforeDraft: 'g' })
    expect(onSelect(reader, refA, null, 'assistant')).toEqual({ ...reader, draftFrom: 'pick', beforeDraft: null })
  })

  it("onPick keeps another agent's draft of the same item", () => {
    const reader = st({ activeId: 'b', draft: draftFor(refA, 'reader'), beforeDraft: 'b' })
    expect(onPick(reader, refA, null, PICK)).toEqual({
      state: st({ activeId: 'b', draft: draftFor(refA, 'reader'), draftFrom: 'pick' }),
      lookup: null,
    })
  })

  it('onClose of the shown chat shows next, keeping the override', () => {
    const s = onClose(st({ activeId: 'a', override: 'assistant' }), 'a', { next: 'ra', agentItem: refA })
    expect(s).toEqual(st({ activeId: 'ra', override: 'assistant' }))
    expect(onClose(st({ activeId: 'a' }), 'a', { next: 'g', agentItem: null })).toEqual(st({ activeId: 'g' }))
  })

  it('onClose of the shown chat with no next goes to the agent view, else General', () => {
    expect(onClose(st({ activeId: 'a' }), 'a', { next: null, agentItem: refA })).toEqual(st({ bare: refA, override: 'agent' }))
    expect(onClose(st({ activeId: 'a' }), 'a', CLOSE)).toEqual(st({ override: 'assistant' }))
  })

  it('onClose of a chat underneath ignores next', () => {
    expect(onClose(st({ activeId: 'a', draft: draftFor(refB), beforeDraft: 'a' }), 'a', { next: 'ra', agentItem: null })).toEqual(
      st({ draft: draftFor(refB) }),
    )
  })
})

describe('the agent view', () => {
  const AGENT_VISIT = { ask: false, view: 'agent' } as const

  it("a route's item with ask off is bare: shown, its chat not asked for", () => {
    expect(onRouteChange(st({ activeId: 'b' }), refA, null, AGENT_VISIT)).toEqual({ state: st({ bare: refA }), lookup: null })
  })

  it("a route's item with an open chat shows it, ask or not", () => {
    expect(onRouteChange(st({ bare: refB }), refA, 'a', AGENT_VISIT)).toEqual({ state: st({ activeId: 'a' }), lookup: null })
  })

  it('a route to an item clears the view override, so the kept view applies', () => {
    expect(onRouteChange(st({ activeId: 'b', override: 'assistant' }), refA, null, VISIT).state.override).toBeNull()
    expect(onRouteChange(st({ override: 'assistant' }), refA, 'a', VISIT).state.override).toBeNull()
  })

  it("leaving an item page on the agent view keeps a visit's draft as bare", () => {
    const step = onRouteChange(st({ activeId: 'b', draft: draftFor(refA), beforeDraft: 'b' }), null, null, { ask: true, view: 'agent' })
    expect(step).toEqual({ state: st({ bare: refA }), lookup: null })
  })

  it('leaving on the agent view while the lookup is in flight keeps the item, and drops the late answer', () => {
    const left = onRouteChange(st({ activeId: 'b', want: refA }), null, null, { ask: true, view: 'agent' })
    expect(left.state).toEqual(st({ bare: refA }))
    expect(onLookup(left.state, refA, tabA)).toBe(left.state)
    expect(onLookup(left.state, refA, null)).toBe(left.state)
  })

  it('leaving item pages keeps a bare item and the view override, on either view', () => {
    const s = st({ bare: refA, override: 'agent' })
    expect(onRouteChange(s, null, null, VISIT).state).toBe(s)
    expect(onRouteChange(s, null, null, AGENT_VISIT).state).toBe(s)
  })

  it('a pick that asks nothing shows the item bare, with the given override', () => {
    expect(onPick(st({ activeId: 'b' }), refA, null, { ask: false, override: null })).toEqual({ state: st({ bare: refA }), lookup: null })
    expect(onPick(st({ bare: refA }), refA, null, { ask: false, override: null })).toEqual({ state: st({ bare: refA }), lookup: null })
  })

  it('every pick carries its override', () => {
    expect(onPick(st({ override: 'agent' }), refA, 'a', { ask: true, override: 'assistant' }).state).toEqual(st({ activeId: 'a', override: 'assistant' }))
    expect(onPick(st({ override: 'assistant' }), refA, null, PICK)).toEqual({ state: st({ want: refA, wantFrom: 'pick' }), lookup: refA })
    expect(onPick(st({ draft: draftFor(refA) }), refA, null, { ask: false, override: 'assistant' }).state).toEqual(
      st({ draft: draftFor(refA), draftFrom: 'pick', override: 'assistant' }),
    )
  })

  it('onAsk turns a bare item into a lookup, keeping the override; anything else is left alone', () => {
    expect(onAsk(st({ bare: refA, override: 'agent' }), null)).toEqual({ state: st({ want: refA, wantFrom: 'pick', override: 'agent' }), lookup: refA })
    const shown = st({ activeId: 'a' })
    expect(onAsk(shown, null)).toEqual({ state: shown, lookup: null })
    expect(onAsk(shown, 'ra')).toEqual({ state: shown, lookup: null })
  })

  it('onViewChosen clears the override and keeps what is shown', () => {
    expect(onViewChosen(st({ bare: refA, override: 'agent' }))).toEqual(st({ bare: refA }))
  })
})

describe('shownRef', () => {
  it('names the item shown: a want, a draft, a bare item or the active chat; null for General', () => {
    const tabs = [general(), tabA, tabB]
    expect(shownRef(st({ activeId: 'b', want: refA }), tabs)).toEqual(refA)
    expect(shownRef(st({ activeId: 'b', draft: draftFor(refA) }), tabs)).toEqual(refA)
    expect(shownRef(st({ bare: refA }), tabs)).toEqual(refA)
    expect(shownRef(st({ activeId: 'b' }), tabs)).toEqual(refB)
    expect(shownRef(st({ activeId: 'g' }), tabs)).toBeNull()
    expect(shownRef(initialTabState, tabs)).toBeNull()
    // An active chat missing from the list shows nothing yet.
    expect(shownRef(st({ activeId: 'gone' }), tabs)).toBeNull()
  })
})

describe('onPick', () => {
  it('picking a row with an open chat shows it, with no lookup', () => {
    expect(onPick(st({ activeId: 'b', draft: draftFor(refB) }), refA, 'a', PICK)).toEqual({ state: st({ activeId: 'a' }), lookup: null })
  })

  it("picking a row with no open chat asks for the item's chat and keeps the active tab underneath", () => {
    expect(onPick(st({ activeId: 'b' }), refA, null, PICK)).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: refA })
  })

  it("picking another row drops a visit's draft back to the tab before it", () => {
    const step = onPick(st({ activeId: 'b', draft: draftFor(refB), beforeDraft: 'b' }), refA, null, PICK)
    expect(step).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: refA })
  })

  it("picking the shown draft's row asks nothing and keeps the draft past the page", () => {
    const step = onPick(st({ activeId: 'b', draft: draftFor(refA), beforeDraft: 'b' }), refA, null, PICK)
    expect(step).toEqual({ state: st({ activeId: 'b', draft: draftFor(refA), draftFrom: 'pick' }), lookup: null })
    expect(onRouteChange(step.state, null, null, VISIT).state).toBe(step.state)
  })

  it('picking the row whose chat is already being asked for sends no second lookup', () => {
    const step = onPick(st({ activeId: 'b', want: refA }), refA, null, PICK)
    expect(step).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: null })
  })
})

describe('onSelect', () => {
  it('shows an open chat on either view', () => {
    for (const view of ['assistant', 'agent'] as const) {
      expect(onSelect(initialTabState, refA, 'c1', view)).toEqual({ ...initialTabState, activeId: 'c1' })
    }
  })
  it('makes a pick draft on the assistant view, keeping the active chat underneath', () => {
    expect(onSelect({ ...initialTabState, activeId: 'c9' }, refA, null, 'assistant')).toEqual({
      ...initialTabState,
      activeId: 'c9',
      draft: draftFor(refA),
      draftFrom: 'pick',
    })
  })
  it('replaces a draft, a pending lookup and a bare item of another item', () => {
    const want = { ...initialTabState, want: refB, wantFrom: 'pick' as const }
    expect(onSelect(want, refA, null, 'assistant')).toEqual({ ...initialTabState, draft: draftFor(refA), draftFrom: 'pick' })
    const visit = { ...initialTabState, activeId: null, draft: draftFor(refB), draftFrom: 'route' as const, beforeDraft: 'c2' }
    expect(onSelect(visit, refA, null, 'assistant')).toEqual({ ...initialTabState, activeId: 'c2', draft: draftFor(refA), draftFrom: 'pick' })
    const bare = { ...initialTabState, bare: refB }
    expect(onSelect(bare, refA, null, 'assistant')).toEqual({ ...initialTabState, draft: draftFor(refA), draftFrom: 'pick' })
  })
  it('keeps the same item shown as a draft, turning a visit into a pick', () => {
    const visit = { ...initialTabState, activeId: null, draft: draftFor(refA), draftFrom: 'route' as const, beforeDraft: 'c2' }
    expect(onSelect(visit, refA, null, 'assistant')).toEqual({ ...visit, draftFrom: 'pick', beforeDraft: null })
  })
  it('shows the item bare on the agent view', () => {
    expect(onSelect({ ...initialTabState, activeId: 'c9' }, refA, null, 'agent')).toEqual({ ...initialTabState, bare: refA })
  })
  it('keeps the override', () => {
    expect(onSelect({ ...initialTabState, override: 'assistant' }, refA, null, 'assistant').override).toBe('assistant')
    expect(onSelect({ ...initialTabState, override: 'agent' }, refA, 'c1', 'agent').override).toBe('agent')
    expect(onSelect({ ...initialTabState, override: 'agent' }, refA, null, 'agent').override).toBe('agent')
  })
  it('never leaves a want behind', () => {
    for (const view of ['assistant', 'agent'] as const) expect(onSelect(initialTabState, refA, null, view).want).toBeNull()
  })
})

describe('onTabsListed', () => {
  it("swaps a visit's draft for the item's chat once the list holds it", () => {
    const visit = st({ activeId: 'g', draft: draftFor(refA), draftFrom: 'route', beforeDraft: 'g' })
    expect(onTabsListed(visit, [general(), tabA])).toEqual(st({ activeId: 'a' }))
  })
  it("swaps a pick's draft too, keeping the override", () => {
    const pick = st({ draft: draftFor(refA), draftFrom: 'pick', override: 'assistant' })
    expect(onTabsListed(pick, [tabB, tabA])).toEqual(st({ activeId: 'a', override: 'assistant' }))
  })
  it('leaves a draft whose item has no chat in the list, as the same state', () => {
    const visit = st({ activeId: 'g', draft: draftFor(refA), beforeDraft: 'g' })
    expect(onTabsListed(visit, [general(), tabB])).toBe(visit)
  })
  it("a chat for the draft's item and another agent leaves the draft", () => {
    const s = st({ activeId: 'g', draft: draftFor(refA, 'reader'), draftFrom: 'pick' })
    expect(onTabsListed(s, [general(), tabA])).toBe(s)
  })
  it("the draft's own agent's chat replaces it", () => {
    const s = st({ draft: draftFor(refA, 'reader'), draftFrom: 'pick', override: 'assistant' })
    expect(onTabsListed(s, [general(), tabA, readerA]).activeId).toBe('ra')
    expect(onTabsListed(s, [general(), tabA, readerA])).toEqual(st({ activeId: 'ra', override: 'assistant' }))
  })
  it('leaves a state with no draft alone', () => {
    for (const s of [st({ activeId: 'b' }), st({ want: refA }), st({ bare: refA })]) expect(onTabsListed(s, [general(), tabA])).toBe(s)
  })
})

describe('finishedTurns', () => {
  it('finishedTurns reports tabs whose turn ended', () => {
    const prev = [general({ turn_in_flight: true }), itemTab('a', refA, { turn_in_flight: true }), itemTab('b', refB, { turn_in_flight: true })]
    const next = [general({ turn_in_flight: true }), itemTab('a', refA), itemTab('c', { ...refA, number: 3 })]
    expect(finishedTurns(prev, next)).toEqual(['a'])
  })
})

describe('routeItem', () => {
  it('routeItem reads an item page and ignores other pages', () => {
    expect(routeItem({ namespace: 'acme', project_key: 'PROJ', page: 'item', item_number: 7 })).toEqual({
      namespace: 'acme',
      project_key: 'PROJ',
      number: 7,
    })
    expect(routeItem({ namespace: 'acme', project_key: 'PROJ', page: 'items' })).toBeNull()
    expect(routeItem({ project_key: 'PROJ', page: 'item', item_number: 7 })).toBeNull()
    expect(routeItem(null)).toBeNull()
    expect(itemKey(refA)).toBe('acme/PROJ-1')
  })
})

describe('shownConversation', () => {
  it('is the active tab, else General', () => {
    expect(shownConversation({ ...initialTabState, activeId: 'c1' }, 'gen')).toBe('c1')
    expect(shownConversation(initialTabState, 'gen')).toBe('gen')
    expect(shownConversation(initialTabState, null)).toBeNull()
  })

  it('is none while a draft, a pending lookup or a bare item shows', () => {
    const base = { ...initialTabState, activeId: 'c1' }
    expect(shownConversation({ ...base, draft: { item: refA, agent: 'assistant' } }, 'gen')).toBeNull()
    expect(shownConversation({ ...base, want: refA }, 'gen')).toBeNull()
    expect(shownConversation({ ...base, bare: refA }, 'gen')).toBeNull()
  })
})

describe('showChatPlan', () => {
  const tabs = [general(), tabA, readerA]

  it('shows the agent\'s open chat at once, on an answered list or not', () => {
    expect(showChatPlan(tabs, refA, 'reader', true)).toEqual({ kind: 'open', chatId: 'ra' })
    expect(showChatPlan(tabs, refA, 'reader', false)).toEqual({ kind: 'open', chatId: 'ra' })
  })

  it('falls back to a pick for an agent with no open chat on an answered list', () => {
    expect(showChatPlan(tabs, refA, 'editor', true)).toEqual({ kind: 'pick' })
    expect(showChatPlan(tabs, refB, 'reader', true)).toEqual({ kind: 'pick' })
  })

  it('picks, then waits for the list, when it has not answered and the link names an agent', () => {
    expect(showChatPlan([], refA, 'reader', false)).toEqual({ kind: 'pickThenSwitch' })
  })

  it('picks with no agent named, whether the list answered or not', () => {
    expect(showChatPlan(tabs, refA, undefined, true)).toEqual({ kind: 'pick' })
    expect(showChatPlan(tabs, refA, undefined, false)).toEqual({ kind: 'pick' })
  })
})

describe('stillWanted', () => {
  it('holds only while the state waits on that item', () => {
    expect(stillWanted(st({ want: refA }), refA)).toBe(true)
    expect(stillWanted(st({ want: refB }), refA)).toBe(false)
    expect(stillWanted(st(), refA)).toBe(false)
  })

  it('is false once the user left the item for another state', () => {
    const asked = onRouteChange(st(), refA, null, VISIT)
    expect(stillWanted(asked.state, refA)).toBe(true)
    expect(stillWanted(onGeneral(), refA)).toBe(false)
    expect(stillWanted(onPick(asked.state, refB, 'b', PICK).state, refA)).toBe(false)
    expect(stillWanted(onRouteChange(asked.state, null, null, VISIT).state, refA)).toBe(false)
  })
})

describe('onReturn: back to the page\'s item, on the view the dock shows now', () => {
  const KEPT = { ask: true, view: 'assistant', kept: 'assistant' } as const

  it('shows the open chat of the item, with no lookup', () => {
    const step = onReturn(st({ activeId: 'b' }), refA, 'a', KEPT)
    expect(step.state).toEqual(st({ activeId: 'a' }))
    expect(step.lookup).toBeNull()
  })

  it('keeps the view the dock shows when it is not the kept one', () => {
    expect(onReturn(st({ activeId: 'b' }), refA, 'a', { ask: true, view: 'agent', kept: 'assistant' }).state.override).toBe('agent')
    expect(onReturn(st({ activeId: 'b' }), refA, 'a', { ask: true, view: 'assistant', kept: 'agent' }).state.override).toBe('assistant')
  })

  it('leaves no override when the shown view is the kept one', () => {
    expect(onReturn(st({ activeId: 'b', override: 'agent' }), refA, 'a', KEPT).state.override).toBeNull()
  })

  it('asks for the item\'s chat when it has none open and the page is an item page with the assistant', () => {
    const step = onReturn(st({ activeId: 'b' }), refA, null, KEPT)
    expect(step.lookup).toEqual(refA)
    expect(step.state.want).toEqual(refA)
    expect(step.state.override).toBeNull()
    expect(onReturn(st({ activeId: 'b' }), refA, null, { ask: true, view: 'agent', kept: 'assistant' }).state.override).toBe('agent')
  })

  it('shows the item bare, asking for nothing, when it may not ask', () => {
    const step = onReturn(st({ activeId: 'b' }), refA, null, { ask: false, view: 'agent', kept: 'assistant' })
    expect(step.lookup).toBeNull()
    expect(step.state.bare).toEqual(refA)
    expect(step.state.override).toBe('agent')
  })

  it('answers as onRouteChange does, apart from the override', () => {
    for (const [chatId, ask] of [['a', true], [null, true], [null, false]] as const) {
      const route = onRouteChange(st({ activeId: 'b' }), refA, chatId, { ask, view: 'assistant' })
      const back = onReturn(st({ activeId: 'b' }), refA, chatId, { ask, view: 'assistant', kept: 'assistant' })
      expect(back).toEqual(route)
    }
  })
})
