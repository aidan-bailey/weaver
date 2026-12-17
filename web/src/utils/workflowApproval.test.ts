import { describe, expect, it } from 'vitest'
import type { TFunction } from 'i18next'
import { SAVE_KEYS, SAVE_WORKFLOW, changedStatusLabel, changedTransitionLabel, dropsOf, parseWorkflowSave } from './workflowApproval'

const parse = (input: unknown) => parseWorkflowSave(SAVE_WORKFLOW, input)

// The create input of TestSaveWorkflow_CreateSendsStatusesInOrder (mcp/tool_save_workflow_test.go).
const create = {
  name: 'Dev',
  description: 'For dev',
  statuses: [
    { name: 'open', display_name: 'Open', category: 'todo' },
    { name: 'in_progress', display_name: 'In Progress', category: 'in_progress' },
    { name: 'done', display_name: 'Done', category: 'done' },
  ],
  transitions: [{ from: 'Open', to: 'in_progress', name: 'Start' }, { from: 'in_progress', to: 'done' }],
}

describe('parseWorkflowSave', () => {
  it('parses a create: no workflow, statuses in order, nothing removed', () => {
    const save = parse(create)
    expect(save).toEqual({
      mode: 'create',
      name: 'Dev',
      description: 'For dev',
      statuses: [
        { name: 'open', display_name: 'Open', category: 'todo', remove: false },
        { name: 'in_progress', display_name: 'In Progress', category: 'in_progress', remove: false },
        { name: 'done', display_name: 'Done', category: 'done', remove: false },
      ],
      transitions: [
        { from: 'Open', to: 'in_progress', name: 'Start', remove: false },
        { from: 'in_progress', to: 'done', remove: false },
      ],
      dropsActionsOn: [],
      removesStatus: false,
    })
  })

  it('parses an edit that removes a status and lists the actions it drops', () => {
    const save = parse({
      workflow: 'Dev',
      statuses: [{ name: 'blocked', remove: true }],
      drops_actions_on: ['in_progress -> blocked'],
    })
    expect(save?.mode).toBe('edit')
    expect(save?.workflow).toBe('Dev')
    expect(save?.removesStatus).toBe(true)
    expect(save?.dropsActionsOn).toEqual(['in_progress -> blocked'])
    expect(save?.statuses).toEqual([{ name: 'blocked', remove: true }])
  })

  it('keeps only the fields an edit entry gives, and a position as sent (0-based)', () => {
    const save = parse({ workflow: 'Dev', statuses: [{ name: 'in_review', category: 'in_progress', position: 2 }] })
    expect(save?.statuses).toEqual([{ name: 'in_review', category: 'in_progress', position: 2, remove: false }])
  })

  it('reads a cleared description as the empty string, and a cleared transition name', () => {
    const save = parse({ workflow: 'Dev', description: '', transitions: [{ from: 'a', to: 'b', name: '' }] })
    expect(save?.description).toBe('')
    expect(save?.transitions[0].name).toBe('')
  })

  it('reads a rename', () => {
    expect(parse({ workflow: 'Dev', name: 'Dev Flow' })?.name).toBe('Dev Flow')
  })

  it('accepts the tool with the mcp server prefix', () => {
    expect(parseWorkflowSave('mcp__weaver__save_workflow', create)).not.toBeNull()
  })

  it('returns null for another tool', () => {
    for (const tool of ['save_transition_actions', 'update_items', 'delete']) {
      expect(parseWorkflowSave(tool, create)).toBeNull()
    }
  })

  it('returns null for a non-object input or one the runner left out', () => {
    for (const input of [null, undefined, 'x', 3, ['a']]) {
      expect(parse(input)).toBeNull()
    }
  })

  it('returns null for a call that changes nothing', () => {
    expect(parse({ workflow: 'Dev' })).toBeNull()
    expect(parse({ workflow: 'Dev', statuses: [], transitions: [] })).toBeNull()
    expect(parse({ workflow: 'Dev', drops_actions_on: ['a -> b'] })).toBeNull()
  })

  it('returns null for a create without a name', () => {
    expect(parse({ statuses: create.statuses })).toBeNull()
    expect(parse({ name: '  ', statuses: create.statuses })).toBeNull()
  })

  it('returns null for a create that removes something', () => {
    expect(parse({ name: 'Dev', statuses: [{ name: 'open', remove: true }] })).toBeNull()
    expect(parse({ name: 'Dev', transitions: [{ from: 'a', to: 'b', remove: true }] })).toBeNull()
  })

  it('returns null for a create that lists drops_actions_on', () => {
    expect(parse({ ...create, drops_actions_on: ['review -> done'] })).toBeNull()
    expect(parse({ ...create, workflow: '  ', drops_actions_on: ['review -> done'] })).toBeNull()
  })

  it('returns null for input of the wrong shape', () => {
    const edit = { workflow: 'Dev' }
    const bad: unknown[] = [
      { ...edit, statuses: 'x' },
      { ...edit, statuses: ['open'] },
      { ...edit, statuses: [{ display_name: 'Open' }] },
      { ...edit, statuses: [{ name: 'open', position: '2' }] },
      { ...edit, statuses: [{ name: 'open', position: -1 }] },
      { ...edit, statuses: [{ name: 'open', position: 1.5 }] },
      { ...edit, statuses: [{ name: 'open', category: 3 }] },
      { ...edit, statuses: [{ name: 'open', remove: 'yes' }] },
      { ...edit, transitions: 'x' },
      { ...edit, transitions: [{ from: 'a' }] },
      { ...edit, transitions: [{ from: 'a', to: 'b', name: 4 }] },
      { ...edit, transitions: [{ from: 'a', to: 'b', remove: 1 }] },
      { ...edit, name: 7 },
      { ...edit, name: 'X', drops_actions_on: [1] },
      { ...edit, name: 'X', drops_actions_on: 'a -> b' },
      { workflow: 5, name: 'X' },
    ]
    for (const input of bad) expect(parse(input)).toBeNull()
  })

  // The tool binds null as absent (a nil pointer, false, a nil slice), so the
  // card must too, or it falls back to the summary line on a call the tool runs.
  describe('null is absent, as the tool binds it', () => {
    it('reads a null description, name or drop list as absent', () => {
      const save = parse({ workflow: 'Dev', name: 'Dev 2', description: null, drops_actions_on: null })
      expect(save).toEqual({
        mode: 'edit', workflow: 'Dev', name: 'Dev 2', statuses: [], transitions: [], dropsActionsOn: [], removesStatus: false,
      })
      expect(parse({ workflow: 'Dev', name: null, description: '' })?.description).toBe('')
    })

    it('reads null statuses or transitions as none', () => {
      const save = parse({ workflow: 'Dev', statuses: null, transitions: [{ from: 'a', to: 'b', remove: true }], drops_actions_on: ['a -> b'] })
      expect(save?.statuses).toEqual([])
      expect(save?.transitions).toEqual([{ from: 'a', to: 'b', remove: true }])
      expect(parse({ workflow: 'Dev', name: 'X', transitions: null })?.transitions).toEqual([])
    })

    it('reads a null position, display_name, category or remove as not given', () => {
      const save = parse({ workflow: 'Dev', statuses: [{ name: 'review', position: null, display_name: null, category: null, remove: null }] })
      expect(save?.statuses).toEqual([{ name: 'review', remove: false }])
    })

    it('reads a null remove on a status as no removal', () => {
      const save = parse({ workflow: 'Dev', statuses: [{ name: 'review', category: 'done', remove: null }] })
      expect(save?.statuses).toEqual([{ name: 'review', category: 'done', remove: false }])
      expect(save?.removesStatus).toBe(false)
    })

    it('reads a null transition name as no rename', () => {
      const save = parse({ workflow: 'Dev', transitions: [{ from: 'a', to: 'b', name: null }] })
      expect(save?.transitions).toEqual([{ from: 'a', to: 'b', remove: false }])
    })

    it('reads a null workflow as a create', () => {
      const save = parse({ ...create, workflow: null })
      expect(save?.mode).toBe('create')
      expect(save).not.toHaveProperty('workflow')
    })
  })

  // encoding/json binds a key in any case; the tool refuses any key it
  // doesn't take, and so does the card.
  it('returns null for a key the tool does not take, in any case or place', () => {
    const edit = { workflow: 'Dev', name: 'Dev 2' }
    const bad: unknown[] = [
      { ...edit, Statuses: [{ name: 'review', remove: true }] },
      { ...edit, Drops_actions_on: ['review -> done'] },
      { ...edit, foo: 1 },
      { ...edit, transitions: [{ from: 'a', to: 'b', Remove: true }] },
      { ...edit, statuses: [{ name: 'review', Position: 0 }] },
      { ...edit, statuses: [{ name: 'review', colour: 'red' }] },
    ]
    for (const input of bad) expect(parse(input)).toBeNull()
  })
})

