import { describe, it, expect } from 'vitest'
import type { TFunction } from 'i18next'
import { actorName } from './memoryActor'

const t = ((key: string) => key) as unknown as TFunction

describe('actorName', () => {
  it('prefers the user display name', () => {
    expect(actorName({ author: 'human', user: { id: 'u', display_name: 'Ada' } }, t)).toBe('Ada')
    expect(actorName({ author: 'claude', user: { id: 'u', display_name: 'Ada' } }, t)).toBe('Ada')
  })
  it('names the author when there is no user', () => {
    expect(actorName({ author: 'claude', user: null }, t)).toBe('memories.actor.claude')
    expect(actorName({ author: 'curation', user: null }, t)).toBe('memories.actor.curation')
  })
  it('calls a person with no account a deleted user', () => {
    expect(actorName({ author: 'human', user: null }, t)).toBe('memories.deletedUser')
  })
  it('shows an unknown author as is', () => {
    expect(actorName({ author: 'robot', user: null }, t)).toBe('robot')
  })
})
