import { describe, expect, it } from 'vitest'
import type { MyAgentSession } from '@/api/agentSessions'
import type { AssistantTab } from '@/api/assistantTypes'
import {
  currentEntryKey,
  dockRouteItem,
  isWorkspacePath,
  keptWorkspaceItem,
  railEntries,
  railGroups,
  workspaceItemFromPath,
  workspaceMiddle,
  workspacePath,
} from './agentWorkspace'

const ours = { namespace: 'default', projectKey: 'ADEVT', itemNumber: 405 }
const acme = { namespace: 'acme', projectKey: 'ADEVT', itemNumber: 405 }
const p1 = { namespace: 'default', projectKey: 'PROJ', itemNumber: 1 }
const row = (n: number) =>
  ({ id: `s${n}`, namespace_slug: 'default', project_key: 'PROJ', item_number: n }) as unknown as MyAgentSession

describe('workspacePath', () => {
  it('is the bare page with no item', () => expect(workspacePath(null)).toBe('/user/agents'))
  it('writes the default namespace as d, then the display ID', () => expect(workspacePath(ours)).toBe('/user/agents/d/ADEVT-405'))
  it('writes another namespace by its slug', () => expect(workspacePath(acme)).toBe('/user/agents/acme/ADEVT-405'))
})

describe('workspaceItemFromPath', () => {
  it('reads back what workspacePath writes, keeping the namespace apart', () => {
    expect(workspaceItemFromPath(workspacePath(ours))).toEqual(ours)
    expect(workspaceItemFromPath(workspacePath(acme))).toEqual(acme)
  })
  it('upper-cases the project key', () => expect(workspaceItemFromPath('/user/agents/d/adevt-405')).toEqual(ours))
  it('accepts a trailing slash', () => expect(workspaceItemFromPath('/user/agents/d/ADEVT-405/')).toEqual(ours))
  it('is null for the bare page', () => {
    for (const p of ['/user/agents', '/user/agents/']) expect(workspaceItemFromPath(p)).toBeNull()
  })
  it('is null for a partial or malformed selection', () => {
    for (const p of ['/user/agents/d', '/user/agents/d/ADEVT', '/user/agents/d/ADEVT-', '/user/agents/d/ADEVT-0',
      '/user/agents/d/ADEVT-4x', '/user/agents/d/A-405', '/user/agents/d/ADEVTXX-405', '/user/agents/d/ADEVT-405/extra'])
      expect(workspaceItemFromPath(p)).toBeNull()
  })
  it('is null off the workspace', () => {
    for (const p of ['/d/agents', '/user/inbox', '/user/agentsx/d/ADEVT-405', '/d/projects/ADEVT/items/405'])
      expect(workspaceItemFromPath(p)).toBeNull()
  })
})

describe('isWorkspacePath', () => {
  it('is true for the page with or without a selection', () => {
    for (const p of ['/user/agents', '/user/agents/', '/user/agents/d/ADEVT-405', '/user/agents/d/nonsense'])
      expect(isWorkspacePath(p)).toBe(true)
  })
  it('is false elsewhere', () => {
    for (const p of ['/user/agentsx', '/d/agents', '/user/inbox', '/']) expect(isWorkspacePath(p)).toBe(false)
  })
})

describe('dockRouteItem', () => {
  it('reads an item page', () => expect(dockRouteItem('/d/projects/ADEVT/items/405')).toEqual(ours))
  it('reads a workspace selection', () => expect(dockRouteItem('/user/agents/acme/ADEVT-405')).toEqual(acme))
  it('is null elsewhere', () => {
    for (const p of ['/d/projects', '/user/agents', '/user/inbox']) expect(dockRouteItem(p)).toBeNull()
  })
})

