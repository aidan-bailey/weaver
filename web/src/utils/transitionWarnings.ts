// Formatting for the transition-trigger engine's output: the warnings a status
// change returns when one of the transition's actions fails, and the
// transition_action_run / transition_action_failed item events. Pure: imports
// types and pure helpers only, so Vitest can load it without the API client.
import type { WorkItemWarning } from './dependencies'
import type { FormatTime } from './localTime'
import { statusText } from './workflowStatus'

export type TranslateFn = (key: string, params?: Record<string, unknown>) => string

export const TRANSITION_ACTION_FAILED = 'transition_action_failed'

const EVENT_RUN = 'transition_action_run'
const EVENT_FAILED = 'transition_action_failed'
const FALLBACK_REASON = 'errors.transition_action_dispatch_failed'

/** The warnings that report a failed transition action. */
export function transitionActionWarnings(warnings?: WorkItemWarning[] | null): WorkItemWarning[] {
  return (warnings ?? []).filter((w) => w.code === TRANSITION_ACTION_FAILED)
}

const REASON_QUEUED_START_RETRYING = 'queued_start_retrying'

/**
 * Translates a reason key from the API; an unknown key becomes the generic dispatch failure. A retrying
 * start names the time Weaver gives up (`until`, UTC) in the caller's format, or says nothing of a time
 * when the API sent none or an unreadable one.
 */
function reasonText(reason: unknown, reasonParams: Record<string, unknown> | undefined, t: TranslateFn, formatTime: FormatTime): string {
  if (reason === REASON_QUEUED_START_RETRYING) {
    const until = String(reasonParams?.until ?? '')
    if (until === '' || Number.isNaN(Date.parse(until))) return t('errors.queued_start_retrying_no_time')
    return t('errors.queued_start_retrying', { ...reasonParams, until: formatTime(until) })
  }
  const key = `errors.${String(reason ?? '')}`
  const text = t(key, reasonParams ?? {})
  return text === key ? t(FALLBACK_REASON) : text
}

/** A status's label from the server's key and display name; see `statusText`. */
function statusLabel(key: unknown, displayName: unknown, t: TranslateFn): string {
  const name = key ? String(key) : ''
  const display = displayName ? String(displayName) : ''
  return name ? statusText(t, name, display) : display
}

/** One sentence for a failed transition action, prefixed with `displayId: ` when given. */
export function formatTransitionWarning(w: WorkItemWarning, t: TranslateFn, formatTime: FormatTime, displayId?: string): string {
  const p = w.params ?? {}
  const from = statusLabel(p.from, p.from_name, t)
  const to = statusLabel(p.to, p.to_name, t)
  const reason = reasonText(p.reason, w.reason_params, t, formatTime)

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
  formatTime: FormatTime,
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
    // A start queued behind the closing session, or a prompt queued for a session to be ready; the run event
    // of the start follows (outcome 'started').
    if (m.outcome !== 'queued') return t('activity.transitionActionRun', params)
    return t(m.waiting_for === 'ready' ? 'activity.transitionActionQueuedReady' : 'activity.transitionActionQueued', params)
  }
  return t('activity.transitionActionFailed', {
    ...params,
    reason: reasonText(m.reason, m.reason_params as Record<string, unknown> | undefined, t, formatTime),
  })
}
