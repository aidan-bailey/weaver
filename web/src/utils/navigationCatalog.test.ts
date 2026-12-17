import { describe, it, expect } from 'vitest'
import { buildNavigationCatalog } from './navigationCatalog'
import type { CatalogNamespace, NavigationCatalogInput, NavigationEntry } from './navigationCatalog'
import { matchNavigationItems } from './navigationSearch'
import * as sidebarNav from './sidebarNav'
import { preferencesNavItems, scopedNavItems, systemSettingsNavItems, userNavItems } from './sidebarNav'
import type { NavUser, SidebarNavItem } from './sidebarNav'
import { GLOBAL_SCOPE } from './scope'
import type { Scope } from './scope'

/** Stand-in for i18next's `t`: echoes the key so tests assert on keys, not copy. */
function keyEcho(key: string, params?: Record<string, unknown>): string {
  return params && 'name' in params ? `${key}(${String(params.name)})` : key
}

/** Stand-in locale, to prove labels really come from `t`. */
const FRENCH: Record<string, string> = {
  'sidebar.overview': "Vue d'ensemble",
  'sidebar.items': 'Éléments',
  'preferences.sidebar.profile': 'Profil',
  'user.sidebar.inbox': 'Boîte de réception',
}

function frenchT(key: string, params?: Record<string, unknown>): string {
  return FRENCH[key] ?? keyEcho(key, params)
}

const DEFAULT_NS: CatalogNamespace = {
  slug: 'default',
  display_name: 'Public',
  icon: 'building2',
  color: 'slate',
  is_default: true,
}

const TEAM_NS: CatalogNamespace = {
  slug: 'acme',
  display_name: 'Acme',
  icon: 'rocket',
  color: 'indigo',
  is_default: false,
}

const TF: Scope = { namespace: 'default', projectKey: 'TF' }

const MEMBER: NavUser = { global_role: 'member', total_project_count: 3 }
const ADMIN: NavUser = { global_role: 'admin', total_project_count: 3 }

function build(overrides: Partial<NavigationCatalogInput> = {}): NavigationEntry[] {
  return buildNavigationCatalog({
    t: keyEcho,
    p: (path) => `/d${path}`,
    toSegment: (slug) => (slug === 'default' ? 'd' : slug),
    user: MEMBER,
    scope: GLOBAL_SCOPE,
    namespaces: [],
    ...overrides,
  })
}

const labels = (entries: NavigationEntry[]) => entries.map((e) => e.label)
const inGroup = (entries: NavigationEntry[], group: NavigationEntry['group']) =>
  entries.filter((e) => e.group === group)
const routes = (entries: NavigationEntry[]) => entries.map((e) => (e.target.kind === 'route' ? e.target.to : ''))