describe('the agent settings', () => {
  it('parses agent_moves_items and merged_status on a create', () => {
    const save = parse({ ...create, agent_moves_items: true, merged_status: 'done' })
    expect(save?.agentMovesItems).toBe(true)
    expect(save?.mergedStatus).toBe('done')
  })

  it('reads an empty merged_status as cleared, and false as set', () => {
    const save = parse({ workflow: 'Dev', agent_moves_items: false, merged_status: '' })
    expect(save?.agentMovesItems).toBe(false)
    expect(save?.mergedStatus).toBe('')
  })

  it('leaves both out when the call does not send them, or sends null', () => {
    const save = parse({ ...create, agent_moves_items: null, merged_status: null })
    expect(save).not.toHaveProperty('agentMovesItems')
    expect(save).not.toHaveProperty('mergedStatus')
    expect(parse(create)).not.toHaveProperty('agentMovesItems')
  })

  it('rejects a non-boolean agent_moves_items and a non-string merged_status', () => {
    for (const bad of [{ agent_moves_items: 'yes' }, { agent_moves_items: 1 }, { merged_status: 3 }, { merged_status: true }]) {
      expect(parse({ ...create, ...bad })).toBeNull()
    }
  })

  it('does not call an edit with only one of the two fields nothing to change', () => {
    expect(parse({ workflow: 'Dev', agent_moves_items: false })?.agentMovesItems).toBe(false)
    expect(parse({ workflow: 'Dev', merged_status: '' })?.mergedStatus).toBe('')
    expect(parse({ workflow: 'Dev', merged_status: 'done' })).not.toBeNull()
  })

  it('takes exactly the keys the tool takes', () => {
    expect(SAVE_KEYS).toEqual([
      'workflow', 'name', 'description', 'agent_moves_items', 'merged_status', 'statuses', 'transitions', 'drops_actions_on',
    ])
  })
})

