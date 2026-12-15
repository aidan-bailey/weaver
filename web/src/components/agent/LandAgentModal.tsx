import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { shortBase } from '@/utils/agentChanges'
import { ATTENTION, MUTED } from './styles'

interface LandAgentModalProps {
  /** The commit the diff on screen was read at; null when loom sent none, so the land can't be held to it. */
  head: string | null
  /** The uncommitted files the Changes tab listed, which don't land; null for an older loom's whole diff. */
  uncommitted: number | null
  running: boolean
  onConfirm: () => void
  onClose: () => void
}

/**
 * Confirms landing the session's branch: a fast-forward of the local base branch, held to the reviewed commit when there
 * is one. Beside the uncommitted view it names the commit the tab shows, and says that its uncommitted files don't land.
 */
export function LandAgentModal({ head, uncommitted, running, onConfirm, onClose }: LandAgentModalProps): ReactElement {
  const { t } = useTranslation()
  return (
    <Modal open onClose={onClose} title={t('agentLand.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{t('agentLand.body')}</p>
        {head ? (
          <p className="text-sm text-gray-700 dark:text-gray-300">
            {t(uncommitted === null ? 'agentLand.checked' : 'agentLand.checkedHead', { head: shortBase(head) })}
          </p>
        ) : (
          <p className={`rounded-md border p-3 text-sm ${ATTENTION}`}>{t('agentLand.unchecked')}</p>
        )}
        {uncommitted !== null && uncommitted > 0 && (
          <p className={`rounded-md border p-3 text-sm ${ATTENTION}`}>{t('agentLand.uncommitted', { count: uncommitted })}</p>
        )}
        {running && <p role="status" className={`text-sm ${MUTED}`}>{t('agentLand.running')}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>{t('common.cancel')}</Button>
          <Button type="button" disabled={running} onClick={onConfirm}>{t('agentLand.button')}</Button>
        </div>
      </div>
    </Modal>
  )
}
