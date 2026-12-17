import { useCallback, useRef, useState } from 'react'
import { IDLE_ACTION, actionSettled, actionStarted, settleAction, type ActionState } from '@/utils/agentAction'

export interface AgentActions<O> {
  /** The action state of the agent with this key; idle for none and for one that never ran it. */
  stateOf(itemKey: string | null): ActionState<O>
  /**
   * Runs `perform` for the agent and stores its outcome. `perform` returns its failures as outcomes and starts its
   * own follow-up refreshes before it resolves (the caller does not wait for them); one that rejects anyway leaves
   * the agent idle. The promise resolves when the outcome is stored and never rejects; a call for an agent already running returns that run's promise.
   */
  run(itemKey: string, perform: () => Promise<O>): Promise<void>
}

/**
 * The page's state of one per-agent action (Land, Push), one entry per agent. It is not a `useMutation`: several
 * agents can run the action at once, and the state must outlive every component under the page (a tab, a dialog
 * or the pane switching to another agent unmounts its observers, and a mutation's result goes with them). Mount
 * it once, high on the page.
 */
export function useAgentActions<O>(): AgentActions<O> {
  const [states, setStates] = useState<Record<string, ActionState<O>>>({})
  // The runs in flight by agent, read synchronously so a second click before the next render joins the first run
  // (and the dialog it came from closes with it) instead of starting another.
  const inFlight = useRef(new Map<string, Promise<void>>())

  const stateOf = useCallback((itemKey: string | null): ActionState<O> => (itemKey === null ? IDLE_ACTION : (states[itemKey] ?? IDLE_ACTION)), [states])

  const run = useCallback((itemKey: string, perform: () => Promise<O>): Promise<void> => {
    const running = inFlight.current.get(itemKey)
    if (running) return running
    setStates((prev) => actionStarted(prev, itemKey))
    const settle = (): Promise<void> => settleAction(perform, (outcome) => setStates((prev) => actionSettled(prev, itemKey, outcome)))
    // Released only if the entry is still this run's: `finally` runs before the promise resolves, so a caller that
    // resumes finds the agent idle.
    const promise: Promise<void> = settle().finally(() => {
      if (inFlight.current.get(itemKey) === promise) inFlight.current.delete(itemKey)
    })
    inFlight.current.set(itemKey, promise)
    return promise
  }, [])

  return { stateOf, run }
}
