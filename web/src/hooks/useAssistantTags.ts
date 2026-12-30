import { keepPreviousData, useQuery } from '@tanstack/react-query'
import type { AssistantTagResult } from '@/api/assistantTypes'
import { useDebounce } from '@/hooks/useDebounce'

/** Delay between the last keystroke after `@` and the search request. */
const TAG_SEARCH_DEBOUNCE_MS = 150

/** Where a chat's `@` picker searches. */
export interface TagSource {
  search: (q: string, signal: AbortSignal) => Promise<AssistantTagResult[]>
  /** The query key of a search for `q`, null before the first. */
  searchKey: (q: string | null) => readonly unknown[]
}

/**
 * The @ popup's search. `query` is null while no popup is open (nothing is
 * fetched); the previous rows stay on screen while the next query loads.
 * `searched` is the query the rows answer (or are being fetched for): it lags
 * `query` by the debounce, and null before the first popup opened.
 */
export function useTagSearch(query: string | null, source: TagSource | undefined) {
  const debounced = useDebounce(query, TAG_SEARCH_DEBOUNCE_MS)
  const search = useQuery({
    queryKey: source ? source.searchKey(debounced) : ['no-tag-search'],
    queryFn: ({ signal }) => source?.search(debounced ?? '', signal) ?? [],
    enabled: source !== undefined && debounced !== null,
    placeholderData: keepPreviousData,
  })
  return { ...search, searched: debounced }
}
