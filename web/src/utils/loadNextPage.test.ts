import { describe, expect, it, vi } from 'vitest'
import { InfiniteQueryObserver, QueryClient } from '@tanstack/react-query'
import { loadNextPage } from './loadNextPage'

/** A list of `last` pages whose requests end when the test says: `answer()` ends the oldest one under way. */
function pagedList(last: number) {
  const asked: number[] = []
  const open: { resolve: () => void; reject: () => void }[] = []
  let version = 'old'
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const observer = new InfiniteQueryObserver(client, {
    queryKey: ['list'],
    queryFn: ({ pageParam }) => {
      asked.push(pageParam)
      const answer = `${version} ${pageParam}`
      return new Promise<string>((resolve, reject) => open.push({ resolve: () => resolve(answer), reject: () => reject(new Error('refused')) }))
    },
    initialPageParam: 1,
    getNextPageParam: (_page: string, _pages: string[], param: number) => (param < last ? param + 1 : undefined),
  })
  observer.subscribe(() => {})
  /** Ends the oldest open request and lets what waits for it go on. */
  async function answer(how: 'resolve' | 'reject' = 'resolve') {
    await vi.waitFor(() => expect(open.length).toBeGreaterThan(0))
    open.shift()![how]()
    await new Promise((resolve) => setTimeout(resolve, 0))
  }
  return {
    asked,
    answer,
    change: () => { version = 'new'; void client.invalidateQueries({ queryKey: ['list'] }) },
    pages: () => observer.getCurrentResult().data?.pages,
    loadMore: (wanted = () => true) => loadNextPage(observer.fetchNextPage, observer.getCurrentResult().data?.pages.length ?? 0, wanted),
  }
}

describe('loadNextPage', () => {
  it('loads one page', async () => {
    const list = pagedList(3)
    await list.answer()
    const more = list.loadMore()
    await list.answer()
    await more
    expect(list.pages()).toEqual(['old 1', 'old 2'])
    expect(list.asked).toEqual([1, 2])
  })

  it('lets a refetch under way end first, so the rows it reads are the ones that stay', async () => {
    const list = pagedList(3)
    await list.answer()
    list.change()
    const more = list.loadMore()
    await list.answer()
    await list.answer()
    await more
    expect(list.pages()).toEqual(['new 1', 'new 2'])
    expect(list.asked).toEqual([1, 1, 2])
  })

  it('asks again for a page whose request a change cancelled', async () => {
    const list = pagedList(3)
    await list.answer()
    const more = list.loadMore()
    list.change()
    for (let i = 0; i < 3; i++) await list.answer() // the cancelled page, the refetch, the page
    await more
    expect(list.pages()).toEqual(['new 1', 'new 2'])
    expect(list.asked).toEqual([1, 2, 1, 2])
  })

  it('ends with a page that failed, and with a list that has no next page', async () => {
    const list = pagedList(2)
    await list.answer()
    const failed = list.loadMore()
    await list.answer('reject')
    await failed
    expect(list.pages()).toEqual(['old 1'])
    expect(list.asked).toEqual([1, 2])

    const again = list.loadMore()
    await list.answer()
    await again
    await list.loadMore()
    expect(list.pages()).toEqual(['old 1', 'old 2'])
  })

  it('stops once the list is no longer the one on the page', async () => {
    const list = pagedList(3)
    await list.answer()
    let shown = true
    list.change()
    const more = list.loadMore(() => shown)
    shown = false
    await list.answer()
    await more
    expect(list.pages()).toEqual(['new 1'])
    expect(list.asked).toEqual([1, 1])
  })

  it('gives up on a list that never answers with the page', async () => {
    const fetchNextPage = vi.fn(async () => ({ data: { pages: ['a'] }, hasNextPage: true, isFetchNextPageError: false }))
    await loadNextPage(fetchNextPage, 1, () => true)
    expect(fetchNextPage.mock.calls.length).toBeLessThanOrEqual(100)
  })
})
