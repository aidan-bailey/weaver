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
import {
  ASSISTANT_EFFORTS,
  TEMP_CHAT_DEFAULT_EFFORT,
  TEMP_CHAT_DEFAULT_MODEL,
  effectiveModelSettings,
  effectiveTempModelSettings,
  effortDefaultLabel,
  modelSave,
  type EffortDefaultLabel,
} from '@/utils/assistantModel'
import { ASSISTANT_API_KEY_VAR, apiKeyToggleEnabled, authNotice, selectedAuth } from '@/utils/assistantAuth'
import { ASSISTANT_LIMIT_MAX, ASSISTANT_LIMIT_MIN, effectiveLimit, limitSave } from '@/utils/assistantLimits'

const SIGN_IN_COMMAND = 'docker compose exec assistant claude auth login'

const STATUS_KEY = ['assistant', 'status']

/** One model/effort pair on the card: the main chats' or the temp chat's. */
interface ModelSettingsConfig {
  modelField: 'model_setting' | 'temp_model_setting'
  effortField: 'effort_setting' | 'temp_effort_setting'
  modelKey: 'assistant_model' | 'assistant_temp_model'
  effortKey: 'assistant_effort' | 'assistant_temp_effort'
  /** Prefix of the controls' ids and test ids. */
  idPrefix: 'assistant' | 'assistant-temp'
  heading?: string
  effortLabel: string
  modelLabel: string
  /** The effort select's Default option. */
  effortDefault: string
  modelPlaceholder?: string
  /** The Save button's accessible name, when its visible "Save" is not enough to tell it apart. */
  saveLabel?: string
  hint: string
}

/**
 * The effort and model one kind of chat starts with. Each saves on its own:
 * the effort on change, the model with Save; Default or an empty model deletes
 * the setting, which leaves the default (the runner's ASSISTANT_* value, or
 * sonnet at high for a temp chat).
 */
function AssistantModelSettings({ st, cfg }: { st: AssistantStatusView; cfg: ModelSettingsConfig }): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setSetting = useSetSystemSetting()
  const deleteSetting = useDeleteSystemSetting()
  const [draft, setDraft] = useState<string | null>(null)
  const [savedField, setSavedField] = useState<'model' | 'effort' | null>(null)
  const [saveError, setSaveError] = useState<unknown>(null)
  const pending = setSetting.isPending || deleteSetting.isPending
  const storedModel = st[cfg.modelField] ?? ''
  const modelText = draft ?? storedModel
  const pendingModelSave = modelSave(modelText, storedModel)

  // value null deletes the setting. The status cache is updated up front so
  // the controls don't flash back to the old value while it refetches.
  const save = (which: 'model' | 'effort', value: string | null) => {
    const field = which === 'model' ? cfg.modelField : cfg.effortField
    qc.setQueryData<AssistantStatusView>(STATUS_KEY, (old) => old && { ...old, [field]: value ?? undefined })
    const callbacks = {
      onSuccess: () => {
        setSaveError(null)
        if (which === 'model') setDraft(null)
        setSavedField(which)
        setTimeout(() => setSavedField(null), 2000)
      },
      onError: (err: unknown) => setSaveError(err),
      onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }),
    }
    const key = which === 'model' ? cfg.modelKey : cfg.effortKey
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
    if (pendingModelSave.kind === 'set') save('model', pendingModelSave.value)
    else if (pendingModelSave.kind === 'delete') save('model', null)
  }

  return (
    <div className="space-y-2 pt-2">
      {cfg.heading && <h4 className="text-sm font-medium text-gray-700 dark:text-gray-300">{cfg.heading}</h4>}
      <div className="flex flex-wrap items-end gap-4">
        <div className="flex max-w-full items-end gap-2">
          <div className="w-48 min-w-0">
            <Select
              id={`${cfg.idPrefix}-effort`}
              data-testid={`${cfg.idPrefix}-effort`}
              label={cfg.effortLabel}
              value={st[cfg.effortField] ?? ''}
              disabled={pending}
              onChange={(e) => save('effort', e.target.value || null)}
            >
              <option value="">{cfg.effortDefault}</option>
              {ASSISTANT_EFFORTS.map((level) => (
                <option key={level} value={level}>
                  {level}
                </option>
              ))}
            </Select>
          </div>
          {savedField === 'effort' && <Check className="mb-2.5 h-4 w-4 text-green-500" />}
        </div>
        <form className="flex max-w-full flex-wrap items-end gap-2" onSubmit={submitModel}>
          <div className="w-56 max-w-full">
            <Input
              id={`${cfg.idPrefix}-model-input`}
              data-testid={`${cfg.idPrefix}-model-input`}
              label={cfg.modelLabel}
              placeholder={cfg.modelPlaceholder}
              value={modelText}
              disabled={pending}
              onChange={(e) => setDraft(e.target.value)}
            />
          </div>
          <Button type="submit" variant="secondary" aria-label={cfg.saveLabel} disabled={pending || pendingModelSave.kind === 'none'}>
            {t('common.save')}
          </Button>
          {savedField === 'model' && <Check className="mb-2.5 h-4 w-4 text-green-500" />}
        </form>
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{cfg.hint}</p>
      {saveError != null && (
        <p className="text-xs text-red-600 dark:text-red-400" data-testid={`${cfg.idPrefix}-setting-error`}>
          {getLocalizedError(saveError, t, 'assistant.settingSaveFailed')}
        </p>
      )}
    </div>
  )
}

