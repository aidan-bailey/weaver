import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ExpandableConfigCard } from '@/components/ui/ExpandableConfigCard'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { useIssueSyncSettings, useSetIssueSyncSettings } from '@/hooks/useSystemSettings'
import { getLocalizedError } from '@/utils/apiError'
import { minutesFromSeconds, parseSyncMinutes } from '@/utils/issueSyncSettings'

/** What the admin has changed and not saved; a field that is absent shows the server's value. */
interface Draft {
  enabled?: boolean
  interval?: string
  anonInterval?: string
}

/** Whether a field's text is a different value than the server's (an invalid text always is). */
function fieldChanged(text: string | undefined, serverSeconds: number): boolean {
  if (text === undefined) return false
  const minutes = parseSyncMinutes(text)
  return minutes === null || minutes !== minutesFromSeconds(serverSeconds)
}

/** System Settings → Integrations: whether GitHub issues are copied into Weaver, and how often. */
export function IssueSyncSettingsCard() {
  const { t } = useTranslation()
  const { data: settings, isError: loadFailed } = useIssueSyncSettings()
  const save = useSetIssueSyncSettings()
  const [draft, setDraft] = useState<Draft>({})
  const [expanded, setExpanded] = useState(false)
  const [saved, setSaved] = useState(false)
  const [saveError, setSaveError] = useState('')

  const enabled = draft.enabled ?? settings?.enabled ?? false
  const intervalText = draft.interval ?? (settings ? String(minutesFromSeconds(settings.interval_seconds)) : '')
  const anonText = draft.anonInterval ?? (settings ? String(minutesFromSeconds(settings.anon_interval_seconds)) : '')
  const intervalMinutes = parseSyncMinutes(intervalText)
  const anonMinutes = parseSyncMinutes(anonText)

  const changed =
    settings !== undefined &&
    ((draft.enabled !== undefined && draft.enabled !== settings.enabled) ||
      fieldChanged(draft.interval, settings.interval_seconds) ||
      fieldChanged(draft.anonInterval, settings.anon_interval_seconds))
  const canSave = changed && intervalMinutes !== null && anonMinutes !== null

  function edit(patch: Draft) {
    setDraft((prev) => ({ ...prev, ...patch }))
    setSaved(false)
    setSaveError('')
  }

  function cancel() {
    setDraft({})
    setSaved(false)
    setSaveError('')
  }

  function handleSave() {
    if (!canSave) return
    setSaved(false)
    setSaveError('')
    save.mutate(
      { enabled, interval_seconds: intervalMinutes * 60, anon_interval_seconds: anonMinutes * 60 },
      {
        onSuccess: () => {
          setDraft({})
          setSaved(true)
        },
        onError: (err) => setSaveError(getLocalizedError(err, t, 'admin.integrations.issueSync.saveError')),
      },
    )
  }

  function body() {
    // A failed refetch keeps the form while there is data to show.
    if (loadFailed && !settings) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {t('admin.integrations.issueSync.loadError')}
        </p>
      )
    }
    if (!settings) {
      return (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )
    }
    return (
      <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
        <div>
          <Input
            label={t('admin.integrations.issueSync.interval')}
            type="text"
            inputMode="numeric"
            value={intervalText}
            disabled={save.isPending}
            onChange={(e) => edit({ interval: e.target.value })}
            error={draft.interval !== undefined && intervalMinutes === null ? t('admin.integrations.issueSync.range') : undefined}
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('admin.integrations.issueSync.intervalHelp')}</p>
        </div>
        <div>
          <Input
            label={t('admin.integrations.issueSync.anonInterval')}
            type="text"
            inputMode="numeric"
            value={anonText}
            disabled={save.isPending}
            onChange={(e) => edit({ anonInterval: e.target.value })}
            error={draft.anonInterval !== undefined && anonMinutes === null ? t('admin.integrations.issueSync.range') : undefined}
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('admin.integrations.issueSync.anonIntervalHelp')}</p>
        </div>
      </div>
    )
  }

  return (
    <section aria-label={t('admin.integrations.issueSync.title')}>
      <ExpandableConfigCard
        title={t('admin.integrations.issueSync.title')}
        description={t('admin.integrations.issueSync.description')}
        enabled={enabled}
        // Switching it on or off is a change to save: open the card so Save is in view.
        onToggle={(value) => {
          edit({ enabled: value })
          setExpanded(true)
        }}
        toggleDisabled={!settings || save.isPending}
        expanded={expanded}
        onToggleExpand={() => setExpanded((prev) => !prev)}
        onSave={handleSave}
        onCancel={Object.keys(draft).length > 0 ? cancel : undefined}
        canSave={canSave}
        saving={save.isPending}
        saved={saved}
        savedMessage={t('admin.integrations.issueSync.saved')}
        error={saveError}
      >
        {body()}
      </ExpandableConfigCard>
    </section>
  )
}
