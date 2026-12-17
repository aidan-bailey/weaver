import { describe, expect, it } from 'vitest'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantItemRef, AssistantTab } from '@/api/assistantTypes'
import { filterList, listModel, markerOf, shownItem, type ListModel } from './assistantList'
import { initialTabState, type TabState } from './assistantTabs'

function ref(number: number, namespace = 'acme', project_key = 'PROJ'): AssistantItemRef {
  return { namespace, project_key, number }
}

const ASSISTANT = { key: 'assistant', name: 'Assistant', icon: 'sparkles' }
const READER = { key: 'reader', name: 'Reader', icon: 'book-open' }
const WRITER = { key: 'writer', name: 'Writer', icon: 'pen-tool' }

function general(extra: Partial<AssistantTab> = {}): AssistantTab {
  return { id: 'g', kind: 'general', agent: { key: 'assistant', name: 'Assistant', icon: 'sparkles' }, turn_in_flight: false, awaiting_approval: false, last_active_at: '2026-01-01T00:00:00Z', created_at: '2026-01-01T00:00:00Z', ...extra }
}

function chat(id: string, r: AssistantItemRef, extra: Partial<AssistantTab> = {}): AssistantTab {
  return {
    id,
    kind: 'item',
    agent: { key: 'assistant', name: 'Assistant', icon: 'sparkles' },
    item: { ...r, display_id: `${r.project_key}-${r.number}`, title: `Chat title ${r.number}` },
    turn_in_flight: false,
    awaiting_approval: false,
    last_active_at: '2026-01-01T00:00:00Z',
    created_at: '2026-01-01T00:00:00Z',
    ...extra,
  }
}

type Group = MyAgentSession['session_group']
type Verdict = MyAgentSession['verdict']

function agent(id: string, r: AssistantItemRef, group: Group, verdict: Verdict = null, extra: Partial<MyAgentSession> = {}): MyAgentSession {
  return {
    id,
    namespace_slug: r.namespace,
    namespace_name: `NS ${r.namespace}`,
    project_key: r.project_key,
    item_number: r.number,
    item_title: `Agent title ${r.number}`,
    status: group === null ? 'starting' : 'running',
    session_group: group,
    verdict,
    ended_at: null,
    close_requested_at: null,
    sync_error: null,
    ...extra,
  } as unknown as MyAgentSession
}

function st(over: Partial<TabState> = {}): TabState {
  return { ...initialTabState, ...over }
}

const NONE: ReadonlySet<string> = new Set()
/** General listed but not shown, as when the dock shows an item. */
const LISTED = { general: 'listed' } as const

/** Each group's name and its rows' display IDs, in order. */
function shape(m: ListModel): [string, string[]][] {
  return m.groups.map((g) => [g.group, g.rows.map((r) => r.displayId)])
}

