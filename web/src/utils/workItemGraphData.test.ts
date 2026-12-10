import { describe, expect, it, vi } from 'vitest'
import type { RelatedItem, RelationEdge } from '@/api/workitems'
import { collectGraphPages, GRAPH_ITEM_CAP, GRAPH_PAGE_SIZE, type GraphPage } from './workItemGraphData'

type Row = { id: string }

const page = (ids: string[], cursor: string, hasMore: boolean, extra: Partial<GraphPage<Row>> = {}): GraphPage<Row> => ({
  data: ids.map((id) => ({ id })),
  meta: { cursor, has_more: hasMore, total: 7 },
  ...extra,
})

const edge = (id: string, source = 's', target = 't'): RelationEdge => ({
  id,
  source_id: source,
  target_id: target,
  relation_type: 'blocks',
})

const related = (id: string, title = id): RelatedItem => ({
  id,
  display_id: `X-${id}`,
  project_key: 'X',
  item_number: 1,
  namespace_slug: 'default',
  type: 'task',
  title,
  status: 'Open',
  status_category: 'todo',
})

/** Serves `make()` on every call, but throws past 20 calls so a loop that never ends fails the test instead of hanging it. */
function endlessFetch(make: () => GraphPage<Row>) {
  let calls = 0
  return vi.fn(async () => {
    if (++calls > 20) throw new Error('fetched more than 20 pages')
    return make()
  })
}

/** Serves the given pages in order, recording the cursor each call received. */
function fakeFetch(pages: GraphPage<Row>[]) {
  const cursors: (string | undefined)[] = []
  const fetchPage = vi.fn(async (cursor: string | undefined) => {
    cursors.push(cursor)
    return pages[cursors.length - 1]
  })
  return { fetchPage, cursors }
}

const ids = (start: number, n: number) => Array.from({ length: n }, (_, i) => `i${start + i}`)

describe('collectGraphPages', () => {
  it('has the documented page size and cap', () => {
    expect(GRAPH_PAGE_SIZE).toBe(100)
    expect(GRAPH_ITEM_CAP).toBe(1000)
  })

  it('follows the cursor until has_more is false', async () => {
    const { fetchPage, cursors } = fakeFetch([page(['a', 'b'], 'c1', true), page(['c'], 'c2', true), page(['d'], '', false)])
    const result = await collectGraphPages(fetchPage)
    expect(cursors).toEqual([undefined, 'c1', 'c2'])
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b', 'c', 'd'])
    expect(result).toMatchObject({ total: 7, truncated: false, relations: [], relatedItems: [] })
  })

  it('stops at the cap and says the cap cut it short', async () => {
    const pages = Array.from({ length: 12 }, (_, p) => page(ids(p * 100, 100), `c${p}`, true))
    const { fetchPage } = fakeFetch(pages)
    const result = await collectGraphPages(fetchPage)
    expect(fetchPage).toHaveBeenCalledTimes(10)
    expect(result.items).toHaveLength(1000)
    expect(result.truncated).toBe(true)
    expect(result.total).toBe(7)
  })

  it('is not truncated when the last page ends exactly at the cap', async () => {
    const pages = Array.from({ length: 10 }, (_, p) => page(ids(p * 100, 100), `c${p}`, p < 9))
    const { fetchPage } = fakeFetch(pages)
    const result = await collectGraphPages(fetchPage)
    expect(fetchPage).toHaveBeenCalledTimes(10)
    expect(result.items).toHaveLength(1000)
    expect(result.truncated).toBe(false)
  })

  it('cuts a page that would pass the cap', async () => {
    const { fetchPage } = fakeFetch([page(['a', 'b'], 'c1', true), page(['c', 'd'], 'c2', true), page(['e', 'f'], 'c3', true)])
    const result = await collectGraphPages(fetchPage, 3)
    expect(fetchPage).toHaveBeenCalledTimes(2)
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b', 'c'])
    expect(result.truncated).toBe(true)
  })

  it('is truncated when the final page is cut even though it has no more pages', async () => {
    const { fetchPage } = fakeFetch([page(['a', 'b'], 'c1', true), page(['c', 'd'], '', false)])
    const result = await collectGraphPages(fetchPage, 3)
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b', 'c'])
    expect(result.truncated).toBe(true)
  })

  it('keeps the first copy of an item, relation or related item seen on two pages', async () => {
    const first = { id: 'a', v: 1 }
    const { fetchPage } = fakeFetch([
      {
        data: [first],
        meta: { cursor: 'c1', has_more: true, total: 7 },
        relations: [edge('r1', 'a', 'x')],
        related_items: [related('x', 'first copy')],
      },
      {
        data: [{ id: 'a', v: 2 }, { id: 'b', v: 3 }],
        meta: { cursor: '', has_more: false, total: 7 },
        relations: [edge('r1', 'changed', 'changed'), edge('r2', 'b', 'x')],
        related_items: [related('x', 'second copy'), related('y')],
      },
    ] as unknown as GraphPage<Row>[])
    const result = await collectGraphPages(fetchPage)
    expect(result.items).toEqual([first, { id: 'b', v: 3 }])
    expect(result.relations).toEqual([edge('r1', 'a', 'x'), edge('r2', 'b', 'x')])
    expect(result.relatedItems).toEqual([related('x', 'first copy'), related('y')])
  })

  it('drops a related item that is also an item, whether that item came on an earlier or a later page', async () => {
    const { fetchPage } = fakeFetch([
      // 'a' is an item on this page; 'b' is only a related item here but an item on the next page.
      page(['a'], 'c1', true, { related_items: [related('a'), related('b'), related('z')] }),
      page(['b'], '', false, { related_items: [related('a')] }),
    ])
    const result = await collectGraphPages(fetchPage)
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b'])
    expect(result.relatedItems.map((r) => r.id)).toEqual(['z'])
  })

  it('stops when the API repeats a page with has_more still true', async () => {
    const fetchPage = endlessFetch(() => page(['a', 'b'], 'c1', true))
    const result = await collectGraphPages(fetchPage)
    expect(fetchPage).toHaveBeenCalledTimes(2)
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b'])
    expect(result.truncated).toBe(false)
  })

  it('stops when has_more is true but the cursor is empty', async () => {
    const fetchPage = endlessFetch(() => page(['a'], '', true))
    const result = await collectGraphPages(fetchPage)
    expect(fetchPage).toHaveBeenCalledTimes(1)
    expect(result.items.map((i) => i.id)).toEqual(['a'])
  })

  it('stops when a page adds no new item, even with a new cursor', async () => {
    const { fetchPage, cursors } = fakeFetch([page(['a', 'b'], 'c1', true), page(['a', 'b'], 'c2', true), page(['c'], '', false)])
    const result = await collectGraphPages(fetchPage)
    expect(cursors).toEqual([undefined, 'c1'])
    expect(result.items.map((i) => i.id)).toEqual(['a', 'b'])
  })

  it('rejects when a page fails', async () => {
    const fetchPage = vi
      .fn<(cursor: string | undefined) => Promise<GraphPage<Row>>>()
      .mockResolvedValueOnce(page(['a'], 'c1', true))
      .mockRejectedValueOnce(new Error('boom'))
    await expect(collectGraphPages(fetchPage)).rejects.toThrow('boom')
    expect(fetchPage).toHaveBeenCalledTimes(2)
  })
})
