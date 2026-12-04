import { describe, it, expect } from 'vitest'
import { projectListScope, scopeProjectGroups, scopeProjectLabel, scopeProjectOptions } from './scopeProjects'
import type { ScopeProjectOption } from './scopeProjects'
import type { Scope } from './scope'

const GLOBAL: Scope = { namespace: 'default', projectKey: null }
const NAMES = { personal: 'Personal', acme: 'Acme Corp' }

const opt = (key: string, name: string, namespace: string, customer = false): ScopeProjectOption => ({
  key,
  name,
  namespace,
  customer,
})

const OPTIONS: ScopeProjectOption[] = [
  opt('ZED', 'Zed', 'default'),
  opt('ALPHA', 'Alpha', 'default'),
  opt('PAY', 'Billing API', 'personal'),
  opt('WEB', 'Website', 'acme'),
  opt('APP', 'App', 'acme'),
]

describe('scopeProjectGroups', () => {
  it("lists every namespace's projects under Global, default first", () => {
    expect(scopeProjectGroups(OPTIONS, GLOBAL, '', NAMES)).toEqual([
      { namespace: 'default', heading: 'default', projects: [OPTIONS[1], OPTIONS[0]] },
      { namespace: 'acme', heading: 'Acme Corp', projects: [OPTIONS[4], OPTIONS[3]] },
      { namespace: 'personal', heading: 'Personal', projects: [OPTIONS[2]] },
    ])
  })

  it('treats a default-namespace project scope as Global', () => {
    const scope: Scope = { namespace: 'default', projectKey: 'ALPHA' }
    expect(scopeProjectGroups(OPTIONS, scope, '', NAMES)).toEqual(scopeProjectGroups(OPTIONS, GLOBAL, '', NAMES))
  })

  it("lists only the namespace's projects under a namespace", () => {
    const scope: Scope = { namespace: 'acme', projectKey: null }
    expect(scopeProjectGroups(OPTIONS, scope, '', NAMES)).toEqual([
      { namespace: 'acme', heading: null, projects: [OPTIONS[4], OPTIONS[3]] },
    ])
  })

  it('filters on key and name, case-insensitively', () => {
    expect(scopeProjectGroups(OPTIONS, GLOBAL, 'alp', NAMES)).toEqual([
      { namespace: 'default', heading: null, projects: [OPTIONS[1]] },
    ])
    expect(scopeProjectGroups(OPTIONS, GLOBAL, '  BILLING ', NAMES)).toEqual([
      { namespace: 'personal', heading: null, projects: [OPTIONS[2]] },
    ])
    expect(scopeProjectGroups(OPTIONS, GLOBAL, 'billing', NAMES)).toEqual([
      { namespace: 'personal', heading: null, projects: [OPTIONS[2]] },
    ])
  })

  it('omits empty groups and hides headings when one group remains', () => {
    expect(scopeProjectGroups(OPTIONS, GLOBAL, 'ap', NAMES)).toEqual([
      { namespace: 'acme', heading: 'Acme Corp', projects: [OPTIONS[4]] },
      { namespace: 'personal', heading: 'Personal', projects: [OPTIONS[2]] },
    ])
    expect(scopeProjectGroups(OPTIONS, GLOBAL, 'zzz', NAMES)).toEqual([])
    expect(scopeProjectGroups(OPTIONS, GLOBAL, 'web', NAMES)).toEqual([
      { namespace: 'acme', heading: null, projects: [OPTIONS[3]] },
    ])
  })

  it('sorts projects by key within a group', () => {
    const options = [opt('C', 'c', 'acme'), opt('A', 'a', 'acme'), opt('B', 'b', 'acme')]
    expect(scopeProjectGroups(options, GLOBAL, '', NAMES)).toEqual([
      { namespace: 'acme', heading: null, projects: [options[1], options[2], options[0]] },
    ])
  })

  it('falls back to the slug as the heading and sorts groups by heading', () => {
    const options = [opt('A', 'a', 'zeta'), opt('B', 'b', 'beta'), opt('C', 'c', 'acme')]
    expect(scopeProjectGroups(options, GLOBAL, '', { acme: 'Zulu' })).toEqual([
      { namespace: 'beta', heading: 'beta', projects: [options[1]] },
      { namespace: 'zeta', heading: 'zeta', projects: [options[0]] },
      { namespace: 'acme', heading: 'Zulu', projects: [options[2]] },
    ])
  })
})

