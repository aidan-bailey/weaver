import { describe, expect, it } from 'vitest'
import type { MyAgentSession } from '@/api/agentSessions'
import { dockRouteItem, isWorkspacePath, keptWorkspaceItem, workspaceItemFromPath, workspacePath } from './agentWorkspace'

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