describe('buildNavigationCatalog — scope pages', () => {
  it("lists the pages of the scope's project", () => {
    const scope = inGroup(build({ scope: TF }), 'scope')
    expect(labels(scope)).toEqual([
      'sidebar.overview',
      'sidebar.graph',
      'sidebar.items',
      'sidebar.milestones',
      'sidebar.issues',
      'sidebar.pullRequests',
      'sidebar.ci',
      'sidebar.repositories',
      'sidebar.queues',
      'sidebar.workflows',
      'sidebar.settings',
    ])
    expect(scope[0].target).toEqual({ kind: 'route', to: '/d/projects/TF' })
    expect(scope[1].target).toEqual({ kind: 'route', to: '/d/projects/TF/graph' })
    expect(scope[2].target).toEqual({ kind: 'route', to: '/d/projects/TF/items' })
    expect(scope[7].target).toEqual({ kind: 'route', to: '/d/projects/TF/repositories' })
  })

  it('lists Agents between Repositories and Queues when agents are enabled', () => {
    const scope = inGroup(build({ scope: TF, agentsEnabled: true }), 'scope')
    expect(labels(scope)).toEqual([
      'sidebar.overview',
      'sidebar.graph',
      'sidebar.items',
      'sidebar.milestones',
      'sidebar.issues',
      'sidebar.pullRequests',
      'sidebar.ci',
      'sidebar.repositories',
      'sidebar.agents',
      'sidebar.queues',
      'sidebar.workflows',
      'sidebar.settings',
    ])
    expect(scope[8].target).toEqual({ kind: 'route', to: '/d/projects/TF/agents' })
  })

  it('lists Agents for a user with the assistant while loom is off', () => {
    const scope = inGroup(build({ scope: TF, user: ADMIN, assistant: true }), 'scope')
    expect(routes(scope)).toContain('/d/projects/TF/agents')
  })

  it('leaves Agents out while agents are disabled', () => {
    const scope = inGroup(build({ scope: TF, agentsEnabled: false }), 'scope')
    expect(routes(scope)).not.toContain('/d/projects/TF/agents')
  })

  it('lists only the pages that work under All, with no project-only ones', () => {
    const scope = inGroup(build(), 'scope')
    expect(labels(scope)).toEqual(['sidebar.graph', 'sidebar.items', 'sidebar.milestones', 'sidebar.ci', 'sidebar.repositories'])
    expect(routes(scope)).toEqual(['/d/graph', '/d/items', '/d/milestones', '/d/ci', '/d/repositories'])
    expect(labels(scope)).not.toContain('sidebar.overview')
    expect(labels(scope)).not.toContain('sidebar.issues')
    expect(labels(scope)).not.toContain('sidebar.pullRequests')
    expect(labels(scope)).not.toContain('sidebar.queues')
    expect(labels(scope)).not.toContain('sidebar.workflows')
    expect(labels(scope)).not.toContain('sidebar.settings')
  })

  it("lists a namespace's pages under its All, with Settings only as a namespace row", () => {
    const entries = build({ scope: { namespace: 'acme', projectKey: null }, namespaces: [TEAM_NS] })
    expect(routes(inGroup(entries, 'scope'))).toEqual(['/acme/graph', '/acme/items', '/acme/milestones', '/acme/ci', '/acme/repositories'])
    const settings = entries.filter((e) => e.target.kind === 'route' && e.target.to === '/acme/settings')
    expect(settings.map((e) => e.group)).toEqual(['namespace'])
  })

  it('gives a customer in that project Support and nothing else', () => {
    const customer: NavUser = {
      global_role: 'member',
      total_project_count: 5,
      portal_projects: [{ project_key: 'TF' }],
    }
    const scope = inGroup(build({ user: customer, scope: TF }), 'scope')
    expect(labels(scope)).toEqual(['sidebar.support'])
    expect(scope[0].target).toEqual({ kind: 'route', to: '/d/projects/TF/support' })
  })

  it('is empty for a user who is a customer in every project, under All', () => {
    const customerOnly: NavUser = {
      global_role: 'member',
      total_project_count: 1,
      portal_projects: [{ project_key: 'TF' }],
    }
    expect(inGroup(build({ user: customerOnly, agentsEnabled: true }), 'scope')).toEqual([])
  })

  it('lists each page once', () => {
    const scope = labels(inGroup(build({ scope: TF, agentsEnabled: true }), 'scope'))
    expect(new Set(scope).size).toBe(scope.length)
  })

  it('gives a system admin the full sections even for a portal project', () => {
    const adminCustomer: NavUser = {
      global_role: 'admin',
      total_project_count: 5,
      portal_projects: [{ project_key: 'TF' }],
    }
    const scope = inGroup(build({ user: adminCustomer, scope: TF }), 'scope')
    expect(labels(scope)).toContain('sidebar.overview')
    expect(labels(scope)).not.toContain('sidebar.support')
  })

  it('carries the sidebar icon for every entry', () => {
    for (const entry of build({ scope: TF, namespaces: [DEFAULT_NS, TEAM_NS] })) {
      expect(entry.icon).toBeTruthy()
    }
  })

  it('gives every entry a unique id', () => {
    const entries = build({
      user: ADMIN,
      scope: TF,
      namespaces: [DEFAULT_NS, TEAM_NS],
    })
    expect(new Set(entries.map((e) => e.id)).size).toBe(entries.length)
  })
})

