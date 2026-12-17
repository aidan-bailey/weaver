import { describe, expect, it } from 'vitest'
import type { AssistantAgent, AssistantAgentRef, AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import { compareAgents } from './assistantList'
import { initialTabState, itemKey, onClose, shownRef, type TabState } from './assistantTabs'
import {
  chatAfterClose,
  chatToShow,
  dockTabs,
  parseChosenChats,
  serializeChosenChats,
  type DockTabsInput,
} from './dockTabs'
import { ASSISTANT_AGENT } from './testFixtures/assistantAgent'

const ITEM: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 1 }
const OTHER: AssistantItemRef = { namespace: 'acme', project_key: 'PROJ', number: 2 }

const ASSISTANT = ASSISTANT_AGENT
const READER = { key: 'reader', name: 'Reader', icon: 'book-open' }
const EDITOR = { key: 'editor', name: 'Editor', icon: 'pen-tool' }

function listed(a: { key: string; name: string; icon: string }): AssistantAgent {
  return { ...a, description: '', builtin: a.key === 'assistant' }
}
const AGENTS = [listed(ASSISTANT), listed(READER), listed(EDITOR)]

function chat(id: string, r: AssistantItemRef, agent: AssistantAgentRef = ASSISTANT, extra: Partial<AssistantTab> = {}): AssistantTab {
  return {
    id,
    kind: 'item',
    agent,
    item: { ...r, display_id: `${r.project_key}-${r.number}`, title: `Title ${r.number}` },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
    ...extra,
  }
}

function st(over: Partial<TabState> = {}): TabState {
  return { ...initialTabState, ...over }
}

function input(over: Partial<DockTabsInput> = {}): DockTabsInput {
  return {
    item: ITEM,
    tabs: [],
    agents: [listed(ASSISTANT)],
    state: st(),
    view: 'assistant',
    loom: false,
    loomAgent: null,
    unread: new Set(),
    live: null,
    ...over,
  }
}

describe('chatToShow', () => {
  const assistant = chat('a', ITEM, ASSISTANT, { last_active_at: '2026-01-03T00:00:00Z' })
  const reader = chat('r', ITEM, READER, { last_active_at: '2026-01-02T00:00:00Z' })

  it("the chosen agent's open chat", () => {
    expect(chatToShow(ITEM, [assistant, reader], 'reader')).toBe('r')
  })

  it('the most recently active open chat when nothing is chosen, or the chosen agent has none', () => {
    expect(chatToShow(ITEM, [reader, assistant], undefined)).toBe('a')
    expect(chatToShow(ITEM, [reader, assistant], 'editor')).toBe('a')
    expect(chatToShow(ITEM, [chat('r', ITEM, READER, { last_active_at: '2026-01-09T00:00:00Z' }), assistant], undefined)).toBe('r')
  })

  it("a tie in last_active_at goes to the Assistant's chat, then the list's order", () => {
    const at = { last_active_at: '2026-01-02T00:00:00Z' }
    expect(chatToShow(ITEM, [chat('r', ITEM, READER, at), chat('a', ITEM, ASSISTANT, at)], undefined)).toBe('a')
    expect(chatToShow(ITEM, [chat('e', ITEM, EDITOR, at), chat('r', ITEM, READER, at)], undefined)).toBe('e')
  })

  it("a chosen Assistant with no open chat on the item is null, not another agent's chat: ask for the Assistant's", () => {
    expect(chatToShow(ITEM, [reader], 'assistant')).toBeNull()
    expect(chatToShow(ITEM, [reader, chat('o', OTHER)], 'assistant')).toBeNull()
    expect(chatToShow(ITEM, [assistant, reader], 'assistant')).toBe('a')
  })

  it('null when the item has no open chat; other items\' chats are ignored', () => {
    expect(chatToShow(ITEM, [], undefined)).toBeNull()
    expect(chatToShow(ITEM, [chat('o', OTHER)], 'assistant')).toBeNull()
  })
})

