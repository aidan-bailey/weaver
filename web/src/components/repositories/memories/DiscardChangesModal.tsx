import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'

/** The prompt before leaving a memory draft with unsaved changes. */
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
    <Modal open={open} onClose={onKeep} title={t('memories.discard.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('memories.discard.body')}</p>
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onKeep}>
            {t('memories.discard.keep')}
          </Button>
          <Button variant="danger" onClick={onDiscard}>
            {t('memories.discard.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
