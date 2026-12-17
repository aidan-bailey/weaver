import { describe, it, expect } from 'vitest'
import { namespaceSectionLabel, preferencesNavItems, scopedNavItems, systemSettingsNavItems, userNavItems } from './sidebarNav'
import type { NavUser, ScopedNavItem } from './sidebarNav'
import { GLOBAL_SCOPE } from './scope'
import type { Scope } from './scope'

const t = (key: string) => `[${key}]`

describe('namespaceSectionLabel', () => {
  it('is "All namespaces" in d, whatever display name is known', () => {
    expect(namespaceSectionLabel(t, 'd')).toBe('[sidebar.allNamespaces]')
    expect(namespaceSectionLabel(t, 'd', 'Public')).toBe('[sidebar.allNamespaces]')
  })

  it("is the namespace's display name elsewhere", () => {
    expect(namespaceSectionLabel(t, 'personal', 'Personal Space')).toBe('Personal Space')
  })

  it('falls back to the URL segment while the namespace list is still loading', () => {
    expect(namespaceSectionLabel(t, 'personal')).toBe('personal')
    expect(namespaceSectionLabel(t, 'personal', '')).toBe('personal')
  })
})

describe('userNavItems', () => {
  it('lists Inbox, Watchlist and Feed', () => {
    expect(userNavItems(t).map((i) => i.to)).toEqual(['/user/inbox', '/user/watchlist', '/user/feed'])
    expect(userNavItems(t, {}).map((i) => i.to)).toEqual(['/user/inbox', '/user/watchlist', '/user/feed'])
  })

  it('ends with the Agent workspace when agentWorkspace is set', () => {
    const items = userNavItems(t, { agentWorkspace: true })
    expect(items.map((i) => i.to)).toEqual(['/user/inbox', '/user/watchlist', '/user/feed', '/user/agents'])
    expect(items.at(-1)).toMatchObject({ label: '[agentWorkspace.title]', end: false })
  })

  it('leaves it out when agentWorkspace is false', () => {
    expect(userNavItems(t, { agentWorkspace: false }).map((i) => i.to)).not.toContain('/user/agents')
  })
})

const PROJECT: Scope = { namespace: 'personal', projectKey: 'ADEVT' }
const NS_ALL: Scope = { namespace: 'personal', projectKey: null }
const MEMBER: NavUser = { global_role: 'member', total_project_count: 3 }
const keys = (items: ScopedNavItem[]) => items.map((i) => i.label)
const ALL_PAGES = ['[sidebar.overview]', '[sidebar.graph]', '[sidebar.items]', '[sidebar.milestones]', '[sidebar.issues]',
  '[sidebar.pullRequests]', '[sidebar.ci]', '[sidebar.repositories]',
  '[sidebar.queues]', '[sidebar.workflows]', '[sidebar.settings]']

