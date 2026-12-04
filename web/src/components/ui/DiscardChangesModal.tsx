import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'

/** The prompt before leaving a draft with unsaved changes (see `useDirtyGuard`). */
export function DiscardChangesModal({
  open,
  onKeep,
  onDiscard,
}: {
  open: boolean
  onKeep: () => void
  onDiscard: () => void
}) {
  const { t } = useTranslation()
  return (
    <Modal open={open} onClose={onKeep} title={t('common.discard.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('common.discard.body')}</p>
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onKeep}>
            {t('common.discard.keep')}
          </Button>
          <Button variant="danger" onClick={onDiscard}>
            {t('common.discard.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
