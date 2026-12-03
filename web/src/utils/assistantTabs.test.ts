import { describe, expect, it } from 'vitest'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import {
  finishedTurns,
  initialTabState,
  itemKey,
  onClose,
  onDraftCreated,
  onLookup,
  onRouteChange,
  onSelect,
  routeItem,
  stripModel,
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

describe('assistant tab state', () => {
  it('visiting an item with an open tab activates it', () => {
    const step = onRouteChange({ ...initialTabState, draft: refB, beforeDraft: null }, refA, [general(), tabA])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual({ activeId: 'a', draft: null, beforeDraft: null })
  })

  it('visiting an item without a tab asks for a lookup and keeps the active tab', () => {
    const s: TabState = { activeId: 'b', draft: null, beforeDraft: null }
    const step = onRouteChange(s, refA, [general(), tabB])
    expect(step.lookup).toEqual(refA)
    expect(step.state).toEqual(s)
  })

  it('a lookup that finds a chat activates it', () => {
    const s = onLookup(initialTabState, refA, refA, tabA)
    expect(s).toEqual({ activeId: 'a', draft: null, beforeDraft: null })
  })

  it('a lookup that finds nothing shows a draft and remembers the previous tab', () => {
    const s = onLookup({ activeId: 'b', draft: null, beforeDraft: null }, refA, refA, null)
    expect(s).toEqual({ activeId: 'b', draft: refA, beforeDraft: 'b' })
  })

  it('leaving the item of a draft removes it and returns to the previous tab', () => {
    const s: TabState = { activeId: 'b', draft: refA, beforeDraft: 'b' }
    const step = onRouteChange(s, null, [general(), tabB])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual({ activeId: 'b', draft: null, beforeDraft: null })
    const fromGeneral = onRouteChange({ activeId: null, draft: refA, beforeDraft: null }, null, [general()])
    expect(fromGeneral.state).toEqual(initialTabState)
  })

  it('navigating to a non-item page keeps the active item tab', () => {
    const s: TabState = { activeId: 'a', draft: null, beforeDraft: null }
    const step = onRouteChange(s, null, [general(), tabA])
    expect(step.lookup).toBeNull()
    expect(step.state).toEqual(s)
  })

  it("a draft's first send swaps in the real tab", () => {
    const s: TabState = { activeId: 'b', draft: refA, beforeDraft: 'b' }
    expect(onDraftCreated(s, tabA)).toEqual({ activeId: 'a', draft: null, beforeDraft: null })
  })

  it('closing the active tab returns to General', () => {
    const s: TabState = { activeId: 'a', draft: null, beforeDraft: null }
    expect(onClose(s, 'a').activeId).toBeNull()
    expect(onClose(s, 'other')).toEqual(s)
  })

  it('closing the tab of the current item keeps it closed until the route changes', () => {
    const s: TabState = { activeId: 'a', draft: null, beforeDraft: null }
    const closed = onClose(s, 'a')
    expect(closed.activeId).toBeNull()
    expect(closed.draft).toBeNull()
    const strip = stripModel([general(), tabB], closed, new Set(), 'General')
    expect(strip.some((t) => t.id === 'a')).toBe(false)
    expect(strip.find((t) => t.kind === 'general')?.active).toBe(true)
    // Only a fresh route change for the item asks for a lookup again.
    expect(onRouteChange(closed, refA, [general(), tabB]).lookup).toEqual(refA)
  })

  it('a stale lookup for an item no longer on screen is ignored', () => {
    const s: TabState = { activeId: 'b', draft: null, beforeDraft: null }
    expect(onLookup(s, refA, refB, null)).toBe(s)
    expect(onLookup(s, refA, null, tabA)).toBe(s)
  })

  it('onSelect also drops a draft', () => {
    const s: TabState = { activeId: 'b', draft: refA, beforeDraft: 'b' }
    expect(onSelect(s, null)).toEqual(initialTabState)
    expect(onSelect(s, 'a')).toEqual({ activeId: 'a', draft: null, beforeDraft: null })
  })
})

describe('stripModel', () => {
  it('stripModel orders General, open items, then the draft', () => {
    const s: TabState = { activeId: null, draft: refB, beforeDraft: null }
    const strip = stripModel([tabA, general()], s, new Set(), 'General')
    expect(strip.map((t) => [t.kind, t.label])).toEqual([
      ['general', 'General'],
      ['item', 'PROJ-1'],
      ['draft', '+PROJ-2'],
    ])
    expect(strip.map((t) => t.key)).toEqual(['general', 'a', 'draft:acme/PROJ-2'])
    expect(strip[1].title).toBe('Title 1')
    expect(strip[2].id).toBeNull()
    expect(strip.map((t) => t.active)).toEqual([false, false, true])
  })

  it('stripModel marks approval over busy over unread', () => {
    const tabs = [
      general(),
      itemTab('a', refA, { awaiting_approval: true, turn_in_flight: true }),
      itemTab('b', refB, { turn_in_flight: true }),
      itemTab('c', { ...refA, number: 3 }),
      itemTab('d', { ...refA, number: 4 }),
    ]
    const strip = stripModel(tabs, initialTabState, new Set(['a', 'b', 'c']), 'General')
    expect(strip.map((t) => t.marker)).toEqual([null, 'approval', 'busy', 'unread', null])
  })

  it('stripModel lets the open transcript override the list for its own chat only', () => {
    const tabs = [
      general(),
      itemTab('a', refA, { turn_in_flight: true }),
      itemTab('b', refB, { turn_in_flight: true }),
    ]
    const live = { id: 'a', turnInFlight: false, awaitingApproval: false }
    const strip = stripModel(tabs, initialTabState, new Set(), 'General', live)
    expect(strip.map((t) => t.marker)).toEqual([null, null, 'busy'])
    const asking = stripModel(tabs, initialTabState, new Set(), 'General', { ...live, awaitingApproval: true })
    expect(asking[1].marker).toBe('approval')
  })

  it('General is never closable', () => {
    const strip = stripModel([general(), tabA], { activeId: 'a', draft: null, beforeDraft: null }, new Set(), 'General')
    expect(strip.map((t) => [t.kind, t.closable, t.active])).toEqual([
      ['general', false, false],
      ['item', true, true],
    ])
  })

  it('stripModel shows General first even when the list has no general tab', () => {
    const strip = stripModel([tabA], initialTabState, new Set(), 'Allgemein')
    expect(strip[0]).toMatchObject({ kind: 'general', label: 'Allgemein', id: null, active: true, closable: false })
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
