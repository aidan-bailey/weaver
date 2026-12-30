/** The part of an infinite query's answer that says whether its next page came. */
interface Answer {
  data?: { pages: unknown[] }
  hasNextPage: boolean
  isFetchNextPageError: boolean
}

// A turn ends when a request does, or when a change to the list restarts it, so this many are only met by as many
// changes in a row.
const MAX_TURNS = 100

/**
 * Loads the page after the `loaded` ones the list has. Asked not to cancel, `fetchNextPage` joins a refetch that is
 * under way and answers when that ends, and a page's request that a refetch cancels answers with the refetch: neither
 * brings the page, so it is asked for again. Ends with the page, with its error, when there is no page left, and once
 * `wanted` says the list is no longer the one on the page.
 */
export async function loadNextPage(
  fetchNextPage: (options: { cancelRefetch: boolean }) => Promise<Answer>,
  loaded: number,
  wanted: () => boolean,
): Promise<void> {
  for (let turn = 0; turn < MAX_TURNS && wanted(); turn++) {
    const { data, hasNextPage, isFetchNextPageError } = await fetchNextPage({ cancelRefetch: false })
    if ((data?.pages.length ?? 0) > loaded || !hasNextPage || isFetchNextPageError) return
  }
}
