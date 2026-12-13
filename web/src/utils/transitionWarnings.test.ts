import { describe, expect, it } from 'vitest'
import type { WorkItemWarning } from './dependencies'
import {
  formatTransitionActionEvent,
  formatTransitionWarning,
  transitionActionWarnings,
  type TranslateFn,
} from './transitionWarnings'

const dict: Record<string, string> = {
  'errors.transition_action_not_assignee': 'Assign the item to yourself to run its transition actions.',
  'errors.transition_action_timeout': 'The action took too long to start and was stopped.',
  'errors.transition_action_dispatch_failed': 'The action could not be started.',
  'errors.transition_action_lookup_failed': "The transition's actions could not be loaded.",
  'errors.transition_action_no_session': 'This item has no active agent session to prompt.',
  'workitems.transitionWarning.failed':
    'Moved from {{from}} to {{to}}, but action {{number}} of {{count}} ({{action}}) failed: {{reason}}',
  'workitems.transitionWarning.remaining': "The remaining actions didn't run.",
  'workitems.transitionWarning.lookupFailed':
    'Moved from {{from}} to {{to}}, but its actions could not run: {{reason}}',
  'activity.transitionActionRun': 'ran action {{number}} ({{action}}) on {{from}} → {{to}}',
  'activity.transitionActionQueued':
    'queued action {{number}} ({{action}}) on {{from}} → {{to}}; it starts once the current session has closed',
  'activity.transitionActionQueuedReady':
    "queued action {{number}} ({{action}}) on {{from}} → {{to}}; its prompt is sent once the session is ready",
  'errors.queued_start_retrying': 'Loom could not be reached. Weaver keeps trying until {{until}}.',
  'errors.queued_start_retrying_no_time': 'Loom could not be reached. Weaver keeps trying.',
  'activity.transitionActionFailed': 'action {{number}} ({{action}}) failed on {{from}} → {{to}}: {{reason}}',
  'workitems.statuses.done': 'Erledigt',
  'admin.workflowActions.types.prompt_session': 'Prompt session',
  'admin.workflowActions.types.start_session': 'Start session',
}

/** A stand-in for the app's formatter: the zone and locale are the caller's, so a test sees which time it got. */
const fmt = (iso: string): string => `local(${iso})`

const t: TranslateFn = (key, params) => {
  const tpl = dict[key]
  if (tpl === undefined) return typeof params?.defaultValue === 'string' ? params.defaultValue : key
  return tpl.replace(/\{\{(\w+)\}\}/g, (_, name: string) => String(params?.[name] ?? ''))
}

function failed(params: Record<string, string>): WorkItemWarning {
  return {
    code: 'transition_action_failed',
    blockers: null,
    hidden_blockers: 0,
    params: {
      from: 'in_progress',
      to: 'in_review',
      from_name: 'In Progress',
      to_name: 'In Review',
      action_id: 'a1',
      action_type: 'prompt_session',
      action_number: '1',
      action_count: '2',
      reason: 'transition_action_no_session',
      ...params,
    },
  }
}

describe('transitionActionWarnings', () => {
  it('filters to transition warnings', () => {
    const out = transitionActionWarnings([
      { code: 'blocked_item_started', blockers: ['A-1'] },
      failed({}),
    ])
    expect(out).toHaveLength(1)
    expect(out[0].code).toBe('transition_action_failed')
  })

  it('tolerates missing warnings', () => {
    expect(transitionActionWarnings(undefined)).toEqual([])
    expect(transitionActionWarnings(null)).toEqual([])
  })
})

