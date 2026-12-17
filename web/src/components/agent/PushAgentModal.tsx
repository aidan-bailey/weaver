import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { ATTENTION, MUTED } from '@/components/ui/styles'

interface PushAgentModalProps {
  running: boolean
  /** The agent's turn is on: loom accepts a push mid-turn and would commit work in progress, so Weaver's confirm waits for the turn to end. */
  working: boolean
  onConfirm: () => void
  onClose: () => void
}

/** Confirms pushing the session's branch: loom commits what is uncommitted, then pushes to origin. */
export function PushAgentModal({ running, working, onConfirm, onClose }: PushAgentModalProps): ReactElement {
  const { t } = useTranslation()
  return (
    <Modal open onClose={onClose} title={t('agentPush.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('agentPush.body')}</p>
        {working && <p className={`rounded-md border p-3 text-sm ${ATTENTION}`}>{t('agentPush.waits')}</p>}
        {running && <p role="status" className={`text-sm ${MUTED}`}>{t('agentPush.running')}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" disabled={running || working} onClick={onConfirm}>{t('agentPush.button')}</Button>
        </div>
      </div>
    </Modal>
  )
}
