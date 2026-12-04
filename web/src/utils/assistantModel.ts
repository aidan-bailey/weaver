import type { AssistantStatusView } from '@/api/assistantTypes'

/** The runner's --effort levels, in order (api/internal/assistant/models.go). */
export const ASSISTANT_EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max'] as const

type ModelFields = Pick<AssistantStatusView, 'model' | 'effort' | 'model_setting' | 'effort_setting'>

/** What a new assistant chat starts with: the admin's setting, else the runner's default, else ''. */
export function effectiveModelSettings(st: ModelFields): { model: string; effort: string } {
  return {
    model: st.model_setting || st.model || '',
    effort: st.effort_setting || st.effort || '',
  }
}

export type ModelSave = { kind: 'none' } | { kind: 'delete' } | { kind: 'set'; value: string }

/** What saving the model field does: the trimmed text against the stored setting ('' when unset). */
export function modelSave(draft: string, stored: string): ModelSave {
  const value = draft.trim()
  if (value === stored) return { kind: 'none' }
  if (value === '') return { kind: 'delete' }
  return { kind: 'set', value }
}
