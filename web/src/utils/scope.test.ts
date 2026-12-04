import { describe, it, expect } from 'vitest'
import {
  GLOBAL_SCOPE,
  landingPath,
  pageFromPath,
  parseStoredScope,
  sameScope,
  scopeFromPath,
  scopeHome,
  scopePath,
  scopeTarget,
  serializeScope,
} from './scope'
import type { Scope, ScopePage } from './scope'

const NS: Scope = { namespace: 'personal', projectKey: null }
const PROJECT: Scope = { namespace: 'personal', projectKey: 'ADEVT' }
const DEFAULT_PROJECT: Scope = { namespace: 'default', projectKey: 'TF' }

describe('scopeFromPath', () => {
  it('reads the three levels', () => {
    expect(scopeFromPath('/d/items')).toEqual({ namespace: 'default', projectKey: null })
    expect(scopeFromPath('/personal/items')).toEqual({ namespace: 'personal', projectKey: null })
    expect(scopeFromPath('/personal/projects/ADEVT/items')).toEqual({ namespace: 'personal', projectKey: 'ADEVT' })
    expect(scopeFromPath('/d/projects/TF')).toEqual({ namespace: 'default', projectKey: 'TF' })
    expect(scopeFromPath('/personal/projects')).toEqual({ namespace: 'personal', projectKey: null })
    expect(scopeFromPath('/personal')).toEqual({ namespace: 'personal', projectKey: null })
  })

  it('returns null for unscoped paths', () => {
    for (const p of ['/', '', '/user/inbox', '/preferences/appearance', '/admin/repositories', '/portal/d/projects/TF', '/login']) {
      expect(scopeFromPath(p)).toBeNull()
    }
  })

  it('reads a namespace named like a page by position', () => {
    expect(scopeFromPath('/projects/projects/KEY/items')).toEqual({ namespace: 'projects', projectKey: 'KEY' })
    expect(scopeFromPath('/items/items')).toEqual({ namespace: 'items', projectKey: null })
  })
})

describe('pageFromPath', () => {
  it('reads list pages at each level', () => {
    expect(pageFromPath('/d/projects')).toBe('projects')
    expect(pageFromPath('/personal/settings')).toBe('settings')
    expect(pageFromPath('/personal/projects/ADEVT')).toBe('overview')
    expect(pageFromPath('/personal/projects/ADEVT/')).toBe('overview')
    expect(pageFromPath('/personal/projects/ADEVT/workflows')).toBe('workflows')
  })

  it('collapses detail routes and drops project-only oddities', () => {
    expect(pageFromPath('/d/projects/TF/items/42')).toBe('items')
    expect(pageFromPath('/d/projects/TF/queues/abc/items')).toBe('queues')
    expect(pageFromPath('/d/projects/TF/repositories/abc/blob/main/src/a.ts')).toBe('repositories')
    expect(pageFromPath('/d/projects/TF/support')).toBeNull()
    expect(pageFromPath('/d/projects/TF/teams/abc')).toBeNull()
    expect(pageFromPath('/personal')).toBeNull()
    expect(pageFromPath('/d/nonsense')).toBeNull()
    expect(pageFromPath('/user/inbox')).toBeNull()
  })
})

/** Every page at every level: the design's table, with null where a page doesn't exist. */
const TABLE: [Scope, ScopePage, string | null][] = [
  [GLOBAL_SCOPE, 'projects', '/d/projects'],
  [GLOBAL_SCOPE, 'overview', null],
  [GLOBAL_SCOPE, 'items', '/d/items'],
  [GLOBAL_SCOPE, 'milestones', '/d/milestones'],
  [GLOBAL_SCOPE, 'repositories', '/d/repositories'],
  [GLOBAL_SCOPE, 'agents', '/d/agents'],
  [GLOBAL_SCOPE, 'queues', null],
  [GLOBAL_SCOPE, 'workflows', null],
  [GLOBAL_SCOPE, 'settings', null],
  [NS, 'projects', '/personal/projects'],
  [NS, 'overview', null],
  [NS, 'items', '/personal/items'],
  [NS, 'milestones', '/personal/milestones'],
  [NS, 'repositories', '/personal/repositories'],
  [NS, 'agents', '/personal/agents'],
  [NS, 'queues', null],
  [NS, 'workflows', null],
  [NS, 'settings', '/personal/settings'],
  [PROJECT, 'projects', null],
  [PROJECT, 'overview', '/personal/projects/ADEVT'],
  [PROJECT, 'items', '/personal/projects/ADEVT/items'],
  [PROJECT, 'milestones', '/personal/projects/ADEVT/milestones'],
  [PROJECT, 'repositories', '/personal/projects/ADEVT/repositories'],
  [PROJECT, 'agents', '/personal/projects/ADEVT/agents'],
  [PROJECT, 'queues', '/personal/projects/ADEVT/queues'],
  [PROJECT, 'workflows', '/personal/projects/ADEVT/workflows'],
  [PROJECT, 'settings', '/personal/projects/ADEVT/settings'],
  [DEFAULT_PROJECT, 'projects', null],
  [DEFAULT_PROJECT, 'overview', '/d/projects/TF'],
  [DEFAULT_PROJECT, 'items', '/d/projects/TF/items'],
  [DEFAULT_PROJECT, 'settings', '/d/projects/TF/settings'],
]

