import { describe, expect, it } from 'vitest'
import type { TransitionAction } from '@/api/transitionActionTypes'
import {
  TRANSITION_ACTION_TOOLS,
  isLongPrompt,
  parseTransitionActionChange,
  promptChange,
  promptStart,
  settingChanges,
} from './transitionActionApproval'

const W = '11111111-1111-4111-8111-111111111111'
const T = '22222222-2222-4222-8222-222222222222'
const A = '33333333-3333-4333-8333-333333333333'
const B = '44444444-4444-4444-8444-444444444444'

const ids = { workflow_id: W, transition_id: T }

function action(over: Partial<TransitionAction> = {}): TransitionAction {
  return {
    id: A,
    transition_id: T,
    action_type: 'start_session',
    prompt: 'old prompt',
    context_fields: ['title'],
    session_policy: 'new',
    post_output_as_comment: false,
    enabled: true,
    position: 0,
    created_by: null,
    created_at: '2026-01-01T00:00:00Z',
    updated_at: '2026-01-01T00:00:00Z',
    ...over,
  }
}

describe('TRANSITION_ACTION_TOOLS', () => {
  it('lists the four write tools', () => {
    expect([...TRANSITION_ACTION_TOOLS].sort()).toEqual([
      'create_transition_action',
      'delete_transition_action',
      'reorder_transition_actions',
      'update_transition_action',
    ])
  })
})

