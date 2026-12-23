import { useId, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useQueryClient } from '@tanstack/react-query'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Toggle } from '@/components/ui/Toggle'
import type { ItemChecksStatus } from '@/api/itemChecks'
import { itemChecksStatusKey, useItemChecksStatus, useRecheckAllItems } from '@/hooks/useItemChecks'
import { useModelProvider, usePublicSettings, useSetSystemSetting } from '@/hooks/useSystemSettings'
import { getLocalizedError } from '@/utils/apiError'
import { clipPausedMessage, itemChecksBlocker, pausedReasonKey } from '@/utils/itemChecks'
import { keyStored } from '@/utils/modelProviderForm'

const SETTING_KEY = 'feature_item_checks'

/**
 * Item checks on System Settings → Features: the switch (with the prerequisites
 * it needs and the disclosure of what it sends), the number of items waiting,
 * the paused state and Check all again.
 */
export function ItemChecksCard() {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const id = useId()
  const { data: publicSettings } = usePublicSettings()
  const provider = useModelProvider()
  const setSetting = useSetSystemSetting()
  const recheck = useRecheckAllItems()

  const [confirming, setConfirming] = useState(false)
  const [toggleError, setToggleError] = useState<unknown>(null)
  // The cached status a successful recheck left: the done line shows while the
  // status is still that object (a refetch that changes nothing keeps its
  // identity), and clears when the status next changes.
  const [rechecked, setRechecked] = useState<ItemChecksStatus | null>(null)
  const [recheckError, setRecheckError] = useState<unknown>(null)

  const settings = publicSettings ?? {}
  const on = settings[SETTING_KEY] === true
  const semanticSearchOn = settings.feature_semantic_search === true
  const providerLoading = provider.isLoading
  const keySaved = provider.data !== undefined && keyStored(provider.data)
  // A switch that is on is never blocked: it can always be turned off.
  const blocker = on || providerLoading ? null : itemChecksBlocker(semanticSearchOn, keySaved)
  const switchDisabled = !on && (providerLoading || blocker !== null)

  const status = useItemChecksStatus(on)
  const statusData = status.data
  const recheckDone = on && rechecked !== null && statusData === rechecked

  const save = async (value: boolean) => {
    setToggleError(null)
    try {
      await setSetting.mutateAsync({ key: SETTING_KEY, value })
      // Close before the refetch: the confirm button is enabled again once the save settles, and a
      // second click during the refetch would send the save twice.
      setConfirming(false)
      await qc.invalidateQueries({ queryKey: itemChecksStatusKey })
    } catch (err) {
      setToggleError(err)
    } finally {
      setConfirming(false)
    }
  }

  const handleSwitch = (value: boolean) => {
    if (value) {
      setToggleError(null)
      setConfirming(true)
      return
    }
    setRechecked(null)
    setRecheckError(null)
    void save(false)
  }

  const handleRecheck = async () => {
    setRecheckError(null)
    setRechecked(null)
    try {
      await recheck.mutateAsync()
      // Read the cached object, not the response: the cache keeps the previous
      // object when the new data equals it.
      setRechecked(qc.getQueryData<ItemChecksStatus>(itemChecksStatusKey) ?? null)
    } catch (err) {
      setRecheckError(err)
    }
  }

  const blockerId = `${id}-blocker`
  const blockerKey = blocker === 'semantic_search'
    ? 'admin.features.itemChecks.needsSemanticSearch'
    : 'admin.features.itemChecks.needsModelKey'
  const paused = statusData?.paused ?? null
  const pausedMessage = paused ? clipPausedMessage(paused.message) : ''

  return (
    <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-6" data-testid="item-checks-card">
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0 break-words">
          <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100">
            {t('admin.features.itemChecks.title')}
          </h3>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {t('admin.features.itemChecks.description')}
          </p>
          <p
            className="mt-2 text-xs text-gray-500 dark:text-gray-400"
            data-testid="item-checks-sends"
          >
            {t('admin.features.itemChecks.sends')}
          </p>
          {blocker && (
            <p
              id={blockerId}
              className="mt-2 text-xs text-amber-600 dark:text-amber-400"
              data-testid="item-checks-blocker"
            >
              {t(blockerKey)}
            </p>
          )}
        </div>
        <Toggle
          enabled={on}
          onChange={handleSwitch}
          disabled={switchDisabled}
          label={t('admin.features.itemChecks.title')}
          describedBy={blocker ? blockerId : undefined}
        />
      </div>

      {toggleError !== null && (
        <p className="mt-3 text-xs text-red-600 dark:text-red-400" role="alert" data-testid="item-checks-error">
          {getLocalizedError(toggleError, t, 'admin.features.itemChecks.toggleError')}
        </p>
      )}

      {on && (
        <div className="mt-4 space-y-2 border-t border-gray-200 dark:border-gray-700 pt-4">
          {status.isError && statusData === undefined ? (
            <p className="text-sm text-red-600 dark:text-red-400" data-testid="item-checks-status-error">
              {t('admin.features.itemChecks.statusError')}
            </p>
          ) : statusData !== undefined ? (
            <p className="text-sm text-gray-700 dark:text-gray-300" data-testid="item-checks-waiting">
              {statusData.waiting > 0
                ? t('admin.features.itemChecks.waiting', { count: statusData.waiting })
                : t('admin.features.itemChecks.upToDate')}
            </p>
          ) : null}

          {paused && (
            <p className="text-sm text-amber-600 dark:text-amber-400" data-testid="item-checks-paused">
              {t(pausedReasonKey(paused.reason))}
              {pausedMessage !== '' && <> {pausedMessage}</>}
            </p>
          )}

          <div className="flex flex-wrap items-center gap-3">
            <Button
              variant="secondary"
              size="sm"
              onClick={handleRecheck}
              disabled={recheck.isPending}
              data-testid="item-checks-recheck"
            >
              {t('admin.features.itemChecks.recheck')}
            </Button>
            {recheckDone && (
              <span className="text-xs text-green-600 dark:text-green-400" data-testid="item-checks-recheck-done">
                {t('admin.features.itemChecks.recheckDone')}
              </span>
            )}
            {recheckError !== null && (
              <span className="text-xs text-red-600 dark:text-red-400" role="alert" data-testid="item-checks-recheck-error">
                {getLocalizedError(recheckError, t, 'admin.features.itemChecks.recheckError')}
              </span>
            )}
          </div>
        </div>
      )}

      <Modal
        open={confirming}
        onClose={() => setConfirming(false)}
        title={t('admin.features.itemChecks.confirmTitle')}
      >
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">
            {t('admin.features.itemChecks.sends')}
          </p>
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setConfirming(false)}>
              {t('common.cancel')}
            </Button>
            <Button
              onClick={() => void save(true)}
              disabled={setSetting.isPending}
              data-testid="item-checks-confirm"
            >
              {t('admin.features.itemChecks.confirm')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
