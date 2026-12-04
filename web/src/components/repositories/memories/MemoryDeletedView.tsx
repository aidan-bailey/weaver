import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { ChangedSinceModal } from '@/components/repositories/memories/ChangedSinceModal'
import { MemoryContentView } from '@/components/repositories/memories/MemoryContentView'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { memoryKeys, useMemoryVersion, useMemoryVersions, useMemoryWrite } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import { actorName } from '@/utils/memoryActor'
import { lastLiveVersion } from '@/utils/memoryHistory'
import type { MemoryDeletedFile } from '@/utils/memoryTypes'
import type { WriteCheck } from '@/utils/memoryWriteCheck'

/**
 * The Content tab of a deleted file: a banner saying who deleted it and when (from the
 * tombstone, the first history row), over the last live version's content, read-only. A writer
 * can restore the file, which writes that content back as a new file. `onRestored` runs after
 * it did; the page then shows the live file.
 */
export function MemoryDeletedView({
  repoId,
  file,
  canWrite,
  onRestored,
}: {
  repoId: string
  file: MemoryDeletedFile
  canWrite: boolean
  onRestored: () => void
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { checkThenPut } = useMemoryWrite(repoId)
  const history = useMemoryVersions(repoId, file.path, true)
  const versions = history.data?.pages.flatMap((p) => p.versions) ?? []
  const tombstone = versions[0]?.deleted ? versions[0] : null
  const lastLive = lastLiveVersion(versions)
  const live = useMemoryVersion(repoId, lastLive?.id ?? null)
  const content = live.data?.content ?? null

  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [blocked, setBlocked] = useState<WriteCheck | null>(null)

  async function restore(force: boolean) {
    if (content === null) return
    setBusy(true)
    setError(null)
    try {
      // The path is free (that is what a deleted file is), so the write expects to create it.
      const result = await checkThenPut(file.path, content, 'create', null, force)
      if (result.kind === 'blocked') {
        setBlocked(result.check)
        return
      }
      setBlocked(null)
      onRestored()
    } catch (err) {
      setError(getLocalizedError(err, t, 'memories.restore.failed'))
    } finally {
      setBusy(false)
    }
  }

  let body
  if (history.error && versions.length === 0) {
    body = (
      <div role="alert" className="space-y-2 text-sm text-red-700 dark:text-red-400">
        <p>{getLocalizedError(history.error, t, 'memories.historyList.loadFailed')}</p>
        <Button size="sm" variant="secondary" onClick={() => void history.refetch()}>
          {t('repositories.code.retry')}
        </Button>
      </div>
    )
  } else if (history.isPending || (lastLive && live.isPending && !live.error)) {
    body = (
      <div className="flex items-center justify-center py-6">
        <Spinner />
      </div>
    )
  } else if (live.error) {
    body = (
      <div role="alert" className="space-y-2 text-sm text-red-700 dark:text-red-400">
        <p>{getLocalizedError(live.error, t, 'memories.version.loadFailed')}</p>
        <Button size="sm" variant="secondary" onClick={() => void live.refetch()}>
          {t('repositories.code.retry')}
        </Button>
      </div>
    )
  } else if (content === null) {
    body = <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.deletedView.noContent')}</p>
  } else {
    body = <MemoryContentView key={lastLive?.id} content={content} path={file.path} />
  }

  return (
    <div className="space-y-4 min-w-0">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-2 rounded-lg border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/20 p-3 text-sm text-red-800 dark:text-red-300">
        <span>
          {tombstone ? t('memories.deletedBy', { who: actorName(tombstone, t) }) : t('memories.deletedAt')}
        </span>
        <MemoryTime iso={tombstone?.created_at ?? file.deleted_at} />
        {canWrite && (
          <Button size="sm" variant="secondary" className="ml-auto" disabled={busy || content === null} onClick={() => void restore(false)}>
            {t('memories.deletedView.restore')}
          </Button>
        )}
      </div>
      {error && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{error}</p>}
      {body}
      {blocked && (
        <ChangedSinceModal
          open
          check={blocked}
          onOverwrite={() => {
            setBlocked(null)
            void restore(true)
          }}
          onCancel={() => {
            setBlocked(null)
            // Someone re-created the file: refetch so the page shows it.
            void qc.invalidateQueries({ queryKey: memoryKeys.all(repoId) })
          }}
        />
      )}
    </div>
  )
}