describe('parseTransitionActionChange', () => {
  it('returns null for a tool that is not a transition action tool', () => {
    expect(parseTransitionActionChange('get_workflow', ids)).toBeNull()
  })

  it('returns null without a workflow or transition id', () => {
    expect(parseTransitionActionChange('create_transition_action', { transition_id: T, action_type: 'start_session' })).toBeNull()
    expect(parseTransitionActionChange('create_transition_action', { workflow_id: W, action_type: 'start_session' })).toBeNull()
    expect(parseTransitionActionChange('create_transition_action', { ...ids, workflow_id: 5, action_type: 'start_session' })).toBeNull()
  })

  it('returns null for a non-object input', () => {
    for (const input of [null, undefined, 'x', 3, ['a']]) {
      expect(parseTransitionActionChange('delete_transition_action', input)).toBeNull()
    }
  })

  it('parses a create with only the keys given', () => {
    expect(
      parseTransitionActionChange('create_transition_action', { ...ids, action_type: 'prompt_session', prompt: 'hi', enabled: false }),
    ).toEqual({
      kind: 'create',
      workflowId: W,
      transitionId: T,
      fields: { action_type: 'prompt_session', prompt: 'hi', enabled: false },
    })
  })

  it('parses a create with every field', () => {
    const change = parseTransitionActionChange('create_transition_action', {
      ...ids,
      action_type: 'start_session',
      session_policy: 'reuse_or_new',
      prompt: 'p',
      context_fields: ['title', 'comments'],
      post_output_as_comment: true,
      enabled: true,
    })
    expect(change).toEqual({
      kind: 'create',
      workflowId: W,
      transitionId: T,
      fields: {
        action_type: 'start_session',
        session_policy: 'reuse_or_new',
        prompt: 'p',
        context_fields: ['title', 'comments'],
        post_output_as_comment: true,
        enabled: true,
      },
    })
  })

  it('returns null for a create without an action type', () => {
    expect(parseTransitionActionChange('create_transition_action', { ...ids, prompt: 'x' })).toBeNull()
  })

  it('reads enabled alone as disable or enable', () => {
    expect(parseTransitionActionChange('update_transition_action', { ...ids, action_id: A, enabled: false })).toEqual({
      kind: 'disable',
      workflowId: W,
      transitionId: T,
      actionId: A,
    })
    expect(parseTransitionActionChange('update_transition_action', { ...ids, action_id: A, enabled: true })).toEqual({
      kind: 'enable',
      workflowId: W,
      transitionId: T,
      actionId: A,
    })
  })

  it('reads enabled with other fields as an update', () => {
    expect(
      parseTransitionActionChange('update_transition_action', { ...ids, action_id: A, enabled: false, prompt: 'x' }),
    ).toEqual({
      kind: 'update',
      workflowId: W,
      transitionId: T,
      actionId: A,
      patch: { enabled: false, prompt: 'x' },
    })
  })

  it('keeps an empty context field list and an empty prompt in an update patch', () => {
    const change = parseTransitionActionChange('update_transition_action', { ...ids, action_id: A, context_fields: [], prompt: '' })
    expect(change).toMatchObject({ kind: 'update', patch: { context_fields: [], prompt: '' } })
  })

  it('returns null for an update without an action id', () => {
    expect(parseTransitionActionChange('update_transition_action', { ...ids, enabled: false })).toBeNull()
  })

  it('parses a delete', () => {
    expect(parseTransitionActionChange('delete_transition_action', { ...ids, action_id: A })).toEqual({
      kind: 'delete',
      workflowId: W,
      transitionId: T,
      actionId: A,
    })
    expect(parseTransitionActionChange('delete_transition_action', ids)).toBeNull()
  })

  it('parses a reorder', () => {
    expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, action_ids: [B, A] })).toEqual({
      kind: 'reorder',
      workflowId: W,
      transitionId: T,
      actionIds: [B, A],
    })
  })

  it('returns null for an id that is not a UUID, so it never reaches a request path', () => {
    for (const bad of ['#', '?x', '../a', 'x/../../../../../auth/me?', '', 'w1']) {
      expect(parseTransitionActionChange('create_transition_action', { ...ids, workflow_id: bad, action_type: 'start_session' })).toBeNull()
      expect(parseTransitionActionChange('create_transition_action', { ...ids, transition_id: bad, action_type: 'start_session' })).toBeNull()
      for (const tool of ['update_transition_action', 'delete_transition_action']) {
        expect(parseTransitionActionChange(tool, { ...ids, workflow_id: bad, action_id: A, enabled: false })).toBeNull()
        expect(parseTransitionActionChange(tool, { ...ids, transition_id: bad, action_id: A, enabled: false })).toBeNull()
        expect(parseTransitionActionChange(tool, { ...ids, action_id: bad, enabled: false })).toBeNull()
      }
      expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, workflow_id: bad, action_ids: [A] })).toBeNull()
      expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, transition_id: bad, action_ids: [A] })).toBeNull()
      expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, action_ids: [B, bad] })).toBeNull()
    }
  })

  it('accepts UUIDs in either case', () => {
    expect(
      parseTransitionActionChange('delete_transition_action', { ...ids, action_id: 'ABCDEFAB-CDEF-4ABC-8DEF-ABCDEFABCDEF' }),
    ).not.toBeNull()
  })

  it('returns null for a reorder whose action_ids is not an array of strings', () => {
    expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, action_ids: 'a' })).toBeNull()
    expect(parseTransitionActionChange('reorder_transition_actions', { ...ids, action_ids: [A, 2] })).toBeNull()
    expect(parseTransitionActionChange('reorder_transition_actions', ids)).toBeNull()
  })

  it('returns null, never a half-parsed change, when a field has the wrong type', () => {
    const base = { ...ids, action_id: A }
    expect(parseTransitionActionChange('update_transition_action', { ...base, enabled: 'no' })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, context_fields: [1] })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, context_fields: 'title' })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, prompt: 5 })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, post_output_as_comment: 1 })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, action_type: 7 })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, prompt: 'ok', enabled: 'no' })).toBeNull()
    expect(parseTransitionActionChange('create_transition_action', { ...ids, action_type: 'start_session', enabled: 'no' })).toBeNull()
    expect(parseTransitionActionChange('update_transition_action', { ...base, session_policy: 3 })).toBeNull()
  })

  it('carries an unknown action type, session policy or context field through as given', () => {
    expect(parseTransitionActionChange('create_transition_action', { ...ids, action_type: 'start-session' })).toMatchObject({
      kind: 'create',
      fields: { action_type: 'start-session' },
    })
    expect(
      parseTransitionActionChange('update_transition_action', {
        ...ids,
        action_id: A,
        session_policy: 'sometimes',
        context_fields: ['title', 'bogus'],
      }),
    ).toMatchObject({ kind: 'update', patch: { session_policy: 'sometimes', context_fields: ['title', 'bogus'] } })
  })

  it('passes prompt text through untouched', () => {
    const prompt = 'Run ```bash\nls\n``` then <b>bold</b> & "quote"'
    const created = parseTransitionActionChange('create_transition_action', { ...ids, action_type: 'start_session', prompt })
    expect(created).toMatchObject({ kind: 'create', fields: { prompt } })
    const updated = parseTransitionActionChange('update_transition_action', { ...ids, action_id: A, prompt })
    expect(updated).toMatchObject({ kind: 'update', patch: { prompt } })
  })
})

