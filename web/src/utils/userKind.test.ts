import { describe, expect, it } from 'vitest'
import { canEnable, isAgent, memberRoleFor, pickablePeople, type MarkedUser } from './userKind'

const PERSON: MarkedUser = { kind: 'person' }
const AGENT: MarkedUser = { kind: 'agent', agent_icon: 'wrench' }

describe('isAgent', () => {
  it('is true only for a user of kind agent', () => {
    expect(isAgent(AGENT)).toBe(true)
    expect(isAgent(PERSON)).toBe(false)
  })

  it('is false for no user and for one with no kind', () => {
    expect(isAgent(undefined)).toBe(false)
    expect(isAgent(null)).toBe(false)
    expect(isAgent({})).toBe(false)
  })
})

describe('pickablePeople', () => {
  it('drops agents and keeps the order of the rest', () => {
    const users = [
      { id: 'a', kind: 'person' as const },
      { id: 'b', kind: 'agent' as const },
      { id: 'c' },
      { id: 'd', kind: 'agent' as const },
      { id: 'e', kind: 'person' as const },
    ]
    expect(pickablePeople(users).map((u) => u.id)).toEqual(['a', 'c', 'e'])
  })
})

describe('memberRoleFor', () => {
  it('adds an agent as a member whatever role is chosen', () => {
    expect(memberRoleFor(AGENT, 'admin')).toBe('member')
  })

  it('adds anyone else with the chosen role', () => {
    expect(memberRoleFor(PERSON, 'admin')).toBe('admin')
    expect(memberRoleFor({}, 'viewer')).toBe('viewer')
  })
})

describe('canEnable', () => {
  it('is false for the user of a deleted agent', () => {
    expect(canEnable({ ...AGENT, agent_deleted: true })).toBe(false)
  })

  it('is true for the user of a live agent and for a person', () => {
    expect(canEnable(AGENT)).toBe(true)
    expect(canEnable({ ...AGENT, agent_deleted: false })).toBe(true)
    expect(canEnable(PERSON)).toBe(true)
  })
})
