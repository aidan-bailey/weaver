import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Modal } from '@/components/ui/Modal'
import { Button } from '@/components/ui/Button'
import { useCloseAgentSession } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'
import { ERROR_TEXT } from '@/components/ui/styles'
import { SkipWrapUpOption } from './SkipWrapUpOption'

interface CloseAgentModalProps {
  projectKey: string
  itemNumber: number
  namespace?: string
  onClose: () => void
}

/**
 * Confirms closing the item's agent session: pause, copy the chats, delete the loom session. `namespace` is what
 * a request passes (paneNamespace of the item's slug): undefined for the active namespace's item.
 */
export function CloseAgentModal({ projectKey, itemNumber, namespace, onClose }: CloseAgentModalProps): ReactElement {
  const { t } = useTranslation()
  const [error, setError] = useState('')
  const [skipWrapUp, setSkipWrapUp] = useState(false)
  const close = useCloseAgentSession(projectKey, itemNumber, namespace)

  // mutateAsync, not mutate's callbacks: the refetch that follows turns the session to closing and can unmount the
  // button that opened this dialog, and a mutate-level callback does not fire for an unmounted caller.
  async function confirm() {
    setError('')
    try {
      await close.mutateAsync({ skipWrapUp })
      onClose()
    } catch (err) {
      setError(getLocalizedError(err, t, 'agent.close.requestFailed'))
    }
  }

  return (
    <Modal open onClose={onClose} title={t('agent.close.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('agent.close.body')}</p>
        <SkipWrapUpOption checked={skipWrapUp} onChange={setSkipWrapUp} disabled={close.isPending} />
        {error && <p className={`text-sm ${ERROR_TEXT}`}>{error}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" variant="danger" disabled={close.isPending} onClick={() => void confirm()}>{t('agent.close.confirm')}</Button>
        </div>
      </div>
    </Modal>
  )
}