describe('listModel: the merge', () => {
  it('lists open item chats, with no agent, under Chats in the list order', () => {
    const m = listModel([general(), chat('c9', ref(9)), chat('c2', ref(2))], [], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['chats', ['PROJ-9', 'PROJ-2']]])
    expect(m.groups[0].rows[0]).toMatchObject({
      key: 'acme/PROJ-9',
      item: ref(9),
      title: 'Chat title 9',
      chats: [{ id: 'c9', agent: ASSISTANT, marker: null }],
      badge: null,
      namespaceName: null,
    })
  })

  it('lists agents with no chat, titled from the agent row', () => {
    const m = listModel([general()], [agent('s1', ref(1), 'working')], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['agents', ['PROJ-1']]])
    expect(m.groups[0].rows[0]).toMatchObject({
      key: 'acme/PROJ-1',
      item: ref(1),
      title: 'Agent title 1',
      chats: [],
      badge: 'working',
      namespaceName: 'NS acme',
    })
  })

  it('carries the agent a session runs as, null for a plain session or an API that sends none', () => {
    const named = { key: 'implementer', name: 'Implementer', icon: 'wrench' }
    const m = listModel(
      [general()],
      [agent('s1', ref(1), 'working', null, { agent: named }), agent('s2', ref(2), 'working', null, { agent: null }), agent('s3', ref(3), 'working')],
      st(),
      NONE,
      LISTED,
    )
    expect(m.groups[0].rows.map((r) => r.agent)).toEqual([named, null, null])
  })

  it('carries the item\'s active session beside its badge, null for a row with none', () => {
    const m = listModel([general(), chat('c9', ref(9))], [agent('s1', ref(1), 'working', null, { status_label: 'Working' })], st(), NONE, LISTED)
    const rows = m.groups.flatMap((g) => g.rows)
    expect(rows.find((r) => r.displayId === 'PROJ-1')?.session).toMatchObject({ id: 's1', status_label: 'Working' })
    expect(rows.find((r) => r.displayId === 'PROJ-9')?.session).toBeNull()
  })

  it('makes one row of an item with both a chat and an agent, in the agent group', () => {
    const m = listModel([general(), chat('c1', ref(1), { turn_in_flight: true })], [agent('s1', ref(1), 'needs_you', 'needs_you')], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['answer', ['PROJ-1']]])
    expect(m.groups[0].rows[0]).toMatchObject({ chats: [{ id: 'c1', agent: ASSISTANT, marker: 'busy' }], badge: 'needs_you' })
  })

  it('keeps the same project key and number in two namespaces apart, and labels the rows', () => {
    const m = listModel([general(), chat('c1', ref(1, 'acme'))], [agent('s1', ref(1, 'other'), 'working')], st(), NONE, LISTED)
    expect(m.groups.map((g) => g.rows.map((r) => r.key))).toEqual([['other/PROJ-1'], ['acme/PROJ-1']])
    expect(m.labelled).toBe(true)
  })

  it('labels no row while every row is in one namespace', () => {
    const m = listModel([general(), chat('c1', ref(1))], [agent('s2', ref(2), 'working')], st(), NONE, LISTED)
    expect(m.labelled).toBe(false)
  })

  it('works before the agents list has loaded', () => {
    const m = listModel([general(), chat('c1', ref(1))], undefined, st(), NONE, LISTED)
    expect(shape(m)).toEqual([['chats', ['PROJ-1']]])
  })
})

describe('listModel: an item with several chats', () => {
  const at = '2026-12-13T10:00:00Z'

  it('makes one row of two chats on one item, with the chats in agent order', () => {
    const tabs = [general(), chat('r1', ref(1), { agent: READER }), chat('a1', ref(1))]
    const m = listModel(tabs, [], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['chats', ['PROJ-1']]])
    expect(m.groups[0].rows[0].chats.map((c) => [c.id, c.agent.key])).toEqual([
      ['a1', 'assistant'],
      ['r1', 'reader'],
    ])
  })

  it("orders a row's chats by the agents list, and unlisted agents last by name", () => {
    const tabs = [
      general(),
      chat('w', ref(1), { agent: WRITER }),
      chat('x', ref(1), { agent: { key: 'x', name: 'Zed' } }),
      chat('r', ref(1), { agent: READER }),
      chat('y', ref(1), { agent: { key: 'y', name: 'Abe' } }),
    ]
    const agents = [
      { ...ASSISTANT, description: '', builtin: true },
      { ...WRITER, description: '', builtin: false },
      { ...READER, description: '', builtin: false },
    ]
    const m = listModel(tabs, [], st(), NONE, { ...LISTED, agents })
    expect(m.groups[0].rows[0].chats.map((c) => c.id)).toEqual(['w', 'r', 'y', 'x'])
  })

  it('keeps Chats rows in the order of each item\'s first chat', () => {
    const tabs = [general(), chat('r2', ref(2), { agent: READER }), chat('a1', ref(1)), chat('a2', ref(2)), chat('r1', ref(1), { agent: READER })]
    expect(shape(listModel(tabs, [], st(), NONE, LISTED))).toEqual([['chats', ['PROJ-2', 'PROJ-1']]])
  })

  it('carries each chat\'s own marker', () => {
    const tabs = [general(), chat('a1', ref(1)), chat('r1', ref(1), { agent: READER, awaiting_approval: true })]
    const row = listModel(tabs, [], st(), NONE, LISTED).groups.flatMap((g) => g.rows)[0]
    expect(row.chats.map((c) => [c.id, c.marker])).toEqual([
      ['a1', null],
      ['r1', 'approval'],
    ])
  })

  it('waits when any of its chats waits, with or without an agent', () => {
    const tabs = [
      general(),
      chat('a1', ref(1)),
      chat('r1', ref(1), { agent: READER, attention: { verdict: 'needs_you', gist: 'g', at } }),
      chat('a2', ref(2)),
      chat('r2', ref(2), { agent: READER, awaiting_approval: true }),
      chat('a3', ref(3)),
    ]
    expect(shape(listModel(tabs, [agent('s2', ref(2), 'working')], st(), NONE, LISTED))).toEqual([
      ['answer', ['PROJ-1', 'PROJ-2']],
      ['chats', ['PROJ-3']],
    ])
  })

  it('lets live override only the chat it names', () => {
    const tabs = [general(), chat('a1', ref(1), { turn_in_flight: true }), chat('r1', ref(1), { agent: READER, turn_in_flight: true })]
    const live = { id: 'r1', turnInFlight: false, awaitingApproval: false }
    const row = listModel(tabs, [], st(), NONE, { ...LISTED, live }).groups[0].rows[0]
    expect(row.chats.map((c) => [c.id, c.marker])).toEqual([
      ['a1', 'busy'],
      ['r1', null],
    ])
  })

  it("gives an agent's item with no chat an empty chats", () => {
    const m = listModel([general()], [agent('s1', ref(1), 'working')], st(), NONE, LISTED)
    expect(m.groups[0].rows[0].chats).toEqual([])
  })
})

