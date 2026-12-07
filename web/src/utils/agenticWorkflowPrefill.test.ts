import { describe, expect, it } from 'vitest'
import type { AssistantSkillSummary } from '@/api/assistantSkillTypes'
import { AGENTIC_WORKFLOW_SKILL, hasAgenticWorkflowSkill, prefillText } from './agenticWorkflowPrefill'

function skill(name: string, scope: AssistantSkillSummary['scope'] = 'global'): AssistantSkillSummary {
  return { id: `id-${name}`, scope, name, description: '', version: 1 }
}

describe('prefillText', () => {
  it('starts with the skill command when the skill is available', () => {
    expect(prefillText('draft an action', true)).toBe('/agentic-workflow draft an action')
  })

  it('is the bare request when the skill is not available', () => {
    expect(prefillText('draft an action', false)).toBe('draft an action')
  })

  it('uses the exported skill name', () => {
    expect(AGENTIC_WORKFLOW_SKILL).toBe('agentic-workflow')
  })
})

describe('hasAgenticWorkflowSkill', () => {
  it('is true for a shared skill with the name', () => {
    expect(hasAgenticWorkflowSkill({ shared: [skill('other'), skill('agentic-workflow')], personal: [] })).toBe(true)
  })

  it('is false while the skills load', () => {
    expect(hasAgenticWorkflowSkill(undefined)).toBe(false)
  })

  it('is false when only a personal skill has the name', () => {
    expect(hasAgenticWorkflowSkill({ shared: [], personal: [skill('agentic-workflow', 'user')] })).toBe(false)
  })
})