describe('scopedNavItems', () => {
  it('links every page of a project', () => {
    const items = scopedNavItems(t, PROJECT, MEMBER)
    expect(keys(items)).toEqual(ALL_PAGES)
    expect(items.every((i) => !i.disabled)).toBe(true)
    expect(items.map((i) => i.to)).toEqual([
      '/personal/projects/ADEVT', '/personal/projects/ADEVT/graph', '/personal/projects/ADEVT/items', '/personal/projects/ADEVT/milestones',
      '/personal/projects/ADEVT/issues', '/personal/projects/ADEVT/pull-requests', '/personal/projects/ADEVT/ci', '/personal/projects/ADEVT/repositories',
      '/personal/projects/ADEVT/queues',
      '/personal/projects/ADEVT/workflows', '/personal/projects/ADEVT/settings',
    ])
    expect(items.map((i) => i.end)).toEqual([true, false, false, false, false, false, false, false, false, false, false])
  })
  it('lists Agents between Repositories and Queues only while loom is on', () => {
    expect(keys(scopedNavItems(t, PROJECT, MEMBER, true))[8]).toBe('[sidebar.agents]')
    expect(scopedNavItems(t, PROJECT, MEMBER, true)[8].to).toBe('/personal/projects/ADEVT/agents')
    expect(keys(scopedNavItems(t, PROJECT, MEMBER, false))).not.toContain('[sidebar.agents]')
    expect(scopedNavItems(t, NS_ALL, MEMBER, true).find((i) => i.page === 'agents')?.to).toBe('/personal/agents')
  })
  it('greys out the project-only pages under All, with no path', () => {
    const items = scopedNavItems(t, GLOBAL_SCOPE, MEMBER)
    expect(keys(items)).toEqual(ALL_PAGES)
    expect(items.filter((i) => i.disabled).map((i) => i.page)).toEqual(['overview', 'issues', 'pull-requests', 'queues', 'workflows', 'settings'])
    expect(items.filter((i) => i.disabled).every((i) => i.to === '')).toBe(true)
    expect(items.filter((i) => !i.disabled).map((i) => i.to)).toEqual(['/d/graph', '/d/items', '/d/milestones', '/d/ci', '/d/repositories'])
  })
  it("greys out Settings under a namespace's All", () => {
    const settings = scopedNavItems(t, NS_ALL, MEMBER).find((i) => i.page === 'settings')
    expect(settings).toMatchObject({ disabled: true, to: '' })
  })
  it('lists each label once in every scope', () => {
    for (const scope of [GLOBAL_SCOPE, NS_ALL, PROJECT]) {
      for (const agents of [false, true]) {
        const labels = keys(scopedNavItems(t, scope, MEMBER, agents))
        expect(new Set(labels).size).toBe(labels.length)
      }
    }
  })
  it('disables an entry exactly when it has no path, in every scope', () => {
    for (const scope of [GLOBAL_SCOPE, NS_ALL, PROJECT]) {
      for (const agents of [false, true]) {
        const items = scopedNavItems(t, scope, MEMBER, agents)
        expect(items.every((i) => i.disabled === (i.to === ''))).toBe(true)
      }
    }
  })
  it("gives a customer in the scope's project Support only", () => {
    const customer: NavUser = { global_role: 'member', total_project_count: 3, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(scopedNavItems(t, PROJECT, customer, true)).toEqual([
      expect.objectContaining({ page: 'support', label: '[sidebar.support]', to: '/personal/projects/ADEVT/support', disabled: false }),
    ])
  })
  it('gives a system admin every page even for a portal project', () => {
    const admin: NavUser = { global_role: 'admin', portal_projects: [{ project_key: 'ADEVT' }] }
    expect(keys(scopedNavItems(t, PROJECT, admin))).toEqual(ALL_PAGES)
  })
  it('gives a customer-only user nothing under All', () => {
    const customerOnly: NavUser = { global_role: 'member', total_project_count: 1, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(scopedNavItems(t, GLOBAL_SCOPE, customerOnly, true)).toEqual([])
  })
  it('gives a mixed user the All entries', () => {
    const mixed: NavUser = { global_role: 'member', total_project_count: 3, portal_projects: [{ project_key: 'ADEVT' }] }
    expect(keys(scopedNavItems(t, NS_ALL, mixed))).toEqual(ALL_PAGES)
  })
})

describe('systemSettingsNavItems', () => {
  it('links the assistant skills page', () => {
    expect(systemSettingsNavItems(t).map((i) => i.to)).toContain('/admin/assistant-skills')
  })

  it('lists Assistant agents right after Assistant skills', () => {
    const to = systemSettingsNavItems(t).map((i) => i.to)
    expect(to.indexOf('/admin/assistant-agents')).toBe(to.indexOf('/admin/assistant-skills') + 1)
  })

  it('links the agent environment page only when asked to', () => {
    expect(systemSettingsNavItems(t, { agentEnv: true }).map((i) => i.to)).toContain('/admin/agent-env')
    expect(systemSettingsNavItems(t).map((i) => i.to)).not.toContain('/admin/agent-env')
    expect(systemSettingsNavItems(t, { agentEnv: false }).map((i) => i.to)).not.toContain('/admin/agent-env')
  })
})

describe('preferencesNavItems', () => {
  it('links the assistant skills page only when asked to', () => {
    expect(preferencesNavItems(t, { assistantSkills: true }).map((i) => i.to)).toContain('/preferences/assistant-skills')
    expect(preferencesNavItems(t).map((i) => i.to)).not.toContain('/preferences/assistant-skills')
    expect(preferencesNavItems(t, { assistantSkills: false }).map((i) => i.to)).not.toContain('/preferences/assistant-skills')
  })
})
