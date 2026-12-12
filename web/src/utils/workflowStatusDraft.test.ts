import { describe, it, expect } from 'vitest'
import {
  STATUS_CATEGORIES,
  MAX_STATUS_NAME_LENGTH,
  nameFromDisplayName,
  checkNewStatus,
  addStatus,
  renameStatus,
  removeStatus,
  togglePoolStatus,
  firstBlankDisplayName,
  type StatusDraft,
  type WorkflowDraft,
} from './workflowStatusDraft'

const s = (name: string, position: number, display_name = name, category: StatusDraft['category'] = 'todo'): StatusDraft => ({
  name,
  display_name,
  category,
  position,
})

const threeStatuses = (): WorkflowDraft => ({
  statuses: [s('open', 0, 'Open'), s('doing', 1, 'Doing', 'in_progress'), s('done', 2, 'Done', 'done')],
  transitions: [
    { from_status: 'open', to_status: 'doing', name: '' },
    { from_status: 'doing', to_status: 'done', name: 'Finish' },
    { from_status: 'open', to_status: 'done', name: '' },
  ],
})

describe('constants', () => {
  it('list the four categories the API accepts and the name length cap', () => {
    expect(STATUS_CATEGORIES).toEqual(['todo', 'in_progress', 'done', 'cancelled'])
    expect(MAX_STATUS_NAME_LENGTH).toBe(50)
  })
})

describe('nameFromDisplayName', () => {
  it('lower-cases and joins words with _', () => {
    expect(nameFromDisplayName('Needs Info')).toBe('needs_info')
  })
  it('collapses runs of other characters and trims _ from the ends', () => {
    expect(nameFromDisplayName('  Peer   Review! ')).toBe('peer_review')
  })
  it('strips accents', () => {
    expect(nameFromDisplayName('Ünïcode Café')).toBe('unicode_cafe')
  })
  it('keeps a leading digit (the check refuses it, the admin edits it)', () => {
    expect(nameFromDisplayName('2nd Look')).toBe('2nd_look')
  })
  it('gives an empty name for an empty display name', () => {
    expect(nameFromDisplayName('')).toBe('')
  })
})

describe('checkNewStatus', () => {
  const pool = [{ name: 'open' }, { name: 'done' }]
  const selected = [{ name: 'open' }, { name: 'triage' }]
  const input = (name: string, display_name = 'Something') => ({ name, display_name, category: 'todo' as const })

  it('accepts a valid new status', () => {
    expect(checkNewStatus(input('design', 'Design'), selected, pool)).toBeNull()
  })
  it('refuses a blank display name first', () => {
    expect(checkNewStatus(input('design', '   '), selected, pool)).toEqual({ key: 'workflows.newStatus.displayNameRequired' })
  })
  it.each(['', 'Bad', '2nd_look', 'a-b', 'a'.repeat(51)])('refuses the name %j', (name) => {
    expect(checkNewStatus(input(name), selected, pool)).toEqual({ key: 'workflows.newStatus.nameInvalid' })
  })
  it('accepts a name of exactly 50 characters', () => {
    expect(checkNewStatus(input('a'.repeat(50)), selected, pool)).toBeNull()
  })
  it('refuses a name already selected, even when the pool also has it', () => {
    expect(checkNewStatus(input('open'), selected, pool)).toEqual({ key: 'workflows.newStatus.nameTaken', params: { name: 'open' } })
    expect(checkNewStatus(input('triage'), selected, pool)).toEqual({ key: 'workflows.newStatus.nameTaken', params: { name: 'triage' } })
  })
  it('refuses a name only the pool has', () => {
    expect(checkNewStatus(input('done'), selected, pool)).toEqual({ key: 'workflows.newStatus.nameInPool', params: { name: 'done' } })
  })
})

describe('addStatus', () => {
  it('appends at the end with a trimmed display name and leaves transitions and the input alone', () => {
    const draft = threeStatuses()
    const before = structuredClone(draft)
    const next = addStatus(draft, { name: 'triage', display_name: '  Triage ', category: 'todo' })
    expect(next.statuses).toHaveLength(4)
    expect(next.statuses[3]).toEqual({ name: 'triage', display_name: 'Triage', category: 'todo', position: 3 })
    expect(next.transitions).toEqual(before.transitions)
    expect(draft).toEqual(before)
  })
})

describe('renameStatus', () => {
  it('changes only the named status, keeping the raw text', () => {
    const draft = threeStatuses()
    const before = structuredClone(draft)
    const next = renameStatus(draft, 'doing', 'Implement ')
    expect(next.statuses.map((x) => x.display_name)).toEqual(['Open', 'Implement ', 'Done'])
    expect(next.transitions).toEqual(before.transitions)
    expect(draft).toEqual(before)
  })
})

describe('removeStatus', () => {
  it('drops the status and the transitions that use it, and renumbers the rest', () => {
    const draft = threeStatuses()
    const before = structuredClone(draft)
    const next = removeStatus(draft, 'doing')
    expect(next.statuses).toEqual([s('open', 0, 'Open'), s('done', 1, 'Done', 'done')])
    expect(next.transitions).toEqual([{ from_status: 'open', to_status: 'done', name: '' }])
    expect(draft).toEqual(before)
  })
  it('renumbers by position even when the list is out of order', () => {
    const draft: WorkflowDraft = { statuses: [s('c', 2), s('a', 0), s('b', 1)], transitions: [] }
    expect(removeStatus(draft, 'a').statuses).toEqual([s('b', 0), s('c', 1)])
  })
})

describe('togglePoolStatus', () => {
  it('adds an absent pool status at the end, copying its display name and category', () => {
    const next = togglePoolStatus(threeStatuses(), { name: 'cancelled', display_name: 'Cancelled', category: 'cancelled' })
    expect(next.statuses[3]).toEqual({ name: 'cancelled', display_name: 'Cancelled', category: 'cancelled', position: 3 })
  })
  it('removes a present status exactly as removeStatus does', () => {
    const draft = threeStatuses()
    expect(togglePoolStatus(draft, { name: 'doing', display_name: 'Doing', category: 'in_progress' })).toEqual(removeStatus(draft, 'doing'))
  })
})

describe('firstBlankDisplayName', () => {
  it('names the first status by position whose display name is blank', () => {
    expect(firstBlankDisplayName([s('c', 2, ' '), s('a', 0, 'A'), s('b', 1, '')])).toBe('b')
  })
  it('returns null when every status has a display name', () => {
    expect(firstBlankDisplayName(threeStatuses().statuses)).toBeNull()
  })
})