describe('settingChanges', () => {
  it('lists only the patched keys whose value differs, in field order', () => {
    const changes = settingChanges(action(), {
      enabled: false,
      post_output_as_comment: false,
      session_policy: 'reuse',
      action_type: 'start_session',
    })
    expect(changes).toEqual([
      { field: 'session_policy', before: 'new', after: 'reuse' },
      { field: 'enabled', before: true, after: false },
    ])
  })

  it('reports an emptied context field list', () => {
    expect(settingChanges(action({ context_fields: ['title'] }), { context_fields: [] })).toEqual([
      { field: 'context_fields', before: ['title'], after: [] },
    ])
  })

  it('treats an equal context field list as no change', () => {
    expect(settingChanges(action({ context_fields: ['title', 'labels'] }), { context_fields: ['title', 'labels'] })).toEqual([])
  })

  it('lists every patched key with an undefined before when the current action is unknown', () => {
    expect(
      settingChanges(undefined, {
        post_output_as_comment: true,
        enabled: false,
        context_fields: ['title'],
        session_policy: 'end',
        action_type: 'end_session',
      }),
    ).toEqual([
      { field: 'action_type', before: undefined, after: 'end_session' },
      { field: 'session_policy', before: undefined, after: 'end' },
      { field: 'context_fields', before: undefined, after: ['title'] },
      { field: 'enabled', before: undefined, after: false },
      { field: 'post_output_as_comment', before: undefined, after: true },
    ])
  })

  it('never lists the prompt', () => {
    expect(settingChanges(action(), { prompt: 'new' })).toEqual([])
    expect(settingChanges(undefined, { prompt: 'new' })).toEqual([])
  })
})

describe('promptChange', () => {
  it('is none when the patch has no prompt key', () => {
    expect(promptChange(action(), { enabled: false })).toEqual({ kind: 'none' })
  })

  it('is cleared for an empty prompt', () => {
    expect(promptChange(action(), { prompt: '' })).toEqual({ kind: 'cleared' })
    expect(promptChange(undefined, { prompt: '' })).toEqual({ kind: 'cleared' })
  })

  it('is a diff when the current prompt is known', () => {
    expect(promptChange(action({ prompt: 'before' }), { prompt: 'after' })).toEqual({ kind: 'diff', before: 'before', after: 'after' })
  })

  it('is set when the current action is unknown', () => {
    expect(promptChange(undefined, { prompt: 'new text' })).toEqual({ kind: 'set', text: 'new text' })
  })

  it('is set when the current action has no prompt', () => {
    expect(promptChange(action({ prompt: null }), { prompt: 'new text' })).toEqual({ kind: 'set', text: 'new text' })
  })

  it('is none when the prompt equals the current one', () => {
    expect(promptChange(action({ prompt: 'same' }), { prompt: 'same' })).toEqual({ kind: 'none' })
  })

  it('passes prompt text through untouched', () => {
    const prompt = 'a ```\ncode\n``` <b>x</b>'
    expect(promptChange(undefined, { prompt })).toEqual({ kind: 'set', text: prompt })
    expect(promptChange(action({ prompt: '<i>' }), { prompt })).toEqual({ kind: 'diff', before: '<i>', after: prompt })
  })
})

describe('promptStart', () => {
  it('cuts a long prompt at 300 characters and adds an ellipsis', () => {
    expect(promptStart('a'.repeat(400))).toBe('a'.repeat(300) + '…')
  })

  it('leaves a short prompt unchanged', () => {
    expect(promptStart('short')).toBe('short')
    expect(promptStart('a'.repeat(300))).toBe('a'.repeat(300))
  })

  it('returns an empty string for null or undefined', () => {
    expect(promptStart(null)).toBe('')
    expect(promptStart(undefined)).toBe('')
  })

  it('takes a custom length', () => {
    expect(promptStart('abcdef', 3)).toBe('abc…')
  })

  it('does not split a character outside the Latin-1 range', () => {
    expect(promptStart('😀'.repeat(5), 2)).toBe('😀😀…')
  })
})

describe('isLongPrompt', () => {
  it('is false at 12 lines and true at 13', () => {
    expect(isLongPrompt(Array(12).fill('x').join('\n'))).toBe(false)
    expect(isLongPrompt(Array(13).fill('x').join('\n'))).toBe(true)
  })
})
