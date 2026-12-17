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

/** actionSettled ends an agent's action with its outcome (null: back to idle) and leaves every other agent's state as it was. */
export function actionSettled<O>(states: Record<string, ActionState<O>>, itemKey: string, outcome: O | null): Record<string, ActionState<O>> {
  return { ...states, [itemKey]: { running: false, outcome } }
}

/**
 * settleAction runs `perform` and hands what it ended with to `onSettled`: its outcome, or for a rejection (or a
 * throw) the `failureOutcome` the caller builds from the error, or null without one, which puts the agent back to
 * idle. It never rejects, so an agent whose action failed in a way nobody planned is not left `running`.
 */
export async function settleAction<O>(
  perform: () => Promise<O>,
  onSettled: (outcome: O | null) => void,
  failureOutcome?: (error: unknown) => O,
): Promise<void> {
  let outcome: O | null
  try {
    outcome = await perform()
  } catch (error) {
    outcome = failureOutcome ? failureOutcome(error) : null
  }
  onSettled(outcome)
}