/**
 * The switch between the Claude subscription and the Anthropic API key set on
 * the assistant container (the assistant_auth setting). It can be turned on
 * only while the container has a key, and off at any time. Saving it stops
 * running chats on the server; each picks up on its next message.
 */
function AssistantAuthSetting({ st }: { st: AssistantStatusView }): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setSetting = useSetSystemSetting()
  const [saved, setSaved] = useState(false)
  const [saveError, setSaveError] = useState<unknown>(null)
  const useKey = selectedAuth(st) === 'api_key'

  // The status cache is updated up front so the switch doesn't flash back
  // while the status refetches.
  const save = (on: boolean) => {
    const value = on ? 'api_key' : 'subscription'
    qc.setQueryData<AssistantStatusView>(STATUS_KEY, (old) => old && { ...old, auth_setting: value })
    setSetting.mutate(
      { key: 'assistant_auth', value },
      {
        onSuccess: () => {
          setSaveError(null)
          setSaved(true)
          setTimeout(() => setSaved(false), 2000)
        },
        onError: (err: unknown) => setSaveError(err),
        onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }),
      },
    )
  }

  return (
    <div className="space-y-1 pt-2">
      <div className="flex items-center gap-3">
        <Toggle enabled={useKey} onChange={save} disabled={!apiKeyToggleEnabled(st) || setSetting.isPending} label={t('assistant.useApiKey')} />
        <span className="min-w-0 break-words text-sm text-gray-700 dark:text-gray-300">{t('assistant.useApiKey')}</span>
        {saved && <Check className="h-4 w-4 text-green-500" />}
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.authHint')}</p>
      {!st.api_key_set ? (
        <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.apiKeyMissingHint', { name: ASSISTANT_API_KEY_VAR })}</p>
      ) : (
        useKey && <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.apiKeyUnchecked')}</p>
      )}
      {saveError != null && (
        <p className="text-xs text-red-600 dark:text-red-400" data-testid="assistant-auth-error">
          {getLocalizedError(saveError, t, 'assistant.settingSaveFailed')}
        </p>
      )}
    </div>
  )
}

/** One limit on the card: live chats per user, or unattended runs at once. */
interface LimitConfig {
  field: 'max_chats_setting' | 'run_concurrency_setting'
  defaultField: 'max_chats_default' | 'run_concurrency_default'
  key: 'assistant_max_chats' | 'assistant_run_concurrency'
  /** The control's id and test id. */
  id: 'assistant-max-chats' | 'assistant-run-concurrency'
  label: string
  /** The Save button's accessible name, which tells it from the card's other Save buttons. */
  saveLabel: string
}

/**
 * One of the assistant's limits. Save stores a whole number from 1 to 16; an
 * empty field deletes the setting, which returns the limit to its default
 * (the placeholder). The API reads the limit live, so a change needs no
 * restart, and lowering it stops nothing that is running.
 */