describe('buildNavigationCatalog — user pages', () => {
  it('lists Projects, Inbox, Watchlist and Feed', () => {
    expect(labels(inGroup(build(), 'user'))).toEqual([
      'sidebar.projects',
      'user.sidebar.inbox',
      'user.sidebar.watchlist',
      'user.sidebar.feed',
    ])
  })

  it('hides the personal pages for a user who is a customer in every project', () => {
    const customerOnly: NavUser = {
      global_role: 'member',
      total_project_count: 1,
      portal_projects: [{ project_key: 'TF' }],
    }
    // Projects survives the gate — AppSidebar links it for customers too.
    expect(labels(inGroup(build({ user: customerOnly }), 'user'))).toEqual(['sidebar.projects'])
  })

  it('adds Agent workspace after Feed while agents are enabled', () => {
    const user = inGroup(build({ agentsEnabled: true }), 'user')
    expect(labels(user).slice(-2)).toEqual(['user.sidebar.feed', 'agentWorkspace.title'])
    expect(user.at(-1)!.target).toEqual({ kind: 'route', to: '/user/agents' })
  })

  it("lists Agent workspace once, under the sidebar's id", () => {
    for (const input of [{ agentsEnabled: true }, { user: ADMIN, assistant: true }]) {
      const entries = build(input).filter((e) => e.target.kind === 'route' && e.target.to === '/user/agents')
      expect(entries.map((e) => e.id)).toEqual(['user:/user/agents'])
    }
  })

  it('has no Agent workspace entry with neither loom nor the assistant', () => {
    const routes = build({ agentsEnabled: false, assistant: false }).map((e) => (e.target.kind === 'route' ? e.target.to : ''))
    expect(routes).not.toContain('/user/agents')
  })

  it('adds Agent workspace for a user with the assistant', () => {
    expect(labels(inGroup(build({ user: ADMIN, assistant: true }), 'user'))).toContain('agentWorkspace.title')
  })

  it('leaves Agent workspace out while agents are disabled', () => {
    expect(labels(inGroup(build({ agentsEnabled: false }), 'user'))).not.toContain('agentWorkspace.title')
  })

  it('hides Agent workspace from a user who is a customer in every project', () => {
    const customerOnly: NavUser = { global_role: 'member', total_project_count: 1, portal_projects: [{ project_key: 'TF' }] }
    expect(labels(inGroup(build({ user: customerOnly, agentsEnabled: true }), 'user'))).toEqual(['sidebar.projects'])
  })
})

describe('buildNavigationCatalog — the project list', () => {
  const projectsRow = (entries: NavigationEntry[]) =>
    entries.find((e) => e.label === 'sidebar.projects')

  it('routes to the namespace-prefixed project list', () => {
    expect(projectsRow(build())?.target).toEqual({ kind: 'route', to: '/d/projects' })
  })

  it('is present under All — the palette is the only way there', () => {
    const entries = build()
    expect(projectsRow(entries)?.group).toBe('user')
  })

  it("is present under a project, and is not one of the scope's pages", () => {
    const entries = build({ scope: TF })
    expect(projectsRow(entries)?.group).toBe('user')
    expect(labels(inGroup(entries, 'scope'))).not.toContain('sidebar.projects')
  })

  it('is matchable by name from the very first character', () => {
    expect(labels(matchNavigationItems(build(), 'sidebar.proj'))).toEqual(['sidebar.projects'])
  })
})

describe('buildNavigationCatalog — preferences', () => {
  it('lists the five preferences pages for every user', () => {
    expect(labels(inGroup(build(), 'preferences'))).toEqual([
      'preferences.sidebar.profile',
      'preferences.sidebar.general',
      'preferences.sidebar.appearance',
      'preferences.sidebar.notifications',
      'preferences.sidebar.authentication',
    ])
  })

  it('adds assistant skills for a system admin only', () => {
    expect(labels(inGroup(build({ user: ADMIN }), 'preferences'))).toContain('preferences.sidebar.assistantSkills')
    expect(labels(inGroup(build({ user: MEMBER }), 'preferences'))).not.toContain('preferences.sidebar.assistantSkills')
    expect(labels(inGroup(build({ user: null }), 'preferences'))).not.toContain('preferences.sidebar.assistantSkills')
  })
})