describe('dropsOf', () => {
  it('returns the drop list of a save_workflow call whose input the card cannot parse', () => {
    const input = { workflow: 'Dev', statuses: 'x', drops_actions_on: ['review -> done', 'a -> review'] }
    expect(parse(input)).toBeNull()
    expect(dropsOf(SAVE_WORKFLOW, input)).toEqual(['review -> done', 'a -> review'])
    expect(dropsOf('mcp__weaver__save_workflow', input)).toEqual(['review -> done', 'a -> review'])
  })

  it('returns none for a create, whose call the tool refuses', () => {
    const input = { ...create, drops_actions_on: ['review -> done'] }
    expect(parse(input)).toBeNull()
    expect(dropsOf(SAVE_WORKFLOW, input)).toEqual([])
    expect(dropsOf(SAVE_WORKFLOW, { name: 'Dev', workflow: '  ', drops_actions_on: ['a -> b'] })).toEqual([])
    expect(dropsOf(SAVE_WORKFLOW, { name: 'Dev', workflow: null, drops_actions_on: ['a -> b'] })).toEqual([])
  })

  it('reads only the exact key', () => {
    expect(dropsOf(SAVE_WORKFLOW, { Drops_actions_on: ['a -> b'] })).toEqual([])
  })

  it('returns none for another tool, or a list that is not all strings', () => {
    expect(dropsOf('update_items', { drops_actions_on: ['a -> b'] })).toEqual([])
    for (const input of [null, 'x', ['a -> b'], {}, { drops_actions_on: null }, { drops_actions_on: 'a -> b' }, { drops_actions_on: ['a -> b', 1] }]) {
      expect(dropsOf(SAVE_WORKFLOW, input)).toEqual([])
    }
  })
})

// A `t` over the card's own keys: a key with no entry gives its defaultValue, as i18next does.
const TEXT: Record<string, string> = {
  'global.categories.todo': 'To do',
  'assistant.workflowCard.position': 'position {{n}}',
  'assistant.workflowCard.cleared': 'cleared',
}
const t = ((key: string, opts?: { defaultValue?: string; n?: number }) =>
  (TEXT[key] ?? opts?.defaultValue ?? key).replace('{{n}}', String(opts?.n))) as unknown as TFunction

describe('changedStatusLabel', () => {
  it('shows a name given alone as it is', () => {
    expect(changedStatusLabel(t, { name: 'open', remove: false })).toBe('open')
  })

  it('puts the name beside a display name that differs from it', () => {
    expect(changedStatusLabel(t, { name: 'in_progress', display_name: 'In Progress', remove: false })).toBe('In Progress (in_progress)')
  })

  it('leaves the name out when the display name is the same', () => {
    expect(changedStatusLabel(t, { name: 'open', display_name: 'open', remove: false })).toBe('open')
  })

  it('adds the category, by its label when the app has one and as sent when not', () => {
    expect(changedStatusLabel(t, { name: 'open', display_name: 'Open', category: 'todo', remove: false })).toBe('Open (open, To do)')
    expect(changedStatusLabel(t, { name: 'open', category: 'limbo', remove: false })).toBe('open (limbo)')
  })

  it('shows the position 1-based, after the rest', () => {
    expect(changedStatusLabel(t, { name: 'open', position: 0, remove: false })).toBe('open, position 1')
    expect(changedStatusLabel(t, { name: 'open', display_name: 'Open', category: 'todo', position: 2, remove: false })).toBe(
      'Open (open, To do), position 3',
    )
  })
})

describe('changedTransitionLabel', () => {
  it('shows from and to', () => {
    expect(changedTransitionLabel(t, { from: 'Open', to: 'done', remove: false })).toBe('Open → done')
  })

  it('quotes a name', () => {
    expect(changedTransitionLabel(t, { from: 'Open', to: 'done', name: 'Finish', remove: false })).toBe('Open → done “Finish”')
  })

  it('says cleared for an empty name', () => {
    expect(changedTransitionLabel(t, { from: 'Open', to: 'done', name: '', remove: false })).toBe('Open → done (cleared)')
  })
})
