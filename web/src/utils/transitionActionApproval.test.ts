import { describe, expect, it } from 'vitest'
import {
  SAVE_TRANSITION_ACTIONS,
  isLongPrompt,
  parseTransitionActionsSave,
  patchSettings,
  promptChange,
} from './transitionActionApproval'

const A = '33333333-3333-4333-8333-333333333333'
const B = '44444444-4444-4444-8444-444444444444'

const at = { workflow: 'Default', transition: 'open -> in_progress' }
const parse = (input: unknown) => parseTransitionActionsSave(SAVE_TRANSITION_ACTIONS, input)

describe('parseTransitionActionsSave', () => {
  it('returns null for another tool, the old tool names included', () => {
    const input = { ...at, actions: [{ action_type: 'start_session' }] }
    for (const tool of ['update_items', 'create_transition_action', 'update_transition_action', 'delete']) {
      expect(parseTransitionActionsSave(tool, input)).toBeNull()
    }
  })

  it('accepts the tool with the mcp server prefix', () => {
    expect(parseTransitionActionsSave('mcp__weaver__save_transition_actions', { ...at, order: [A] })).not.toBeNull()
  })

  it('returns null for a non-object input or one the runner left out', () => {
    for (const input of [null, undefined, 'x', 3, ['a']]) {
      expect(parse(input)).toBeNull()
    }
  })

  it('returns null without a workflow or transition, or with one that is not a non-empty string', () => {
    const actions = [{ action_type: 'start_session' }]
    expect(parse({ transition: at.transition, actions })).toBeNull()
    expect(parse({ workflow: at.workflow, actions })).toBeNull()
    expect(parse({ ...at, workflow: 5, actions })).toBeNull()
    expect(parse({ ...at, transition: '  ', actions })).toBeNull()
  })

  it('shows workflow and transition as the input names them, names or IDs', () => {
    expect(parse({ ...at, order: [A] })).toMatchObject({ workflow: 'Default', transition: 'open -> in_progress' })
    expect(parse({ workflow: A, transition: B, order: [A] })).toMatchObject({ workflow: A, transition: B })
  })

  it('returns null when the call neither saves an action nor reorders', () => {
    expect(parse(at)).toBeNull()
    expect(parse({ ...at, actions: [] })).toBeNull()
  })

  it('parses an action without an id as a create with only the keys given', () => {
    expect(parse({ ...at, actions: [{ action_type: 'prompt_session', prompt: 'hi', enabled: false }] })).toEqual({
      ...at,
      actions: [{ kind: 'create', fields: { action_type: 'prompt_session', prompt: 'hi', enabled: false } }],
    })
  })

  it('parses a create with every field', () => {
    const fields = {
      action_type: 'start_session',
      session_policy: 'reuse_or_new',
      prompt: 'Work on {{display_id}}',
      context_fields: ['title', 'description'],
      post_output_as_comment: true,
      allow_home_repo: true,
      continue_branch: true,
      enabled: true,
    }
    expect(parse({ ...at, actions: [fields] })?.actions).toEqual([{ kind: 'create', fields }])
  })

  it('parses a skill action with its skill name, for a create and for a change', () => {
    const fields = { action_type: 'run_agent', skill_name: 'triage', prompt: 'Focus on bugs' }
    expect(parse({ ...at, actions: [fields] })?.actions).toEqual([{ kind: 'create', fields }])
    expect(parse({ ...at, actions: [{ id: A, skill_name: 'triage' }] })?.actions).toEqual([
      { kind: 'update', id: A, patch: { skill_name: 'triage' } },
    ])
    expect(parse({ ...at, actions: [{ id: A, skill_name: null }] })?.actions).toEqual([
      { kind: 'update', id: A, patch: { skill_name: null } },
    ])
  })

  it('returns null for a skill name that is not a string or null, so the card shows the summary', () => {
    for (const skill_name of [5, true, ['triage'], { name: 'triage' }]) {
      expect(parse({ ...at, actions: [{ action_type: 'run_agent', skill_name }] })).toBeNull()
      expect(parse({ ...at, actions: [{ id: A, skill_name }] })).toBeNull()
    }
  })

  it('parses an agent for a create and for a change, and keeps null', () => {
    const fields = { action_type: 'run_agent', agent: 'reader-bot', prompt: 'Look at {{title}}' }
    expect(parse({ ...at, actions: [fields] })?.actions).toEqual([{ kind: 'create', fields }])
    expect(parse({ ...at, actions: [{ id: A, agent: 'reader-bot' }] })?.actions).toEqual([
      { kind: 'update', id: A, patch: { agent: 'reader-bot' } },
    ])
    expect(parse({ ...at, actions: [{ id: A, agent: null }] })?.actions).toEqual([
      { kind: 'update', id: A, patch: { agent: null } },
    ])
  })

  it('returns null for an agent that is not a string or null, so the card shows the summary', () => {
    for (const agent of [5, true, ['reader-bot'], { key: 'reader-bot' }]) {
      expect(parse({ ...at, actions: [{ action_type: 'run_agent', agent }] })).toBeNull()
      expect(parse({ ...at, actions: [{ id: A, agent }] })).toBeNull()
    }
  })

  it('returns null for a create without an action type', () => {
    expect(parse({ ...at, actions: [{ prompt: 'hi' }] })).toBeNull()
  })

  it('parses an action with an id as a change, and an enabled-only change as a switch', () => {
    const save = parse({
      ...at,
      actions: [
        { id: A, prompt: 'new prompt', session_policy: 'new' },
        { id: A, enabled: false },
        { id: B, enabled: true },
        { id: B },
      ],
    })
    expect(save?.actions).toEqual([
      { kind: 'update', id: A, patch: { prompt: 'new prompt', session_policy: 'new' } },
      { kind: 'disable', id: A },
      { kind: 'enable', id: B },
      { kind: 'update', id: B, patch: {} },
    ])
  })

  it('keeps a null prompt, which clears it', () => {
    expect(parse({ ...at, actions: [{ id: A, prompt: null }] })?.actions).toEqual([{ kind: 'update', id: A, patch: { prompt: null } }])
  })

  it('parses creates, changes and a reorder in one call', () => {
    const save = parse({ ...at, actions: [{ action_type: 'end_session' }, { id: A, enabled: false }], order: [B, A] })
    expect(save).toEqual({
      ...at,
      actions: [
        { kind: 'create', fields: { action_type: 'end_session' } },
        { kind: 'disable', id: A },
      ],
      order: [B, A],
    })
  })

  it('returns null for an order that is not a non-empty list of names', () => {
    for (const order of ['x', [], [A, 3], [A, '']]) {
      expect(parse({ ...at, order })).toBeNull()
    }
  })

  it('returns null when any action is malformed, never a partial card', () => {
    const good = { action_type: 'start_session' }
    const bad = [
      'x',
      null,
      [good],
      { id: 7, prompt: 'p' },
      { id: '', prompt: 'p' },
      { action_type: 1 },
      { ...good, session_policy: 2 },
      { ...good, prompt: 3 },
      { ...good, context_fields: 'title' },
      { ...good, context_fields: ['title', 4] },
      { ...good, post_output_as_comment: 'yes' },
      { ...good, allow_home_repo: 'yes' },
      { ...good, continue_branch: 'yes' },
      { ...good, enabled: 'yes' },
    ]
    for (const action of bad) {
      expect(parse({ ...at, actions: [good, action] })).toBeNull()
    }
    expect(parse({ ...at, actions: good })).toBeNull()
  })
})

