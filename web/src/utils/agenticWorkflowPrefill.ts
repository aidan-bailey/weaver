import type { AssistantSkillsInEffect } from '@/api/assistantSkillTypes'

/** The seeded global skill that guides the assistant through drafting transition actions. */
export const AGENTIC_WORKFLOW_SKILL = 'agentic-workflow'

/** The text a "draft with the assistant" button types into the box: the skill's command, or the bare request when the skill is not offered. */
export function prefillText(request: string, skillAvailable: boolean): string {
  return skillAvailable ? `/${AGENTIC_WORKFLOW_SKILL} ${request}` : request
}

/** Whether the picker offers the skill as a shared one (the seeded skill is global; a personal skill of the same name is not it). */
export function hasAgenticWorkflowSkill(skills: AssistantSkillsInEffect | undefined): boolean {
  return skills?.shared.some((s) => s.name === AGENTIC_WORKFLOW_SKILL) ?? false
}
