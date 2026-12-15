import { describe, expect, it } from 'vitest'
import { buildUrlParams, openStatusNames, parseUrlFilter, pickSavedFilter, savedSearchFilter, urlHasFilterParams } from './projectItemsParams'

describe('buildUrlParams', () => {
  it('leaves out the list view and the default sort', () => {
    expect(buildUrlParams({}, '', 'list', 'created_at', 'desc').toString()).toBe('')
  })
  it('writes filters, search, view and a non-default sort', () => {
    const sp = buildUrlParams({ type: ['bug', 'task'], dependency: 'ready' }, 'leak', 'graph', 'title', 'asc')
    expect(sp.get('type')).toBe('bug,task')
    expect(sp.get('dependency')).toBe('ready')
    expect(sp.get('q')).toBe('leak')
    expect(sp.get('view')).toBe('graph')
    expect(sp.get('sort')).toBe('title')
    expect(sp.get('order')).toBe('asc')
  })
  it('never writes view when includeView is false', () => {
    expect(buildUrlParams({ type: ['bug'] }, '', 'graph', 'created_at', 'desc', false).toString()).toBe('type=bug')
  })
})

describe('parseUrlFilter and urlHasFilterParams', () => {
  it('round-trips what buildUrlParams wrote', () => {
    const filter = { status: ['open', 'in_progress'], labels_any: ['a'], dependency: 'blocked' as const }
    const sp = buildUrlParams(filter, '', 'list', 'created_at', 'desc')
    expect(parseUrlFilter(sp)).toEqual(filter)
    expect(urlHasFilterParams(sp)).toBe(true)
  })
  it('drops an unknown dependency value and reports an empty URL as having none', () => {
    expect(parseUrlFilter(new URLSearchParams('dependency=nonsense'))).toEqual({})
    expect(urlHasFilterParams(new URLSearchParams(''))).toBe(false)
    expect(urlHasFilterParams(new URLSearchParams('view=graph'))).toBe(true)
  })
  it('ignores view when includeView is false, and nothing else', () => {
    expect(urlHasFilterParams(new URLSearchParams('view=list'), false)).toBe(false)
    expect(urlHasFilterParams(new URLSearchParams('view=list&type=bug'), false)).toBe(true)
    expect(urlHasFilterParams(new URLSearchParams('q=x'), false)).toBe(true)
  })
})

describe('savedSearchFilter', () => {
  it('copies non-empty lists and a valid dependency, and nothing else', () => {
    expect(savedSearchFilter({ q: 'x', type: ['bug'], status: [], dependency: 'ready' })).toEqual({ type: ['bug'], dependency: 'ready' })
    expect(savedSearchFilter({ dependency: 'nonsense' })).toEqual({})
  })
})

describe('openStatusNames', () => {
  it("keeps a project's own names for the open categories", () => {
    const statuses = [
      { name: 'triage', category: 'todo' },
      { name: 'building', category: 'in_progress' },
      { name: 'shipped', category: 'done' },
      { name: 'dropped', category: 'cancelled' },
      { name: 'triage', category: 'todo' },
    ]
    expect(openStatusNames(statuses)).toEqual(['triage', 'building'])
  })
  it('is undefined until statuses have loaded', () => {
    expect(openStatusNames(undefined)).toBeUndefined()
    expect(openStatusNames([])).toBeUndefined()
  })
})

describe('pickSavedFilter', () => {
  it('keeps only the saved keys', () => {
    // toStrictEqual, so the undefined keys count: toEqual would take any of them for absent.
    expect(pickSavedFilter({ type: ['bug'], q: 'x', sort: 'title', limit: 50 })).toStrictEqual({
      type: ['bug'], status: undefined, priority: undefined, assignee: undefined, milestone: undefined, repositories: undefined,
      hierarchy: undefined, labels_all: undefined, labels_any: undefined, labels_none: undefined, complexity: undefined, dependency: undefined, has_problems: undefined,
    })
  })
  it('keeps has_problems', () => {
    expect(pickSavedFilter({ has_problems: true }).has_problems).toBe(true)
  })
})

describe('has_problems', () => {
  it('is read from the URL only as exactly true', () => {
    expect(parseUrlFilter(new URLSearchParams('has_problems=true')).has_problems).toBe(true)
    for (const v of ['1', 'yes', 'false', '']) {
      expect(parseUrlFilter(new URLSearchParams(`has_problems=${v}`))).not.toHaveProperty('has_problems')
    }
  })
  it('counts as a filter param in the URL', () => {
    expect(urlHasFilterParams(new URLSearchParams('has_problems=true'))).toBe(true)
  })
  it('is written to the URL when set, and not otherwise', () => {
    expect(buildUrlParams({ has_problems: true }, '', 'list', 'created_at', 'desc').get('has_problems')).toBe('true')
    expect(buildUrlParams({}, '', 'list', 'created_at', 'desc').has('has_problems')).toBe(false)
  })
  it('survives a saved search', () => {
    expect(savedSearchFilter({ has_problems: true }).has_problems).toBe(true)
    expect(savedSearchFilter({})).not.toHaveProperty('has_problems')
    expect(savedSearchFilter({ has_problems: false })).not.toHaveProperty('has_problems')
  })
})

describe('complexity', () => {
  it('is read from the URL, dropping a value the API would reject', () => {
    expect(parseUrlFilter(new URLSearchParams('complexity=low,bogus,none')).complexity).toEqual(['low', 'none'])
    expect(parseUrlFilter(new URLSearchParams('complexity=bogus'))).not.toHaveProperty('complexity')
  })
  it('counts as a filter param in the URL', () => {
    expect(urlHasFilterParams(new URLSearchParams('complexity=high'))).toBe(true)
  })
  it('is written to the URL when set, and not otherwise', () => {
    expect(buildUrlParams({ complexity: ['high'] }, '', 'list', 'created_at', 'desc').get('complexity')).toBe('high')
    expect(buildUrlParams({}, '', 'list', 'created_at', 'desc').has('complexity')).toBe(false)
  })
  it('survives a saved search, minus a bad value', () => {
    expect(savedSearchFilter({ complexity: ['xhigh', 'bogus'] }).complexity).toEqual(['xhigh'])
    expect(savedSearchFilter({ complexity: ['bogus'] })).not.toHaveProperty('complexity')
    expect(savedSearchFilter({})).not.toHaveProperty('complexity')
  })
  it('is kept by pickSavedFilter', () => {
    expect(pickSavedFilter({ complexity: ['low', 'none'] }).complexity).toEqual(['low', 'none'])
  })
})
