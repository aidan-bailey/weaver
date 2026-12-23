import { describe, it, expect } from 'vitest'
import { pageTitle } from './pageTitle'
import { buildNavigationCatalog } from './navigationCatalog'
import type { NavUser } from './sidebarNav'
import { GLOBAL_SCOPE } from './scope'
import type { Scope } from './scope'

const LABELS: Record<string, string> = {
  'sidebar.projects': 'Projects',
  'sidebar.overview': 'Overview',
  'sidebar.items': 'Items',
  'sidebar.pullRequests': 'Pull requests',
  'sidebar.settings': 'Settings',
  'sidebar.support': 'Support',
  'user.sidebar.inbox': 'Inbox',
  'preferences.sidebar.profile': 'Profile',
  'admin.sidebar.logs': 'Server logs',
}

const ADMIN: NavUser = { global_role: 'admin', total_project_count: 3 }
const WEB: Scope = { namespace: 'default', projectKey: 'WEB' }

function titleOf(pathname: string, { scope = GLOBAL_SCOPE, section, user = ADMIN, brandName = 'Weaver' }: {
  scope?: Scope
  section?: string
  user?: NavUser
  brandName?: string
} = {}) {
  const entries = buildNavigationCatalog({
    t: (key, params) => LABELS[key] ?? (key === 'palette.nav.namespaceSettings' ? `${String(params?.name)} settings` : key),
    p: (path) => `/d${path}`,
    toSegment: (slug) => (slug === 'default' ? 'd' : slug),
    user,
    scope,
    namespaces: [{ slug: 'acme', display_name: 'Acme', icon: 'rocket', color: 'indigo', is_default: false }],
  })
  return pageTitle({ pathname, entries, section, brandName })
}

describe('pageTitle', () => {
  it('names a project page after its entry and the project', () => {
    expect(titleOf('/d/projects/WEB/items', { scope: WEB, section: 'WEB' })).toBe('Items · WEB - Weaver')
    expect(titleOf('/d/projects/WEB', { scope: WEB, section: 'WEB' })).toBe('Overview · WEB - Weaver')
  })

  it('names a detail page after its list', () => {
    expect(titleOf('/d/projects/WEB/pull-requests/0b7e/1', { scope: WEB, section: 'WEB' })).toBe('Pull requests · WEB - Weaver')
  })

  it('names a page with no entry of its own after the project alone, not after the project list or the overview', () => {
    expect(titleOf('/d/projects/WEB/teams/42', { scope: WEB, section: 'WEB' })).toBe('WEB - Weaver')
  })

  it('matches whole path segments', () => {
    expect(titleOf('/d/itemsish')).toBe('Weaver')
  })

  it('names pages outside a project', () => {
    expect(titleOf('/d/projects')).toBe('Projects - Weaver')
    expect(titleOf('/d/items')).toBe('Items - Weaver')
    expect(titleOf('/user/inbox', { scope: WEB })).toBe('Inbox - Weaver')
    expect(titleOf('/acme/settings', { scope: { namespace: 'acme', projectKey: null } })).toBe('Acme settings - Weaver')
    expect(titleOf('/preferences/profile', { section: 'User Preferences' })).toBe('Profile · User Preferences - Weaver')
    expect(titleOf('/admin/logs', { section: 'System Settings' })).toBe('Server logs · System Settings - Weaver')
  })

  it("names a customer's ticket after Support, the only page a customer has", () => {
    const user: NavUser = { portal_projects: [{ project_key: 'WEB' }], total_project_count: 1 }
    expect(titleOf('/d/projects/WEB/support/21', { scope: WEB, section: 'WEB', user })).toBe('Support · WEB - Weaver')
  })

  it("leaves a work item's page to name itself, and only that page", () => {
    expect(titleOf('/d/projects/WEB/items/12', { scope: WEB, section: 'WEB' })).toBeNull()
    expect(titleOf('/acme/projects/WEB/items/12/', { scope: WEB, section: 'WEB' })).toBeNull()
    expect(titleOf('/d/projects/WEB/items/new', { scope: WEB, section: 'WEB' })).toBe('Items · WEB - Weaver')
  })

  it('ends in the brand name, or is only that', () => {
    expect(titleOf('/d/items', { brandName: 'Acme Desk' })).toBe('Items - Acme Desk')
    expect(titleOf('/nowhere', { brandName: 'Acme Desk' })).toBe('Acme Desk')
  })
})
