import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'

/** The delete confirmation: names the file, says when Claude stops seeing it and that history stays. */
export function DeleteMemoryModal({
  open,
  path,
  busy,
  error,
  onConfirm,
  onClose,
}: {
  open: boolean
  path: string
  busy: boolean
  error: string | null
  onConfirm: () => void
  onClose: () => void
}) {
  const { t } = useTranslation()
  return (
    <Modal open={open} onClose={() => !busy && onClose()} title={t('memories.delete.title', { path })}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('memories.delete.body')}</p>
        {error && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{error}</p>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" disabled={busy} onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" disabled={busy} onClick={onConfirm}>
            {t('memories.delete.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