describe('buildNavigationCatalog — system admin gate', () => {
  it('includes System Settings for a system admin', () => {
    const admin = inGroup(build({ user: ADMIN }), 'admin')
    expect(labels(admin)).toEqual([
      'admin.sidebar.general',
      'admin.sidebar.directory',
      'admin.sidebar.workflows',
      'admin.sidebar.authentication',
      'admin.sidebar.apiKeys',
      'admin.sidebar.integrations',
      'admin.sidebar.repositories',
      'admin.sidebar.features',
      'admin.sidebar.labels',
      'admin.sidebar.assistantSkills',
      'admin.sidebar.assistantAgents',
      'admin.sidebar.logs',
    ])
    expect(admin[4].target).toEqual({ kind: 'route', to: '/admin/api-keys' })
    expect(admin[8].target).toEqual({ kind: 'route', to: '/admin/labels' })
  })

  it('lists the agent environment page for an admin only while the agents are on', () => {
    const on = labels(inGroup(build({ user: ADMIN, agentsEnabled: true }), 'admin'))
    expect(on).toContain('admin.sidebar.agentEnv')
    expect(on.indexOf('admin.sidebar.agentEnv')).toBe(on.indexOf('admin.sidebar.labels') + 1)
    expect(labels(inGroup(build({ user: ADMIN, agentsEnabled: false }), 'admin'))).not.toContain('admin.sidebar.agentEnv')
    expect(labels(inGroup(build({ user: ADMIN }), 'admin'))).not.toContain('admin.sidebar.agentEnv')
  })

  it('keeps the agent environment page on loom alone', () => {
    // With loom on the entry shows; the assistant alone, with loom off, leaves it out while the scope's Agents pages stay.
    expect(labels(inGroup(build({ user: ADMIN, agentsEnabled: true }), 'admin'))).toContain('admin.sidebar.agentEnv')
    const assistantOnly = build({ user: ADMIN, scope: TF, agentsEnabled: false, assistant: true })
    expect(labels(inGroup(assistantOnly, 'admin'))).not.toContain('admin.sidebar.agentEnv')
    expect(routes(inGroup(assistantOnly, 'scope'))).toContain('/d/projects/TF/agents')
    expect(labels(inGroup(build({ user: ADMIN, assistant: true }), 'admin'))).not.toContain('admin.sidebar.agentEnv')
  })

  it('omits System Settings for a non-admin, and for no user at all', () => {
    expect(inGroup(build({ user: MEMBER }), 'admin')).toEqual([])
    expect(inGroup(build({ user: null }), 'admin')).toEqual([])
    expect(inGroup(build({ user: undefined }), 'admin')).toEqual([])
  })

  it('never leaks an /admin route into a member catalog', () => {
    const entries = build({ user: MEMBER, scope: TF, namespaces: [DEFAULT_NS, TEAM_NS] })
    const routes = entries.flatMap((e) => (e.target.kind === 'route' ? [e.target.to] : []))
    expect(routes.filter((r) => r.startsWith('/admin'))).toEqual([])
  })
})

