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

function label(name: unknown, fallback: unknown): string {
  return String(name || fallback || '')
}

/** One sentence for a failed transition action, prefixed with `displayId: ` when given. */
export function formatTransitionWarning(w: WorkItemWarning, t: TranslateFn, displayId?: string): string {
  const p = w.params ?? {}
  const from = label(p.from_name, p.from)
  const to = label(p.to_name, p.to)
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
    from: label(m.from_name, m.from),
    to: label(m.to_name, m.to),
    number: m.action_number,
    action: t(`admin.workflowActions.types.${m.action_type}`),
  }
  if (event.event_type === EVENT_RUN) return t('activity.transitionActionRun', params)
  return t('activity.transitionActionFailed', {
    ...params,
    reason: reasonText(m.reason, m.reason_params as Record<string, unknown> | undefined, t),
  })
}