describe('formatTransitionWarning', () => {
  it('formats a failure with remaining actions', () => {
    expect(formatTransitionWarning(failed({}), t, fmt)).toBe(
      "Moved from In Progress to In Review, but action 1 of 2 (Prompt session) failed: This item has no active agent session to prompt. The remaining actions didn't run.",
    )
  })

  it('omits the remaining sentence for the last action', () => {
    const msg = formatTransitionWarning(failed({ action_number: '2', action_count: '2' }), t, fmt)
    expect(msg).not.toContain('remaining')
  })

  it('falls back to status names', () => {
    const w = failed({ from: 'open', to: 'in_progress' })
    delete w.params!.from_name
    delete w.params!.to_name
    expect(formatTransitionWarning(w, t, fmt)).toContain('from open to in_progress')
  })

  it('translates built-in status names and keeps the display name of others', () => {
    const msg = formatTransitionWarning(failed({ from: 'qa_hold', from_name: 'QA Hold', to: 'done', to_name: 'Done' }), t, fmt)
    expect(msg).toContain('Moved from QA Hold to Erledigt,')
  })

  it("keeps a workflow's own display name on a built-in status key", () => {
    const msg = formatTransitionWarning(failed({ from: 'in_progress', from_name: 'Implement', to: 'done', to_name: 'Done' }), t, fmt)
    expect(msg).toContain('Moved from Implement to Erledigt,')
  })

  it('unknown reason falls back', () => {
    const msg = formatTransitionWarning(
      failed({ reason: 'transition_action_brand_new', action_number: '2' }),
      t,
      fmt,
    )
    expect(msg.endsWith('failed: The action could not be started.')).toBe(true)
  })

  it('lookup failure', () => {
    const w: WorkItemWarning = {
      code: 'transition_action_failed',
      params: {
        from: 'open',
        to: 'in_progress',
        from_name: 'Open',
        to_name: 'In Progress',
        reason: 'transition_action_lookup_failed',
      },
    }
    expect(formatTransitionWarning(w, t, fmt)).toBe(
      "Moved from Open to In Progress, but its actions could not run: The transition's actions could not be loaded.",
    )
  })

  it('passes reason_params to the reason', () => {
    const seen: Array<Record<string, unknown> | undefined> = []
    const spy: TranslateFn = (key, params) => {
      if (key.startsWith('errors.')) seen.push(params)
      return t(key, params)
    }
    const w = failed({})
    w.reason_params = { max: '5' }
    formatTransitionWarning(w, spy, fmt)
    expect(seen[0]).toEqual({ max: '5' })
  })

  it('names the time Weaver gives up on a retrying start, formatted by the caller', () => {
    const w = failed({ reason: 'queued_start_retrying', action_number: '2' })
    w.reason_params = { until: '2026-12-12T09:00:00Z' }
    expect(formatTransitionWarning(w, t, fmt).endsWith('failed: Loom could not be reached. Weaver keeps trying until local(2026-12-12T09:00:00Z).')).toBe(true)
  })

  it('drops the time from a retrying start when until is missing or not a date', () => {
    const noTime = 'failed: Loom could not be reached. Weaver keeps trying.'
    const missing = failed({ reason: 'queued_start_retrying', action_number: '2' })
    expect(formatTransitionWarning(missing, t, fmt).endsWith(noTime)).toBe(true)
    const bad = failed({ reason: 'queued_start_retrying', action_number: '2' })
    bad.reason_params = { until: 'not a date' }
    expect(formatTransitionWarning(bad, t, fmt).endsWith(noTime)).toBe(true)
  })

  it('prefixes display id', () => {
    expect(formatTransitionWarning(failed({}), t, fmt, 'ADEVT-7').startsWith('ADEVT-7: Moved from')).toBe(true)
  })
})

