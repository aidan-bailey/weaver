/**
 * The state of an Agents workspace action (Land, Push) that runs per agent. Pure and client-free: the hook that
 * holds the per-agent states applies these.
 */

/** ActionState is one agent's action: whether a request is in flight, and how the last one ended (null: none yet). */
export interface ActionState<O> {
  running: boolean
  outcome: O | null
}

/** IDLE_ACTION is an agent that has not run the action. */
export const IDLE_ACTION: ActionState<never> = Object.freeze({ running: false, outcome: null })

/** actionStarted marks an agent's action as running and clears its last outcome; an agent already running returns `states` itself. */
export function actionStarted<O>(states: Record<string, ActionState<O>>, itemKey: string): Record<string, ActionState<O>> {
  if (states[itemKey]?.running) return states
  return { ...states, [itemKey]: { running: true, outcome: null } }
}

/** actionSettled ends an agent's action with its outcome and leaves every other agent's state as it was. */
export function actionSettled<O>(states: Record<string, ActionState<O>>, itemKey: string, outcome: O): Record<string, ActionState<O>> {
  return { ...states, [itemKey]: { running: false, outcome } }
}