describe('buildNavigationCatalog — namespaces', () => {
  it('adds a switch row per namespace that calls setActiveNamespace', () => {
    const ns = inGroup(build({ namespaces: [DEFAULT_NS, TEAM_NS] }), 'namespace')
    expect(ns[0].label).toBe('palette.nav.switchToNamespace(Public)')
    expect(ns[0].target).toEqual({ kind: 'namespace', slug: 'default' })
    expect(ns[0].namespace).toEqual({ slug: 'default', icon: 'building2', color: 'slate' })

    const acmeSwitch = ns.find((e) => e.target.kind === 'namespace' && e.target.slug === 'acme')
    expect(acmeSwitch?.label).toBe('palette.nav.switchToNamespace(Acme)')
  })

  it('adds a Settings row for a non-default namespace', () => {
    const ns = inGroup(build({ namespaces: [TEAM_NS] }), 'namespace')
    expect(labels(ns)).toEqual([
      'palette.nav.switchToNamespace(Acme)',
      'palette.nav.namespaceSettings(Acme)',
    ])
    expect(ns[1].target).toEqual({ kind: 'route', to: '/acme/settings' })
  })

  it('omits the Settings row for the default namespace', () => {
    const ns = inGroup(build({ namespaces: [DEFAULT_NS] }), 'namespace')
    expect(labels(ns)).toEqual(['palette.nav.switchToNamespace(Public)'])
    expect(ns.every((e) => e.target.kind === 'namespace')).toBe(true)
  })

  it('adds nothing when the user has no namespaces', () => {
    expect(inGroup(build({ namespaces: [] }), 'namespace')).toEqual([])
  })
})

describe('buildNavigationCatalog — translation', () => {
  it('takes labels from t, so a locale switch changes what matches', () => {
    const english = build({ scope: TF })
    const french = build({ t: frenchT, scope: TF })

    expect(labels(french)).toContain("Vue d'ensemble")
    expect(labels(french)).toContain('Éléments')
    expect(labels(french)).toContain('Profil')

    // "Éléments" is only reachable in French; "sidebar.items" only in English.
    expect(matchNavigationItems(french, 'elem')).toHaveLength(1)
    expect(matchNavigationItems(english, 'elem')).toHaveLength(0)
    expect(matchNavigationItems(english, 'sidebar.items')).toHaveLength(1)
  })

  it('matches accented translated labels without the accents', () => {
    const french = build({ t: frenchT })
    expect(labels(matchNavigationItems(french, 'boite'))).toEqual(['Boîte de réception'])
  })
})

/**
 * The rule from CLAUDE.md — every sidebar destination is reachable from the
 * palette — holds by construction *within* a builder: `buildNavigationCatalog`
 * maps the very array the sidebar renders, so a page added to `scopedNavItems`
 * cannot go missing. What is not automatic is the wiring: a brand-new sidebar
 * section means a brand-new builder in `sidebarNav`, and nothing stops it from
 * being rendered by a sidebar and never handed to the catalog. That is the gap
 * these two tests close.
 */
describe('every shared sidebar builder is wired into the catalog', () => {
  /**
   * How to call each builder with the same arguments the catalog uses. A
   * builder missing from here fails the first test — which is the point: you
   * cannot add a sidebar section without deciding whether the palette lists it.
   */
  const builderCalls: Record<string, () => SidebarNavItem[]> = {
    // A project scope disables nothing, so every destination is in the catalog.
    scopedNavItems: () => scopedNavItems(keyEcho, TF, ADMIN, true),
    userNavItems: () => userNavItems(keyEcho, { agentWorkspace: true }),
    preferencesNavItems: () => preferencesNavItems(keyEcho, { assistantSkills: true }),
    systemSettingsNavItems: () => systemSettingsNavItems(keyEcho, { agentEnv: true }),
  }

  it('covers every *NavItems builder sidebarNav exports', () => {
    const exported = Object.entries(sidebarNav)
      .filter(([name, value]) => name.endsWith('NavItems') && typeof value === 'function')
      .map(([name]) => name)
    expect(exported.sort()).toEqual(Object.keys(builderCalls).sort())
  })

  it('lists every destination those builders produce', () => {
    // An admin in a project sees every group at once.
    const routes = build({ user: ADMIN, scope: TF, agentsEnabled: true }).flatMap((e) =>
      e.target.kind === 'route' ? [e.target.to] : [],
    )
    for (const [name, call] of Object.entries(builderCalls)) {
      for (const item of call()) {
        expect(routes, `${name} → ${item.to} is missing from the catalog`).toContain(item.to)
      }
    }
  })
})
