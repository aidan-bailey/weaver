import { useState } from 'react'
import type { FormEvent, ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import type { AssistantStatusView } from '@/api/assistantTypes'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import { Spinner } from '@/components/ui/Spinner'
import { Toggle } from '@/components/ui/Toggle'
import { useAssistantStatus } from '@/hooks/useAssistant'
import { useDeleteSystemSetting, useSetSystemSetting } from '@/hooks/useSystemSettings'
import { getLocalizedError, isNotFound } from '@/utils/apiError'
import { ASSISTANT_EFFORTS, effectiveModelSettings, effortDefaultLabel, modelSave } from '@/utils/assistantModel'

const SIGN_IN_COMMAND = 'docker compose exec assistant claude auth login'

const STATUS_KEY = ['assistant', 'status']

type ModelField = 'model_setting' | 'effort_setting'

const SETTING_KEYS: Record<ModelField, string> = {
  model_setting: 'assistant_model',
  effort_setting: 'assistant_effort',
}

/**
 * The effort and model new assistant chats start with. Each saves on its own:
 * the effort on change, the model with Save; Default or an empty model deletes
 * the setting, which leaves the runner's ASSISTANT_* value.
 */
function AssistantModelSettings({ st }: { st: AssistantStatusView }): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setSetting = useSetSystemSetting()
  const deleteSetting = useDeleteSystemSetting()
  const [draft, setDraft] = useState<string | null>(null)
  const [savedId, setSavedId] = useState<ModelField | null>(null)
  const [saveError, setSaveError] = useState<unknown>(null)
  const pending = setSetting.isPending || deleteSetting.isPending
  const storedModel = st.model_setting ?? ''
  const modelText = draft ?? storedModel
  const pendingModelSave = modelSave(modelText, storedModel)
  const defaultLabel = effortDefaultLabel(st.effort)

  // value null deletes the setting. The status cache is updated up front so
  // the controls don't flash back to the old value while it refetches.
  const save = (field: ModelField, value: string | null) => {
    qc.setQueryData<AssistantStatusView>(STATUS_KEY, (old) => old && { ...old, [field]: value ?? undefined })
    const callbacks = {
      onSuccess: () => {
        setSaveError(null)
        if (field === 'model_setting') setDraft(null)
        setSavedId(field)
        setTimeout(() => setSavedId(null), 2000)
      },
      onError: (err: unknown) => setSaveError(err),
      onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }),
    }
    const key = SETTING_KEYS[field]
    if (value === null) {
      // A 404 means the setting is already unset (another admin or tab reset
      // it), which is what Default asked for.
      deleteSetting.mutate(key, { ...callbacks, onError: (err) => (isNotFound(err) ? callbacks.onSuccess() : setSaveError(err)) })
    } else {
      setSetting.mutate({ key, value }, callbacks)
    }
  }

  const submitModel = (e: FormEvent) => {
    e.preventDefault()
    if (pendingModelSave.kind === 'set') save('model_setting', pendingModelSave.value)
    else if (pendingModelSave.kind === 'delete') save('model_setting', null)
  }

  return (
    <div className="space-y-2 pt-2">
      <div className="flex flex-wrap items-end gap-4">
        <div className="flex items-end gap-2">
          <div className="w-48">
            <Select
              id="assistant-effort"
              data-testid="assistant-effort"
              label={t('assistant.effortLabel')}
              value={st.effort_setting ?? ''}
              disabled={pending}
              onChange={(e) => save('effort_setting', e.target.value || null)}
            >
              <option value="">{'params' in defaultLabel ? t(defaultLabel.key, defaultLabel.params) : t(defaultLabel.key)}</option>
              {ASSISTANT_EFFORTS.map((level) => (
                <option key={level} value={level}>
                  {level}
                </option>
              ))}
            </Select>
          </div>
          {savedId === 'effort_setting' && <Check className="mb-2.5 h-4 w-4 text-green-500" />}
        </div>
        <form className="flex items-end gap-2" onSubmit={submitModel}>
          <div className="w-56">
            <Input
              id="assistant-model-input"
              data-testid="assistant-model-input"
              label={t('assistant.modelLabel')}
              placeholder={st.model}
              value={modelText}
              disabled={pending}
              onChange={(e) => setDraft(e.target.value)}
            />
          </div>
          <Button type="submit" variant="secondary" disabled={pending || pendingModelSave.kind === 'none'}>
            {t('common.save')}
          </Button>
          {savedId === 'model_setting' && <Check className="mb-2.5 h-4 w-4 text-green-500" />}
        </form>
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.modelSettingsHint')}</p>
      {saveError != null && (
        <p className="text-xs text-red-600 dark:text-red-400" data-testid="assistant-setting-error">
          {getLocalizedError(saveError, t, 'assistant.settingSaveFailed')}
        </p>
      )}
    </div>
  )
}

/**
 * System Settings → Features: switch the AI assistant on, see its runner and
 * Claude Code login, and set the effort and model new chats start with. The
 * toggle stays disabled until ASSISTANT_URL is set, like Semantic Search
 * without Ollama.
 */
export function AssistantCard(): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { data: st, isLoading, error } = useAssistantStatus(true)
  const setSetting = useSetSystemSetting()

  const setEnabled = (on: boolean) =>
    setSetting.mutate({ key: 'assistant_enabled', value: on }, { onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }) })
  const effective = st ? effectiveModelSettings(st) : null

  return (
    <section className="rounded-lg border border-gray-200 dark:border-gray-700 p-6" aria-labelledby="assistant-card-title" data-testid="assistant-card">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0 space-y-2">
          <div>
            <h3 id="assistant-card-title" className="text-lg font-medium text-gray-900 dark:text-gray-100">{t('assistant.cardTitle')}</h3>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('assistant.cardDescription')}</p>
          </div>
          {isLoading ? (
            <Spinner />
          ) : error ? (
            <p className="text-xs text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'assistant.loadFailed')}</p>
          ) : !st?.configured ? (
            <p className="text-xs text-amber-600 dark:text-amber-400">{t('assistant.notConfigured')}</p>
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2 text-sm">
                {st.reachable ? <Badge color="green">{t('assistant.runnerReachable')}</Badge> : <Badge color="red">{t('assistant.runnerUnreachable')}</Badge>}
                {st.reachable &&
                  (st.signed_in ? <Badge color="green">{t('assistant.signedIn')}</Badge> : <Badge color="yellow">{t('assistant.signedOut')}</Badge>)}
                {st.version && <span className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.version', { version: st.version })}</span>}
                {effective?.model && (
                  <span className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-model">
                    {t('assistant.model', { model: effective.model, effort: effective.effort })}
                  </span>
                )}
              </div>
              {st.reachable && !st.signed_in && (
                <code className="block select-all rounded bg-gray-100 px-2 py-1 font-mono text-xs text-gray-800 dark:bg-gray-800 dark:text-gray-200">{SIGN_IN_COMMAND}</code>
              )}
              <AssistantModelSettings st={st} />
            </>
          )}
        </div>
        <Toggle
          enabled={st?.enabled ?? false}
          onChange={setEnabled}
          disabled={!st?.configured || setSetting.isPending}
          label={t('assistant.enabled')}
        />
      </div>
    </section>
  )
}
