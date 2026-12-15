import { describe, it, expect } from 'vitest'
import {
  buildGlobalItemsParams,
  categoryStatus,
  filterVisit,
  filterWriteState,
  OPEN_CATEGORIES,
  parseGlobalItemsParams,
  parseItemsView,
  toGlobalItemFilter,
  urlHasGlobalItemsParams,
} from './globalItemsParams'

describe('parseGlobalItemsParams', () => {
  it('defaults an empty URL to the list view, newest first', () => {
    const p = parseGlobalItemsParams(new URLSearchParams())
    expect(p).toMatchObject({ view: 'list', sort: 'created_at', order: 'desc', q: '', labels_all: [], labels_any: [], labels_none: [], status: [], assignee: [] })
  })

  it('reads the API parameter names', () => {
    const p = parseGlobalItemsParams(new URLSearchParams(
      'namespace=a,b&status_category=todo,done&assignees=me&milestones=m1&repositories=r1&type=bug&priority=high&labels_all=x&labels_any=y,z&labels_none=w&q=hi&sort=title&order=asc&view=board',
    ))
    expect(p).toEqual({
      namespace: ['a', 'b'], status: ['todo', 'done'], type: ['bug'], priority: ['high'], complexity: [], assignee: ['me'],
      milestone: ['m1'], repositories: ['r1'], labels_all: ['x'], labels_any: ['y', 'z'], labels_none: ['w'], q: 'hi', sort: 'title', order: 'asc', view: 'board', has_problems: false,
    })
  })

  it('falls back on an unknown view or order', () => {
    const p = parseGlobalItemsParams(new URLSearchParams('view=grid&order=sideways'))
    expect(p.view).toBe('list')
    expect(p.order).toBe('desc')
  })

  it('reads view=graph', () => {
    expect(parseGlobalItemsParams(new URLSearchParams('view=graph')).view).toBe('graph')
  })
})

describe('parseItemsView', () => {
  it('parses a view value', () => {
    expect(parseItemsView('board')).toBe('board')
    expect(parseItemsView('graph')).toBe('graph')
    expect(parseItemsView('grid')).toBe('list')
    expect(parseItemsView(null)).toBe('list')
  })
})

describe('legacy label parameter', () => {
  it('parses label=a,b into labels_all', () => {
    const p = parseGlobalItemsParams(new URLSearchParams('label=a,b'))
    expect(p.labels_all).toEqual(['a', 'b'])
    expect(p).not.toHaveProperty('label')
  })

  it('lets labels_all win when a URL carries both, as the API refuses the pair', () => {
    const p = parseGlobalItemsParams(new URLSearchParams('label=a,b&labels_all=c'))
    expect(p.labels_all).toEqual(['c'])
  })

  it('builds labels_all and never label', () => {
    const sp = buildGlobalItemsParams(parseGlobalItemsParams(new URLSearchParams('label=a,b')))
    expect(sp.get('labels_all')).toBe('a,b')
    expect(sp.has('label')).toBe(false)
  })
})

describe('has_problems', () => {
  it('is true only for exactly true', () => {
    expect(parseGlobalItemsParams(new URLSearchParams('has_problems=true')).has_problems).toBe(true)
    for (const v of ['1', 'yes', 'false', '']) {
      expect(parseGlobalItemsParams(new URLSearchParams(`has_problems=${v}`)).has_problems).toBe(false)
    }
    expect(parseGlobalItemsParams(new URLSearchParams()).has_problems).toBe(false)
  })

  it('counts as a URL param', () => {
    expect(urlHasGlobalItemsParams(new URLSearchParams('has_problems=true'), false)).toBe(true)
  })

  it('round-trips through the URL and is left out when false', () => {
    const p = parseGlobalItemsParams(new URLSearchParams('has_problems=true'))
    expect(buildGlobalItemsParams(p).toString()).toBe('has_problems=true')
    expect(parseGlobalItemsParams(buildGlobalItemsParams(p))).toEqual(p)
    expect(buildGlobalItemsParams({ ...p, has_problems: false }).has('has_problems')).toBe(false)
  })

  it('reaches the API filter only when true', () => {
    const defaults = parseGlobalItemsParams(new URLSearchParams())
    expect(toGlobalItemFilter({ ...defaults, has_problems: true }).has_problems).toBe(true)
    expect(toGlobalItemFilter({ ...defaults, has_problems: false }).has_problems).toBeUndefined()
  })
})

describe('complexity', () => {
  it('is read from the URL, dropping a value the API would reject', () => {
    expect(parseGlobalItemsParams(new URLSearchParams('complexity=low,bogus')).complexity).toEqual(['low'])
    expect(parseGlobalItemsParams(new URLSearchParams('complexity=bogus')).complexity).toEqual([])
  })
  it('is sent to the API filter, and undefined when empty', () => {
    const defaults = parseGlobalItemsParams(new URLSearchParams())
    expect(toGlobalItemFilter({ ...defaults, complexity: ['low'] }).complexity).toEqual(['low'])
    expect(toGlobalItemFilter(defaults).complexity).toBeUndefined()
  })
  it('round-trips through the URL', () => {
    const p = parseGlobalItemsParams(new URLSearchParams('complexity=high,none'))
    expect(buildGlobalItemsParams(p).get('complexity')).toBe('high,none')
    expect(parseGlobalItemsParams(buildGlobalItemsParams(p)).complexity).toEqual(['high', 'none'])
    expect(buildGlobalItemsParams({ ...p, complexity: [] }).has('complexity')).toBe(false)
  })
})