function AssistantLimitSetting({ st, cfg }: { st: AssistantStatusView; cfg: LimitConfig }): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setSetting = useSetSystemSetting()
  const deleteSetting = useDeleteSystemSetting()
  const [draft, setDraft] = useState<string | null>(null)
  const [saved, setSaved] = useState(false)
  const [saveError, setSaveError] = useState<unknown>(null)
  const pending = setSetting.isPending || deleteSetting.isPending
  const stored = st[cfg.field]
  const text = draft ?? (stored === undefined ? '' : String(stored))
  const pendingSave = limitSave(text, stored)

  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (pendingSave.kind !== 'set' && pendingSave.kind !== 'delete') return
    const value = pendingSave.kind === 'set' ? pendingSave.value : undefined
    // The status cache is updated up front so the field doesn't flash back
    // to the old value while it refetches.
    qc.setQueryData<AssistantStatusView>(STATUS_KEY, (old) => old && { ...old, [cfg.field]: value })
    const callbacks = {
      onSuccess: () => {
        setSaveError(null)
        setDraft(null)
        setSaved(true)
        setTimeout(() => setSaved(false), 2000)
      },
      onError: (err: unknown) => setSaveError(err),
      onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }),
    }
    if (value === undefined) {
      // A 404 means the setting is already unset, which is what clearing asked for.
      deleteSetting.mutate(cfg.key, { ...callbacks, onError: (err) => (isNotFound(err) ? callbacks.onSuccess() : setSaveError(err)) })
    } else {
      setSetting.mutate({ key: cfg.key, value }, callbacks)
    }
  }

  const fallback = st[cfg.defaultField]
  return (
    <form className="max-w-full space-y-1" onSubmit={submit}>
      <div className="flex flex-wrap items-end gap-2">
        <div className="w-56 max-w-full">
          <Input
            id={cfg.id}
            data-testid={cfg.id}
            label={cfg.label}
            inputMode="numeric"
            placeholder={fallback === undefined ? undefined : String(fallback)}
            value={text}
            disabled={pending}
            onChange={(e) => setDraft(e.target.value)}
            error={pendingSave.kind === 'invalid' ? t('assistant.limitInvalid', { min: ASSISTANT_LIMIT_MIN, max: ASSISTANT_LIMIT_MAX }) : undefined}
          />
        </div>
        <Button
          type="submit"
          variant="secondary"
          aria-label={cfg.saveLabel}
          disabled={pending || (pendingSave.kind !== 'set' && pendingSave.kind !== 'delete')}
        >
          {t('common.save')}
        </Button>
        {saved && <Check className="mb-2.5 h-4 w-4 text-green-500" />}
      </div>
      {saveError != null && (
        <p className="text-xs text-red-600 dark:text-red-400" data-testid={`${cfg.id}-error`}>
          {getLocalizedError(saveError, t, 'assistant.settingSaveFailed')}
        </p>
      )}
    </form>
  )
}

/** The live chat and unattended run limits, which every agent shares. */
function AssistantLimitSettings({ st }: { st: AssistantStatusView }): ReactElement {
  const { t } = useTranslation()
  const chats = effectiveLimit(st.max_chats_setting, st.max_chats_default)
  const runs = effectiveLimit(st.run_concurrency_setting, st.run_concurrency_default)
  return (
    <div className="space-y-2 pt-2">
      <h4 className="text-sm font-medium text-gray-700 dark:text-gray-300">{t('assistant.limits')}</h4>
      {chats !== undefined && runs !== undefined && (
        <p className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-limits">
          {t('assistant.limitsLine', { chats, runs })}
        </p>
      )}
      <div className="flex flex-wrap items-start gap-4">
        <AssistantLimitSetting
          st={st}
          cfg={{
            field: 'max_chats_setting',
            defaultField: 'max_chats_default',
            key: 'assistant_max_chats',
            id: 'assistant-max-chats',
            label: t('assistant.maxChatsLabel'),
            saveLabel: t('assistant.maxChatsSave'),
          }}
        />
        <AssistantLimitSetting
          st={st}
          cfg={{
            field: 'run_concurrency_setting',
            defaultField: 'run_concurrency_default',
            key: 'assistant_run_concurrency',
            id: 'assistant-run-concurrency',
            label: t('assistant.runConcurrencyLabel'),
            saveLabel: t('assistant.runConcurrencySave'),
          }}
        />
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.limitsHint', { min: ASSISTANT_LIMIT_MIN, max: ASSISTANT_LIMIT_MAX })}</p>
    </div>
  )
}

/** The variable the assistant container reads the optional Context7 key from. */
const CONTEXT7_KEY_VAR = 'ASSISTANT_CONTEXT7_API_KEY'

/**
 * The switch that gives new chats Context7's library docs lookups, run without
 * asking (the assistant_context7 setting). It always saves true or false,
 * never deletes the setting, so saving stops running chats on the server;
 * each picks up on its next message.
 */
