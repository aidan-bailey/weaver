import { describe, expect, it } from 'vitest'
import type { AgentSessionView, MyAgentSession } from '@/api/agentSessions'
import {
  agentRoleCanManage,
  dockAvailable,
  dockItemFromPath,
  dockItemOfRow,
  paneNamespace,
  resolveDockItem,
  isPlainClick,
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
  it('is true when the view has no session', () => {
    expect(rowOutOfDate(row(), { session: null, loom: null })).toBe(true)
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
  it('is false while the session closes and neither side waits on the user, whatever loom says of it', () => {
    const closing = '2026-12-16T10:00:00Z'
    const r = row({ session_group: 'needs_you', close_requested_at: closing })
    expect(rowOutOfDate(r, view({ id: 's1', close_requested_at: closing }, { group: 'needs_you' }))).toBe(false)
    const done = row({ session_group: 'your_turn', verdict: 'done', close_requested_at: closing })
    expect(rowOutOfDate(done, view({ id: 's1', close_requested_at: closing }, { group: 'your_turn', verdict: 'done' }))).toBe(false)
  })
  describe('a close that waits on a question', () => {
    // The close's columns, as the row and the view's session both carry them.
    const close = {
      close_requested_at: '2026-12-16T10:00:00Z', close_step: 'wrapping_up' as const, close_skip_wrap_up: false,
      close_wrap_up_sent_at: '2026-12-16T10:01:00Z',
    }
    const waiting = () => row({ session_group: 'needs_you', status: 'Prompting', ...close })

    it('is false when the live view agrees: loom Prompting at the same step', () => {
      expect(rowOutOfDate(waiting(), view({ id: 's1', status: 'Prompting', ...close }, { group: 'needs_you', status: 'Prompting' }))).toBe(false)
    })
    it('is true when loom is Running: the row waits and the live view does not', () => {
      expect(rowOutOfDate(waiting(), view({ id: 's1', status: 'Prompting', ...close }, { group: 'working', status: 'Running' }))).toBe(true)
    })
    it('is true when the live close was skipped', () => {
      expect(rowOutOfDate(waiting(), view({ id: 's1', ...close, close_skip_wrap_up: true }, { group: 'needs_you', status: 'Prompting' }))).toBe(true)
    })
    it('is true when the row is a closing one that does not wait and the live view is at wrapping_up, wrap-up sent, loom Prompting', () => {
      const plain = row({ session_group: 'working', status: 'Running', ...close })
      expect(rowOutOfDate(plain, view({ id: 's1', ...close }, { group: 'needs_you', status: 'Prompting' }))).toBe(true)
    })
    it('is false for a plain closing row and a plain closing view', () => {
      const plain = row({ session_group: 'working', status: 'Running', ...close })
      expect(rowOutOfDate(plain, view({ id: 's1', ...close }, { group: 'working', status: 'Running' }))).toBe(false)
    })
  })
  describe('a change of status that does not flip the wait', () => {
    it('is true when the row works and loom says it waits on a job (verdict waiting)', () => {
      const r = row({ session_group: 'working', verdict: null })
      expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'working', verdict: 'waiting', status: 'Running' }))).toBe(true)
    })
    it('is true when the row works and loom says your turn without a verdict (idle)', () => {
      const r = row({ session_group: 'working', verdict: null })
      expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'your_turn', verdict: null, status: 'Idle' }))).toBe(true)
    })
    it('is true when the row works and loom says paused', () => {
      const r = row({ session_group: 'working' })
      expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'paused', verdict: null, status: 'Paused' }))).toBe(true)
    })
    it('is true when only the status label differs (a Needs you row, an Asks you view)', () => {
      const r = row({ session_group: 'needs_you', status_label: 'Needs you' })
      expect(rowOutOfDate(r, view({ id: 's1', status_label: 'Asks you' }, { group: 'needs_you', status: 'Prompting' }))).toBe(true)
    })
    it('is false when the meaning and the label agree', () => {
      const r = row({ session_group: 'needs_you', status_label: 'Asks you' })
      expect(rowOutOfDate(r, view({ id: 's1', status_label: 'Asks you' }, { group: 'needs_you', status: 'Prompting' }))).toBe(false)
    })
    it('counts a null label and an absent one as equal', () => {
      const r = row({ session_group: 'working', status_label: null })
      expect(rowOutOfDate(r, view({ id: 's1' }, { group: 'working', status: 'Running' }))).toBe(false)
      expect(rowOutOfDate(row({ session_group: 'working' }), view({ id: 's1', status_label: null }, { group: 'working', status: 'Running' }))).toBe(false)
    })
  })
  it('is true when the view closes and the row does not know yet', () => {
    const r = row({ session_group: 'needs_you', close_requested_at: null })
    expect(rowOutOfDate(r, view({ id: 's1', close_requested_at: '2026-12-16T10:00:00Z' }, { group: 'needs_you' }))).toBe(true)
  })
})

describe('isPlainClick', () => {
  const click = { button: 0, metaKey: false, ctrlKey: false, shiftKey: false, altKey: false }
  it('is true for a primary click with no modifier', () => {
    expect(isPlainClick(click)).toBe(true)
  })
  it.each(['metaKey', 'ctrlKey', 'shiftKey', 'altKey'] as const)('is false with %s held', (key) => {
    expect(isPlainClick({ ...click, [key]: true })).toBe(false)
  })
  it.each([1, 2])('is false for button %i', (button) => {
    expect(isPlainClick({ ...click, button })).toBe(false)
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
