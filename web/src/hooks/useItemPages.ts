import { useEffect, useRef, useState } from 'react'
import { hashKey, keepPreviousData, useInfiniteQuery } from '@tanstack/react-query'
import type { InfiniteData, QueryKey, UseInfiniteQueryResult } from '@tanstack/react-query'
import { listInboxItems, type InboxFilter } from '@/api/inbox'
import { listWatchedItems, listWorkItems, type WorkItemFilter, type WorkItemListResponse } from '@/api/workitems'
import { loadNextPage } from '@/utils/loadNextPage'

// The lists that "Load more" makes longer. One infinite query holds all their pages, so whatever refreshes a list
// (a change to its items, the Refresh button, the refresh interval) reads every loaded page again, not only the first.
// Each hook returns the query beside `loadMore`, which a Load more button calls in place of `fetchNextPage`.

/** The cursor of the page after `last`: the id of its last row. */
const nextCursor = (last: WorkItemListResponse) => (last.meta.has_more ? last.data[last.data.length - 1]?.id : undefined)

/**
 * What a Load more button needs of an infinite query. `loadMore` lets a refetch under way end first, where
 * `fetchNextPage` would cancel it and leave the rows on the page as they were, and it still loads the page when a
 * change to the list cancels the load. A list with another key, or a page that is left, ends the wait.
 */
export function useLoadMore(
  query: Pick<UseInfiniteQueryResult<InfiniteData<unknown>>, 'data' | 'isFetchingNextPage' | 'fetchNextPage'>,
  queryKey: QueryKey,
) {
  const { data, isFetchingNextPage, fetchNextPage } = query
  const list = hashKey(queryKey)
  const shownList = useRef<string | null>(null)
  useEffect(() => {
    shownList.current = list
    return () => { shownList.current = null }
  }, [list])

  const [loadingList, setLoadingList] = useState<string | null>(null)
  async function loadMore() {
    setLoadingList(list)
    await loadNextPage(fetchNextPage, data?.pages.length ?? 0, () => shownList.current === list)
    setLoadingList((loading) => (loading === list ? null : loading))
  }

  return { loadMore, isLoadingMore: isFetchingNextPage || loadingList === list }
}

/** A project's items, page by page. */
export function useWorkItemPages(projectKey: string, filter: WorkItemFilter, refetchInterval?: number, enabled = true) {
  const queryKey = ['projects', projectKey, 'items', filter, 'pages']
  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => listWorkItems(projectKey, { ...filter, cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: nextCursor,
    enabled: !!projectKey && enabled,
    refetchInterval: refetchInterval || false,
  })
  return { query, ...useLoadMore(query, queryKey) }
}

/** The items the user watches, page by page. */
export function useWatchedItemPages(projectKeys: string[], filter: WorkItemFilter, refetchInterval?: number) {
  const queryKey = ['watchedItems', 'list', projectKeys, filter, 'pages']
  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => listWatchedItems(projectKeys, { ...filter, cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: nextCursor,
    refetchInterval: refetchInterval || false,
  })
  return { query, ...useLoadMore(query, queryKey) }
}

/** The user's inbox, page by page. */
export function useInboxPages(filter: InboxFilter, refetchInterval?: number) {
  const queryKey = ['inbox', 'items', filter, 'pages']
  const query = useInfiniteQuery({
    queryKey,
    queryFn: ({ pageParam }) => listInboxItems({ ...filter, cursor: pageParam || undefined }),
    initialPageParam: '',
    getNextPageParam: (last) => (last.has_more ? last.items[last.items.length - 1]?.id : undefined),
    refetchInterval: refetchInterval || false,
    placeholderData: keepPreviousData,
  })
  return { query, ...useLoadMore(query, queryKey) }
}
