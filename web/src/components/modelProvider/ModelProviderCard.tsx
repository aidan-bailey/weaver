import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { useDeleteModelProvider, useModelProvider, useSetModelProvider } from '@/hooks/useSystemSettings'
import type { ModelProviderConfig } from '@/api/systemSettings'
import { Input } from '@/components/ui/Input'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { getLocalizedError } from '@/utils/apiError'
import { API_KEY_MASK, afterKeyBlur, canSave, draftFrom, keyStored, toPayload } from '@/utils/modelProviderForm'
import type { ModelProviderDraft } from '@/utils/modelProviderForm'

const SAVED_MESSAGE_MS = 2000

export function ModelProviderCard() {
  const { t } = useTranslation()
  const { data: saved, isLoading, error: loadError } = useModelProvider()

  return (
    <div
      data-testid="model-provider-card"
      className="rounded-lg border border-gray-200 dark:border-gray-700 p-6"
    >
      <h3 className="text-base font-semibold text-gray-900 dark:text-gray-100">
        {t('admin.integrations.modelProvider.title')}
      </h3>
      <p className="mt-1 mb-4 text-sm text-gray-500 dark:text-gray-400">
        {t('admin.integrations.modelProvider.description')}
      </p>
      {isLoading && <Spinner />}
      {!isLoading && !saved && (
        <p className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(loadError, t, 'admin.integrations.modelProvider.loadError')}
        </p>
      )}
      {saved && <ModelProviderForm saved={saved} />}
    </div>
  )
}

function ModelProviderForm({ saved }: { saved: ModelProviderConfig }) {
  const { t } = useTranslation()
  const setMutation = useSetModelProvider()
  const deleteMutation = useDeleteModelProvider()

  // null means "follow the server": the draft is rebuilt from the refetched
  // config after a save or a remove, so no effect has to copy it over.
  const [edited, setEdited] = useState<ModelProviderDraft | null>(null)
  const [justSaved, setJustSaved] = useState(false)
  const [error, setError] = useState('')
  const [confirmingRemove, setConfirmingRemove] = useState(false)

  const draft = edited ?? draftFrom(saved)
  const stored = keyStored(saved)

  useEffect(() => {
    if (!justSaved) return
    const timer = setTimeout(() => setJustSaved(false), SAVED_MESSAGE_MS)
    return () => clearTimeout(timer)
  }, [justSaved])

  const update = (patch: Partial<ModelProviderDraft>) => {
    setEdited({ ...draft, ...patch })
    setJustSaved(false)
    setError('')
  }

  const handleSave = async () => {
    setError('')
    try {
      await setMutation.mutateAsync(toPayload(draft, saved))
      setEdited(null)
      setJustSaved(true)
    } catch (err) {
      setError(getLocalizedError(err, t, 'admin.integrations.modelProvider.saveError'))
    }
  }

  const handleRemove = async () => {
    setError('')
    setJustSaved(false)
    try {
      await deleteMutation.mutateAsync()
      setEdited(null)
    } catch (err) {
      setError(getLocalizedError(err, t, 'admin.integrations.modelProvider.removeError'))
    } finally {
      setConfirmingRemove(false)
    }
  }

  const statusKey = saved.key_unreadable
    ? 'statusUnreadable'
    : stored
      ? 'statusSaved'
      : 'statusNone'

  // While a key is stored and untouched the field shows the mask; a focus
  // empties it and a blur that leaves it blank shows the mask again, as the
  // SMTP password field does.
  const showMask = stored && !draft.keyTouched

  return (
    <div className="space-y-4">
      <p
        data-testid="model-provider-key-status"
        className={`text-sm ${saved.key_unreadable ? 'text-amber-700 dark:text-amber-400' : 'text-gray-600 dark:text-gray-300'}`}
      >
        {t(`admin.integrations.modelProvider.${statusKey}`)}
      </p>

      <Input
        id="model-provider-model"
        data-testid="model-provider-model"
        label={t('admin.integrations.modelProvider.model')}
        value={draft.model}
        autoCapitalize="none"
        autoCorrect="off"
        spellCheck={false}
        onChange={(e) => update({ model: e.target.value })}
      />

      <Input
        id="model-provider-key"
        data-testid="model-provider-key"
        label={t('admin.integrations.modelProvider.apiKey')}
        type="password"
        autoComplete="off"
        value={showMask ? API_KEY_MASK : draft.apiKey}
        placeholder={showMask ? undefined : t('admin.integrations.modelProvider.apiKeyPlaceholder')}
        onChange={(e) => update({ apiKey: e.target.value, keyTouched: true })}
        onFocus={() => {
          if (showMask) update({ apiKey: '', keyTouched: true })
        }}
        onBlur={() => {
          // Only the field's display changes: the save's outcome and any error stay shown.
          const next = afterKeyBlur(draft, saved)
          if (next !== draft) setEdited(next)
        }}
      />

      <div>
        <Input
          id="model-provider-base-url"
          data-testid="model-provider-base-url"
          label={t('admin.integrations.modelProvider.baseUrl')}
          value={draft.baseUrl}
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
          aria-describedby="model-provider-base-url-hint"
          onChange={(e) => update({ baseUrl: e.target.value })}
        />
        <p id="model-provider-base-url-hint" className="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {t('admin.integrations.modelProvider.baseUrlHint')}
        </p>
      </div>

      {error && (
        <p data-testid="model-provider-error" className="text-sm text-red-600 dark:text-red-400">
          {error}
        </p>
      )}

      <div className="flex items-center gap-3">
        <Button
          data-testid="model-provider-save"
          onClick={handleSave}
          disabled={!canSave(draft, saved) || setMutation.isPending}
        >
          {t('common.save')}
        </Button>
        {justSaved && (
          <span className="inline-flex items-center gap-1 text-sm text-green-600 dark:text-green-400">
            <Check className="h-4 w-4" />
            {t('admin.integrations.modelProvider.saved')}
          </span>
        )}
        {(stored || saved.key_unreadable) && (
          <Button
            variant="danger"
            data-testid="model-provider-remove"
            className="ms-auto"
            onClick={() => setConfirmingRemove(true)}
          >
            {t('admin.integrations.modelProvider.remove')}
          </Button>
        )}
      </div>

      <Modal
        open={confirmingRemove}
        onClose={() => setConfirmingRemove(false)}
        title={t('admin.integrations.modelProvider.removeTitle')}
      >
        <p className="text-sm text-gray-600 dark:text-gray-300">
          {t('admin.integrations.modelProvider.removeBody')}
        </p>
        <div className="mt-4 flex justify-end gap-2">
          <Button variant="secondary" onClick={() => setConfirmingRemove(false)}>
            {t('common.cancel')}
          </Button>
          <Button
            variant="danger"
            data-testid="model-provider-remove-confirm"
            disabled={deleteMutation.isPending}
            onClick={handleRemove}
          >
            {t('admin.integrations.modelProvider.remove')}
          </Button>
        </div>
      </Modal>
    </div>
  )
}
