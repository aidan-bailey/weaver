// Formatting for the transition-trigger engine's output: the warnings a status
// change returns when one of the transition's actions fails, and the
// transition_action_run / transition_action_failed item events. Pure: imports
// types only, so Vitest can load it without the API client.
import type { WorkItemWarning } from './dependencies'

export type TranslateFn = (key: string, params?: Record<string, unknown>) => string

export const TRANSITION_ACTION_FAILED = 'transition_action_failed'

const EVENT_RUN = 'transition_action_run'
const EVENT_FAILED = 'transition_action_failed'
const FALLBACK_REASON = 'errors.transition_action_dispatch_failed'

/** The warnings that report a failed transition action. */
export function transitionActionWarnings(warnings?: WorkItemWarning[] | null): WorkItemWarning[] {
  return (warnings ?? []).filter((w) => w.code === TRANSITION_ACTION_FAILED)
}

/** Translates a reason key from the API; an unknown key becomes the generic dispatch failure. */
function reasonText(reason: unknown, reasonParams: Record<string, unknown> | undefined, t: TranslateFn): string {
  const key = `errors.${String(reason ?? '')}`
  const text = t(key, reasonParams ?? {})
  return text === key ? t(FALLBACK_REASON) : text
}

/** A status's label: the translation of a built-in status, else the server's display name, else the status key. */
function statusLabel(key: unknown, displayName: unknown, t: TranslateFn): string {
  const fallback = String(displayName || key || '')
  if (!key) return fallback
  return t(`workitems.statuses.${String(key)}`, { defaultValue: fallback })
}

/** One sentence for a failed transition action, prefixed with `displayId: ` when given. */
export function formatTransitionWarning(w: WorkItemWarning, t: TranslateFn, displayId?: string): string {
  const p = w.params ?? {}
  const from = statusLabel(p.from, p.from_name, t)
  const to = statusLabel(p.to, p.to_name, t)
  const reason = reasonText(p.reason, w.reason_params, t)

  let message: string
  if (p.action_number === undefined) {
    message = t('workitems.transitionWarning.lookupFailed', { from, to, reason })
  } else {
    message = t('workitems.transitionWarning.failed', {
      from,
      to,
      number: p.action_number,
      count: p.action_count,
      action: t(`admin.workflowActions.types.${p.action_type}`),
      reason,
    })
    if (Number(p.action_number) < Number(p.action_count)) {
      message += ' ' + t('workitems.transitionWarning.remaining')
    }
  }
  return displayId ? `${displayId}: ${message}` : message
}

/** The activity-feed text for a transition action event, or null for any other event type. */
export function formatTransitionActionEvent(
  event: { event_type: string; metadata: Record<string, unknown> },
  t: TranslateFn,
): string | null {
  if (event.event_type !== EVENT_RUN && event.event_type !== EVENT_FAILED) return null
  const m = event.metadata ?? {}
  const params = {
    from: statusLabel(m.from, m.from_name, t),
    to: statusLabel(m.to, m.to_name, t),
    number: m.action_number,
    action: t(`admin.workflowActions.types.${m.action_type}`),
  }
  if (event.event_type === EVENT_RUN) {
    // A start queued behind the closing session; the run event of its start follows (outcome 'started').
    return t(m.outcome === 'queued' ? 'activity.transitionActionQueued' : 'activity.transitionActionRun', params)
  }
  return t('activity.transitionActionFailed', {
    ...params,
    reason: reasonText(m.reason, m.reason_params as Record<string, unknown> | undefined, t),
  })
}
