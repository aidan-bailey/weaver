import { describe, expect, it } from 'vitest'
import { AGENT_WALL_KEYS, wallOn, wallPatch } from './agentWalls'

describe('AGENT_WALL_KEYS', () => {
  it('lists the four switches in the order the screen shows them', () => {
    expect(AGENT_WALL_KEYS).toEqual(['merge', 'push', 'done', 'delete'])
  })
})

describe('wallPatch', () => {
  it('changes only the one switch', () => {
    expect(wallPatch('push', false)).toEqual({ agent_walls: { push: false } })
    expect(wallPatch('delete', true)).toEqual({ agent_walls: { delete: true } })
  })
})

describe('wallOn', () => {
  it('reads the switch the project carries', () => {
    const walls = { merge: true, push: false, done: true, delete: false }
    expect(AGENT_WALL_KEYS.map((key) => wallOn(walls, key))).toEqual([true, false, true, false])
  })

  it('takes a missing value as on, the default', () => {
    expect(AGENT_WALL_KEYS.map((key) => wallOn(undefined, key))).toEqual([true, true, true, true])
  })
})
