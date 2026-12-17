import type { SSEFrame } from '@/utils/sseParser'

/**
 * What an item's agent stream tells the page. `ready` opens the stream and `live` follows a change of
 * whether Weaver's feed is connected to loom's stream; both carry that. `session` says the item's session row changed and
 * `turns` that its transcript grew, so the page refetches the one it names.
 */
export type AgentLiveSignal = { kind: 'ready' | 'live'; live: boolean } | { kind: 'session' } | { kind: 'turns' }

/** parseAgentLiveFrame reads one SSE frame of the API's relay; null for a frame it does not know or cannot read. */
export function parseAgentLiveFrame(frame: SSEFrame): AgentLiveSignal | null {
  switch (frame.event) {
    case 'ready':
    case 'live': {
      let body: unknown
      try {
        body = JSON.parse(frame.data)
      } catch {
        return null
      }
      const live = (body as { live?: unknown } | null)?.live
      return typeof live === 'boolean' ? { kind: frame.event, live } : null
    }
    case 'session':
      return { kind: 'session' }
    case 'turns':
      return { kind: 'turns' }
    default:
      return null
  }
}

/**
 * agentStreamOpened is whether a `ready` or `live` frame connects the page to a live feed, so the chat must be read
 * again: the server signals a change only when loom reports one, never on a subscribe, so a change in the gap
 * before `ready`, or while the feed was not live, would otherwise be missed. True for a `ready` that says live (a
 * stream that opened or reconnected) and for a `live` that turns a feed live that was not; a `live` frame for a
 * feed already live, and any frame that says not live, need nothing: the polls cover them.
 */
export function agentStreamOpened(sig: { kind: 'ready' | 'live'; live: boolean }, wasLive: boolean): boolean {
  return sig.live && (sig.kind === 'ready' || !wasLive)
}

/** The stream is dropped and reopened when nothing, not even a ping, arrives for this long. */
export const AGENT_STREAM_IDLE_MS = 45000
/** A stream that stayed open this long counts as healthy: the backoff starts over. */
export const AGENT_STREAM_STABLE_MS = 30000
/** The wait before the first reconnect of a stream that was open. */
export const AGENT_STREAM_RECONNECT_MS = 250
/** The wait before the second reconnect; each further failure doubles it. */
export const AGENT_STREAM_RETRY_MS = 2000
/** The longest wait between reconnects. */
export const AGENT_STREAM_RETRY_MAX_MS = 30000

/** agentStreamDelay is the wait before reconnecting after `failures` failures in a row. */
export function agentStreamDelay(failures: number): number {
  if (failures <= 0) return AGENT_STREAM_RECONNECT_MS
  return Math.min(AGENT_STREAM_RETRY_MS * 2 ** (failures - 1), AGENT_STREAM_RETRY_MAX_MS)
}

/** agentLiveKey names one item's stream; the namespace is its slug, empty for the active one. */
export function agentLiveKey(projectKey: string, itemNumber: number, namespace = ''): string {
  return `${namespace}/${projectKey}/${itemNumber}`
}

/** What the page knows from an item's stream: whether Weaver's feed is connected to loom's stream, and a count of transcript changes. */
export interface AgentLiveState {
  live: boolean
  turns: number
}

/** The state of an item with no stream held. */
export const NO_AGENT_LIVE: AgentLiveState = Object.freeze({ live: false, turns: 0 })

/**
 * A registry shares one stream per item among every component that wants it. States are immutable and
 * replaced on change, so `get` returns the same object until a value changes (what
 * `useSyncExternalStore` needs from a snapshot).
 */
export interface AgentLiveRegistry {
  /** acquire holds the key's stream, starting it with `start` for the first holder; the returned release is safe to call twice. */
  acquire(key: string, start: () => () => void): () => void
  get(key: string): AgentLiveState
  /** setLive records whether Weaver's feed is connected to loom's stream; it does nothing for a key nobody holds. */
  setLive(key: string, live: boolean): void
  /** bumpTurns records that the transcript changed; it does nothing for a key nobody holds. */
  bumpTurns(key: string): void
  subscribe(listener: () => void): () => void
}