describe('keptWorkspaceItem', () => {
  it('keeps the first row when nothing is selected or kept', () => expect(keptWorkspaceItem(null, null, [row(1), row(2)])).toEqual(p1))
  it('keeps what it kept after a new agent moves to the top', () => expect(keptWorkspaceItem(null, p1, [row(2), row(1)])).toEqual(p1))
  it('keeps what it kept after that agent leaves the list', () => expect(keptWorkspaceItem(null, p1, [row(2)])).toEqual(p1))
  it('keeps nothing new while the URL selects an agent', () => expect(keptWorkspaceItem(ours, null, [row(1)])).toBeNull())
  it('keeps nothing until the list has rows', () => {
    expect(keptWorkspaceItem(null, null, undefined)).toBeNull()
    expect(keptWorkspaceItem(null, null, [])).toBeNull()
  })
})

const item = (n: number) => ({ namespace: 'default', projectKey: 'PROJ', itemNumber: n })
const loom = (id: string, n: number, group: MyAgentSession['session_group']) =>
  ({ id, namespace_slug: 'default', project_key: 'PROJ', item_number: n, session_group: group, verdict: null, ended_at: null }) as unknown as MyAgentSession
const loomWorking = (id: string, n: number) => loom(id, n, 'working')
const loomWaiting = (id: string, n: number) => loom(id, n, 'needs_you')
const DESIGNER = { key: 'designer', name: 'Designer', icon: 'compass' }
const PLANNER = { key: 'planner', name: 'Planner', icon: 'map' }
const chat = (id: string, n: number, over: Partial<AssistantTab> = {}): AssistantTab => ({
  id,
  kind: 'item',
  agent: DESIGNER,
  item: { namespace: 'default', project_key: 'PROJ', number: n, display_id: `PROJ-${n}`, title: 't' },
  turn_in_flight: false,
  awaiting_approval: false,
  last_active_at: '2026-12-15T09:00:00Z',
  created_at: '2026-12-15T09:00:00Z',
  attention: null,
  ...over,
})
const chatAsks = (id: string, n: number) => chat(id, n, { awaiting_approval: true })
const chatIdle = (id: string, n: number, agent = DESIGNER) => chat(id, n, { agent })

describe('railEntries', () => {
  it('lists waiting loom rows, waiting chats, the other loom rows, then the other chats', () => {
    expect(railEntries([loomWorking('lk', 1), loomWaiting('lw', 2)], [chatAsks('cn', 3), chatIdle('ci', 4)]).map((e) => e.key))
      .toEqual(['loom:lw', 'chat:cn', 'loom:lk', 'chat:ci'])
  })
  // A chat's verdict is what the judge said of its last turn; an approval pending is a wait for an answer too.
  const chatJudged = (id: string, n: number, verdict: 'needs_you' | 'done') =>
    chat(id, n, { attention: { verdict, gist: 'g', at: '2026-12-15T09:00:00Z' } })
  const loomDone = (id: string, n: number) => ({ ...loom(id, n, 'your_turn'), verdict: 'done' }) as MyAgentSession
  it('puts each entry in the group of how it waits on the user', () => {
    const entries = railEntries(
      [loomWorking('lk', 1), loomDone('ld', 2), loomWaiting('ln', 3)],
      [chatIdle('ci', 4), chatJudged('cd', 5, 'done'), chatJudged('cn', 6, 'needs_you')],
    )
    expect(entries.map((e) => [e.group, e.key])).toEqual([
      ['answer', 'loom:ln'], ['answer', 'chat:cn'],
      ['review', 'loom:ld'], ['review', 'chat:cd'],
      ['other', 'loom:lk'], ['other', 'chat:ci'],
    ])
  })
  it('keeps each part in the order it was given', () => {
    const entries = railEntries([loomWaiting('b', 2), loomWaiting('a', 1)], [chatAsks('d', 4), chatAsks('c', 3)])
    expect(entries.map((e) => e.key)).toEqual(['loom:b', 'loom:a', 'chat:d', 'chat:c'])
  })
  it('puts a closing row that loom still groups needs_you in other', () => {
    const closing = { ...loomWaiting('lc', 1), close_requested_at: '2026-12-15T09:00:00Z' } as MyAgentSession
    const ended = { ...loomWaiting('le', 2), ended_at: '2026-12-15T09:00:00Z' } as MyAgentSession
    expect(railEntries([closing, ended], []).map((e) => e.group)).toEqual(['other', 'other'])
  })
  it('gives every chat on one item its own row', () => {
    const keys = railEntries([loomWorking('l1', 1)], [chatIdle('d', 1), chatIdle('p', 1, PLANNER)]).map((e) => e.key)
    expect(keys).toEqual(['loom:l1', 'chat:d', 'chat:p'])
  })
})