function AssistantContext7Setting({ st }: { st: AssistantStatusView }): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setSetting = useSetSystemSetting()
  const [saved, setSaved] = useState(false)
  const [saveError, setSaveError] = useState<unknown>(null)
  const on = st.context7_setting === true

  // The status cache is updated up front so the switch doesn't flash back
  // while the status refetches.
  const save = (value: boolean) => {
    qc.setQueryData<AssistantStatusView>(STATUS_KEY, (old) => old && { ...old, context7_setting: value })
    setSetting.mutate(
      { key: 'assistant_context7', value },
      {
        onSuccess: () => {
          setSaveError(null)
          setSaved(true)
          setTimeout(() => setSaved(false), 2000)
        },
        onError: (err: unknown) => setSaveError(err),
        onSettled: () => qc.invalidateQueries({ queryKey: STATUS_KEY }),
      },
    )
  }

  return (
    <div className="space-y-1 pt-2">
      <div className="flex items-center gap-3">
        <Toggle enabled={on} onChange={save} disabled={setSetting.isPending} label={t('assistant.context7')} />
        <span className="min-w-0 break-words text-sm text-gray-700 dark:text-gray-300">{t('assistant.context7')}</span>
        {saved && <Check className="h-4 w-4 text-green-500" />}
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.context7Hint')}</p>
      <p className="text-xs text-gray-500 dark:text-gray-400">
        {st.context7_key_set ? t('assistant.context7KeySet') : t('assistant.context7KeyMissing', { name: CONTEXT7_KEY_VAR })}
      </p>
      {saveError != null && (
        <p className="text-xs text-red-600 dark:text-red-400" data-testid="assistant-context7-error">
          {getLocalizedError(saveError, t, 'assistant.settingSaveFailed')}
        </p>
      )}
    </div>
  )
}

/**
 * System Settings → Features: switch the AI assistant on, see its runner,
 * Claude Code login and API key, switch chats between the subscription and the
 * key, set the effort and model new chats and temp chats start with, and the
 * live chat and unattended run limits. The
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
  const notice = st ? authNotice(st) : null
  const effortDefault = (l: EffortDefaultLabel) => ('params' in l ? t(l.key, l.params) : t(l.key))
  const mainSettings: ModelSettingsConfig = {
    modelField: 'model_setting',
    effortField: 'effort_setting',
    modelKey: 'assistant_model',
    effortKey: 'assistant_effort',
    idPrefix: 'assistant',
    effortLabel: t('assistant.effortLabel'),
    modelLabel: t('assistant.modelLabel'),
    effortDefault: effortDefault(effortDefaultLabel(st?.effort)),
    modelPlaceholder: st?.model,
    hint: t('assistant.modelSettingsHint'),
  }
  const tempSettings: ModelSettingsConfig = {
    modelField: 'temp_model_setting',
    effortField: 'temp_effort_setting',
    modelKey: 'assistant_temp_model',
    effortKey: 'assistant_temp_effort',
    idPrefix: 'assistant-temp',
    heading: t('assistant.tempChat'),
    effortLabel: t('assistant.tempEffortLabel'),
    modelLabel: t('assistant.tempModelLabel'),
    effortDefault: effortDefault(effortDefaultLabel(TEMP_CHAT_DEFAULT_EFFORT)),
    modelPlaceholder: TEMP_CHAT_DEFAULT_MODEL,
    saveLabel: t('assistant.tempModelSave'),
    hint: t('assistant.tempModelSettingsHint'),
  }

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
                {st.reachable &&
                  (st.api_key_set ? <Badge color="green">{t('assistant.apiKeySet')}</Badge> : <Badge>{t('assistant.apiKeyNotSet')}</Badge>)}
                {st.version && <span className="text-xs text-gray-500 dark:text-gray-400">{t('assistant.version', { version: st.version })}</span>}
                {effective?.model && (
                  <span className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-model">
                    {t('assistant.model', { model: effective.model, effort: effective.effort })}
                  </span>
                )}
                <span className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-temp-model">
                  {t('assistant.tempModelLine', effectiveTempModelSettings(st))}
                </span>
              </div>
              {notice === 'sign_in' && (
                <code className="block select-all rounded bg-gray-100 px-2 py-1 font-mono text-xs text-gray-800 dark:bg-gray-800 dark:text-gray-200">{SIGN_IN_COMMAND}</code>
              )}
              {notice === 'key_missing' && (
                <p className="text-xs text-amber-600 dark:text-amber-400" data-testid="assistant-key-missing">
                  {t('assistant.apiKeySelectedMissing')}
                </p>
              )}
              <AssistantAuthSetting st={st} />
              <AssistantContext7Setting st={st} />
              <AssistantModelSettings st={st} cfg={mainSettings} />
              <AssistantModelSettings st={st} cfg={tempSettings} />
              <AssistantLimitSettings st={st} />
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