describe('scopePath', () => {
  it('maps every page at every level', () => {
    for (const [scope, page, path] of TABLE) {
      expect(scopePath(scope, page), `${scope.namespace}/${scope.projectKey ?? 'All'} ${page}`).toBe(path)
    }
  })

  it('round-trips with scopeFromPath and pageFromPath', () => {
    for (const [scope, page, path] of TABLE) {
      if (path === null) continue
      expect(scopeFromPath(path)).toEqual(scope)
      expect(pageFromPath(path)).toBe(page)
    }
  })
})

describe('scopeTarget', () => {
  it('keeps the page when it exists and falls back to items', () => {
    expect(scopeTarget(NS, 'milestones')).toBe('/personal/milestones')
    expect(scopeTarget(NS, 'workflows')).toBe('/personal/items')
    expect(scopeTarget(GLOBAL_SCOPE, 'settings')).toBe('/d/items')
    expect(scopeTarget(PROJECT, 'projects')).toBe('/personal/projects/ADEVT/items')
    expect(scopeTarget(PROJECT, null)).toBe('/personal/projects/ADEVT/items')
  })
})

describe('scopeHome', () => {
  it('opens a project on its overview and anything else on its projects list', () => {
    expect(scopeHome(PROJECT)).toBe('/personal/projects/ADEVT')
    expect(scopeHome(NS)).toBe('/personal/projects')
    expect(scopeHome(GLOBAL_SCOPE)).toBe('/d/projects')
  })
})

describe('sameScope', () => {
  it('compares namespace and project', () => {
    expect(sameScope(PROJECT, { namespace: 'personal', projectKey: 'ADEVT' })).toBe(true)
    expect(sameScope(PROJECT, NS)).toBe(false)
    expect(sameScope({ namespace: 'other', projectKey: 'ADEVT' }, PROJECT)).toBe(false)
  })
})

describe('stored scope', () => {
  it('round-trips', () => {
    expect(parseStoredScope(serializeScope(PROJECT))).toEqual(PROJECT)
    expect(parseStoredScope(serializeScope(GLOBAL_SCOPE))).toEqual(GLOBAL_SCOPE)
  })

  it('rejects garbled stored scopes', () => {
    for (const raw of [
      null,
      '',
      'personal',
      '{',
      '[]',
      '42',
      'null',
      '{}',
      '{"namespace":""}',
      '{"namespace":5,"projectKey":null}',
      '{"namespace":"personal","projectKey":7}',
      '{"namespace":"../admin","projectKey":null}',
      '{"namespace":"a/b","projectKey":null}',
      '{"namespace":"personal","projectKey":"X/Y"}',
    ]) {
      expect(parseStoredScope(raw), String(raw)).toBeNull()
    }
  })
})

describe('landingPath', () => {
  const projects = [{ key: 'K', namespace_slug: 'a' }, { key: 'K', namespace_slug: 'b' }, { key: 'D' }]

  it('opens a remembered project that still exists in its own namespace', () => {
    expect(landingPath({ namespace: 'b', projectKey: 'K' }, projects)).toBe('/b/projects/K')
    expect(landingPath({ namespace: 'default', projectKey: 'D' }, projects)).toBe('/d/projects/D')
  })

  it('falls back to the namespace when the project is gone or unknown', () => {
    expect(landingPath({ namespace: 'c', projectKey: 'K' }, projects)).toBe('/c/projects')
    expect(landingPath({ namespace: 'a', projectKey: 'GONE' }, projects)).toBe('/a/projects')
    expect(landingPath({ namespace: 'a', projectKey: 'K' }, null)).toBe('/a/projects')
    expect(landingPath({ namespace: 'a', projectKey: null }, projects)).toBe('/a/projects')
  })

  it('falls back to Global when the remembered namespace is not one the user can open', () => {
    const open = ['default', 'a', 'b']
    // Deleted, renamed or mistyped (`/inbox` matches `/:namespace`).
    expect(landingPath({ namespace: 'gone', projectKey: 'K' }, projects, open)).toBe('/d/projects')
    expect(landingPath({ namespace: 'inbox', projectKey: null }, projects, open)).toBe('/d/projects')
    // Namespaces disabled: the caller passes no namespaces, and only Global opens.
    expect(landingPath({ namespace: 'b', projectKey: 'K' }, projects, [])).toBe('/d/projects')
  })

  it('keeps an openable namespace and always keeps Global', () => {
    expect(landingPath({ namespace: 'b', projectKey: 'K' }, projects, ['default', 'b'])).toBe('/b/projects/K')
    expect(landingPath({ namespace: 'b', projectKey: 'GONE' }, projects, ['default', 'b'])).toBe('/b/projects')
    expect(landingPath({ namespace: 'default', projectKey: 'D' }, projects, [])).toBe('/d/projects/D')
    // Unknown (logged out, or the list failed): the namespace isn't judged.
    expect(landingPath({ namespace: 'gone', projectKey: null }, null, null)).toBe('/gone/projects')
  })
})
