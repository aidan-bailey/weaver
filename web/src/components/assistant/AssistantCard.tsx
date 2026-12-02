import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Badge } from '@/components/ui/Badge'
import { Spinner } from '@/components/ui/Spinner'
import { Toggle } from '@/components/ui/Toggle'
import { useAssistantStatus } from '@/hooks/useAssistant'
import { useSetSystemSetting } from '@/hooks/useSystemSettings'
import { getLocalizedError } from '@/utils/apiError'

const SIGN_IN_COMMAND = 'docker compose exec assistant claude auth login'

/**
 * System Settings → Features: switch the AI assistant on and see its runner
 * and Claude Code login. The toggle stays disabled until ASSISTANT_URL is set,
 * like Semantic Search without Ollama.
 */
export function AssistantCard(): ReactElement {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { data: st, isLoading, error } = useAssistantStatus(true)
  const setSetting = useSetSystemSetting()

  const setEnabled = (on: boolean) =>
    setSetting.mutate(
      { key: 'assistant_enabled', value: on },
      { onSettled: () => qc.invalidateQueries({ queryKey: ['assistant', 'status'] }) },
    )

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
                {st.model && (
                  <span className="text-xs text-gray-500 dark:text-gray-400" data-testid="assistant-model">
                    {t('assistant.model', { model: st.model, effort: st.effort ?? '' })}
                  </span>
                )}
              </div>
              {st.reachable && !st.signed_in && (
                <code className="block select-all rounded bg-gray-100 px-2 py-1 font-mono text-xs text-gray-800 dark:bg-gray-800 dark:text-gray-200">{SIGN_IN_COMMAND}</code>
              )}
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
