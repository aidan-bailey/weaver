import { describe, expect, it } from 'vitest'
import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import {
  agentRoleCanManage,
  dockAvailable,
  dockItemFromPath,
  dockItemOfRow,
  paneNamespace,
  resolveDockItem,
  resolveDocks,
  rowOutOfDate,
  sameDockItem,
  spansNamespaces,
} from './agentDock'

function row(over: Partial<MyAgentSession> = {}): MyAgentSession {
  return {
    id: 's1',
    namespace_slug: 'default',
    project_key: 'PROJ',
    item_number: 1,
    session_group: 'working',
    verdict: null,
    ended_at: null,
    ...over,
  } as unknown as MyAgentSession
}

function view(session: Record<string, unknown>, loom?: Record<string, unknown>): AgentSessionView {
  return { session, loom: loom ?? null } as unknown as AgentSessionView
}

const item = { namespace: 'default', projectKey: 'PROJ', itemNumber: 1 }

describe('dockAvailable', () => {
  it('is false with loom off', () => {
    expect(dockAvailable(false, { global_role: 'user' })).toBe(false)
  })
  it('is false with no user', () => {
    expect(dockAvailable(true, null)).toBe(false)
    expect(dockAvailable(true, undefined)).toBe(false)
  })
  it('is false for a customer-only user', () => {
    const user = { portal_projects: [{ project_key: 'A' }], total_project_count: 1 }
    expect(dockAvailable(true, user)).toBe(false)
  })
  it('is true for a member', () => {
    expect(dockAvailable(true, { portal_projects: [], total_project_count: 2 })).toBe(true)
  })
  it('is true for a global admin whose only projects are portal projects', () => {
    const user = { global_role: 'admin', portal_projects: [{ project_key: 'A' }], total_project_count: 1 }
    expect(dockAvailable(true, user)).toBe(true)
  })
})

describe('dockItemFromPath', () => {
  it('parses the default namespace', () => {
    expect(dockItemFromPath('/d/projects/PROJ/items/12')).toEqual({ namespace: 'default', projectKey: 'PROJ', itemNumber: 12 })
  })
  it('parses a named namespace', () => {
    expect(dockItemFromPath('/acme/projects/PROJ/items/3')).toEqual({ namespace: 'acme', projectKey: 'PROJ', itemNumber: 3 })
  })
  it.each(['/d/projects/PROJ/items', '/d/projects/PROJ/board', '/user/feed', '/'])('is null for %s', (p) => {
    expect(dockItemFromPath(p)).toBeNull()
  })
})

describe('sameDockItem', () => {
  it('is true for equal fields', () => {
    expect(sameDockItem(item, { ...item })).toBe(true)
  })
  it('is false when only the namespace differs', () => {
    expect(sameDockItem(item, { ...item, namespace: 'acme' })).toBe(false)
  })
  it('is false when only the project key differs', () => {
    expect(sameDockItem(item, { ...item, projectKey: `${item.projectKey}X` })).toBe(false)
  })
  it('is false when only the item number differs', () => {
    expect(sameDockItem(item, { ...item, itemNumber: item.itemNumber + 1 })).toBe(false)
  })
  it('is false when either side is null or undefined', () => {
    expect(sameDockItem(item, null)).toBe(false)
    expect(sameDockItem(undefined, item)).toBe(false)
    expect(sameDockItem(null, null)).toBe(false)
    expect(sameDockItem(undefined, undefined)).toBe(false)
  })
})

describe('dockItemOfRow', () => {
  it('maps the row fields', () => {
    expect(dockItemOfRow(row({ namespace_slug: 'acme', project_key: 'X', item_number: 7 }))).toEqual({
      namespace: 'acme',
      projectKey: 'X',
      itemNumber: 7,
    })
  })
})

describe('resolveDockItem', () => {
  const route = { namespace: 'acme', projectKey: 'R', itemNumber: 5 }
  const last = { namespace: 'acme', projectKey: 'L', itemNumber: 6 }
  const rows = [row({ namespace_slug: 'default', project_key: 'ROW', item_number: 9 })]
  it('prefers the route item over the last item and the rows', () => {
    expect(resolveDockItem(route, last, rows)).toEqual(route)
  })
  it('keeps the last item off an item page, even without a row', () => {
    expect(resolveDockItem(null, last, rows)).toEqual(last)
  })
  it('falls back to the first row', () => {
    expect(resolveDockItem(null, null, rows)).toEqual({ namespace: 'default', projectKey: 'ROW', itemNumber: 9 })
  })
  it('is null with no rows', () => {
    expect(resolveDockItem(null, null, [])).toBeNull()
    expect(resolveDockItem(null, null, undefined)).toBeNull()
  })
})

