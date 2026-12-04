import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { formatRelativeTime } from '@/utils/duration'
import { actorName } from '@/utils/memoryActor'
import type { WriteCheck } from '@/utils/memoryWriteCheck'

/**
 * The "changed in the meantime" prompt every guarded memory write shares. `check` is the
 * blocked outcome of a write: `changed` (someone saved a newer version), `gone` (the file was
 * deleted) or `exists` (a file to create is already there). It names who changed the file and
 * when, from `check.current`. Overwrite writes anyway; Cancel closes. For `exists` the Cancel
 * button reads "Open file": the caller shows the existing file in `onCancel`. Escape and a click
 * on the backdrop call `onDismiss` (default `onCancel`), so a caller whose Cancel does more than
 * close can make them just close. `onReview`, when given, adds "Review changes" for a `changed` file. `labels` overrides the Cancel and Overwrite
 * button text. `action` is 'delete' when the blocked write
 * was a delete: the text and the button then say the file is deleted anyway. An `ok` check
 * renders nothing.
 */
export function ChangedSinceModal({
  open,
  check,
  onOverwrite,
  onCancel,
  onDismiss,
  onReview,
  action = 'save',
  labels,
}: {
  open: boolean
  check: WriteCheck
  onOverwrite: () => void
  onCancel: () => void
  onDismiss?: () => void
  onReview?: () => void
  action?: 'save' | 'delete'
  labels?: { cancel?: string; overwrite?: string }
}) {
  const { t } = useTranslation()
  if (check.kind === 'ok') return null

  const current = check.kind === 'gone' ? null : check.current
  const body =
    check.kind === 'gone'
      ? t('memories.changed.gone')
      : t(
          check.kind === 'changed'
            ? action === 'delete'
              ? 'memories.changed.changedDelete'
              : 'memories.changed.changed'
            : 'memories.changed.exists',
          {
            who: actorName(check.current, t),
            version: check.current.version,
            when: formatRelativeTime(check.current.created_at),
          },
        )

  return (
    <Modal open={open} onClose={onDismiss ?? onCancel} title={t('memories.changed.title')}>
      <div className="space-y-4">
        <p className="text-sm text-gray-700 dark:text-gray-300">{body}</p>
        {current && (
          <p className="text-xs text-gray-500 dark:text-gray-400">{new Date(current.created_at).toLocaleString()}</p>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="secondary" onClick={onCancel}>
            {labels?.cancel ?? (check.kind === 'exists' ? t('memories.changed.openFile') : t('common.cancel'))}
          </Button>
          {onReview && check.kind === 'changed' && (
            <Button variant="secondary" onClick={onReview}>
              {t('memories.changed.review')}
            </Button>
          )}
          <Button variant="danger" onClick={onOverwrite}>
            {labels?.overwrite ??
              (action === 'delete' ? t('memories.changed.deleteAnyway') : t('memories.changed.overwrite'))}
          </Button>
        </div>
      </div>
    </Modal>
  )
}
