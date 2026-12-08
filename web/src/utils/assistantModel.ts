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

/** What a temp chat starts with when its settings are unset (api/internal/service/assistant.go). */
export const TEMP_CHAT_DEFAULT_MODEL = 'sonnet'
export const TEMP_CHAT_DEFAULT_EFFORT = 'high'

type TempModelFields = Pick<AssistantStatusView, 'temp_model_setting' | 'temp_effort_setting'>

/** What a temp chat starts with: the admin's temp setting, else sonnet at high, per field. */
export function effectiveTempModelSettings(st: TempModelFields): { model: string; effort: string } {
  return {
    model: st.temp_model_setting || TEMP_CHAT_DEFAULT_MODEL,
    effort: st.temp_effort_setting || TEMP_CHAT_DEFAULT_EFFORT,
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

export type EffortDefaultLabel =
  | { key: 'assistant.effortDefault'; params: { effort: string } }
  | { key: 'assistant.effortDefaultUnknown' }

/** The translation for the effort select's Default option: it names the runner's effort when the runner reported one. */
export function effortDefaultLabel(runnerEffort: string | undefined): EffortDefaultLabel {
  return runnerEffort ? { key: 'assistant.effortDefault', params: { effort: runnerEffort } } : { key: 'assistant.effortDefaultUnknown' }
}
