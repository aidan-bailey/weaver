import { describe, expect, it } from 'vitest'
import { SAVE_WORKFLOW, parseWorkflowSave } from './workflowApproval'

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
      { ...edit, description: null },
      { ...edit, name: 'X', drops_actions_on: [1] },
      { ...edit, name: 'X', drops_actions_on: 'a -> b' },
      { workflow: 5, name: 'X' },
    ]
    for (const input of bad) expect(parse(input)).toBeNull()
  })
})
