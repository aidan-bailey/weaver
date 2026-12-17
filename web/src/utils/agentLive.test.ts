import { afterEach, beforeEach, describe, it, expect, vi } from 'vitest'
import {
  AGENT_REFETCH_GAP_MS,
  AGENT_REFETCH_TIMEOUT_MS,
  AGENT_STREAM_RETRY_MAX_MS,
  NO_AGENT_LIVE,
  agentLiveKey,
  agentStreamDelay,
  agentStreamOpened,
  createAgentLiveRegistry,
  createLoadGate,
  createRefetchThrottle,
  parseAgentLiveFrame,
} from '@/utils/agentLive'

const item = '{"namespace":"acme","project_key":"PROJ","item_number":3}'

describe('parseAgentLiveFrame', () => {
  it('reads the ready and live frames', () => {
    expect(parseAgentLiveFrame({ event: 'ready', data: '{"live":true}' })).toEqual({ kind: 'ready', live: true })
    expect(parseAgentLiveFrame({ event: 'live', data: '{"live":false}' })).toEqual({ kind: 'live', live: false })
  })
  it('reads the session and turns frames', () => {
    expect(parseAgentLiveFrame({ event: 'session', data: item })).toEqual({ kind: 'session' })
    expect(parseAgentLiveFrame({ event: 'turns', data: item })).toEqual({ kind: 'turns' })
  })
  it('drops a frame it cannot read', () => {
    expect(parseAgentLiveFrame({ event: 'ready', data: 'nope' })).toBeNull()
    expect(parseAgentLiveFrame({ event: 'ready', data: '{"live":"yes"}' })).toBeNull()
    expect(parseAgentLiveFrame({ event: 'ready', data: 'null' })).toBeNull()
    expect(parseAgentLiveFrame({ event: 'other', data: item })).toBeNull()
    expect(parseAgentLiveFrame({ event: 'message', data: item })).toBeNull()
  })
})

describe('agentStreamOpened', () => {
  it('is true for a ready frame that says live, whatever the registry held', () => {
    expect(agentStreamOpened({ kind: 'ready', live: true }, false)).toBe(true)
    expect(agentStreamOpened({ kind: 'ready', live: true }, true)).toBe(true)
  })
  it('is true for a live frame only when it turns a feed live that was not', () => {
    expect(agentStreamOpened({ kind: 'live', live: true }, false)).toBe(true)
    expect(agentStreamOpened({ kind: 'live', live: true }, true)).toBe(false)
  })
  it('is false for any frame that says not live', () => {
    expect(agentStreamOpened({ kind: 'ready', live: false }, false)).toBe(false)
    expect(agentStreamOpened({ kind: 'ready', live: false }, true)).toBe(false)
    expect(agentStreamOpened({ kind: 'live', live: false }, true)).toBe(false)
  })
})

describe('agentStreamDelay', () => {
  it('backs off from a quick first reconnect to a cap', () => {
    expect([0, 1, 2, 3, 5, 9].map(agentStreamDelay)).toEqual([250, 2000, 4000, 8000, 30000, 30000])
    expect(agentStreamDelay(1000)).toBe(AGENT_STREAM_RETRY_MAX_MS)
  })
})

describe('agentLiveKey', () => {
  it('names the item, with the namespace when given', () => {
    expect(agentLiveKey('PROJ', 3)).toBe('/PROJ/3')
    expect(agentLiveKey('PROJ', 3, 'acme')).toBe('acme/PROJ/3')
  })
})