describe('chatAfterClose', () => {
  it("the item's other open chat, else null", () => {
    const tabs = [chat('a', ITEM), chat('r', ITEM, READER), chat('o', OTHER)]
    expect(chatAfterClose(ITEM, tabs, 'a')).toBe('r')
    expect(chatAfterClose(ITEM, tabs, 'r')).toBe('a')
    expect(chatAfterClose(ITEM, [chat('a', ITEM), chat('o', OTHER)], 'a')).toBeNull()
    expect(chatAfterClose(null, tabs, 'a')).toBeNull()
  })

  it('the most recently active of several others', () => {
    const tabs = [
      chat('a', ITEM, ASSISTANT, { last_active_at: '2026-01-01T00:00:00Z' }),
      chat('r', ITEM, READER, { last_active_at: '2026-01-02T00:00:00Z' }),
      chat('e', ITEM, EDITOR, { last_active_at: '2026-01-03T00:00:00Z' }),
    ]
    expect(chatAfterClose(ITEM, tabs, 'a')).toBe('e')
  })
})

describe('parseChosenChats', () => {
  it('gives an empty map for null, empty, garbage, a non-object or non-string values', () => {
    for (const raw of [null, '', 'nope', '[1]', '{"a":1}', 'null', '"x"']) {
      expect(parseChosenChats(raw).size).toBe(0)
    }
  })

  it('keeps only the string values', () => {
    expect(parseChosenChats('{"ns/P-1":"reader","x":2}')).toEqual(new Map([['ns/P-1', 'reader']]))
  })

  it('round-trips through serializeChosenChats', () => {
    const chosen = new Map([['acme/PROJ-1', 'reader'], ['acme/PROJ-2', 'assistant']])
    expect(parseChosenChats(serializeChosenChats(chosen))).toEqual(chosen)
    expect(parseChosenChats(serializeChosenChats(new Map())).size).toBe(0)
  })
})

describe('compareAgents', () => {
  it("puts the Assistant first, then the list's order, then unlisted agents by name", () => {
    const refs = [{ key: 'zed', name: 'Zed' }, { key: 'ann', name: 'Ann' }, EDITOR, READER, ASSISTANT]
    const sorted = [...refs].sort(compareAgents(AGENTS)).map((r) => r.key)
    expect(sorted).toEqual(['assistant', 'reader', 'editor', 'ann', 'zed'])
  })

  it('counts every other agent as unlisted while the list loads', () => {
    const sorted = [READER, EDITOR, ASSISTANT].sort(compareAgents(undefined)).map((r) => r.key)
    expect(sorted).toEqual(['assistant', 'editor', 'reader'])
  })
})

