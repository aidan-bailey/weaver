import { describe, it, expect } from 'vitest'
import { eventViaAgentName } from './viaAgent'

describe('eventViaAgentName', () => {
  it('returns the agent name an event carries', () => {
    expect(eventViaAgentName({ via_agent_name: 'Designer' })).toBe('Designer')
  })

  it.each([
    ['empty metadata', {}],
    ['undefined', undefined],
    ['null', null],
    ['an empty name', { via_agent_name: '' }],
    ['a blank name', { via_agent_name: '  ' }],
    ['a non-string name', { via_agent_name: 7 }],
  ])('returns null for %s', (_label, metadata) => {
    expect(eventViaAgentName(metadata as Record<string, unknown> | null | undefined)).toBeNull()
  })
})
