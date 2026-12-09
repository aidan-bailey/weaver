import { describe, expect, it } from 'vitest'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import {
  finishedTurns,
  initialTabState,
  itemKey,
  onClose,
  onDraftCreated,
  onLookup,
  onLookupFailed,
  onPick,
  onRouteChange,
  onSelect,
  routeItem,
  type TabState,
} from './assistantTabs'

const refA: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 1 }
const refB: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 2 }

function general(extra: Partial<AssistantTab> = {}): AssistantTab {
  return { id: 'g', kind: 'general', turn_in_flight: false, awaiting_approval: false, last_active_at: '2026-01-01T00:00:00Z', ...extra }
}

function itemTab(id: string, ref: AssistantItemRef, extra: Partial<AssistantTab> = {}): AssistantTab {
  return {
    id,
    kind: 'item',
    item: { ...ref, display_id: `${ref.project_key}-${ref.number}`, title: `Title ${ref.number}` },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-01-01T00:00:00Z',
    ...extra,
  }
}

const tabA = itemTab('a', refA)
const tabB = itemTab('b', refB)

/** A state with every field at its initial value but those given. */
function st(over: Partial<TabState> = {}): TabState {
  return { ...initialTabState, ...over }
}

describe('assistant tab state', () => {
  it('visiting an item with an open tab activates it', () => {
    const step = onRouteChange(st({ draft: refB }), refA, [general(), tabA])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(st({ activeId: 'a' }))
  })

  it('visiting an item without a tab asks for its chat and keeps the active tab underneath', () => {
    const step = onRouteChange(st({ activeId: 'b' }), refA, [general(), tabB])
    expect(step.lookup).toEqual(refA)
    expect(step.state).toEqual(st({ activeId: 'b', want: refA, wantFrom: 'route' }))
  })

  it("visiting another item drops a visit's draft back to the tab before it", () => {
    const step = onRouteChange(st({ activeId: 'b', draft: refA, beforeDraft: 'b' }), refB, [general()])
    expect(step.lookup).toEqual(refB)
    expect(step.state).toEqual(st({ activeId: 'b', want: refB }))
  })

  it("visiting another item drops a pick's draft too: the page's item shows", () => {
    const step = onRouteChange(st({ activeId: 'g', draft: refA, draftFrom: 'pick' }), refB, [general()])
    expect(step.lookup).toEqual(refB)
    expect(step.state).toEqual(st({ activeId: 'g', want: refB }))
  })

  it('a lookup that finds a chat activates it', () => {
    const s = onLookup(st({ want: refA }), refA, tabA)
    expect(s).toEqual(st({ activeId: 'a' }))
  })

  it("a visit's lookup that finds nothing shows a draft and remembers the previous tab", () => {
    const s = onLookup(st({ activeId: 'b', want: refA }), refA, null)
    expect(s).toEqual(st({ activeId: 'b', draft: refA, draftFrom: 'route', beforeDraft: 'b' }))
  })

  it("a pick's lookup that finds nothing shows a draft marked as picked", () => {
    const s = onLookup(st({ activeId: 'b', want: refA, wantFrom: 'pick' }), refA, null)
    expect(s).toEqual(st({ activeId: 'b', draft: refA, draftFrom: 'pick' }))
  })

  it('an answer for an item the panel no longer wants is dropped', () => {
    const s = st({ activeId: 'b', want: refB })
    expect(onLookup(s, refA, null)).toBe(s)
    expect(onLookup(s, refA, tabA)).toBe(s)
    const none = st({ activeId: 'b' })
    expect(onLookup(none, refA, tabA)).toBe(none)
  })

  it('a failed lookup stops waiting and shows what was shown before', () => {
    expect(onLookupFailed(st({ activeId: 'b', want: refA }), refA)).toEqual(st({ activeId: 'b' }))
    const other = st({ activeId: 'b', want: refB })
    expect(onLookupFailed(other, refA)).toBe(other)
  })

  it("leaving the item of a visit's draft removes it and returns to the previous tab", () => {
    const step = onRouteChange(st({ activeId: 'b', draft: refA, beforeDraft: 'b' }), null, [general(), tabB])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(st({ activeId: 'b' }))
    const fromGeneral = onRouteChange(st({ draft: refA }), null, [general()])
    expect(fromGeneral.state).toEqual(initialTabState)
  })

  it("leaving item pages keeps a pick's draft", () => {
    const s = st({ activeId: 'b', draft: refA, draftFrom: 'pick' })
    expect(onRouteChange(s, null, [general(), tabB])).toEqual({ state: s, lookup: null })
  })

  it("leaving item pages drops a visit's pending lookup but keeps a pick's", () => {
    expect(onRouteChange(st({ activeId: 'b', want: refA }), null, [general()]).state).toEqual(st({ activeId: 'b' }))
    const picked = st({ activeId: 'b', want: refA, wantFrom: 'pick' })
    expect(onRouteChange(picked, null, [general()]).state).toBe(picked)
  })

  it('navigating to a non-item page keeps the active item tab', () => {
    const s = st({ activeId: 'a' })
    const step = onRouteChange(s, null, [general(), tabA])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(s)
  })

  it("a draft's first send swaps in the real tab", () => {
    expect(onDraftCreated(st({ activeId: 'b', draft: refA, beforeDraft: 'b' }), tabA)).toEqual(st({ activeId: 'a' }))
  })

  it('closing the active tab returns to General', () => {
    const s = st({ activeId: 'a' })
    expect(onClose(s, 'a').activeId).toBeNull()
    expect(onClose(s, 'other')).toEqual(s)
  })

  it('closing the tab of the current item keeps it closed until the route changes', () => {
    const closed = onClose(st({ activeId: 'a' }), 'a')
    expect(closed).toEqual(initialTabState)
    // Only a fresh route change for the item asks for a lookup again.
    expect(onRouteChange(closed, refA, [general(), tabB]).lookup).toEqual(refA)
  })

  it('onSelect also drops a draft and a pending lookup', () => {
    expect(onSelect(st({ activeId: 'b', draft: refA, beforeDraft: 'b' }), null)).toEqual(initialTabState)
    expect(onSelect(st({ activeId: 'b', want: refB, wantFrom: 'pick' }), 'a')).toEqual(st({ activeId: 'a' }))
  })
})

describe('onPick', () => {
  it('picking a row with an open chat shows it, with no lookup', () => {
    expect(onPick(st({ activeId: 'b', draft: refB }), refA, 'a')).toEqual({ state: st({ activeId: 'a' }), lookup: null })
  })

  it("picking a row with no open chat asks for the item's chat and keeps the active tab underneath", () => {
    expect(onPick(st({ activeId: 'b' }), refA, null)).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: refA })
  })

  it("picking another row drops a visit's draft back to the tab before it", () => {
    const step = onPick(st({ activeId: 'b', draft: refB, beforeDraft: 'b' }), refA, null)
    expect(step).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: refA })
  })

  it("picking the shown draft's row asks nothing and keeps the draft past the page", () => {
    const step = onPick(st({ activeId: 'b', draft: refA, beforeDraft: 'b' }), refA, null)
    expect(step).toEqual({ state: st({ activeId: 'b', draft: refA, draftFrom: 'pick' }), lookup: null })
    expect(onRouteChange(step.state, null, [general()]).state).toBe(step.state)
  })

  it('picking the row whose chat is already being asked for sends no second lookup', () => {
    const step = onPick(st({ activeId: 'b', want: refA }), refA, null)
    expect(step).toEqual({ state: st({ activeId: 'b', want: refA, wantFrom: 'pick' }), lookup: null })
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