describe('patchSettings', () => {
  it('lists the non-prompt fields a change sets, in the card order', () => {
    expect(patchSettings({ enabled: false, action_type: 'end_session', prompt: 'p', context_fields: [] })).toEqual([
      { field: 'action_type', value: 'end_session' },
      { field: 'context_fields', value: [] },
      { field: 'enabled', value: false },
    ])
    expect(patchSettings({ prompt: 'p' })).toEqual([])
    expect(patchSettings({ allow_home_repo: true, enabled: true })).toEqual([
      { field: 'enabled', value: true },
      { field: 'allow_home_repo', value: true },
    ])
    expect(patchSettings({ continue_branch: true, enabled: true })).toEqual([
      { field: 'enabled', value: true },
      { field: 'continue_branch', value: true },
    ])
  })

  it('puts the skill name right after the action type', () => {
    expect(patchSettings({ enabled: true, skill_name: 'triage', action_type: 'run_agent' })).toEqual([
      { field: 'action_type', value: 'run_agent' },
      { field: 'skill_name', value: 'triage' },
      { field: 'enabled', value: true },
    ])
  })
})

describe('patchSettings and the agent', () => {
  it('puts the agent right after the action type, then the skill name', () => {
    expect(
      patchSettings({ enabled: true, skill_name: 'triage', agent: 'reader-bot', action_type: 'run_agent' }),
    ).toEqual([
      { field: 'action_type', value: 'run_agent' },
      { field: 'agent', value: 'reader-bot' },
      { field: 'skill_name', value: 'triage' },
      { field: 'enabled', value: true },
    ])
  })
})

describe('promptChange', () => {
  it('tells a set prompt from a cleared one and from none', () => {
    expect(promptChange({ enabled: true })).toEqual({ kind: 'none' })
    expect(promptChange({ prompt: undefined })).toEqual({ kind: 'none' })
    expect(promptChange({ prompt: null })).toEqual({ kind: 'cleared' })
    expect(promptChange({ prompt: '' })).toEqual({ kind: 'cleared' })
    expect(promptChange({ prompt: 'Do it' })).toEqual({ kind: 'set', text: 'Do it' })
  })
})

describe('isLongPrompt', () => {
  it('is true past twelve lines', () => {
    expect(isLongPrompt(Array(12).fill('x').join('\n'))).toBe(false)
    expect(isLongPrompt(Array(13).fill('x').join('\n'))).toBe(true)
  })
})
