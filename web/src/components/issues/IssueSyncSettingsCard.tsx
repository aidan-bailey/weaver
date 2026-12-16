import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { ExpandableConfigCard } from '@/components/ui/ExpandableConfigCard'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { useTransientNotice } from '@/hooks/useTransientNotice'
import { useIssueSyncSettings, useSetIssueSyncSettings } from '@/hooks/useSystemSettings'
import { getLocalizedError } from '@/utils/apiError'
import { issueFormToSettings, issueSettingsError, issueSettingsToForm, type IssueSyncForm } from '@/utils/issueSyncSettings'

/** What the admin has changed and not saved; a field that is absent shows the server's value. */
type Draft = Partial<IssueSyncForm>

/** System Settings → Integrations: whether GitHub issues are copied into Weaver, and how often. */
export function IssueSyncSettingsCard() {
  const { t } = useTranslation()
  const { data: settings, isError: loadFailed } = useIssueSyncSettings()
  const save = useSetIssueSyncSettings()
  const [draft, setDraft] = useState<Draft>({})
  const [expanded, setExpanded] = useState(false)
  const [saved, showSaved, clearSaved] = useTransientNotice(false)
  const [saveError, setSaveError] = useState('')

  const serverForm = settings ? issueSettingsToForm(settings) : undefined
  const form: IssueSyncForm | undefined = serverForm && { ...serverForm, ...draft }
  const formError = form ? issueSettingsError(form) : null
  // The settings the form would send, against the stored ones: a field that still shows the stored value sends it as stored.
  const toSave = form && settings ? issueFormToSettings(form, settings) : null
  const canSave =
    settings !== undefined &&
    toSave !== null &&
    (toSave.enabled !== settings.enabled ||
      toSave.interval_seconds !== settings.interval_seconds ||
      toSave.anon_interval_seconds !== settings.anon_interval_seconds)

  function edit(patch: Draft) {
    setDraft((prev) => ({ ...prev, ...patch }))
    clearSaved()
    setSaveError('')
  }

  function cancel() {
    setDraft({})
    clearSaved()
    setSaveError('')
  }

  function handleSave() {
    if (!canSave) return
    clearSaved()
    setSaveError('')
    save.mutate(toSave, {
      onSuccess: () => {
        setDraft({})
        showSaved(true)
      },
      onError: (err) => setSaveError(getLocalizedError(err, t, 'admin.integrations.issueSync.saveError')),
    })
  }

  function body() {
    // A failed refetch keeps the form while there is data to show.
    if (loadFailed && !form) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {t('admin.integrations.issueSync.loadError')}
        </p>
      )
    }
    if (!form) {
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
            inputMode="decimal"
            value={form.interval}
            disabled={save.isPending}
            onChange={(e) => edit({ interval: e.target.value })}
            error={formError === 'interval' ? t('admin.integrations.issueSync.range') : undefined}
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('admin.integrations.issueSync.intervalHelp')}</p>
        </div>
        <div>
          <Input
            label={t('admin.integrations.issueSync.anonInterval')}
            type="text"
            inputMode="decimal"
            value={form.anonInterval}
            disabled={save.isPending}
            onChange={(e) => edit({ anonInterval: e.target.value })}
            error={formError === 'anonInterval' ? t('admin.integrations.issueSync.range') : undefined}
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
        enabled={form?.enabled ?? false}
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
