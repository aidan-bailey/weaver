import { useTranslation } from 'react-i18next'
import type { PullRequestDetail } from '@/api/pullRequests'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { MUTED } from '@/components/agent/styles'
import { pullRef, shortHash } from '@/utils/pullRequests'

interface MergePullRequestModalProps {
  pr: PullRequestDetail
  /** The commit this dialog asks to land: the page's head when Merge was pressed, not a later refetch's. */
  head: string
  /** The merge is running; Merge is disabled, Cancel and Escape still dismiss the dialog and the merge carries on. */
  pending: boolean
  onConfirm: () => void
  onClose: () => void
}

/** Confirms a merge: what lands (the head the page shows), where, and that nothing is pushed. */
export function MergePullRequestModal({ pr, head, pending, onConfirm, onClose }: MergePullRequestModalProps) {
  const { t } = useTranslation()
  return (
    <Modal open onClose={onClose} title={t('pullRequests.merge.title', { ref: pullRef(pr) })}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">
          {t('pullRequests.merge.body', { base: pr.base_branch, commit: shortHash(head) })}
        </p>
        {pending && <p className={`text-sm ${MUTED}`}>{t('pullRequests.merge.running')}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="button" onClick={onConfirm} disabled={pending}>
            {t('pullRequests.merge.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