export function createAgentLiveRegistry(): AgentLiveRegistry {
  interface Entry {
    holders: number
    stop: () => void
    state: AgentLiveState
  }
  const entries = new Map<string, Entry>()
  const listeners = new Set<() => void>()
  const notify = () => {
    for (const l of [...listeners]) l()
  }

  return {
    acquire(key, start) {
      let entry = entries.get(key)
      if (entry) {
        entry.holders++
      } else {
        // Register before starting, so a signal the stream delivers at once finds its key.
        entry = { holders: 1, stop: () => {}, state: NO_AGENT_LIVE }
        entries.set(key, entry)
        entry.stop = start()
      }
      const held = entry
      let released = false
      return () => {
        if (released) return
        released = true
        held.holders--
        if (held.holders > 0) return
        entries.delete(key)
        held.stop()
        if (held.state !== NO_AGENT_LIVE) notify()
      }
    },
    get(key) {
      return entries.get(key)?.state ?? NO_AGENT_LIVE
    },
    setLive(key, live) {
      const entry = entries.get(key)
      if (!entry || entry.state.live === live) return
      entry.state = { ...entry.state, live }
      notify()
    },
    bumpTurns(key) {
      const entry = entries.get(key)
      if (!entry) return
      entry.state = { ...entry.state, turns: entry.state.turns + 1 }
      notify()
    },
    subscribe(listener) {
      listeners.add(listener)
      return () => {
        listeners.delete(listener)
      }
    },
  }
}

/** The least time between the end of one signalled refetch of an item's session and the start of the next. */
export const AGENT_REFETCH_GAP_MS = 300
/** A refetch that has not settled after this long counts as settled, so a hung request cannot hold the throttle until the browser gives up on it. */
export const AGENT_REFETCH_TIMEOUT_MS = 10_000

/**
 * A refetch throttle keeps one refetch cycle in flight. A signal while idle starts one at once; signals
 * during a cycle, or within `gapMs` after it ended, fold into one more, which starts `gapMs` after the
 * previous one ended. A run that rejects still ends its cycle, and so does one that has not settled after
 * AGENT_REFETCH_TIMEOUT_MS; it settling later changes nothing. After `stop`, nothing more runs.
 */
export interface RefetchThrottle {
  signal(): void
  stop(): void
}

export function createRefetchThrottle(run: () => Promise<unknown>, gapMs: number): RefetchThrottle {
  let phase: 'idle' | 'running' | 'gap' = 'idle'
  let owed = false
  let stopped = false
  let timer: ReturnType<typeof setTimeout> | null = null
  let guard: ReturnType<typeof setTimeout> | null = null
  const start = () => {
    phase = 'running'
    let cycle: Promise<unknown>
    try {
      cycle = run()
    } catch (err) {
      cycle = Promise.reject(err)
    }
    // The run's settling and its timeout race to end the cycle; the one that loses finds it ended.
    let ended = false
    const settle = () => {
      if (ended) return
      ended = true
      if (guard !== null) clearTimeout(guard)
      guard = null
      end()
    }
    guard = setTimeout(settle, AGENT_REFETCH_TIMEOUT_MS)
    cycle.then(settle, settle)
  }
  const end = () => {
    if (stopped) return
    phase = 'gap'
    timer = setTimeout(() => {
      timer = null
      if (owed) {
        owed = false
        start()
      } else {
        phase = 'idle'
      }
    }, gapMs)
  }
  return {
    signal() {
      if (stopped) return
      if (phase === 'idle') start()
      else owed = true
    },
    stop() {
      stopped = true
      owed = false
      if (timer !== null) clearTimeout(timer)
      timer = null
      if (guard !== null) clearTimeout(guard)
      guard = null
    },
  }
}

/**
 * A load gate keeps one load of a transcript running at a time. A load asked for by a stream signal
 * (`follow`) that arrives mid-load cannot be dropped, since the load in flight may have read before the
 * change; `end` reports that a follow-up load is owed.
 */
export interface LoadGate {
  /** begin reports whether the caller may load now; false means a load runs (and a follow load is now owed). */
  begin(follow: boolean): boolean
  /** end finishes the load in flight and reports whether a follow-up load is owed. */
  end(): boolean
}

export function createLoadGate(): LoadGate {
  let inFlight = false
  let owed = false
  return {
    begin(follow) {
      if (inFlight) {
        if (follow) owed = true
        return false
      }
      inFlight = true
      return true
    },
    end() {
      inFlight = false
      const o = owed
      owed = false
      return o
    },
  }
}