describe('formatTransitionActionEvent', () => {
  it('formats run and failed events', () => {
    const base = {
      from: 'in_progress',
      to: 'in_review',
      from_name: 'In Progress',
      to_name: 'In Review',
      action_id: 'a1',
      action_type: 'start_session',
      action_number: 1,
    }
    expect(
      formatTransitionActionEvent(
        { event_type: 'transition_action_run', metadata: { ...base, outcome: 'started', session_id: 's1' } },
        t,
        fmt,
      ),
    ).toBe('ran action 1 (Start session) on In Progress → In Review')
    expect(
      formatTransitionActionEvent(
        {
          event_type: 'transition_action_failed',
          metadata: { ...base, action_type: 'prompt_session', reason: 'transition_action_no_session' },
        },
        t,
        fmt,
      ),
    ).toBe(
      'action 1 (Prompt session) failed on In Progress → In Review: This item has no active agent session to prompt.',
    )
  })

  it('says queued for a run the worker has yet to start, and ran once it has', () => {
    const base = {
      from: 'in_progress',
      to: 'in_review',
      from_name: 'In Progress',
      to_name: 'In Review',
      action_type: 'start_session',
      action_number: 2,
    }
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_run', metadata: { ...base, outcome: 'queued' } }, t, fmt),
    ).toBe('queued action 2 (Start session) on In Progress → In Review; it starts once the current session has closed')
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_run', metadata: { ...base, outcome: 'started' } }, t, fmt),
    ).toBe('ran action 2 (Start session) on In Progress → In Review')
  })

  it('translates built-in status names in events', () => {
    expect(
      formatTransitionActionEvent(
        {
          event_type: 'transition_action_run',
          metadata: { from: 'qa_hold', to: 'done', from_name: 'QA Hold', to_name: 'Done', action_type: 'start_session', action_number: 1 },
        },
        t,
        fmt,
      ),
    ).toBe('ran action 1 (Start session) on QA Hold → Erledigt')
  })

  it('formats an event reason with the params the API recorded', () => {
    const withParams: TranslateFn = (key, params) =>
      key === 'errors.agent_transition_prompt_too_long' ? `Too long, max ${String(params?.max)}` : t(key, params)
    expect(
      formatTransitionActionEvent(
        {
          event_type: 'transition_action_failed',
          metadata: { from: 'open', to: 'done', action_type: 'prompt_session', action_number: 1, reason: 'agent_transition_prompt_too_long', reason_params: { max: '49152' } },
        },
        withParams,
        fmt,
      ),
    ).toContain('Too long, max 49152')
  })

  it('falls back to status keys and the generic reason in events', () => {
    expect(
      formatTransitionActionEvent(
        {
          event_type: 'transition_action_failed',
          metadata: { from: 'open', to: 'shipped', action_type: 'end_session', action_number: 3, reason: 'nope' },
        },
        t,
        fmt,
      ),
    ).toContain('on open → shipped: The action could not be started.')
  })

  it('says the prompt waits for the session when a queued prompt waits for it to be ready', () => {
    const base = {
      from: 'in_progress',
      to: 'in_review',
      from_name: 'In Progress',
      to_name: 'In Review',
      action_type: 'prompt_session',
      action_number: 2,
      outcome: 'queued',
    }
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_run', metadata: { ...base, waiting_for: 'ready' } }, t, fmt),
    ).toBe('queued action 2 (Prompt session) on In Progress → In Review; its prompt is sent once the session is ready')
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_run', metadata: { ...base, waiting_for: 'closed' } }, t, fmt),
    ).toContain('it starts once the current session has closed')
  })

  it('formats a retrying failure with the time Weaver gives up, in the caller\'s zone', () => {
    const meta = (reason_params?: Record<string, unknown>) => ({
      from: 'open', to: 'shipped', action_type: 'start_session', action_number: 1, reason: 'queued_start_retrying', reason_params,
    })
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_failed', metadata: meta({ until: '2026-12-12T09:00:00Z' }) }, t, fmt),
    ).toBe('action 1 (Start session) failed on open → shipped: Loom could not be reached. Weaver keeps trying until local(2026-12-12T09:00:00Z).')
    expect(
      formatTransitionActionEvent({ event_type: 'transition_action_failed', metadata: meta() }, t, fmt),
    ).toContain('Weaver keeps trying.')
  })

  it('ignores other events', () => {
    expect(formatTransitionActionEvent({ event_type: 'created', metadata: {} }, t, fmt)).toBeNull()
  })
})