describe('createAgentLiveRegistry', () => {
  it('starts one stream for many holders and stops it with the last', () => {
    const reg = createAgentLiveRegistry()
    const stop = vi.fn()
    const start = vi.fn(() => stop)
    const r1 = reg.acquire('k', start)
    const r2 = reg.acquire('k', start)
    expect(start).toHaveBeenCalledTimes(1)
    r1()
    expect(stop).not.toHaveBeenCalled()
    r2()
    expect(stop).toHaveBeenCalledTimes(1)
  })

  it('ignores a release called twice', () => {
    const reg = createAgentLiveRegistry()
    const stop = vi.fn()
    const r1 = reg.acquire('k', () => stop)
    const r2 = reg.acquire('k', () => stop)
    r1()
    r1()
    expect(stop).not.toHaveBeenCalled()
    r2()
    expect(stop).toHaveBeenCalledTimes(1)
  })

  it('starts again after the last release', () => {
    const reg = createAgentLiveRegistry()
    const start = vi.fn(() => () => {})
    reg.acquire('k', start)()
    reg.acquire('k', start)
    expect(start).toHaveBeenCalledTimes(2)
  })

  it('gives NO_AGENT_LIVE for an unknown key', () => {
    const reg = createAgentLiveRegistry()
    expect(reg.get('nope')).toBe(NO_AGENT_LIVE)
    expect(NO_AGENT_LIVE).toEqual({ live: false, turns: 0 })
    expect(Object.isFrozen(NO_AGENT_LIVE)).toBe(true)
  })

  it('keeps one state object until the state changes', () => {
    const reg = createAgentLiveRegistry()
    reg.acquire('k', () => () => {})
    const first = reg.get('k')
    expect(reg.get('k')).toBe(first)
    reg.setLive('k', false)
    expect(reg.get('k')).toBe(first)
    reg.setLive('k', true)
    const live = reg.get('k')
    expect(live).not.toBe(first)
    expect(live).toEqual({ live: true, turns: 0 })
    expect(reg.get('k')).toBe(live)
    reg.bumpTurns('k')
    expect(reg.get('k')).not.toBe(live)
    expect(reg.get('k')).toEqual({ live: true, turns: 1 })
  })

  it('notifies once per change', () => {
    const reg = createAgentLiveRegistry()
    reg.acquire('k', () => () => {})
    const listener = vi.fn()
    const off = reg.subscribe(listener)
    reg.setLive('k', true)
    expect(listener).toHaveBeenCalledTimes(1)
    reg.setLive('k', true)
    expect(listener).toHaveBeenCalledTimes(1)
    reg.bumpTurns('k')
    reg.bumpTurns('k')
    expect(listener).toHaveBeenCalledTimes(3)
    expect(reg.get('k').turns).toBe(2)
    off()
    reg.bumpTurns('k')
    expect(listener).toHaveBeenCalledTimes(3)
  })

  it('forgets a key after its last release and ignores later signals', () => {
    const reg = createAgentLiveRegistry()
    const release = reg.acquire('k', () => () => {})
    reg.setLive('k', true)
    reg.bumpTurns('k')
    const listener = vi.fn()
    reg.subscribe(listener)
    release()
    expect(listener).toHaveBeenCalledTimes(1)
    expect(reg.get('k')).toBe(NO_AGENT_LIVE)
    reg.setLive('k', true)
    reg.bumpTurns('k')
    expect(reg.get('k')).toBe(NO_AGENT_LIVE)
    expect(listener).toHaveBeenCalledTimes(1)
  })

  it('keeps a signal the stream delivers from inside start, before acquire returns', () => {
    const reg = createAgentLiveRegistry()
    const listener = vi.fn()
    reg.subscribe(listener)
    const stop = vi.fn()
    const release = reg.acquire('k', () => {
      reg.setLive('k', true)
      reg.bumpTurns('k')
      return stop
    })
    expect(reg.get('k')).toEqual({ live: true, turns: 1 })
    expect(listener).toHaveBeenCalledTimes(2)
    // The state survives to be released: the stream's stop runs once, and the key is forgotten.
    release()
    expect(stop).toHaveBeenCalledTimes(1)
    expect(reg.get('k')).toBe(NO_AGENT_LIVE)
  })

  it('notifies nobody on the release of a key whose state never changed', () => {
    const reg = createAgentLiveRegistry()
    const first = reg.acquire('k', () => () => {})
    const second = reg.acquire('k', () => () => {})
    reg.setLive('k', false) // not a change
    const listener = vi.fn()
    reg.subscribe(listener)
    first()
    second()
    expect(reg.get('k')).toBe(NO_AGENT_LIVE)
    expect(listener).not.toHaveBeenCalled()
  })

  it('keeps keys apart', () => {
    const reg = createAgentLiveRegistry()
    reg.acquire('a', () => () => {})
    reg.acquire('b', () => () => {})
    reg.setLive('a', true)
    expect(reg.get('b')).toEqual({ live: false, turns: 0 })
  })
})

describe('createLoadGate', () => {
  it('lets a load start when none runs', () => {
    expect(createLoadGate().begin(false)).toBe(true)
  })
  it('owes a follow-up to a follow load requested while one runs', () => {
    const gate = createLoadGate()
    expect(gate.begin(false)).toBe(true)
    expect(gate.begin(true)).toBe(false)
    expect(gate.end()).toBe(true)
  })
  it('owes nothing when a follow load ran itself', () => {
    const gate = createLoadGate()
    expect(gate.begin(true)).toBe(true)
    expect(gate.end()).toBe(false)
  })
  it('owes nothing to a plain load requested while one runs', () => {
    const gate = createLoadGate()
    expect(gate.begin(false)).toBe(true)
    expect(gate.begin(false)).toBe(false)
    expect(gate.end()).toBe(false)
  })
  it('clears the debt once it is reported', () => {
    const gate = createLoadGate()
    gate.begin(false)
    gate.begin(true)
    expect(gate.end()).toBe(true)
    expect(gate.begin(false)).toBe(true)
    expect(gate.end()).toBe(false)
  })
})

