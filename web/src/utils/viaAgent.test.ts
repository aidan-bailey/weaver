import { describe, it, expect } from 'vitest'
import { commentViaAgentName, eventViaAgentName } from './viaAgent'

describe('eventViaAgentName', () => {
  it('returns the agent name an event carries', () => {
    expect(eventViaAgentName({ via_agent_name: 'Designer' })).toBe('Designer')
  })

  it('trims the name, as the MCP server prints it', () => {
    expect(eventViaAgentName({ via_agent_name: ' Designer ' })).toBe('Designer')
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

describe('commentViaAgentName', () => {
  it('returns the name of the agent a comment came through', () => {
    expect(commentViaAgentName({ key: 'designer', name: 'Designer' })).toBe('Designer')
  })

  it('trims the name, as the MCP server prints it', () => {
    expect(commentViaAgentName({ key: 'designer', name: ' Designer ' })).toBe('Designer')
  })

  it.each([
    ['no agent (null)', null],
    ['no agent (undefined)', undefined],
    ['an empty name', { key: 'x', name: '' }],
    ['a blank name', { key: 'y', name: '  ' }],
  ])('returns null for %s', (_label, via) => {
    expect(commentViaAgentName(via)).toBeNull()
  })
})