describe('listModel: groups and order', () => {
  it('puts each agent state in its group', () => {
    const agents = [
      agent('s1', ref(1), 'needs_you', 'needs_you'),
      agent('s2', ref(2), 'your_turn', 'done'),
      agent('s3', ref(3), 'your_turn', 'waiting'),
      agent('s4', ref(4), 'working'),
      agent('s5', ref(5), 'paused'),
      agent('s6', ref(6), null),
      agent('s7', ref(7), 'working', null, { close_requested_at: '2026-12-09T10:00:00Z' }),
      agent('s8', ref(8), 'working', null, { sync_error: 'loom_unreachable' }),
    ]
    const m = listModel([general()], agents, st(), NONE, LISTED)
    expect(shape(m)).toEqual([
      ['answer', ['PROJ-1']],
      ['review', ['PROJ-2']],
      ['agents', ['PROJ-3', 'PROJ-4', 'PROJ-5', 'PROJ-6', 'PROJ-7', 'PROJ-8']],
    ])
    expect(m.groups[2].rows.map((r) => r.badge)).toEqual(['your_turn', 'working', 'paused', 'starting', 'closing', 'sync_error'])
  })

  it("keeps the server's order inside each group and never sorts by anything else", () => {
    const agents = [
      agent('s9', ref(9), 'working'),
      agent('s3', ref(3), 'needs_you', 'needs_you'),
      agent('s1', ref(1), 'working'),
      agent('s7', ref(7), 'your_turn', 'done'),
    ]
    const tabs = [general(), chat('c8', ref(8)), chat('c4', ref(4)), chat('c6', ref(6))]
    expect(shape(listModel(tabs, agents, st(), NONE, LISTED))).toEqual([
      ['answer', ['PROJ-3']],
      ['review', ['PROJ-7']],
      ['agents', ['PROJ-9', 'PROJ-1']],
      ['chats', ['PROJ-8', 'PROJ-4', 'PROJ-6']],
    ])
  })

  it('puts a waiting chat in Needs your answer, a timed one before an untimed one', () => {
    const at = '2026-12-13T10:00:00Z'
    const agents = [agent('s1', ref(1), 'needs_you', 'needs_you'), agent('s2', ref(2), 'working')]
    const tabs = [
      general(),
      chat('c3', ref(3), { attention: { verdict: 'needs_you', gist: 'g', at } }),
      chat('c2', ref(2), { awaiting_approval: true }),
      chat('c4', ref(4)),
    ]
    expect(shape(listModel(tabs, agents, st(), NONE, LISTED))).toEqual([
      ['answer', ['PROJ-3', 'PROJ-1', 'PROJ-2']],
      ['chats', ['PROJ-4']],
    ])
  })

  it('keeps a chat in Chats when the open transcript says its turn is in flight', () => {
    const at = '2026-12-13T10:00:00Z'
    const tabs = [general(), chat('c3', ref(3), { attention: { verdict: 'needs_you', gist: 'g', at } })]
    const live = { id: 'c3', turnInFlight: true, awaitingApproval: false }
    expect(shape(listModel(tabs, [], st(), NONE, { ...LISTED, live }))).toEqual([['chats', ['PROJ-3']]])
  })

  it("moves an ended agent's item to Chats when it has a chat, and drops it when it has none", () => {
    const ended = { ended_at: '2026-12-09T10:00:00Z' }
    const agents = [agent('s1', ref(1), 'needs_you', 'needs_you', ended), agent('s2', ref(2), 'working', null, ended)]
    const m = listModel([general(), chat('c1', ref(1))], agents, st(), NONE, LISTED)
    expect(shape(m)).toEqual([['chats', ['PROJ-1']]])
    expect(m.groups[0].rows[0].badge).toBeNull()
  })

  it('shows General first and leaves out empty groups', () => {
    const m = listModel([general()], [], st(), NONE, { general: 'shown' })
    expect(m.general).toEqual({ id: 'g', active: true, marker: null })
    expect(m.groups).toEqual([])
  })

  it('shows General before the chat list has loaded', () => {
    expect(listModel([], [], st(), NONE, { general: 'shown' }).general).toEqual({ id: null, active: true, marker: null })
  })

  it('has no General row for a user without the assistant: their agents alone', () => {
    const m = listModel([], [agent('s1', ref(1), 'working')], st(), NONE, { general: 'none' })
    expect(m.general).toBeNull()
    expect(shape(m)).toEqual([['agents', ['PROJ-1']]])
  })

  it('never lists a draft item that has no agent', () => {
    const m = listModel([general()], [], st({ draft: { item: ref(5), agent: 'assistant' } }), NONE, LISTED)
    expect(m.groups).toEqual([])
    expect(m.general?.active).toBe(false)
  })
})

