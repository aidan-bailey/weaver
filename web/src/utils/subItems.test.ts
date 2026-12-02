import { describe, it, expect } from 'vitest'
import {
  classifyTaskListLine,
  formatBulkUpdateErrors,
  hierarchyToQueryParams,
  hasIncompleteSubItems,
  remainingSubItems,
} from './subItems'

describe('classifyTaskListLine', () => {
  it('classifies unchecked markdown checkboxes', () => {
    expect(classifyTaskListLine('- [ ] Implement auth')).toEqual({
      kind: 'unchecked',
      title: 'Implement auth',
    })
  })

  it('classifies indented checked markdown checkboxes', () => {
    expect(classifyTaskListLine('  * [x] Shipped')).toEqual({
      kind: 'checked',
      title: 'Shipped',
    })
    expect(classifyTaskListLine('+ [X] Also shipped')).toEqual({
      kind: 'checked',
      title: 'Also shipped',
    })
  })

  it('classifies unchecked sub-item references', () => {
    expect(classifyTaskListLine('- [ ] PROJ-42')).toEqual({
      kind: 'sub_item_ref',
      displayId: 'PROJ-42',
      checked: false,
    })
  })

  it('classifies checked sub-item references', () => {
    expect(classifyTaskListLine('- [x] PROJ-42')).toEqual({
      kind: 'sub_item_ref',
      displayId: 'PROJ-42',
      checked: true,
    })
    expect(classifyTaskListLine('  - [X] A1_2-99  ')).toEqual({
      kind: 'sub_item_ref',
      displayId: 'A1_2-99',
      checked: true,
    })
  })

  it('treats checkboxes with a display ID followed by extra text as plain checkboxes', () => {
    expect(classifyTaskListLine('- [ ] PROJ-42 follow up')).toEqual({
      kind: 'unchecked',
      title: 'PROJ-42 follow up',
    })
  })

  it('classifies non-checkbox or empty lines as other', () => {
    expect(classifyTaskListLine('- plain bullet')).toEqual({ kind: 'other' })
    expect(classifyTaskListLine('- [ ]   ')).toEqual({ kind: 'other' })
    expect(classifyTaskListLine('Regular paragraph')).toEqual({ kind: 'other' })
  })
})

describe('hierarchyToQueryParams', () => {
  it('returns empty object for undefined or empty array', () => {
    expect(hierarchyToQueryParams(undefined)).toEqual({})
    expect(hierarchyToQueryParams([])).toEqual({})
  })

  it('maps top_level and sub_items to has_parent', () => {
    expect(hierarchyToQueryParams(['top_level'])).toEqual({ has_parent: false })
    expect(hierarchyToQueryParams(['sub_items'])).toEqual({ has_parent: true })
  })

  it('maps has_sub_items and combinations', () => {
    expect(hierarchyToQueryParams(['has_sub_items'])).toEqual({ has_sub_items: true })
    expect(hierarchyToQueryParams(['top_level', 'has_sub_items'])).toEqual({
      has_parent: false,
      has_sub_items: true,
    })
  })

  it('cancels out mutually exclusive top_level and sub_items', () => {
    expect(hierarchyToQueryParams(['top_level', 'sub_items'])).toEqual({})
    expect(hierarchyToQueryParams(['top_level', 'sub_items', 'has_sub_items'])).toEqual({
      has_sub_items: true,
    })
  })
})

describe('hasIncompleteSubItems & remainingSubItems', () => {
  it('handles undefined and null summaries', () => {
    expect(hasIncompleteSubItems(undefined)).toBe(false)
    expect(remainingSubItems(undefined)).toBe(0)
    expect(hasIncompleteSubItems(null)).toBe(false)
    expect(remainingSubItems(null)).toBe(0)
  })

  it('handles zero, partial, and complete summaries', () => {
    expect(hasIncompleteSubItems({ total: 0, completed: 0 })).toBe(false)
    expect(remainingSubItems({ total: 0, completed: 0 })).toBe(0)

    expect(hasIncompleteSubItems({ total: 3, completed: 2 })).toBe(true)
    expect(remainingSubItems({ total: 3, completed: 2 })).toBe(1)

    expect(hasIncompleteSubItems({ total: 3, completed: 3 })).toBe(false)
    expect(remainingSubItems({ total: 3, completed: 3 })).toBe(0)
  })
})

describe('formatBulkUpdateErrors', () => {
  const t = (key: string, params?: Record<string, unknown>) => {
    if (key === 'errors.sub_items_incomplete') {
      return `Cannot complete this item while ${params?.count} sub-item(s) remain open.`
    }
    if (key === 'workitems.bulk.transitionError') {
      return `Invalid status transition for: ${params?.items}`
    }
    return key
  }

  it('surfaces localized sub_items_incomplete message instead of generic transition error', () => {
    const msg = formatBulkUpdateErrors(
      [
        {
          itemNumber: 1,
          displayId: 'PROJ-1',
          message: 'cannot complete',
          error: {
            response: {
              data: {
                error: {
                  error_key: 'sub_items_incomplete',
                  params: { count: '2' },
                },
              },
            },
          },
        },
      ],
      (n) => `PROJ-${n}`,
      t,
    )
    expect(msg).toBe('PROJ-1: Cannot complete this item while 2 sub-item(s) remain open.')
  })

  it('falls back to transitionError for unkeyed failures and separates mixed batches', () => {
    const msg = formatBulkUpdateErrors(
      [
        {
          itemNumber: 1,
          message: 'incomplete',
          error: {
            response: {
              data: {
                error: {
                  error_key: 'sub_items_incomplete',
                  params: { count: '1' },
                },
              },
            },
          },
        },
        {
          itemNumber: 2,
          message: 'invalid transition',
        },
      ],
      (n) => `PROJ-${n}`,
      t,
    )
    expect(msg).toBe(
      'PROJ-1: Cannot complete this item while 1 sub-item(s) remain open. Invalid status transition for: PROJ-2',
    )
  })
})