describe('paneNamespace', () => {
  it('is undefined for the active namespace', () => {
    expect(paneNamespace('acme', 'acme')).toBeUndefined()
    expect(paneNamespace('default', 'default')).toBeUndefined()
  })
  it('is the item namespace when it differs from the active one', () => {
    expect(paneNamespace('acme', 'default')).toBe('acme')
  })
  it('is explicit while namespaces are not loaded', () => {
    expect(paneNamespace('default', undefined)).toBe('default')
  })
})

describe('resolveDocks', () => {
  it('is null unless both are open', () => {
    const prevs = [null, { agents: false, assistant: false }, { agents: true, assistant: false }, { agents: false, assistant: true }]
    for (const prev of prevs) {
      expect(resolveDocks(prev, { agents: true, assistant: false })).toBeNull()
      expect(resolveDocks(prev, { agents: false, assistant: true })).toBeNull()
      expect(resolveDocks(prev, { agents: false, assistant: false })).toBeNull()
    }
  })
  const both = { agents: true, assistant: true }
  it('closes the assistant when Agents just opened', () => {
    expect(resolveDocks({ agents: false, assistant: true }, both)).toBe('assistant')
  })
  it('closes Agents when the assistant just opened', () => {
    expect(resolveDocks({ agents: true, assistant: false }, both)).toBe('agents')
  })
  it('closes the assistant when both were already open', () => {
    expect(resolveDocks(both, both)).toBe('assistant')
  })
  it('closes the assistant when both are open on load', () => {
    expect(resolveDocks(null, both)).toBe('assistant')
    expect(resolveDocks({ agents: false, assistant: false }, both)).toBe('assistant')
  })
})

describe('agentRoleCanManage', () => {
  it.each(['owner', 'admin', 'member'])('is true for %s', (r) => {
    expect(agentRoleCanManage(r, false)).toBe(true)
  })
  it('is true for a global admin in any role', () => {
    expect(agentRoleCanManage(undefined, true)).toBe(true)
    expect(agentRoleCanManage('viewer', true)).toBe(true)
  })
  it.each(['viewer', 'customer', null, undefined])('is false for %s', (r) => {
    expect(agentRoleCanManage(r, false)).toBe(false)
  })
})

describe('rowOutOfDate', () => {
  it('is false with no row or no view', () => {
    expect(rowOutOfDate(undefined, view({ id: 's1' }))).toBe(false)
    expect(rowOutOfDate(row(), null)).toBe(false)
    expect(rowOutOfDate(row(), undefined)).toBe(false)
  })
  it('is false for a view without loom whose session is the row', () => {
    expect(rowOutOfDate(row(), view({ id: 's1', ended_at: null }))).toBe(false)
  })
  it('is true when the view session ended', () => {
    expect(rowOutOfDate(row(), view({ id: 's1', ended_at: '2026-01-01T00:00:00Z' }))).toBe(true)
  })
  it('is true when the view is a different session', () => {
    expect(rowOutOfDate(row(), view({ id: 's2', ended_at: null }))).toBe(true)
  })
  it('is true when the row needs you but loom says your turn without a verdict', () => {
    const r = row({ session_group: 'needs_you' })
    expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'your_turn', verdict: null }))).toBe(true)
  })
  it('is false when the row needs you and loom agrees', () => {
    const r = row({ session_group: 'needs_you' })
    expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'needs_you' }))).toBe(false)
  })
  it('is true when the row works and loom says done', () => {
    expect(rowOutOfDate(row({ session_group: 'working' }), view({ id: 's1' }, { group: 'your_turn', verdict: 'done' }))).toBe(true)
  })
})

describe('spansNamespaces', () => {
  it('is false for no rows or one namespace', () => {
    expect(spansNamespaces([])).toBe(false)
    expect(spansNamespaces([row(), row()])).toBe(false)
  })
  it('is true for two namespaces', () => {
    expect(spansNamespaces([row(), row({ namespace_slug: 'acme' })])).toBe(true)
  })
})
