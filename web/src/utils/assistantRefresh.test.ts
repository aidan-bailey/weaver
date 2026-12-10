import { describe, expect, it } from 'vitest'
import type { AssistantEvent } from '@/api/assistantTypes'
import { assistantEventChangesData } from './assistantRefresh'

const ev = (e: Partial<AssistantEvent>): AssistantEvent => ({ seq: 1, type: 'tool_finished', at: '', ...e })

describe('assistantEventChangesData', () => {
  it('is true for a write tool that finished', () => {
    expect(assistantEventChangesData(ev({ tool: 'update_work_item' }))).toBe(true)
    expect(assistantEventChangesData(ev({ tool: 'create_relation' }))).toBe(true)
  })

  it('classifies the workflow tools: reads do not change data, the four action writes do', () => {
    for (const tool of ['list_workflows', 'get_workflow', 'list_transition_actions']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(false)
    }
    for (const tool of ['create_transition_action', 'update_transition_action', 'delete_transition_action', 'reorder_transition_actions']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(true)
    }
  })

  it('classifies the label tools: list_labels does not change data, add_labels and remove_labels do', () => {
    expect(assistantEventChangesData(ev({ tool: 'list_labels' }))).toBe(false)
    for (const tool of ['add_labels', 'remove_labels']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(true)
    }
  })

  it('strips the mcp server prefix', () => {
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__update_work_item' }))).toBe(true)
    expect(assistantEventChangesData(ev({ tool: 'mcp__weaver__get_work_item' }))).toBe(false)
  })

  it('is false for read tools', () => {
    for (const tool of ['get_work_item', 'list_work_items', 'search_users', 'download_attachment', 'whoami', 'inbox_count']) {
      expect(assistantEventChangesData(ev({ tool }))).toBe(false)
    }
  })

  it('is false for a failed tool or one with no name', () => {
    expect(assistantEventChangesData(ev({ tool: 'update_work_item', is_error: true }))).toBe(false)
    expect(assistantEventChangesData(ev({}))).toBe(false)
  })

  it('is true on turn_done and false on other events', () => {
    expect(assistantEventChangesData(ev({ type: 'turn_done' }))).toBe(true)
    expect(assistantEventChangesData(ev({ type: 'tool_started', tool: 'update_work_item' }))).toBe(false)
    expect(assistantEventChangesData(ev({ type: 'text_delta' }))).toBe(false)
  })
})
