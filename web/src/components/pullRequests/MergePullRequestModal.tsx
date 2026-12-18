import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { PullRequestDetail } from '@/api/pullRequests'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { MUTED } from '@/components/ui/styles'
import { mergeCloseChoice, mergeCloseTicked, pullRef, shortHash } from '@/utils/pullRequests'

interface MergePullRequestModalProps {
  pr: PullRequestDetail
  /** The page can close the session (it has the session's item); without it the dialog offers no tick. */
  canClose: boolean
  /** The commit this dialog asks to land: the page's head when Merge was pressed, not a later refetch's. */
  head: string
  /** The merge is running; Merge is disabled, Cancel and Escape still dismiss the dialog and the merge carries on. */
  pending: boolean
  /** `closeAfter` is the tick as it stood at confirm (false when the dialog offered none): the page never reads it back. */
  onConfirm: (closeAfter: boolean) => void
  onClose: () => void
}

/**
 * Confirms a merge: what lands (the head the page shows) and that GitHub merges it into the base. A live session gets a
 * tick to close it after the merge, on unless the session has commits this merge does not land.
 */
export function MergePullRequestModal({ pr, head, canClose, pending, onConfirm, onClose }: MergePullRequestModalProps) {
  const { t } = useTranslation()
  const choice = mergeCloseChoice(pr, head, canClose)
  // The tick follows the default (which a refetch can turn off when the session turns out to be ahead) until the
  // user touches it; then it keeps their pick.
  const [touched, setTouched] = useState(false)
  const [picked, setPicked] = useState(false)
  const ticked = mergeCloseTicked(choice, touched, picked)
  return (
    <Modal open onClose={onClose} title={t('pullRequests.merge.title', { ref: pullRef(pr) })}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">
          {t('pullRequests.merge.body', { base: pr.base_branch, commit: shortHash(head) })}
        </p>
        {choice.offered && (
          <div className="space-y-1">
            <label className="flex cursor-pointer select-none items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
              <input
                type="checkbox"
                data-testid="merge-close-session"
                checked={ticked}
                onChange={(e) => {
                  setTouched(true)
                  setPicked(e.target.checked)
                }}
                className="rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
              />
              {t('pullRequests.merge.closeSession')}
            </label>
            {choice.ahead && <p className={`text-xs ${MUTED}`}>{t('pullRequests.merge.closeSessionAhead')}</p>}
          </div>
        )}
        {pending && <p className={`text-sm ${MUTED}`}>{t('pullRequests.merge.running')}</p>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="button" onClick={() => onConfirm(ticked)} disabled={pending}>
            {t('pullRequests.merge.confirm')}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
