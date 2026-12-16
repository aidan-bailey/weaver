import { describe, it, expect } from 'vitest'
import {
  GLOBAL_SCOPE,
  SCOPE_SWITCH_STATE,
  carryParams,
  isScopeSwitch,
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
    expect(pageFromPath('/d/projects/TF/issues/0193b3a0-0000-7000-8000-000000000001/7')).toBe('issues')
    expect(pageFromPath('/d/projects/TF/pull-requests/0193b3a0-0000-7000-8000-000000000001/7')).toBe('pull-requests')
    expect(pageFromPath('/d/projects/TF/ci/0193b3a0-0000-7000-8000-000000000001/41234567890')).toBe('ci')
    expect(pageFromPath('/personal/projects/ADEVT/ci/0193b3a0-0000-7000-8000-000000000001/41234567890')).toBe('ci')
    expect(pageFromPath('/personal/ci/0193b3a0-0000-7000-8000-000000000001/41234567890')).toBe('ci')
    expect(pageFromPath('/d/ci/0193b3a0-0000-7000-8000-000000000001/41234567890')).toBe('ci')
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
  [GLOBAL_SCOPE, 'graph', '/d/graph'],
  [GLOBAL_SCOPE, 'items', '/d/items'],
  [GLOBAL_SCOPE, 'milestones', '/d/milestones'],
  [GLOBAL_SCOPE, 'issues', null],
  [GLOBAL_SCOPE, 'pull-requests', null],
  [GLOBAL_SCOPE, 'ci', '/d/ci'],
  [GLOBAL_SCOPE, 'repositories', '/d/repositories'],
  [GLOBAL_SCOPE, 'agents', '/d/agents'],
  [GLOBAL_SCOPE, 'queues', null],
  [GLOBAL_SCOPE, 'workflows', null],
  [GLOBAL_SCOPE, 'settings', null],
  [NS, 'projects', '/personal/projects'],
  [NS, 'overview', null],
  [NS, 'graph', '/personal/graph'],
  [NS, 'items', '/personal/items'],
  [NS, 'milestones', '/personal/milestones'],
  [NS, 'issues', null],
  [NS, 'pull-requests', null],
  [NS, 'ci', '/personal/ci'],
  [NS, 'repositories', '/personal/repositories'],
  [NS, 'agents', '/personal/agents'],
  [NS, 'queues', null],
  [NS, 'workflows', null],
  [NS, 'settings', '/personal/settings'],
  [PROJECT, 'projects', null],
  [PROJECT, 'overview', '/personal/projects/ADEVT'],
  [PROJECT, 'graph', '/personal/projects/ADEVT/graph'],
  [PROJECT, 'items', '/personal/projects/ADEVT/items'],
  [PROJECT, 'milestones', '/personal/projects/ADEVT/milestones'],
  [PROJECT, 'issues', '/personal/projects/ADEVT/issues'],
  [PROJECT, 'pull-requests', '/personal/projects/ADEVT/pull-requests'],
  [PROJECT, 'ci', '/personal/projects/ADEVT/ci'],
  [PROJECT, 'repositories', '/personal/projects/ADEVT/repositories'],
  [PROJECT, 'agents', '/personal/projects/ADEVT/agents'],
  [PROJECT, 'queues', '/personal/projects/ADEVT/queues'],
  [PROJECT, 'workflows', '/personal/projects/ADEVT/workflows'],
  [PROJECT, 'settings', '/personal/projects/ADEVT/settings'],
  [DEFAULT_PROJECT, 'projects', null],
  [DEFAULT_PROJECT, 'overview', '/d/projects/TF'],
  [DEFAULT_PROJECT, 'graph', '/d/projects/TF/graph'],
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
    expect(scopeTarget(NS, 'issues')).toBe('/personal/items')
    expect(scopeTarget(NS, 'pull-requests')).toBe('/personal/items')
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

describe('carryParams', () => {
  const q = (s: string) => Object.fromEntries(new URLSearchParams(s))
  const GLOBAL: Scope = { namespace: 'default', projectKey: null }
  const NS1: Scope = { namespace: 'acme', projectKey: null }
  const NS2: Scope = { namespace: 'beta', projectKey: null }
  const PA: Scope = { namespace: 'acme', projectKey: 'ALPHA' }
  const PB: Scope = { namespace: 'acme', projectKey: 'BRAVO' }
  const PD: Scope = { namespace: 'default', projectKey: 'DELTA' }

  it('carries nothing from a page other than items', () => {
    expect(carryParams(NS1, PA, 'milestones', 'view=board')).toBe('')
    expect(carryParams(NS1, PA, null, 'view=board')).toBe('')
  })

  it('carries nothing when the source has no params', () => {
    expect(carryParams(NS1, PA, 'items', '')).toBe('')
  })

  it('carries search, view, type, priority and sort at every level', () => {
    const pairs: [Scope, Scope][] = [
      [NS1, PA],
      [PA, NS1],
      [PA, PB],
      [GLOBAL, NS1],
      [NS1, GLOBAL],
    ]
    for (const [a, b] of pairs) {
      expect(q(carryParams(a, b, 'items', 'q=bug&view=board&type=task&priority=high&sort=title&order=asc'))).toEqual({
        q: 'bug',
        view: 'board',
        type: 'task',
        priority: 'high',
        sort: 'title',
        order: 'asc',
      })
    }
  })

  it('carries the complexity filter at every level', () => {
    const pairs: [Scope, Scope][] = [[NS1, PA], [PA, NS1], [PA, PB], [GLOBAL, NS1], [NS1, GLOBAL]]
    for (const [a, b] of pairs) {
      expect(q(carryParams(a, b, 'items', 'complexity=low,none'))).toEqual({ complexity: 'low,none' })
    }
  })

  it('accepts a leading question mark', () => {
    expect(q(carryParams(NS1, PA, 'items', '?view=board'))).toEqual({ view: 'board' })
  })

  it("keeps only me and unassigned of an assignee filter, under the target page's name", () => {
    expect(q(carryParams(PA, NS1, 'items', 'assignee=me,u-123,unassigned'))).toEqual({ assignees: 'me,unassigned' })
    expect(q(carryParams(NS1, PA, 'items', 'assignees=me'))).toEqual({ assignee: 'me' })
    expect(q(carryParams(PA, PB, 'items', 'assignee=u-123'))).toEqual({})
    expect(q(carryParams(PA, PB, 'items', 'assignee=unassigned'))).toEqual({ assignee: 'unassigned' })
  })

  it('carries status categories between namespace-level pages only', () => {
    expect(q(carryParams(GLOBAL, NS1, 'items', 'status_category=todo,done'))).toEqual({ status_category: 'todo,done' })
    expect(q(carryParams(NS1, PA, 'items', 'status_category=todo'))).toEqual({})
    expect(q(carryParams(PA, NS1, 'items', 'status=open'))).toEqual({})
    expect(q(carryParams(PA, PB, 'items', 'status=open'))).toEqual({})
  })

  it('carries milestone and repository IDs only into a scope that contains the old one', () => {
    const both = { milestones: 'm1', repositories: 'r1' }
    expect(q(carryParams(PA, NS1, 'items', 'milestone=m1&repositories=r1'))).toEqual(both)
    expect(q(carryParams(PA, GLOBAL, 'items', 'milestone=m1&repositories=r1'))).toEqual(both)
    expect(q(carryParams(PD, GLOBAL, 'items', 'milestone=m1'))).toEqual({ milestones: 'm1' })
    expect(q(carryParams(NS1, GLOBAL, 'items', 'milestones=m1&repositories=r1'))).toEqual(both)
    expect(q(carryParams(GLOBAL, NS1, 'items', 'milestones=m1'))).toEqual({})
    expect(q(carryParams(NS1, NS2, 'items', 'milestones=m1'))).toEqual({})
    expect(q(carryParams(PA, PB, 'items', 'milestone=m1'))).toEqual({})
    expect(q(carryParams(NS1, PA, 'items', 'milestones=m1'))).toEqual({})
  })

  it('keeps the namespace filter only when the target is Global', () => {
    expect(q(carryParams(NS1, GLOBAL, 'items', 'namespace=acme'))).toEqual({ namespace: 'acme' })
    expect(q(carryParams(GLOBAL, NS1, 'items', 'namespace=acme'))).toEqual({})
    expect(q(carryParams(GLOBAL, PA, 'items', 'namespace=acme'))).toEqual({})
  })

  it('carries label between namespace-level pages only', () => {
    expect(q(carryParams(GLOBAL, NS1, 'items', 'label=x'))).toEqual({ label: 'x' })
    expect(q(carryParams(NS1, PA, 'items', 'label=x'))).toEqual({})
  })

  it('carries has_problems at every level, both ways', () => {
    for (const [a, b] of [[PA, PB], [PA, NS1], [PA, GLOBAL], [NS1, PA], [GLOBAL, PA], [NS1, GLOBAL], [GLOBAL, NS1]] as const) {
      expect(q(carryParams(a, b, 'items', 'has_problems=true'))).toEqual({ has_problems: 'true' })
    }
  })

  it('carries hierarchy and dependency between projects only', () => {
    expect(q(carryParams(PA, PB, 'items', 'hierarchy=top&dependency=blocked'))).toEqual({
      hierarchy: 'top',
      dependency: 'blocked',
    })
    expect(q(carryParams(PA, NS1, 'items', 'hierarchy=top&dependency=blocked'))).toEqual({})
  })

  it('drops params it does not know', () => {
    expect(q(carryParams(NS1, PA, 'items', 'foo=1&view=board'))).toEqual({ view: 'board' })
  })
})

describe('isScopeSwitch', () => {
  it('recognises the marker', () => {
    expect(isScopeSwitch(SCOPE_SWITCH_STATE)).toBe(true)
    expect(isScopeSwitch({ scopeSwitch: true })).toBe(true)
  })

  it('rejects anything else', () => {
    for (const v of [null, undefined, 'x', {}, { scopeSwitch: false }]) expect(isScopeSwitch(v)).toBe(false)
  })
})