describe('listModel: the shown row', () => {
  const tabs = [general(), chat('c1', ref(1))]
  const agents = [agent('s2', ref(2), 'working'), agent('s3', ref(3), 'working')]
  const active = (m: ListModel) => m.groups.flatMap((g) => g.rows).filter((r) => r.active).map((r) => r.displayId)

  it("marks the active chat's row", () => {
    const m = listModel(tabs, agents, st({ activeId: 'c1' }), NONE, LISTED)
    expect(active(m)).toEqual(['PROJ-1'])
    expect(m.general?.active).toBe(false)
  })

  it("marks a draft's agent row and an asked-for item's row", () => {
    expect(active(listModel(tabs, agents, st({ activeId: 'c1', draft: { item: ref(2), agent: 'assistant' } }), NONE, LISTED))).toEqual(['PROJ-2'])
    expect(active(listModel(tabs, agents, st({ activeId: 'c1', want: ref(3), wantFrom: 'pick' }), NONE, LISTED))).toEqual(['PROJ-3'])
  })

  it("marks a bare item's row: the agent view shows it without its chat", () => {
    expect(active(listModel(tabs, agents, st({ bare: ref(3) }), NONE, LISTED))).toEqual(['PROJ-3'])
  })

  it('marks General when the dock shows it, and only then', () => {
    expect(listModel(tabs, agents, st(), NONE, { general: 'shown' }).general?.active).toBe(true)
    // The agent view with no item yet shows no General, though the state names no item.
    expect(listModel(tabs, agents, st(), NONE, LISTED).general?.active).toBe(false)
    expect(active(listModel(tabs, agents, st(), NONE, LISTED))).toEqual([])
  })
})

