import { describe, it, expect } from 'vitest'
import type { WorkflowStatus } from '@/api/workflows'
import {
  categoryBoardColumns,
  categoryColumnOf,
  descriptionPreview,
  groupIntoColumns,
  isClosedCategory,
  statusBoardColumns,
  withHeldStatusColumns,
  type BoardColumn,
} from './workItemBoard'

function status(name: string, position: number, category: WorkflowStatus['category'] = 'todo'): WorkflowStatus {
  return { id: name, name, display_name: name.toUpperCase(), position, color: null, category }
}

describe('statusBoardColumns', () => {
  it('sorts by position and carries the category and label', () => {
    const cols = statusBoardColumns([status('b', 2, 'done'), status('a', 1, 'in_progress')], (s) => s.display_name)
    expect(cols).toEqual([
      { key: 'a', label: 'A', category: 'in_progress' },
      { key: 'b', label: 'B', category: 'done' },
    ])
  })

  it('does not reorder its input', () => {
    const input = [status('b', 2), status('a', 1)]
    statusBoardColumns(input, (s) => s.name)
    expect(input.map((s) => s.name)).toEqual(['b', 'a'])
  })
})

describe('withHeldStatusColumns', () => {
  const base: BoardColumn[] = [
    { key: 'backlog', label: 'BACKLOG', category: 'todo' },
    { key: 'in_progress', label: 'IN_PROGRESS', category: 'in_progress' },
    { key: 'done', label: 'DONE', category: 'done' },
  ]
  const known = [status('execution', 5, 'in_progress'), status('plan', 4, 'in_progress'), status('new', 0, 'todo'), status('backlog', 1)]
  const label = (s: WorkflowStatus) => s.display_name

  it('returns the columns unchanged when every item has one', () => {
    expect(withHeldStatusColumns(base, [{ status: 'backlog' }, { status: 'done' }], known, label)).toEqual(base)
  })

  it('adds a column for a status outside the columns, after the last column of its category', () => {
    const cols = withHeldStatusColumns(base, [{ status: 'plan' }, { status: 'backlog' }, { status: 'plan' }], known, label)
    expect(cols).toEqual([
      base[0],
      base[1],
      { key: 'plan', label: 'PLAN', category: 'in_progress' },
      base[2],
    ])
  })

  it('orders added columns of one category by position', () => {
    const cols = withHeldStatusColumns(base, [{ status: 'execution' }, { status: 'new' }, { status: 'plan' }], known, label)
    expect(cols.map((c) => c.key)).toEqual(['backlog', 'new', 'in_progress', 'plan', 'execution', 'done'])
  })

  it('files a status no workflow knows under the item\'s category, named as it is', () => {
    const cols = withHeldStatusColumns(base, [{ status: 'gone', status_category: 'cancelled' }, { status: 'odd' }], known, label)
    expect(cols.map((c) => c.key)).toEqual(['backlog', 'odd', 'in_progress', 'done', 'gone'])
    expect(cols[4]).toEqual({ key: 'gone', label: 'gone', category: 'cancelled' })
    expect(cols[1].category).toBe('todo')
  })

  it('leaves no item without a column', () => {
    const items = [{ status: 'plan' }, { status: 'gone' }, { status: 'done' }]
    const cols = withHeldStatusColumns(base, items, known, label)
    const grouped = groupIntoColumns(items, cols, (i) => i.status)
    expect([...grouped.values()].flat()).toHaveLength(items.length)
  })

  it('does not change its input', () => {
    withHeldStatusColumns(base, [{ status: 'plan' }], known, label)
    expect(base.map((c) => c.key)).toEqual(['backlog', 'in_progress', 'done'])
  })
})

describe('categoryBoardColumns', () => {
  it('yields the four categories in order, keyed by category', () => {
    const cols = categoryBoardColumns((c) => c.toUpperCase())
    expect(cols.map((c) => c.key)).toEqual(['todo', 'in_progress', 'done', 'cancelled'])
    expect(cols.map((c) => c.category)).toEqual(['todo', 'in_progress', 'done', 'cancelled'])
    expect(cols.map((c) => c.label)).toEqual(['TODO', 'IN_PROGRESS', 'DONE', 'CANCELLED'])
  })
})

describe('categoryColumnOf', () => {
  it('files an empty, missing or unknown category under todo', () => {
    expect(categoryColumnOf({ status_category: '' })).toBe('todo')
    expect(categoryColumnOf({})).toBe('todo')
    expect(categoryColumnOf({ status_category: 'weird' })).toBe('todo')
  })

  it('keeps a known category', () => {
    expect(categoryColumnOf({ status_category: 'done' })).toBe('done')
  })
})

describe('groupIntoColumns', () => {
  const columns: BoardColumn[] = [
    { key: 'a', label: 'A', category: 'todo' },
    { key: 'b', label: 'B', category: 'done' },
    { key: 'c', label: 'C', category: 'done' },
  ]
  const items = [
    { id: 1, col: 'b' },
    { id: 2, col: 'a' },
    { id: 3, col: 'zzz' },
    { id: 4, col: 'b' },
  ]
  const grouped = groupIntoColumns(items, columns, (i) => i.col)

  it('keeps column order', () => {
    expect([...grouped.keys()]).toEqual(['a', 'b', 'c'])
  })

  it('keeps input order within a column', () => {
    expect(grouped.get('b')?.map((i) => i.id)).toEqual([1, 4])
  })

  it('gives an empty column an empty array', () => {
    expect(grouped.get('c')).toEqual([])
  })

  it('drops an item that matches no column', () => {
    expect([...grouped.values()].flat().map((i) => i.id)).toEqual([2, 1, 4])
  })
})

describe('descriptionPreview', () => {
  it('takes the first non-blank line, without heading and inline markers', () => {
    expect(descriptionPreview('\n\n## Heading **bold**\nnext')).toBe('Heading bold')
  })

  it('is empty for a blank description', () => {
    expect(descriptionPreview('   ')).toBe('')
    expect(descriptionPreview('')).toBe('')
  })
})

describe('isClosedCategory', () => {
  it('is true for done and cancelled', () => {
    expect(isClosedCategory('done')).toBe(true)
    expect(isClosedCategory('cancelled')).toBe(true)
  })

  it('is false for open or missing categories', () => {
    expect(isClosedCategory('todo')).toBe(false)
    expect(isClosedCategory('in_progress')).toBe(false)
    expect(isClosedCategory(undefined)).toBe(false)
  })
})
