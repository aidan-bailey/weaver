import { describe, expect, it } from 'vitest'
import { assigneeName } from './assigneeName'

const t = (key: string) => key
const members = [{ user_id: 'u1', display_name: 'Sam' }]
const me = { id: 'me', display_name: 'Alex' }

describe('assigneeName', () => {
  it('says unassigned only for an item with no assignee', () => {
    expect(assigneeName(null, members, me, t)).toBe('userPicker.unassigned')
    expect(assigneeName(undefined, members, me, t)).toBe('userPicker.unassigned')
  })

  it('names a member', () => {
    expect(assigneeName('u1', members, me, t)).toBe('Sam')
  })

  it('names the signed-in user though they are not among the members', () => {
    expect(assigneeName('me', members, me, t)).toBe('Alex')
    expect(assigneeName('me', undefined, me, t)).toBe('Alex')
  })

  it('says someone else for anyone the members do not name', () => {
    expect(assigneeName('u2', members, me, t)).toBe('global.items.assigneeOther')
    expect(assigneeName('u2', undefined, null, t)).toBe('global.items.assigneeOther')
  })
})