describe('buildGlobalItemsParams', () => {
  it('writes view=graph', () => {
    const p = { ...parseGlobalItemsParams(new URLSearchParams()), view: 'graph' as const }
    expect(buildGlobalItemsParams(p).toString()).toBe('view=graph')
  })

  it('writes nothing for the defaults', () => {
    expect(buildGlobalItemsParams(parseGlobalItemsParams(new URLSearchParams())).toString()).toBe('')
  })

  it('round-trips a full state', () => {
    const qs = 'namespace=a%2Cb&status_category=todo&type=bug&priority=high&assignees=me&milestones=m1&repositories=r1&labels_all=x&labels_any=y%2Cz&labels_none=w&q=hi&view=board&sort=title&order=asc'
    const p = parseGlobalItemsParams(new URLSearchParams(qs))
    expect(parseGlobalItemsParams(buildGlobalItemsParams(p))).toEqual(p)
  })

  it('keeps a sort that differs from the default only in order', () => {
    const p = { ...parseGlobalItemsParams(new URLSearchParams()), order: 'asc' as const }
    expect(buildGlobalItemsParams(p).get('order')).toBe('asc')
    expect(buildGlobalItemsParams(p).get('sort')).toBe('created_at')
  })
})

describe('toGlobalItemFilter', () => {
  it('sends the status selection as status_category and never as status', () => {
    const f = toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams('status_category=todo,in_progress')))
    expect(f.status_category).toEqual(['todo', 'in_progress'])
    expect(f).not.toHaveProperty('status')
  })

  it('drops a category the API would reject', () => {
    const f = toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams('status_category=todo,open')))
    expect(f.status_category).toEqual(['todo'])
  })

  it('asks for a bigger page on the board than in the list', () => {
    expect(toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams('view=board'))).limit).toBe(200)
    expect(toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams('view=list'))).limit).toBe(50)
  })

  it('leaves unset fields undefined', () => {
    const f = toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams()))
    expect(f).toMatchObject({ q: undefined, type: undefined, status_category: undefined, labels_all: undefined, labels_any: undefined, labels_none: undefined })
    expect(f).not.toHaveProperty('label')
  })

  it('sends the label lists', () => {
    const f = toGlobalItemFilter(parseGlobalItemsParams(new URLSearchParams('labels_all=a,b&labels_none=c')))
    expect(f).toMatchObject({ labels_all: ['a', 'b'], labels_none: ['c'], labels_any: undefined })
    expect(f).not.toHaveProperty('label')
  })
})

describe('urlHasGlobalItemsParams', () => {
  it('is false for an empty URL', () => {
    expect(urlHasGlobalItemsParams(new URLSearchParams())).toBe(false)
    expect(urlHasGlobalItemsParams(new URLSearchParams(), false)).toBe(false)
  })

  it('counts any param, view included, by default', () => {
    expect(urlHasGlobalItemsParams(new URLSearchParams('view=list'))).toBe(true)
    expect(urlHasGlobalItemsParams(new URLSearchParams('type=bug'))).toBe(true)
    expect(urlHasGlobalItemsParams(new URLSearchParams('unknown=1'))).toBe(true)
  })

  it('leaves out a view alone when told to, and counts everything beside it', () => {
    expect(urlHasGlobalItemsParams(new URLSearchParams('view=list'), false)).toBe(false)
    expect(urlHasGlobalItemsParams(new URLSearchParams('view=graph&view=board'), false)).toBe(false)
    expect(urlHasGlobalItemsParams(new URLSearchParams('view=list&type=bug'), false)).toBe(true)
    expect(urlHasGlobalItemsParams(new URLSearchParams('status_category=todo'), false)).toBe(true)
    expect(urlHasGlobalItemsParams(new URLSearchParams('sort=title&order=asc'), false)).toBe(true)
  })
})

describe('filterVisit', () => {
  it("is a navigation's own key when the page did not write it", () => {
    expect(filterVisit({ key: 'k1', state: null })).toBe('k1')
    expect(filterVisit({ key: 'k1', state: undefined })).toBe('k1')
    // A scope switch marks its navigation with state of its own.
    expect(filterVisit({ key: 'k1', state: { scopeSwitch: true } })).toBe('k1')
    expect(filterVisit({ key: 'k1', state: { itemsFilterVisit: 3 } })).toBe('k1')
  })

  it('is the visit the page wrote it in, whatever its key', () => {
    expect(filterVisit({ key: 'k2', state: filterWriteState('k1') })).toBe('k1')
  })
})

describe('OPEN_CATEGORIES', () => {
  it('filters to work that is not finished', () => {
    const params = { ...parseGlobalItemsParams(new URLSearchParams('')), status: [...OPEN_CATEGORIES] }
    expect(toGlobalItemFilter(params).status_category).toEqual(['todo', 'in_progress'])
    expect(buildGlobalItemsParams(params).get('status_category')).toBe('todo,in_progress')
  })
})

describe('categoryStatus', () => {
  it('names a status and its category', () => {
    expect(categoryStatus('review', 'in_progress', 'Review')).toMatchObject([{ name: 'review', category: 'in_progress', display_name: 'Review' }])
  })

  it('files an unknown category under todo', () => {
    expect(categoryStatus('x', '')[0].category).toBe('todo')
  })
})