describe('dockTabs', () => {
  const IMPLEMENTER = { key: 'implementer', name: 'Implementer', icon: 'wrench' }

  it('the loom tab names the agent a session runs as', () => {
    expect(dockTabs(input({ loom: true, loomAgent: IMPLEMENTER })).loomAgent?.name).toBe('Implementer')
  })

  it('names no agent when the loom tab does not show, or the session is plain', () => {
    expect(dockTabs(input({ loom: false, loomAgent: IMPLEMENTER })).loomAgent).toBeNull()
    expect(dockTabs(input({ loom: true, loomAgent: null })).loomAgent).toBeNull()
  })

  it('the Assistant alone with the loom half is today\'s switch', () => {
    const m = dockTabs(input({ loom: true }))
    expect(m.chats.map((c) => c.agent.key)).toEqual(['assistant'])
    expect(m.plus).toEqual([])
    expect(m.loom).toBe(true)
    expect(m.shown).toBe(true)
  })

  it('the Assistant alone with no loom half hides the row', () => {
    const m = dockTabs(input())
    expect(m.shown).toBe(false)
    expect(m.chats).toEqual([{ agent: ASSISTANT, chatId: null, marker: null, selected: false }])
  })

  it('the Assistant\'s tab takes its agent from the open chat, else the list, else the default', () => {
    const renamed = { ...ASSISTANT_AGENT, name: 'Helper', icon: 'wrench' }
    expect(dockTabs(input({ tabs: [chat('a', ITEM, renamed)] })).chats[0].agent).toEqual(renamed)
    expect(dockTabs(input({ agents: [listed(renamed)] })).chats[0].agent).toEqual(renamed)
    expect(dockTabs(input({ agents: undefined })).chats[0].agent).toEqual(ASSISTANT)
  })

  it('a second agent with no chat here is offered by +', () => {
    const m = dockTabs(input({ agents: AGENTS.slice(0, 2), tabs: [chat('a', ITEM)] }))
    expect(m.plus.map((a) => a.key)).toEqual(['reader'])
    expect(m.chats.map((c) => c.agent.key)).toEqual(['assistant'])
    expect(m.shown).toBe(true)
  })

  it('+ is empty while the agents list loads', () => {
    expect(dockTabs(input({ agents: undefined })).plus).toEqual([])
  })

  it("two chats are two tabs in the agents list's order, each with its own marker", () => {
    const m = dockTabs(
      input({
        agents: AGENTS,
        tabs: [chat('r', ITEM, READER, { turn_in_flight: true }), chat('a', ITEM)],
        unread: new Set(['a']),
      }),
    )
    expect(m.chats.map((c) => c.agent.key)).toEqual(['assistant', 'reader'])
    expect(m.chats.map((c) => c.marker)).toEqual(['unread', 'busy'])
    expect(m.chats.map((c) => c.chatId)).toEqual(['a', 'r'])
    expect(m.plus.map((a) => a.key)).toEqual(['editor'])
  })

  it("applies the live transcript's flags to the tab whose id matches", () => {
    const m = dockTabs(
      input({
        agents: AGENTS,
        tabs: [chat('a', ITEM), chat('r', ITEM, READER)],
        live: { id: 'r', turnInFlight: false, awaitingApproval: true },
      }),
    )
    expect(m.chats.map((c) => c.marker)).toEqual([null, 'approval'])
  })

  it("the draft's agent has a tab, selected, with no chat and no marker, and + leaves it out", () => {
    const m = dockTabs(
      input({ agents: AGENTS, tabs: [chat('a', ITEM)], state: st({ draft: { item: ITEM, agent: 'reader' } }) }),
    )
    expect(m.chats.map((c) => [c.agent.key, c.chatId, c.marker, c.selected])).toEqual([
      ['assistant', 'a', null, false],
      ['reader', null, null, true],
    ])
    expect(m.chats[1].agent).toEqual(READER)
    expect(m.plus.map((a) => a.key)).toEqual(['editor'])
  })

  it("a draft's agent the list lacks is named by its key", () => {
    const m = dockTabs(input({ state: st({ draft: { item: ITEM, agent: 'ghost' } }) }))
    expect(m.chats[1].agent).toEqual({ key: 'ghost', name: 'ghost' })
  })

  it("another item's draft adds no tab and selects nothing", () => {
    const m = dockTabs(input({ tabs: [chat('a', ITEM)], state: st({ draft: { item: OTHER, agent: 'reader' }, activeId: 'a' }) }))
    expect(m.chats.map((c) => [c.agent.key, c.selected])).toEqual([['assistant', false]])
  })

  it('a chat for another agent appearing on the shown item adds its tab and keeps the selection', () => {
    const before = input({ agents: AGENTS, tabs: [chat('a', ITEM)], state: st({ activeId: 'a' }) })
    expect(dockTabs(before).chats.map((c) => [c.agent.key, c.selected])).toEqual([['assistant', true]])
    const after = dockTabs({ ...before, tabs: [chat('a', ITEM), chat('r', ITEM, READER)] })
    expect(after.chats.map((c) => [c.agent.key, c.selected])).toEqual([
      ['assistant', true],
      ['reader', false],
    ])
  })

  it('the tab whose chat is active is selected', () => {
    const m = dockTabs(input({ agents: AGENTS, tabs: [chat('a', ITEM), chat('r', ITEM, READER)], state: st({ activeId: 'r' }) }))
    expect(m.chats.map((c) => c.selected)).toEqual([false, true])
  })

  it('a chat whose agent the agents list lacks still gets a tab, after the listed agents', () => {
    const ghost = { key: 'ghost', name: 'Ghost' }
    const m = dockTabs(input({ agents: AGENTS, tabs: [chat('g', ITEM, ghost), chat('e', ITEM, EDITOR), chat('a', ITEM)] }))
    expect(m.chats.map((c) => c.agent.key)).toEqual(['assistant', 'editor', 'ghost'])
    expect(m.chats[2].agent.name).toBe('Ghost')
  })

  it('nothing is selected on the agent view, and loomSelected is', () => {
    const m = dockTabs(input({ view: 'agent', loom: true, tabs: [chat('a', ITEM)], state: st({ activeId: 'a' }) }))
    expect(m.chats.some((c) => c.selected)).toBe(false)
    expect(m.loomSelected).toBe(true)
    expect(dockTabs(input({ loom: true })).loomSelected).toBe(false)
  })

  it("a want or bare item selects the Assistant's tab", () => {
    for (const state of [st({ want: ITEM }), st({ bare: ITEM })]) {
      const m = dockTabs(input({ agents: AGENTS, tabs: [chat('r', ITEM, READER)], state }))
      expect(m.chats.map((c) => [c.agent.key, c.selected])).toEqual([
        ['assistant', true],
        ['reader', false],
      ])
    }
  })

  it("the default Assistant tab's agent is frozen, so one caller's change can't reach every model", () => {
    const agent = dockTabs(input({ agents: undefined })).chats[0].agent
    expect(Object.isFrozen(agent)).toBe(true)
    expect(agent).toEqual(ASSISTANT)
  })

  it("selects by the order shownRef reads the state in: a want, else a draft, else a bare item", () => {
    const tabs = [chat('a', ITEM), chat('r', ITEM, READER)]
    const draft = { item: ITEM, agent: 'reader' }
    const selected = (state: TabState) => dockTabs(input({ agents: AGENTS, tabs, state })).chats.find((c) => c.selected)?.agent.key
    // A want for this item beats a draft of it.
    expect(selected(st({ want: ITEM, draft }))).toBe('assistant')
    // A want for another item beats a draft of this one: nothing here is shown.
    expect(selected(st({ want: OTHER, draft }))).toBeUndefined()
    // A draft beats a bare item, whichever item the bare one is.
    expect(selected(st({ draft, bare: OTHER }))).toBe('reader')
    expect(selected(st({ draft: { item: OTHER, agent: 'reader' }, bare: ITEM }))).toBeUndefined()
    // Each of those agrees with the item shownRef says the state shows.
    for (const state of [st({ want: ITEM, draft }), st({ want: OTHER, draft }), st({ draft, bare: OTHER }), st({ draft: { item: OTHER, agent: 'reader' }, bare: ITEM })]) {
      const shown = shownRef(state, tabs)
      expect(selected(state) !== undefined).toBe(!!shown && itemKey(shown) === itemKey(ITEM))
    }
  })

  it("a want or bare item naming another item selects no tab", () => {
    for (const state of [st({ want: OTHER }), st({ bare: OTHER })]) {
      const m = dockTabs(input({ agents: AGENTS, tabs: [chat('a', ITEM), chat('r', ITEM, READER)], state }))
      expect(m.chats.map((c) => [c.agent.key, c.selected])).toEqual([
        ['assistant', false],
        ['reader', false],
      ])
    }
  })

  it("a draft whose agent already has an open chat on the item adds no second tab and selects that chat's", () => {
    const m = dockTabs(
      input({ agents: AGENTS, tabs: [chat('a', ITEM), chat('r', ITEM, READER)], state: st({ draft: { item: ITEM, agent: 'reader' } }) }),
    )
    expect(m.chats.map((c) => [c.agent.key, c.chatId, c.selected])).toEqual([
      ['assistant', 'a', false],
      ['reader', 'r', true],
    ])
    expect(m.plus.map((a) => a.key)).toEqual(['editor'])
  })

  it('an agent deleted while its tab shows falls back to the Assistant\'s tab', () => {
    const a = chat('a', ITEM)
    const r = chat('r', ITEM, READER)
    const before = dockTabs(input({ agents: AGENTS, tabs: [a, r], state: st({ activeId: 'r' }) }))
    expect(before.chats.find((c) => c.selected)?.agent.key).toBe('reader')

    const gone = [a]
    const next = chatAfterClose(ITEM, [a, r], 'r')
    expect(next).toBe('a')
    const state = onClose(st({ activeId: 'r' }), 'r', { next, agentItem: null })
    const after = dockTabs(input({ agents: AGENTS.filter((x) => x.key !== 'reader'), tabs: gone, state }))
    expect(after.chats.map((c) => [c.agent.key, c.selected])).toEqual([['assistant', true]])
  })
})
