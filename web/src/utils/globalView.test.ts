import { describe, it, expect } from 'vitest'
import {
  STATUS_CATEGORIES,
  groupByCategory,
  groupByNamespace,
  itemPath,
  projectPath,
  scopeForNamespace,
  scopeForRoute,
} from './globalView'

describe('scopeForNamespace', () => {
  it('is unscoped for no namespace and for the default one', () => {
    expect(scopeForNamespace(null)).toEqual({})
    expect(scopeForNamespace('default')).toEqual({})
  })

  it('narrows to any other namespace', () => {
    expect(scopeForNamespace('personal')).toEqual({ namespace: ['personal'] })
  })
})

describe('scopeForRoute', () => {
  it('narrows the default namespace by the namespace filter', () => {
    expect(scopeForRoute('default', ['a', 'b'])).toEqual({ namespace: ['a', 'b'] })
    expect(scopeForRoute('default', [])).toEqual({})
  })

  it('fixes any other namespace and ignores the filter', () => {
    expect(scopeForRoute('personal', ['a', 'b'])).toEqual({ namespace: ['personal'] })
  })
})

describe('itemPath and projectPath', () => {
  it('maps the default namespace to its short URL segment', () => {
    expect(itemPath('default', 'TF', 3)).toBe('/d/projects/TF/items/3')
    expect(projectPath('default', 'TF')).toBe('/d/projects/TF')
  })

  it('uses the slug for any other namespace', () => {
    expect(itemPath('team', 'TF', 3)).toBe('/team/projects/TF/items/3')
    expect(projectPath('team', 'TF')).toBe('/team/projects/TF')
  })
})

describe('groupByNamespace', () => {
  it('puts the default namespace first, then orders by slug', () => {
    const rows = [
      { namespace_slug: 'zed', id: 1 },
      { namespace_slug: 'default', id: 2 },
      { namespace_slug: 'alpha', id: 3 },
      { namespace_slug: 'default', id: 4 },
    ]
    const groups = groupByNamespace(rows)
    expect(groups.map((g) => g.slug)).toEqual(['default', 'alpha', 'zed'])
    expect(groups[0].rows.map((r) => r.id)).toEqual([2, 4])
  })

  it('keeps same-keyed projects of different namespaces in separate groups', () => {
    const rows = [
      { namespace_slug: 'team', project_key: 'TF' },
      { namespace_slug: 'default', project_key: 'TF' },
    ]
    const groups = groupByNamespace(rows)
    expect(groups).toHaveLength(2)
    expect(groups.map((g) => g.slug)).toEqual(['default', 'team'])
    expect(groups.every((g) => g.rows.length === 1)).toBe(true)
  })

  it('files a row with no namespace under the default group', () => {
    expect(groupByNamespace([{ namespace_slug: undefined, id: 1 }]).map((g) => g.slug)).toEqual(['default'])
  })

  it('returns nothing for no rows', () => {
    expect(groupByNamespace([])).toEqual([])
  })
})

describe('groupByCategory', () => {
  it('lists the categories in workflow order', () => {
    expect(STATUS_CATEGORIES).toEqual(['todo', 'in_progress', 'done', 'cancelled'])
  })

  it('buckets every category and sends an empty or unknown one to todo', () => {
    const items = [
      { id: 1, status_category: 'todo' },
      { id: 2, status_category: 'in_progress' },
      { id: 3, status_category: 'done' },
      { id: 4, status_category: 'cancelled' },
      { id: 5, status_category: '' },
      { id: 6, status_category: 'bogus' },
      { id: 7 },
    ]
    const g = groupByCategory(items)
    expect(g.todo.map((i) => i.id)).toEqual([1, 5, 6, 7])
    expect(g.in_progress.map((i) => i.id)).toEqual([2])
    expect(g.done.map((i) => i.id)).toEqual([3])
    expect(g.cancelled.map((i) => i.id)).toEqual([4])
  })

  it('returns all four empty buckets for no items', () => {
    expect(groupByCategory([])).toEqual({ todo: [], in_progress: [], done: [], cancelled: [] })
  })
})
