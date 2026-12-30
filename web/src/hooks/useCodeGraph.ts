import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { codeGraphApi } from '@/api/codeGraph'
import { retryUnlessClientError } from '@/hooks/useRepoCode'
import { getErrorKey, isClientError } from '@/utils/apiError'
import { codeGraphRefetchInterval, type GraphAddress } from '@/utils/codeGraph'

const SEARCH_LIMIT = 10

const key = (repoId: string, ...rest: string[]) => ['codeGraph', repoId, ...rest]

/**
 * What the answers about one graph share: their keys hold its `built_at`, so an answer never goes
 * stale, and one the API refused is not asked for again when the window is focused or the network
 * comes back, which would blank the page for a moment each time.
 */
const unlessRefused = (query: { state: { error: unknown } }) => !isClientError(query.state.error)
const OF_ONE_GRAPH = {
  staleTime: Infinity,
  refetchOnWindowFocus: unlessRefused,
  refetchOnReconnect: unlessRefused,
  retry: retryUnlessClientError,
}

/**
 * The graph as a whole, asked for again while it is being built, behind or failed. `error` is why
 * there is none, and stays while the next answer is on its way: the query itself forgets it then.
 */
function useOutline(repoId: string) {
  const [last, setLast] = useState<{ error: unknown; key?: string }>({ error: null })
  const query = useQuery({
    queryKey: key(repoId, 'outline'),
    queryFn: () => codeGraphApi.outline(repoId),
    // A lost connection says nothing about the graph, so the refusal before it still sets the pace.
    refetchInterval: ({ state }) => codeGraphRefetchInterval(state.data, getErrorKey(state.error) ?? last.key),
    retry: retryUnlessClientError,
  })
  if (query.error && query.error !== last.error) setLast({ error: query.error, key: getErrorKey(query.error) ?? last.key })
  if (query.isSuccess && last.error) setLast({ error: null })
  return { data: query.data, error: query.error ?? (query.data ? null : last.error), refetch: query.refetch }
}

/**
 * The repository's graph and what the page's address names in it. A node's own group is the one
 * shown, whatever group the address names. `gone` says that the graph has no such group or node, and
 * is not said of a group while the node is on its way: it may be in another one by now.
 *
 * All three are of one graph: when a group's or a node's answer comes from another one than the
 * outline, or is refused, the outline is asked for again, and a new one asks for the others again.
 */
export function useCodeGraph(repoId: string, address: GraphAddress) {
  const outline = useOutline(repoId)
  const builtAt = outline.data?.built_at ?? ''

  const node = useQuery({
    ...OF_ONE_GRAPH,
    queryKey: key(repoId, 'node', address.node, builtAt),
    queryFn: () => codeGraphApi.node(repoId, address.node),
    enabled: builtAt !== '' && address.node !== '',
    placeholderData: (previous, of) => (of?.queryKey[1] === repoId && of.queryKey[3] === address.node ? previous : undefined),
  })
  const groupId = (address.node !== '' && node.data?.node.group.id) || address.group
  const group = useQuery({
    ...OF_ONE_GRAPH,
    queryKey: key(repoId, 'group', groupId, builtAt),
    queryFn: () => codeGraphApi.group(repoId, groupId),
    enabled: builtAt !== '' && groupId !== '',
    placeholderData: (previous, of) => (of?.queryKey[1] === repoId && of.queryKey[3] === groupId ? previous : undefined),
  })

  // The last graph's answer, shown meanwhile, says nothing about where the node is in this one.
  const nodeOnItsWay = address.node !== '' && (node.isPending || node.isPlaceholderData)
  const groupError = nodeOnItsWay && isClientError(group.error) ? null : group.error
  const isGone = (error: unknown) => getErrorKey(error) === 'code_graph_name_not_found'
  const gone = isGone(node.error) || isGone(groupError)

  const outdated = [group, node].some(
    (q) => isClientError(q.error) || (q.data !== undefined && !q.isPlaceholderData && q.data.built_at !== builtAt),
  )
  const refetchOutline = outline.refetch
  useEffect(() => {
    if (outdated) void refetchOutline({ cancelRefetch: false })
  }, [outdated, refetchOutline])

  return { outline, group: { data: group.data, error: groupError, refetch: group.refetch }, node, groupId, gone }
}

/** The best matches for a question; the last question's stay while a new one's are on their way. */
export function useCodeGraphSearch(repoId: string, builtAt: string, question: string) {
  return useQuery({
    ...OF_ONE_GRAPH,
    queryKey: key(repoId, 'search', question, builtAt),
    queryFn: () => codeGraphApi.search(repoId, question, SEARCH_LIMIT),
    enabled: question !== '',
    placeholderData: (previous, of) => (of?.queryKey[1] === repoId ? previous : undefined),
  })
}
