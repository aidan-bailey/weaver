import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { ExpandableConfigCard } from '@/components/ui/ExpandableConfigCard'
import { Input } from '@/components/ui/Input'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { useTransientNotice } from '@/hooks/useTransientNotice'
import { useCISyncSettings, useResetCISyncSettings, useSaveCISyncSettings } from '@/hooks/useSystemSettings'
import { getLocalizedError } from '@/utils/apiError'
import { ciDraftChanged, ciFormToSettings, ciSettingsError, ciSettingsToForm, type CISyncForm } from '@/utils/ciRuns'

/** What the admin has changed and not saved; a field that is absent shows the server's value. */
type Draft = Partial<CISyncForm>

/** What the green check says: the settings were saved, or the environment's defaults apply again. */
type Notice = 'saved' | 'reset' | ''

/** System Settings → Integrations: whether GitHub CI runs are copied into Weaver, and how often. */
export function CISyncSettingsCard() {
  const { t } = useTranslation()
  const { data: settings, isError: loadFailed } = useCISyncSettings()
  const save = useSaveCISyncSettings()
  const reset = useResetCISyncSettings()
  const [draft, setDraft] = useState<Draft>({})
  const [expanded, setExpanded] = useState(false)
  const [notice, showNotice, clearNotice] = useTransientNotice<Notice>('')
  const [error, setError] = useState('')
  const [confirmingReset, setConfirmingReset] = useState(false)

  const serverForm = settings ? ciSettingsToForm(settings) : undefined
  const form: CISyncForm | undefined = serverForm && { ...serverForm, ...draft }
  const formError = form ? ciSettingsError(form) : null
  const changed = serverForm !== undefined && ciDraftChanged(draft, serverForm)
  const canSave = changed && form !== undefined && formError === null
  const busy = save.isPending || reset.isPending

  function edit(patch: Draft) {
    setDraft((prev) => ({ ...prev, ...patch }))
    clearNotice()
    setError('')
  }

  function cancel() {
    setDraft({})
    clearNotice()
    setError('')
  }

  function handleSave() {
    const toSave = form && ciFormToSettings(form, settings)
    if (!canSave || !toSave) return
    clearNotice()
    setError('')
    save.mutate(toSave, {
      onSuccess: () => {
        setDraft({})
        showNotice('saved')
      },
      onError: (err) => setError(getLocalizedError(err, t, 'ci.settings.saveError')),
    })
  }

  function handleReset() {
    setConfirmingReset(false)
    clearNotice()
    setError('')
    reset.mutate(undefined, {
      onSuccess: () => {
        setDraft({})
        showNotice('reset')
      },
      onError: (err) => setError(getLocalizedError(err, t, 'ci.settings.resetError')),
    })
  }

  function body() {
    // A failed refetch keeps the form while there is data to show.
    if (loadFailed && !form) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {t('ci.settings.loadError')}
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
            id="ci-sync-interval"
            label={t('ci.settings.interval')}
            type="text"
            inputMode="numeric"
            value={form.interval}
            disabled={busy}
            onChange={(e) => edit({ interval: e.target.value })}
            error={formError === 'interval' ? t('ci.settings.intervalRange') : undefined}
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('ci.settings.intervalHelp')}</p>
        </div>
        <div>
          <Input
            id="ci-sync-active-interval"
            label={t('ci.settings.activeInterval')}
            type="text"
            inputMode="numeric"
            value={form.activeInterval}
            disabled={busy}
            onChange={(e) => edit({ activeInterval: e.target.value })}
            error={
              formError === 'activeInterval'
                ? t('ci.settings.activeIntervalRange')
                : formError === 'activeAboveInterval'
                  ? t('ci.settings.activeAboveInterval')
                  : undefined
            }
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('ci.settings.activeIntervalHelp')}</p>
        </div>
        <div>
          <Input
            id="ci-sync-anon-interval"
            label={t('ci.settings.anonInterval')}
            type="text"
            inputMode="decimal"
            value={form.anonMinutes}
            disabled={busy}
            onChange={(e) => edit({ anonMinutes: e.target.value })}
            error={formError === 'anonInterval' ? t('ci.settings.anonIntervalRange') : undefined}
          />
          <p className="mt-1 text-xs text-gray-500 dark:text-gray-400">{t('ci.settings.anonIntervalHelp')}</p>
        </div>
      </div>
    )
  }

  return (
    <section aria-label={t('ci.settings.title')}>
      <ExpandableConfigCard
        title={t('ci.settings.title')}
        description={t('ci.settings.description')}
        enabled={form?.enabled ?? false}
        // Switching it on or off is a change to save: open the card so Save is in view.
        onToggle={(value) => {
          edit({ enabled: value })
          setExpanded(true)
        }}
        toggleDisabled={!settings || busy}
        expanded={expanded}
        onToggleExpand={() => setExpanded((prev) => !prev)}
        onSave={handleSave}
        onCancel={Object.keys(draft).length > 0 ? cancel : undefined}
        canSave={canSave}
        saving={save.isPending}
        saved={notice !== ''}
        savedMessage={notice === 'reset' ? t('ci.settings.resetDone') : t('ci.settings.saved')}
        error={error}
        extraActions={
          // Edits that are not saved would be lost: ask first. With none, the defaults apply at once.
          <Button variant="secondary" onClick={changed ? () => setConfirmingReset(true) : handleReset} disabled={!settings || busy}>
            {reset.isPending ? t('ci.settings.resetting') : t('ci.settings.reset')}
          </Button>
        }
      >
        {body()}
      </ExpandableConfigCard>
      <Modal open={confirmingReset} onClose={() => setConfirmingReset(false)} title={t('ci.settings.resetConfirmTitle')}>
        <p className="text-sm text-gray-600 dark:text-gray-300">{t('ci.settings.resetConfirmBody')}</p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setConfirmingReset(false)}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" disabled={busy} onClick={handleReset}>
            {t('ci.settings.reset')}
          </Button>
        </div>
      </Modal>
    </section>
  )
}
