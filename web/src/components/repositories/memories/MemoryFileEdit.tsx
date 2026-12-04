import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { ChangedSinceModal } from '@/components/repositories/memories/ChangedSinceModal'
import { MemoryDiffView } from '@/components/repositories/memories/MemoryDiffView'
import { MemoryEditor } from '@/components/repositories/memories/MemoryEditor'
import { useGuardedWrite } from '@/hooks/useGuardedWrite'
import { useMemoryWrite } from '@/hooks/useMemories'
import { toStoredText } from '@/utils/memoryEol'
import { isMemoryTooLarge } from '@/utils/memoryPath'
import type { MemoryVersionWithContent } from '@/utils/memoryTypes'

/**
 * Editing a live memory file: the editor, Save and Cancel. `startedVersionId` is the version the
 * edit began from; Save re-reads the file first and, when it moved on (or was deleted), asks
 * before overwriting, with a diff of the newer version against the draft to review. `onSaved`
 * gets whether a new version was made (false: the text was unchanged). The draft lives with the
 * caller, so it can ask before the page's links discard it. `draft` is LF text; `crlf` says the
 * file is stored with CRLF line breaks, which Save and the review diff restore.
 */
export function MemoryFileEdit({
  repoId,
  path,
  startedVersionId,
  draft,
  crlf,
  canWrite,
  onDraftChange,
  onSaved,
  onCancel,
}: {
  repoId: string
  path: string
  startedVersionId: string
  draft: string
  crlf: boolean
  /** False once the viewer lost write access (a 403 refetched the list): Save stays off. */
  canWrite: boolean
  onDraftChange: (text: string) => void
  onSaved: (created: boolean) => void
  onCancel: () => void
}) {
  const { t } = useTranslation()
  const { checkThenPut } = useMemoryWrite(repoId)
  const write = useGuardedWrite('memories.save.failed')
  const [review, setReview] = useState<MemoryVersionWithContent | null>(null)
  const stored = toStoredText(draft, crlf)

  const save = (force: boolean, recreate = false) =>
    void write.attempt(
      () =>
        recreate
          ? checkThenPut(path, stored, 'create', null, true)
          : checkThenPut(path, stored, 'update', startedVersionId, force),
      onSaved,
    )

  return (
    <div className="space-y-3 min-w-0">
      <MemoryEditor value={draft} onChange={onDraftChange} path={path} crlf={crlf} disabled={write.busy} />
      {write.error && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{write.error}</p>}
      <div className="flex gap-2">
        <Button size="sm" disabled={write.busy || !canWrite || isMemoryTooLarge(stored)} onClick={() => save(false)}>
          {write.busy ? t('common.saving') : t('common.save')}
        </Button>
        <Button size="sm" variant="secondary" disabled={write.busy} onClick={onCancel}>
          {t('common.cancel')}
        </Button>
      </div>

      {write.blocked && (
        <ChangedSinceModal
          open
          check={write.blocked}
          labels={
            write.blocked.kind === 'gone'
              ? { overwrite: t('memories.changed.recreate') }
              : { cancel: t('memories.review.keepEditing') }
          }
          onReview={() => {
            if (write.blocked?.kind !== 'changed') return
            setReview(write.blocked.current)
            write.setBlocked(null)
          }}
          onOverwrite={() => {
            const gone = write.blocked?.kind === 'gone'
            write.setBlocked(null)
            save(true, gone)
          }}
          onCancel={() => write.setBlocked(null)}
        />
      )}
      <Modal open={review !== null} onClose={() => setReview(null)} title={t('memories.review.title')} size="wide">
        <div className="flex-1 min-h-0 overflow-y-auto p-6 space-y-4">
          {review && <MemoryDiffView key={review.id} oldText={review.content ?? ''} newText={stored} />}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setReview(null)}>
              {t('memories.review.keepEditing')}
            </Button>
            <Button
              variant="danger"
              onClick={() => {
                setReview(null)
                save(true)
              }}
            >
              {t('memories.review.saveAnyway')}
            </Button>
          </div>
        </div>
      </Modal>
    </div>
  )
}