describe('listModel: markers', () => {
  it('marks approval over busy over unread, General included', () => {
    const tabs = [
      general({ turn_in_flight: true }),
      chat('a', ref(1), { awaiting_approval: true, turn_in_flight: true }),
      chat('b', ref(2), { turn_in_flight: true }),
      chat('c', ref(3)),
      chat('d', ref(4)),
    ]
    const m = listModel(tabs, [], st(), new Set(['a', 'b', 'c']), LISTED)
    expect(m.general?.marker).toBe('busy')
    // The approval chat waits on the user, so it leads the Needs your answer group; the rest are Chats.
    expect(m.groups.map((g) => [g.group, g.rows.map((r) => r.chats.map((c) => c.marker))])).toEqual([
      ['answer', [['approval']]],
      ['chats', [['busy'], ['unread'], [null]]],
    ])
  })

  it('lets the open transcript override the list for its own chat only', () => {
    const tabs = [general(), chat('a', ref(1), { turn_in_flight: true }), chat('b', ref(2), { turn_in_flight: true })]
    const live = { id: 'a', turnInFlight: false, awaitingApproval: false }
    expect(listModel(tabs, [], st(), NONE, { live, general: 'listed' }).groups[0].rows.map((r) => r.chats[0].marker)).toEqual([null, 'busy'])
    const asking = listModel(tabs, [], st(), NONE, { live: { ...live, awaitingApproval: true }, general: 'listed' })
    expect(asking.groups[0].rows[0].chats[0].marker).toBe('approval')
  })
})

describe('filterList', () => {
  const tabs = [general(), chat('c1', ref(1)), chat('c2', ref(2))]
  const agents = [agent('s3', ref(3, 'acme', 'WEB'), 'needs_you', 'needs_you')]
  const model = listModel(tabs, agents, st(), NONE, LISTED)

  it('returns the model as it is for an empty or blank filter', () => {
    expect(filterList(model, '', 'General')).toBe(model)
    expect(filterList(model, '   ', 'General')).toBe(model)
  })

  it('matches the display ID and the title, ignoring case, and drops groups left empty', () => {
    expect(shape(filterList(model, 'web-3', 'General'))).toEqual([['answer', ['WEB-3']]])
    expect(shape(filterList(model, ' chat TITLE 2 ', 'General'))).toEqual([['chats', ['PROJ-2']]])
    expect(shape(filterList(model, 'proj', 'General'))).toEqual([['chats', ['PROJ-1', 'PROJ-2']]])
  })

  it('keeps General only when its label matches', () => {
    expect(filterList(model, 'proj', 'General').general).toBeNull()
    expect(filterList(model, 'gen', 'General').general).toEqual(model.general)
    expect(filterList(model, 'nothing like it', 'General')).toMatchObject({ general: null, groups: [] })
  })
})

describe('shownItem', () => {
  const tabs = [general(), chat('c1', ref(1))]
  const agents = [agent('s2', ref(2), 'working')]

  it('is null on General', () => {
    expect(shownItem(st(), tabs, agents)).toBeNull()
    expect(shownItem(st({ activeId: 'g' }), tabs, agents)).toBeNull()
  })

  it("names an item chat by its chat's item", () => {
    expect(shownItem(st({ activeId: 'c1' }), tabs, agents)).toEqual({ item: ref(1), displayId: 'PROJ-1', title: 'Chat title 1' })
  })

  it("names a draft or an asked-for item by its agent row, or leaves the title to the caller when it has none", () => {
    expect(shownItem(st({ draft: { item: ref(2), agent: 'assistant' } }), tabs, agents)).toEqual({ item: ref(2), displayId: 'PROJ-2', title: 'Agent title 2' })
    expect(shownItem(st({ want: ref(2) }), tabs, agents)).toEqual({ item: ref(2), displayId: 'PROJ-2', title: 'Agent title 2' })
    expect(shownItem(st({ draft: { item: ref(7), agent: 'assistant' } }), tabs, undefined)).toEqual({ item: ref(7), displayId: 'PROJ-7', title: null })
  })

  it('names a bare item by its agent row, or leaves the title to the caller once its agent has ended', () => {
    expect(shownItem(st({ bare: ref(2) }), tabs, agents)).toEqual({ item: ref(2), displayId: 'PROJ-2', title: 'Agent title 2' })
    const ended = [agent('s2', ref(2), 'working', null, { ended_at: '2026-12-09T10:00:00Z' })]
    expect(shownItem(st({ bare: ref(2) }), tabs, ended)).toEqual({ item: ref(2), displayId: 'PROJ-2', title: null })
  })

  it('is null while the active chat is not in the list yet', () => {
    expect(shownItem(st({ activeId: 'gone' }), tabs, agents)).toBeNull()
  })
})

