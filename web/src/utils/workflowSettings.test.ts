import { describe, expect, it } from 'vitest'
import type { ItemMove } from '@/api/pullRequests'
import { agentSettingsInput, itemMoveNotices, keptMergedStatus, pickDefaultWorkflow } from './workflowSettings'

// A translator that shows the key and its params, so a test sees which text the notice picked.
// A status label shows as its default value, as the app's English statuses do.
const t = (key: string, params?: Record<string, unknown>) => {
  if (key.startsWith('workitems.statuses.')) return String(params?.defaultValue ?? key)
  return params && Object.keys(params).length > 0 ? `${key} ${JSON.stringify(params)}` : key
}
const formatTime = (iso: string) => iso

const move = (over: Partial<ItemMove>): ItemMove => ({
  item: 'PROJ-1',
  status: 'done',
  moved: true,
  reason: '',
  warnings: [],
  ...over,
})

describe('keptMergedStatus', () => {
  it('keeps a merged status that is still one of the statuses', () => {
    expect(keptMergedStatus('done', ['open', 'done'])).toBe('done')
  })

  it('drops it when the statuses no longer hold it', () => {
    expect(keptMergedStatus('done', ['open'])).toBe('')
  })

  it('keeps none as none', () => {
    expect(keptMergedStatus('', ['open', 'done'])).toBe('')
    expect(keptMergedStatus('', [])).toBe('')
  })
})

describe('agentSettingsInput', () => {
  it('always sends both keys, so false and none reach the server', () => {
    const input = agentSettingsInput(false, '')
    expect(input).toEqual({ agent_moves_items: false, merged_status: '' })
    expect(Object.keys(input).sort()).toEqual(['agent_moves_items', 'merged_status'])
  })

  it('sends the values it was given', () => {
    expect(agentSettingsInput(true, 'done')).toEqual({ agent_moves_items: true, merged_status: 'done' })
  })
})

describe('itemMoveNotices', () => {
  it('says nothing about an item that moved without warnings', () => {
    expect(itemMoveNotices([move({})], t, formatTime)).toEqual([])
  })

  it('names the item and the status when the workflow has no move there', () => {
    const notices = itemMoveNotices([move({ moved: false, reason: 'no_transition' })], t, formatTime)
    expect(notices).toHaveLength(1)
    expect(notices[0].error).toBe(true)
    expect(notices[0].text).toContain('pullRequests.merge.itemNotMovedNoTransition')
    expect(notices[0].text).toContain('PROJ-1')
    expect(notices[0].text).toContain('"status":"done"')
  })

  it('names a custom status by its display name, not its key', () => {
    const notices = itemMoveNotices(
      [move({ status: 'ready_for_qa', status_name: 'Ready for QA', moved: false, reason: 'no_transition' })],
      t,
      formatTime,
    )
    expect(notices[0].text).toContain('"status":"Ready for QA"')
    expect(notices[0].text).not.toContain('ready_for_qa')
  })

  it('names a status with no display name by its key', () => {
    const notices = itemMoveNotices([move({ status: 'ready_for_qa', moved: false, reason: 'failed' })], t, formatTime)
    expect(notices[0].text).toContain('"status":"ready_for_qa"')
  })

  it('gives the generic notice for another reason', () => {
    for (const reason of ['sub_items_incomplete', 'failed']) {
      const notices = itemMoveNotices([move({ moved: false, reason })], t, formatTime)
      expect(notices).toHaveLength(1)
      expect(notices[0].text).toContain('pullRequests.merge.itemNotMoved ')
      expect(notices[0].text).toContain('PROJ-1')
    }
  })

  it('copes with an item that could not be read, which has no status', () => {
    const notices = itemMoveNotices([move({ status: '', moved: false, reason: 'failed' })], t, formatTime)
    expect(notices).toHaveLength(1)
    expect(notices[0].text).toContain('pullRequests.merge.itemNotMovedAnywhere')
    expect(notices[0].text).toContain('PROJ-1')
    expect(notices[0].text).not.toContain('"status"')
    // Without a status the no-transition text has nothing to name either.
    const none = itemMoveNotices([move({ status: '', moved: false, reason: 'no_transition' })], t, formatTime)
    expect(none[0].text).toContain('pullRequests.merge.itemNotMovedAnywhere')
  })

  it('shows a moved item\'s action warning through the transition warning text', () => {
    const warning = {
      code: 'transition_action_failed',
      params: { from: 'in_progress', to: 'done', action_number: '1', action_count: '1', action_type: 'start_agent', reason: 'x' },
    }
    const notices = itemMoveNotices([move({ warnings: [warning] })], t, formatTime)
    expect(notices).toHaveLength(1)
    expect(notices[0].error).toBe(true)
    expect(notices[0].text.startsWith('PROJ-1: workitems.transitionWarning.failed')).toBe(true)
  })

  it('ignores a warning that is not a failed action', () => {
    expect(itemMoveNotices([move({ warnings: [{ code: 'blocked_item_started' }] })], t, formatTime)).toEqual([])
  })

  it('keeps the order of the moves', () => {
    const notices = itemMoveNotices(
      [move({ item: 'A-1', moved: false, reason: 'failed' }), move({ item: 'A-2' }), move({ item: 'A-3', moved: false, reason: 'failed' })],
      t,
      formatTime,
    )
    expect(notices.map((n) => (n.text.includes('A-1') ? 'A-1' : 'A-3'))).toEqual(['A-1', 'A-3'])
  })
})

describe('pickDefaultWorkflow', () => {
  const wf = (name: string, is_default: boolean, agent_moves_items = false) => ({ name, is_default, agent_moves_items })

  it('prefers the built-in Task Workflow', () => {
    const list = [wf('Superpowers Workflow', true, true), wf('Task Workflow', true), wf('Bug Flow', true)]
    expect(pickDefaultWorkflow(list)?.name).toBe('Task Workflow')
  })

  it('otherwise takes the first built-in whose agent does not move items', () => {
    const list = [wf('Superpowers Workflow', true, true), wf('Alpha', true), wf('Beta', true)]
    expect(pickDefaultWorkflow(list)?.name).toBe('Alpha')
  })

  it('otherwise takes the first built-in', () => {
    const list = [wf('Custom', false), wf('Superpowers Workflow', true, true), wf('Other', true, true)]
    expect(pickDefaultWorkflow(list)?.name).toBe('Superpowers Workflow')
  })

  it('ignores a workflow a user made under that name', () => {
    const list = [wf('Task Workflow', false), wf('Alpha', true)]
    expect(pickDefaultWorkflow(list)?.name).toBe('Alpha')
  })

  it('returns undefined for an empty list or one with no built-in', () => {
    expect(pickDefaultWorkflow([])).toBeUndefined()
    expect(pickDefaultWorkflow([wf('Custom', false)])).toBeUndefined()
  })
})
