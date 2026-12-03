import { describe, expect, it } from 'vitest'
import { creatableProjects, initialProjectId, lockedProject, projectOptionLabel } from './projectSelection'

const projects = [
  { id: 'a', key: 'TF', name: 'Default TF', namespace_slug: 'default', member_role: 'owner' },
  { id: 'b', key: 'TF', name: 'Acme TF', namespace_slug: 'acme', member_role: 'member' },
  { id: 'c', key: 'SUP', name: 'Support', namespace_slug: 'acme', member_role: 'customer' },
  { id: 'd', key: 'OLD', name: 'Viewer only', namespace_slug: 'acme', member_role: 'viewer' },
  { id: 'e', key: 'ADM', name: 'No role', namespace_slug: 'default' },
  { id: 'f', key: 'NOS', name: 'No slug' },
]

describe('creatableProjects', () => {
  it('drops customer and viewer projects but keeps role-less ones', () => {
    expect(creatableProjects(projects).map((p) => p.id)).toEqual(['a', 'b', 'e', 'f'])
  })

  it('limits to one namespace, counting a missing slug as default', () => {
    expect(creatableProjects(projects, 'acme').map((p) => p.id)).toEqual(['b'])
    expect(creatableProjects(projects, 'default').map((p) => p.id)).toEqual(['a', 'e', 'f'])
  })
})

describe('initialProjectId', () => {
  it('resolves a key held by exactly one creatable project', () => {
    expect(initialProjectId(creatableProjects(projects), 'ADM')).toBe('e')
  })

  it('stays empty when two namespaces hold the key', () => {
    expect(initialProjectId(creatableProjects(projects), 'TF')).toBe('')
  })

  it('resolves a shared key once the scope leaves one match', () => {
    expect(initialProjectId(creatableProjects(projects, 'acme'), 'TF')).toBe('b')
  })

  it('stays empty for a key the caller cannot create in, or no key', () => {
    expect(initialProjectId(creatableProjects(projects), 'SUP')).toBe('')
    expect(initialProjectId(creatableProjects(projects), 'GONE')).toBe('')
    expect(initialProjectId(creatableProjects(projects), null)).toBe('')
  })
})

describe('lockedProject', () => {
  it('resolves the key within the active namespace', () => {
    expect(lockedProject(projects, 'TF', 'acme')?.id).toBe('b')
    expect(lockedProject(projects, 'TF', 'default')?.id).toBe('a')
  })

  it('uses the default namespace when none is active', () => {
    expect(lockedProject(projects, 'TF', null)?.id).toBe('a')
    expect(lockedProject(projects, 'NOS')?.id).toBe('f')
  })

  it('finds nothing for a key outside the active namespace', () => {
    expect(lockedProject(projects, 'SUP', 'default')).toBeUndefined()
  })
})

describe('projectOptionLabel', () => {
  it('reads Namespace name / KEY — Project name', () => {
    expect(projectOptionLabel(projects[1], 'Acme Corp')).toBe('Acme Corp / TF — Acme TF')
  })
})