describe('scopeProjectOptions', () => {
  const projects = [
    { key: 'ALPHA', name: 'Alpha' },
    { key: 'WEB', name: 'Website', namespace_slug: 'acme' },
  ]

  it('adds portal projects missing from the member list, marked customer', () => {
    const portal = [
      { project_key: 'WEB', project_name: 'Website', namespace: 'acme' },
      { project_key: 'WEB', project_name: 'Other Web', namespace: 'other' },
      { project_key: 'SUP', project_name: 'Support', namespace: 'd' },
    ]
    expect(scopeProjectOptions(projects, portal, false)).toEqual([
      { key: 'ALPHA', name: 'Alpha', namespace: 'default', customer: false },
      { key: 'WEB', name: 'Website', namespace: 'acme', customer: false },
      { key: 'WEB', name: 'Other Web', namespace: 'other', customer: true },
      { key: 'SUP', name: 'Support', namespace: 'default', customer: true },
    ])
  })

  it('lists only portal projects for a customer-only user', () => {
    const portal = [
      { project_key: 'WEB', project_name: 'Website', namespace: 'acme' },
      { project_key: 'SUP', project_name: 'Support', namespace: 'd' },
    ]
    expect(scopeProjectOptions(projects, portal, true)).toEqual([
      { key: 'WEB', name: 'Website', namespace: 'acme', customer: true },
      { key: 'SUP', name: 'Support', namespace: 'default', customer: true },
    ])
  })

  it("turns the API's `d` segment into the default slug, so a customer's default project is labelled", () => {
    const options = scopeProjectOptions([], [{ project_key: 'SUP', project_name: 'Support', namespace: 'd' }], true)
    expect(options).toEqual([{ key: 'SUP', name: 'Support', namespace: 'default', customer: true }])
    expect(scopeProjectLabel(options, { namespace: 'default', projectKey: 'SUP' })).toEqual({
      key: 'SUP',
      name: 'Support',
    })
  })

  it('lists a partial customer\'s default-namespace portal project once, with no `d` heading', () => {
    const member = [{ key: 'SUP', name: 'Support', namespace_slug: 'default' }]
    const portal = [{ project_key: 'SUP', project_name: 'Support', namespace: 'd' }]
    const options = scopeProjectOptions(member, portal, false)
    expect(options).toEqual([{ key: 'SUP', name: 'Support', namespace: 'default', customer: false }])
    expect(scopeProjectGroups(options, GLOBAL, '', NAMES)).toEqual([
      { namespace: 'default', heading: null, projects: options },
    ])
  })
})

describe('projectListScope', () => {
  it("lists a customer-only user's portal projects in every namespace, grouped as under Global", () => {
    const options = [opt('SUP', 'Support', 'default', true), opt('WEB', 'Website', 'acme', true)]
    const scope: Scope = { namespace: 'acme', projectKey: 'WEB' }
    expect(scopeProjectGroups(options, projectListScope(scope, true), '', NAMES)).toEqual([
      { namespace: 'default', heading: 'default', projects: [options[0]] },
      { namespace: 'acme', heading: 'Acme Corp', projects: [options[1]] },
    ])
  })

  it("keeps everyone else's list to the scope's namespace", () => {
    const scope: Scope = { namespace: 'acme', projectKey: 'WEB' }
    expect(projectListScope(scope, false)).toBe(scope)
  })
})

describe('scopeProjectLabel', () => {
  it("labels the scope's project, or its bare key when the list lacks it", () => {
    expect(scopeProjectLabel(OPTIONS, GLOBAL)).toBeNull()
    expect(scopeProjectLabel(OPTIONS, { namespace: 'acme', projectKey: 'WEB' })).toEqual({ key: 'WEB', name: 'Website' })
    expect(scopeProjectLabel(OPTIONS, { namespace: 'personal', projectKey: 'WEB' })).toEqual({
      key: 'WEB',
      name: null,
    })
  })
})
