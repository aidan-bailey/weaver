import { describe, it, expect } from 'vitest'
import type { SearchResult } from '@/api/search'
import { linkableWorkItems, parseWorkItemTitle } from './workItemSearch'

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