describe('markerOf', () => {
  const asks = { verdict: 'needs_you', gist: 'pick', at: '2026-12-15T12:40:00Z' } as const
  const waiting = chat('w', ref(1), { attention: asks })
  it('marks the chat that waits', () => expect(markerOf(waiting, NONE)).toBe('waiting'))
  it('puts a pending approval first', () => expect(markerOf({ ...waiting, awaiting_approval: true }, NONE)).toBe('approval'))
  it('puts waiting before unread', () => expect(markerOf(waiting, new Set(['w']))).toBe('waiting'))
  it('calls a turn in flight busy, not waiting', () => expect(markerOf({ ...waiting, turn_in_flight: true }, NONE)).toBe('busy'))
  it('gives a done verdict no marker', () => expect(markerOf(chat('d', ref(1), { attention: { ...asks, verdict: 'done' } }), NONE)).toBeNull())
})

it("listModel marks only the waiting chat of a row's chats", () => {
  const m = listModel([general(), chat('a', ref(1)), chat('r', ref(1), { agent: READER, attention: { verdict: 'needs_you', gist: '', at: '2026-12-15T12:40:00Z' } })], [], st(), NONE, LISTED)
  expect(m.groups[0].group).toBe('answer')
  expect(m.groups[0].rows[0].chats.map((c) => [c.id, c.marker])).toEqual([['a', null], ['r', 'waiting']])
})

