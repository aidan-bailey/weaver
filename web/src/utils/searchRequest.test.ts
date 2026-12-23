import { describe, it, expect } from 'vitest'
import { buildSearchParams, SEARCH_ENTITY_TYPES } from './searchRequest'

const params = (...args: Parameters<typeof buildSearchParams>) =>
  Object.fromEntries(buildSearchParams(...args))

describe('buildSearchParams', () => {
  it('always sends the query', () => {
    expect(params({ query: 'milestone' })).toEqual({ q: 'milestone' })
  })

  it('omits project entirely when none is active — the unscoped global search', () => {
    expect(params({ query: 'ab' })).not.toHaveProperty('project')
    expect(params({ query: 'ab', project: undefined })).not.toHaveProperty('project')
    expect(params({ query: 'ab', project: null })).not.toHaveProperty('project')
    expect(params({ query: 'ab', project: '' })).not.toHaveProperty('project')
    expect(params({ query: 'ab', project: '   ' })).not.toHaveProperty('project')
  })

  it('sends the project key — a key like TF, never a UUID', () => {
    expect(params({ query: 'ab', project: 'TF' })).toEqual({ q: 'ab', project: 'TF' })
  })

  it('trims the project key', () => {
    expect(params({ query: 'ab', project: '  TF  ' }).project).toBe('TF')
  })

  it('carries entity types and limit alongside the project scope', () => {
    expect(params({ query: 'ab', entityTypes: ['work_item', 'milestone'], limit: 20, project: 'TF' }))
      .toEqual({ q: 'ab', entity_type: 'work_item,milestone', limit: '20', project: 'TF' })
  })

  it('omits empty optional parameters', () => {
    expect(params({ query: 'ab', entityTypes: [], limit: 0 })).toEqual({ q: 'ab' })
  })

  it('url-encodes the query and the project key', () => {
    expect(buildSearchParams({ query: 'a b&c', project: 'T F' }).toString())
      .toBe('q=a+b%26c&project=T+F')
  })
})

describe('SEARCH_ENTITY_TYPES', () => {
  it('names every type the palette and the @ dialog ask for, GitHub issues included', () => {
    expect(SEARCH_ENTITY_TYPES).toEqual(['project', 'work_item', 'team', 'milestone', 'queue', 'comment', 'attachment', 'github_issue'])
  })

  it('goes out in entity_type', () => {
    expect(params({ query: 'ab', entityTypes: SEARCH_ENTITY_TYPES }).entity_type).toBe(SEARCH_ENTITY_TYPES.join(','))
  })
})