describe('railGroups', () => {
  it('drops an empty group and keeps the order answer, review, other', () => {
    const entries = railEntries([loomWorking('lk', 1), loomWaiting('ln', 2)], [chatIdle('ci', 3)])
    expect(railGroups(entries).map((g) => [g.group, g.entries.map((e) => e.key)])).toEqual([
      ['answer', ['loom:ln']],
      ['other', ['loom:lk', 'chat:ci']],
    ])
  })
  it('is empty for no entries', () => expect(railGroups([])).toEqual([]))
})

describe('currentEntryKey', () => {
  const entries = railEntries([loomWorking('l1', 1)], [chatAsks('c1', 1), chatIdle('c2', 2), chatIdle('c3', 2, PLANNER)])
  it("marks the item's loom row over its chats", () => expect(currentEntryKey(entries, item(1))).toBe('loom:l1'))
  it("marks the item's first chat row without one", () => expect(currentEntryKey(entries, item(2))).toBe('chat:c2'))
  it('marks nothing for no item or an unlisted one', () => {
    expect(currentEntryKey(entries, null)).toBeNull()
    expect(currentEntryKey(entries, item(9))).toBeNull()
  })
})

describe('workspaceMiddle', () => {
  it('shows the item with loom off', () => expect(workspaceMiddle(false, item(1), undefined, [], 'unknown')).toBe('item'))
  it('keeps the loom pane while loom rows load', () => expect(workspaceMiddle(true, item(1), undefined, [chatIdle('c', 1)], 'unknown')).toBe('loom'))
  it('keeps the loom pane for an item with a loom row', () =>
    expect(workspaceMiddle(true, item(1), [loomWorking('l', 1)], [chatIdle('c', 1)], 'unknown')).toBe('loom'))
  it('shows the item for a chat-only item', () => expect(workspaceMiddle(true, item(1), [], [chatIdle('c', 1)], 'unknown')).toBe('item'))
  it("shows the item while chats load and no loom row is the item's", () =>
    expect(workspaceMiddle(true, item(1), [loomWorking('l', 2)], undefined, 'unknown')).toBe('item'))
  it("keeps the loom pane while chats load and the item's loom row exists", () =>
    expect(workspaceMiddle(true, item(1), [loomWorking('l', 1)], undefined, 'unknown')).toBe('loom'))
  it('keeps the loom pane while both lists load', () => expect(workspaceMiddle(true, item(1), undefined, undefined, 'unknown')).toBe('loom'))
  it("keeps today's pane for an item with neither", () => expect(workspaceMiddle(true, item(1), [], [], 'unknown')).toBe('loom'))
  it('shows the loom pane for a chat-only item whose own session is live', () =>
    expect(workspaceMiddle(true, item(1), [], [chatIdle('c', 1)], 'live')).toBe('loom'))
  it("shows the item for a chat-only item with no session of its own", () =>
    expect(workspaceMiddle(true, item(1), [], [chatIdle('c', 1)], 'none')).toBe('item'))
  it("shows the item for a chat-only item whose session is not known yet", () =>
    expect(workspaceMiddle(true, item(1), [loomWorking('l', 2)], [chatIdle('c', 1)], 'unknown')).toBe('item'))
  it("keeps the loom pane for an item with a loom row of the user's own, whatever is known of the session", () => {
    for (const session of ['live', 'none', 'unknown'] as const) {
      expect(workspaceMiddle(true, item(1), [loomWorking('l', 1)], [chatIdle('c', 1)], session)).toBe('loom')
    }
  })
})
