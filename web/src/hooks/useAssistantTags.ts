import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { searchAssistantTags } from '@/api/assistant'
import { useDebounce } from '@/hooks/useDebounce'

/** Delay between the last keystroke after `@` and the search request. */
const TAG_SEARCH_DEBOUNCE_MS = 150

/**
 * The @ popup's search. `query` is null while no popup is open (nothing is
 * fetched); the previous rows stay on screen while the next query loads.
 * `searched` is the query the rows answer (or are being fetched for): it lags
 * `query` by the debounce, and null before the first popup opened.
 */
export function useAssistantTagSearch(query: string | null, ctx: { namespace?: string; projectKey?: string }) {
  const debounced = useDebounce(query, TAG_SEARCH_DEBOUNCE_MS)
  const search = useQuery({
    queryKey: ['assistant-tags', debounced, ctx.namespace ?? '', ctx.projectKey ?? ''],
    queryFn: ({ signal }) => searchAssistantTags(debounced ?? '', ctx, signal),
    enabled: debounced !== null,
    placeholderData: keepPreviousData,
  })
  return { ...search, searched: debounced }
}
