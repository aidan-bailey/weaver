import { describe, it, expect } from 'vitest'
import type { SearchResult } from '@/api/search'
import { linkableWorkItems, parseWorkItemTitle, projectWorkItems } from './workItemSearch'

function hit(over: Partial<SearchResult>): SearchResult {
  return {
    entity_type: 'work_item',
    entity_id: 'id',
    project_id: 'p',
    score: 1,
    snippet: '[task] Title',
    project_key: 'P',
    item_number: 1,
    namespace_slug: 'default',
    ...over,
  }
}

describe('parseWorkItemTitle', () => {
  it('strips the type prefix and keeps the first line', () => {
    expect(parseWorkItemTitle(hit({ snippet: '[bug] Broken login\nmore text' }))).toBe('Broken login')
    expect(parseWorkItemTitle(hit({ snippet: 'Plain title' }))).toBe('Plain title')
  })
})

describe('linkableWorkItems', () => {
  it('keeps work items from the active namespace across projects', () => {
    const results = [
      hit({ entity_id: 'a', project_key: 'P', item_number: 2, snippet: '[task] Here' }),
      hit({ entity_id: 'b', project_key: 'Q', item_number: 5, snippet: '[task] Other project' }),
    ]
    expect(linkableWorkItems(results, { namespace: 'default', exclude: new Set() })).toEqual([
      { id: 'a', displayId: 'P-2', title: 'Here' },
      { id: 'b', displayId: 'Q-5', title: 'Other project' },
    ])
  })

  it('drops other namespaces, non-items, excluded IDs and incomplete hits', () => {
    const results = [
      hit({ entity_id: 'ns', namespace_slug: 'other', item_number: 3 }),
      hit({ entity_id: 'proj', entity_type: 'project' }),
      hit({ entity_id: 'self', project_key: 'P', item_number: 9 }),
      hit({ entity_id: 'nokey', project_key: undefined }),
      hit({ entity_id: 'nonum', item_number: undefined }),
      hit({ entity_id: 'keep', project_key: 'P', item_number: 4, namespace_slug: undefined }),
    ]
    expect(linkableWorkItems(results, { namespace: 'default', exclude: new Set(['P-9']) }).map((r) => r.id)).toEqual([
      'keep',
    ])
  })

  it('keeps every namespace when none is active', () => {
    const results = [hit({ entity_id: 'x', namespace_slug: 'other' })]
    expect(linkableWorkItems(results, { namespace: undefined, exclude: new Set() })).toHaveLength(1)
  })
})

describe('projectWorkItems', () => {
  const item = (n: number, title = `Item ${n}`) => ({ id: `id${n}`, display_id: `P-${n}`, title })
  const ids = (...args: Parameters<typeof projectWorkItems>) => projectWorkItems(...args).map((r) => r.displayId)

  it('keeps the list in its order', () => {
    expect(projectWorkItems([item(3), item(2)], { exact: null, exclude: new Set() })).toEqual([
      { id: 'id3', displayId: 'P-3', title: 'Item 3' },
      { id: 'id2', displayId: 'P-2', title: 'Item 2' },
    ])
  })

  it('puts the exactly named item first, also when the list lacks it', () => {
    expect(ids([item(12), item(11)], { exact: item(1), exclude: new Set() })).toEqual(['P-1', 'P-12', 'P-11'])
  })

  it('names the exact item once when the list holds it too', () => {
    expect(ids([item(12), item(1), item(11)], { exact: item(1), exclude: new Set() })).toEqual(['P-1', 'P-12', 'P-11'])
  })

  it('drops the excluded IDs, the exact item too', () => {
    expect(ids([item(12), item(1)], { exact: item(1), exclude: new Set(['P-1']) })).toEqual(['P-12'])
    expect(ids([item(12), item(1)], { exact: null, exclude: new Set(['P-12']) })).toEqual(['P-1'])
  })
})
