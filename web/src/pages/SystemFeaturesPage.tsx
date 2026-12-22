import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { FlaskConical } from 'lucide-react'
import { useModelProvider, usePublicSettings, useSetSystemSetting } from '@/hooks/useSystemSettings'
import { Toggle } from '@/components/ui/Toggle'
import { Spinner } from '@/components/ui/Spinner'
import { AssistantCard } from '@/components/assistant/AssistantCard'
import { ItemChecksCard } from '@/components/itemChecks/ItemChecksCard'
import { getLocalizedError } from '@/utils/apiError'
import { providerReady, toggleFailures, type ToggleFailures } from '@/utils/systemFeatures'

export function SystemFeaturesPage() {
  const { t } = useTranslation()
  const { data: publicSettings, isLoading } = usePublicSettings()
  const setSetting = useSetSystemSetting()
  const { data: modelProvider } = useModelProvider()
  // Each switch whose save the API refused and why: it stays until that switch is toggled again,
  // so every card that snapped back says what happened.
  const [failures, setFailures] = useState<ToggleFailures>({})

  if (isLoading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner />
      </div>
    )
  }

  const settings = publicSettings ?? {}

  const statsTimelineEnabled = settings.feature_stats_timeline !== undefined
    ? settings.feature_stats_timeline === true
    : true // default: enabled

  const semanticSearchEnabled = settings.feature_semantic_search === true
  const ollamaAvailable = settings.ollama_available as boolean | undefined

  // The judge needs a saved, readable model provider key; without one the switch can only be turned off.
  const assistantWaitingEnabled = settings.feature_assistant_waiting === true
  const assistantProviderReady = providerReady(modelProvider)

  const namespacesEnabled = settings.namespaces_enabled === true
  const hasCustomNamespaces = (settings.custom_namespace_count as number | undefined) ?? 0

  const handleToggle = async (key: string, value: boolean) => {
    setFailures((f) => toggleFailures(f, { kind: 'toggled', key }))
    try {
      await setSetting.mutateAsync({ key, value })
    } catch (error) {
      setFailures((f) => toggleFailures(f, { kind: 'refused', key, error }))
    }
  }

  const toggleError = (key: string) =>
    Object.hasOwn(failures, key) && (
      <p className="mt-3 text-xs text-red-600 dark:text-red-400" role="alert" data-testid={`feature-error-${key}`}>
        {getLocalizedError(failures[key], t, 'admin.features.toggleError')}
      </p>
    )

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">
          {t('admin.features.title')}
        </h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {t('admin.features.description')}
        </p>
      </div>

      {/* Activity Graph */}
      <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-6">
        <div className="flex items-center justify-between gap-4">
          <div className="min-w-0 break-words">
            <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100">
              {t('admin.features.statsTimeline.title')}
            </h3>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {t('admin.features.statsTimeline.description')}
            </p>
          </div>
          <Toggle
            enabled={statsTimelineEnabled}
            onChange={(val) => handleToggle('feature_stats_timeline', val)}
            label={t('admin.features.statsTimeline.title')}
          />
        </div>
        {toggleError('feature_stats_timeline')}
      </div>

      {/* Semantic Search */}
      <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-6">
        <div className="flex items-center justify-between gap-4">
          <div>
            <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100 flex flex-wrap items-center gap-x-2 gap-y-1">
              {t('admin.features.semanticSearch.title')}
              <span className="inline-flex items-center gap-1 rounded-full px-2 py-0.5 text-[10px] font-medium bg-gray-100 text-gray-500 dark:bg-gray-700/50 dark:text-gray-400">
                <FlaskConical className="h-3 w-3" />
                {t('common.experimental')}
              </span>
            </h3>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {t('admin.features.semanticSearch.description')}
            </p>
            {ollamaAvailable !== undefined && (
              <p className={`mt-2 text-xs ${ollamaAvailable ? 'text-green-600 dark:text-green-400' : 'text-amber-600 dark:text-amber-400'}`}>
                {ollamaAvailable
                  ? t('admin.features.semanticSearch.ollamaAvailable')
                  : t('admin.features.semanticSearch.ollamaUnavailable')}
              </p>
            )}
          </div>
          <Toggle
            enabled={semanticSearchEnabled}
            onChange={(val) => handleToggle('feature_semantic_search', val)}
            disabled={!ollamaAvailable}
            label={t('admin.features.semanticSearch.title')}
          />
        </div>
        {toggleError('feature_semantic_search')}
      </div>

      {/* Item checks: below Semantic Search, which it needs; feature specs find the first two switches by position */}
      <ItemChecksCard />

      {/* Agent chats waiting on you */}
      <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-6" data-testid="assistant-waiting-card">
        <div className="flex items-center justify-between gap-4">
          <div>
            <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100">
              {t('admin.features.assistantWaiting.title')}
            </h3>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {t('admin.features.assistantWaiting.description')}
            </p>
            {!assistantProviderReady && (
              <p className="mt-2 text-xs text-amber-600 dark:text-amber-400">
                <Link to="/admin/integrations" className="underline hover:no-underline">
                  {t('admin.features.assistantWaiting.needsProvider')}
                </Link>
              </p>
            )}
          </div>
          <Toggle
            enabled={assistantWaitingEnabled}
            onChange={(val) => handleToggle('feature_assistant_waiting', val)}
            disabled={!assistantProviderReady && !assistantWaitingEnabled}
            label={t('admin.features.assistantWaiting.title')}
          />
        </div>
        {toggleError('feature_assistant_waiting')}
      </div>

      {/* Namespaces */}
      <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-6">
        <div className="flex items-center justify-between gap-4">
          <div>
            <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100">
              {t('admin.features.namespaces.title')}
            </h3>
            <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
              {t('admin.features.namespaces.description')}
            </p>
            {hasCustomNamespaces > 0 && namespacesEnabled && (
              <p className="mt-2 text-xs text-amber-600 dark:text-amber-400">
                {t('admin.features.namespaces.cannotDisable', { count: hasCustomNamespaces })}
              </p>
            )}
          </div>
          <Toggle
            enabled={namespacesEnabled}
            onChange={(val) => handleToggle('namespaces_enabled', val)}
            disabled={!namespacesEnabled ? false : hasCustomNamespaces > 0}
            label={t('admin.features.namespaces.title')}
          />
        </div>
        {toggleError('namespaces_enabled')}
      </div>

      {/* AI assistant: last, because feature specs find the switches above by position */}
      <AssistantCard />
    </div>
  )
}