describe('listModel: the four groups and their waits', () => {
  const t1 = '2026-12-16T09:00:00Z'
  const t2 = '2026-12-16T09:30:00Z'
  const asks = (at: string, gist = 'g') => ({ verdict: 'needs_you' as const, gist, at })
  const done = (at: string) => ({ verdict: 'done' as const, gist: 'finished', at })

  it('files answers, finished work, live agents and idle chats apart', () => {
    const agents = [
      agent('s1', ref(1), 'needs_you', 'needs_you', { status_since: t1 }),
      agent('s2', ref(2), 'your_turn', 'done'),
      agent('s3', ref(3), 'working'),
    ]
    const tabs = [
      general(),
      chat('c4', ref(4), { attention: asks(t2) }),
      chat('c5', ref(5), { attention: done(t1) }),
      chat('c6', ref(6)),
    ]
    const m = listModel(tabs, agents, st(), NONE, LISTED)
    expect(shape(m)).toEqual([
      ['answer', ['PROJ-1', 'PROJ-4']],
      ['review', ['PROJ-2', 'PROJ-5']],
      ['agents', ['PROJ-3']],
      ['chats', ['PROJ-6']],
    ])
  })

  it('files a working agent whose chat waits for an approval under answer', () => {
    const m = listModel([general(), chat('c1', ref(1), { awaiting_approval: true })], [agent('s1', ref(1), 'working')], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['answer', ['PROJ-1']]])
    expect(m.groups[0].rows[0].wait).toEqual({ kind: 'answer', reason: '', approval: true, since: null })
  })

  it('lets an answer beat a review on one row, and takes the wait of the kind that won', () => {
    const tabs = [general(), chat('c1', ref(1), { attention: asks(t1, 'which one?') })]
    const m = listModel(tabs, [agent('s1', ref(1), 'your_turn', 'done', { wait_reason: 'all done', status_since: t2 })], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['answer', ['PROJ-1']]])
    expect(m.groups[0].rows[0].wait).toEqual({ kind: 'answer', reason: 'which one?', approval: false, since: t1 })
  })

  it('keeps a closing agent that loom still groups needs_you under agents', () => {
    const closing = agent('s1', ref(1), 'needs_you', 'needs_you', { close_requested_at: '2026-12-16T09:00:00Z' })
    const m = listModel([general()], [closing], st(), NONE, LISTED)
    expect(shape(m)).toEqual([['agents', ['PROJ-1']]])
    expect(m.groups[0].rows[0].wait).toBeNull()
  })

  it('orders answers by the time they began to wait, agents and chats together, untimed last in input order', () => {
    const agents = [
      agent('s1', ref(1), 'needs_you', 'needs_you', { status_since: t2 }),
      agent('s2', ref(2), 'needs_you', 'needs_you'),
      agent('s3', ref(3), 'needs_you', 'needs_you', { status_since: 'not a date' }),
    ]
    const tabs = [
      general(),
      chat('c4', ref(4), { attention: asks(t1) }),
      chat('c5', ref(5), { awaiting_approval: true }),
    ]
    expect(shape(listModel(tabs, agents, st(), NONE, LISTED))).toEqual([['answer', ['PROJ-4', 'PROJ-1', 'PROJ-2', 'PROJ-3', 'PROJ-5']]])
  })

  it("gives an answer agent's row its reason and time, and a row outside answer and review none", () => {
    const agents = [
      agent('s1', ref(1), 'needs_you', 'needs_you', { wait_reason: 'Claude asked a question', status_since: t1 }),
      agent('s2', ref(2), 'your_turn', 'done', { wait_reason: 'Done: all tests pass', status_since: t2 }),
      agent('s3', ref(3), 'working'),
    ]
    const m = listModel([general(), chat('c4', ref(4))], agents, st(), NONE, LISTED)
    const rows = Object.fromEntries(m.groups.flatMap((g) => g.rows).map((r) => [r.displayId, r.wait]))
    expect(rows['PROJ-1']).toEqual({ kind: 'answer', reason: 'Claude asked a question', approval: false, since: t1 })
    expect(rows['PROJ-2']).toEqual({ kind: 'review', reason: 'Done: all tests pass', approval: false, since: t2 })
    expect(rows['PROJ-3']).toBeNull()
    expect(rows['PROJ-4']).toBeNull()
  })

  it("gives a working agent's row the wait of its chat that waits", () => {
    const tabs = [general(), chat('a', ref(1)), chat('r', ref(1), { agent: READER, attention: asks(t1, 'pick A or B') })]
    const m = listModel(tabs, [agent('s1', ref(1), 'working')], st(), NONE, LISTED)
    expect(m.groups[0].rows[0].wait).toEqual({ kind: 'answer', reason: 'pick A or B', approval: false, since: t1 })
  })

  it('keeps wait and the group order through filterList', () => {
    const agents = [
      agent('s1', ref(1), 'your_turn', 'done', { wait_reason: 'x', status_since: t1 }),
      agent('s2', ref(2), 'needs_you', 'needs_you', { wait_reason: 'y', status_since: t2 }),
    ]
    const m = filterList(listModel([general()], agents, st(), NONE, LISTED), 'proj', 'General')
    expect(shape(m)).toEqual([['answer', ['PROJ-2']], ['review', ['PROJ-1']]])
    expect(m.groups[0].rows[0].wait).toMatchObject({ kind: 'answer', reason: 'y' })
  })
})

describe('listModel: closable', () => {
  const rowOf = (m: ListModel, displayId: string) => m.groups.flatMap((g) => g.rows).find((r) => r.displayId === displayId)!
  it('is true for a live agent whose viewer may answer it', () => {
    const m = listModel([general()], [agent('s1', ref(1), 'working', null, { can_answer: true })], st(), NONE, LISTED)
    expect(rowOf(m, 'PROJ-1').closable).toBe(true)
  })
  it('is false without can_answer', () => {
    const m = listModel([general()], [agent('s1', ref(1), 'working', null, { can_answer: false })], st(), NONE, LISTED)
    expect(rowOf(m, 'PROJ-1').closable).toBe(false)
  })
  it('is false while the agent is closing', () => {
    const closing = agent('s1', ref(1), 'working', null, { can_answer: true, close_requested_at: '2026-12-03T00:00:00Z' })
    const m = listModel([general()], [closing], st(), NONE, LISTED)
    expect(rowOf(m, 'PROJ-1').closable).toBe(false)
  })
  it('is false for a row with chats and no live agent', () => {
    const m = listModel([general(), chat('c1', ref(2))], [agent('s1', ref(1), 'working', null, { can_answer: true })], st(), NONE, LISTED)
    expect(rowOf(m, 'PROJ-2').closable).toBe(false)
  })
})
