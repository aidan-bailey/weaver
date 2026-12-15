import { useEffect } from 'react'
import { useQueryClient, type QueryClient } from '@tanstack/react-query'
import { AgentStreamError, streamAgentSession } from '@/api/agentSessions'
import { agentLive } from '@/hooks/agentLiveStore'
import { MY_AGENTS_KEY, NEEDS_YOU_KEY } from '@/hooks/useAgentSession'
import { agentSessionQueryKey } from '@/utils/agentSession'
import {
  AGENT_REFETCH_GAP_MS,
  AGENT_STREAM_STABLE_MS,
  agentLiveKey,
  agentStreamDelay,
  createRefetchThrottle,
  parseAgentLiveFrame,
} from '@/utils/agentLive'

interface LiveItem {
  projectKey: string
  itemNumber: number
  namespace?: string
}

/** Resolves after `ms`, or at once when `signal` aborts. */
function wait(ms: number, signal: AbortSignal): Promise<void> {
  return new Promise((resolve) => {
    if (signal.aborted) return resolve()
    const done = () => {
      clearTimeout(id)
      signal.removeEventListener('abort', done)
      resolve()
    }
    const id = setTimeout(done, ms)
    signal.addEventListener('abort', done, { once: true })
  })
}

/**
 * Runs the item's stream until `signal` aborts: each signal updates the registry or refetches a query,
 * and a stream that ends is reopened after a backoff. A 4xx refusal ends the loop. A failure shows nothing.
 */
async function runLoop(qc: QueryClient, item: LiveItem, key: string, signal: AbortSignal): Promise<void> {
  const { projectKey, itemNumber, namespace } = item
  let failures = 0
  // Throttled: an invalidation cancels the query's fetch in flight and starts another, and loom signals
  // a working session several times a second, so unthrottled signals could keep the view from landing.
  const refetch = createRefetchThrottle(
    () =>
      Promise.all([
        // Exact: the view's key prefixes the documents, archives and launch-options keys, which must not refetch per signal.
        qc.invalidateQueries({ queryKey: agentSessionQueryKey(projectKey, itemNumber, namespace), exact: true }),
        qc.invalidateQueries({ queryKey: MY_AGENTS_KEY }),
        qc.invalidateQueries({ queryKey: NEEDS_YOU_KEY }),
      ]),
    AGENT_REFETCH_GAP_MS,
  )
  signal.addEventListener('abort', () => refetch.stop(), { once: true })
  while (!signal.aborted) {
    const openedAt = Date.now()
    let status = 0
    try {
      await streamAgentSession(
        projectKey,
        itemNumber,
        namespace,
        (frame) => {
          const sig = parseAgentLiveFrame(frame)
          if (!sig) return
          if (sig.kind === 'ready' || sig.kind === 'live') {
            // The server signals a change only when loom reports one, never on a subscribe, so a change
            // in the gap before `ready` or across a reconnect is read here. `live` frames that do not
            // connect the feed need nothing: the polls cover them.
            const opened = sig.live && (sig.kind === 'ready' || !agentLive.get(key).live)
            agentLive.setLive(key, sig.live)
            if (opened) {
              refetch.signal()
              agentLive.bumpTurns(key)
            }
          } else if (sig.kind === 'session') {
            refetch.signal()
          } else {
            agentLive.bumpTurns(key)
          }
        },
        signal,
      )
    } catch (err) {
      if (err instanceof AgentStreamError) status = err.status
    }
    // Aborted first: a release followed at once by a new acquire of the same item must not write into the new entry.
    if (signal.aborted) return
    agentLive.setLive(key, false)
    // A refusal (auth, a route this API lacks) will not change by retrying; the polls carry the page.
    if (status >= 400 && status < 500) return
    failures = Date.now() - openedAt >= AGENT_STREAM_STABLE_MS ? 0 : failures + 1
    await wait(agentStreamDelay(failures), signal)
  }
}

/**
 * useAgentLiveStream holds the item's live stream while mounted (null holds none). Components that
 * hold the same item share one connection. The stream's signals refetch the session view and tell
 * `useAgentLiveState` readers when the transcript changed; it never shows an error.
 */
export function useAgentLiveStream(item: LiveItem | null): void {
  const qc = useQueryClient()
  const projectKey = item?.projectKey
  const itemNumber = item?.itemNumber
  const namespace = item?.namespace
  const key = projectKey === undefined || itemNumber === undefined ? null : agentLiveKey(projectKey, itemNumber, namespace)
  useEffect(() => {
    if (key === null || projectKey === undefined || itemNumber === undefined) return
    return agentLive.acquire(key, () => {
      const ctl = new AbortController()
      // The loop catches everything itself; a start that threw would leave the registry's entry stuck.
      void runLoop(qc, { projectKey, itemNumber, namespace }, key, ctl.signal).catch(() => {})
      return () => ctl.abort()
    })
  }, [key, projectKey, itemNumber, namespace, qc])
}