describe('createRefetchThrottle', () => {
  const gap = AGENT_REFETCH_GAP_MS
  // Each call of run returns a promise the test settles.
  const runs = () => {
    const settle: Array<{ resolve: () => void; reject: (e: unknown) => void }> = []
    const run = vi.fn(
      () =>
        new Promise<void>((resolve, reject) => {
          settle.push({ resolve, reject })
        }),
    )
    return { run, settle }
  }
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('runs an idle signal at once', () => {
    const { run } = runs()
    createRefetchThrottle(run, gap).signal()
    expect(run).toHaveBeenCalledTimes(1)
  })
  it('folds signals during a cycle into one more, gapMs after the first ends', async () => {
    const { run, settle } = runs()
    const th = createRefetchThrottle(run, gap)
    th.signal()
    for (let i = 0; i < 5; i++) th.signal()
    await vi.advanceTimersByTimeAsync(gap * 3)
    expect(run).toHaveBeenCalledTimes(1)
    settle[0].resolve()
    await vi.advanceTimersByTimeAsync(gap - 1)
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(run).toHaveBeenCalledTimes(2)
    settle[1].resolve()
    await vi.advanceTimersByTimeAsync(gap * 3)
    expect(run).toHaveBeenCalledTimes(2)
  })
  it('defers a signal within gapMs of a cycle to its end, and runs one after the gap at once', async () => {
    const { run, settle } = runs()
    const th = createRefetchThrottle(run, gap)
    th.signal()
    settle[0].resolve()
    await vi.advanceTimersByTimeAsync(gap / 2)
    th.signal()
    expect(run).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(gap / 2)
    expect(run).toHaveBeenCalledTimes(2)
    settle[1].resolve()
    await vi.advanceTimersByTimeAsync(gap)
    th.signal()
    expect(run).toHaveBeenCalledTimes(3)
  })
  it('ends a cycle whose run rejects or throws', async () => {
    const { run, settle } = runs()
    const th = createRefetchThrottle(run, gap)
    th.signal()
    settle[0].reject(new Error('network'))
    await vi.advanceTimersByTimeAsync(gap)
    th.signal()
    expect(run).toHaveBeenCalledTimes(2)

    const throwing = vi.fn(() => {
      throw new Error('sync')
    })
    const th2 = createRefetchThrottle(throwing, gap)
    th2.signal()
    await vi.advanceTimersByTimeAsync(gap)
    th2.signal()
    expect(throwing).toHaveBeenCalledTimes(2)
  })
  it('stop cancels the pending cycle and ignores later signals', async () => {
    const { run, settle } = runs()
    const th = createRefetchThrottle(run, gap)
    th.signal()
    th.signal()
    settle[0].resolve()
    th.stop()
    await vi.advanceTimersByTimeAsync(gap * 3)
    th.signal()
    await vi.advanceTimersByTimeAsync(gap * 3)
    expect(run).toHaveBeenCalledTimes(1)
  })

  describe('a run that never settles', () => {
    const timeout = AGENT_REFETCH_TIMEOUT_MS

    it('counts as settled after the timeout, then runs the owed follow-up after the gap', async () => {
      const { run } = runs()
      const th = createRefetchThrottle(run, gap)
      th.signal()
      th.signal()
      await vi.advanceTimersByTimeAsync(timeout - 1)
      expect(run).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(gap)
      expect(run).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(1)
      expect(run).toHaveBeenCalledTimes(2)
    })

    it('lets a later signal run at once when nothing was owed', async () => {
      const { run } = runs()
      const th = createRefetchThrottle(run, gap)
      th.signal()
      await vi.advanceTimersByTimeAsync(timeout + gap)
      expect(run).toHaveBeenCalledTimes(1)
      th.signal()
      expect(run).toHaveBeenCalledTimes(2)
    })

    it('ignores the timed-out run settling late: the cycle after it is not ended early', async () => {
      const { run, settle } = runs()
      const th = createRefetchThrottle(run, gap)
      th.signal()
      th.signal()
      await vi.advanceTimersByTimeAsync(timeout + gap)
      expect(run).toHaveBeenCalledTimes(2)
      settle[0].resolve()
      await vi.advanceTimersByTimeAsync(gap * 3)
      th.signal() // the second run is still in flight, so this is owed, not run
      expect(run).toHaveBeenCalledTimes(2)
      settle[1].resolve()
      await vi.advanceTimersByTimeAsync(gap)
      expect(run).toHaveBeenCalledTimes(3)
    })

    it('does not time out a run that settled in time, and leaves no timer behind it', async () => {
      const { run, settle } = runs()
      const th = createRefetchThrottle(run, gap)
      th.signal()
      await vi.advanceTimersByTimeAsync(1000)
      settle[0].resolve()
      await vi.advanceTimersByTimeAsync(gap)
      // Idle again: the settled run's timeout was cleared, not left pending to fire later.
      expect(vi.getTimerCount()).toBe(0)
      th.signal()
      expect(run).toHaveBeenCalledTimes(2)
      th.signal() // owed, to run once the second run ends; the first run's timeout must not end it
      await vi.advanceTimersByTimeAsync(timeout - 1000)
      expect(run).toHaveBeenCalledTimes(2)
    })

    it('starts no follow-up after stop', async () => {
      const { run } = runs()
      const th = createRefetchThrottle(run, gap)
      th.signal()
      th.signal()
      th.stop()
      await vi.advanceTimersByTimeAsync(timeout + gap * 3)
      expect(run).toHaveBeenCalledTimes(1)
    })
  })
})
