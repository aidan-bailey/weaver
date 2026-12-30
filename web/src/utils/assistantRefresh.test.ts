import { describe, expect, it } from 'vitest'
import type { AssistantEvent } from '@/api/assistantTypes'
import { assistantEventChangesData, bareToolName, isReadTool } from './assistantRefresh'

const ev = (e: Partial<AssistantEvent>): AssistantEvent => ({ seq: 1, type: 'tool_finished', at: '', ...e })

describe('assistantEventChangesData', () => {
  it('is true for a write or delete tool that finished', () => {
    for (const tool of ['update_items', 'create_items', 'relate_items', 'save_transition_actions', 'update_project', 'delete']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(true)
    }
  })

  it('is false for read tools', () => {
    for (const tool of ['get_items', 'find_items', 'get_projects', 'read_code', 'search_code', 'get_symbols', 'find_symbols', 'find_references', 'search_graph', 'find_graph_paths', 'get_graph', 'find_memories', 'get_workflows', 'find_users']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(false)
    }
  })

  it('is false for a no-ask write tool: show_screen stores a screen and changes no page data', () => {
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__show_screen' }))).toBe(false)
    expect(assistantEventChangesData(ev({ tool: 'show_screen' }))).toBe(false)
  })

  it('strips the mcp server prefix', () => {
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__update_items' }))).toBe(true)
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__get_items' }))).toBe(false)
  })

  it('treats a name that only contains a read prefix as a write', () => {
    expect(assistantEventChangesData(ev({ tool: 'reget_items' }))).toBe(true)
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__x_find_items' }))).toBe(true)
  })

  it('is false for a failed tool or one with no name', () => {
    expect(assistantEventChangesData(ev({ tool: 'update_items', is_error: true }))).toBe(false)
    expect(assistantEventChangesData(ev({}))).toBe(false)
  })

  it('is true on turn_done and false on other events', () => {
    expect(assistantEventChangesData(ev({ type: 'turn_done' }))).toBe(true)
    expect(assistantEventChangesData(ev({ type: 'tool_started', tool: 'update_items' }))).toBe(false)
    expect(assistantEventChangesData(ev({ type: 'text_delta' }))).toBe(false)
  })
})

describe('bareToolName and isReadTool', () => {
  it('strip only the leading server prefix', () => {
    expect(bareToolName('mcp__weaver__get_items')).toBe('get_items')
    expect(bareToolName('get_items')).toBe('get_items')
    expect(isReadTool('mcp__weaver__search_code')).toBe(true)
    expect(isReadTool('delete')).toBe(false)
  })
})
