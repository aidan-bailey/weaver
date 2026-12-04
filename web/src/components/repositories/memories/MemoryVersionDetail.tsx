import { useEffect, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQueryClient, type InfiniteData } from '@tanstack/react-query'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { MemoryContentView } from '@/components/repositories/memories/MemoryContentView'
import { MemoryDiffView } from '@/components/repositories/memories/MemoryDiffView'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { ChangedSinceModal } from '@/components/repositories/memories/ChangedSinceModal'
import { memoryKeys, useMemoryVersion, useMemoryWrite } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import { previousVersion } from '@/utils/memoryHistory'
import type { MemoryHistoryPage, MemoryVersion } from '@/utils/memoryTypes'
import type { WriteCheck } from '@/utils/memoryWriteCheck'

/** What the Changes view compares the selected version with. */
export type Compare = 'previous' | 'current'

const SEGMENT = 'px-2.5 py-1 text-xs font-medium focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500'
const SEGMENT_ON = 'bg-indigo-600 text-white'
const SEGMENT_OFF = 'bg-white text-gray-700 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700'
const SEGMENT_DISABLED = 'bg-gray-50 text-gray-400 dark:bg-gray-800 dark:text-gray-500 cursor-not-allowed'

function Loading() {
  return (
    <div className="flex items-center justify-center py-6">
      <Spinner />
    </div>
  )
}

/**
 * One history version below the list: its content, or the diff against the previous or the
 * current version (`compare`, null for the content), and Restore for a writer.
 *
 * `versions` is the loaded history, newest first. `currentVersionId` and `currentContent` are the
 * live file's, null when the file is deleted. `compareHref` builds the address of a compare mode
 * (null for the content view). `onRestored` gets the id of the new top row (null if it is not
 * known) after a restore made a new version.
 */
export function MemoryVersionDetail({
  repoId,
  path,
  versionId,
  versions,
  hasMore,
  fetchNextPage,
  fetchingMore,
  fetchMoreFailed,
  canWrite,
  currentVersionId,
  currentContent,
  compare,
  compareHref,
  onRestored,
}: {
  repoId: string
  path: string
  versionId: string
  versions: MemoryVersion[]
  hasMore: boolean
  fetchNextPage: () => void
  fetchingMore: boolean
  fetchMoreFailed: boolean
  canWrite: boolean
  currentVersionId: string | null
  currentContent: string | null
  compare: Compare | null
  compareHref: (compare: Compare | null) => string
  onRestored: (newTopId: string | null) => void
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const { checkThenPut } = useMemoryWrite(repoId)

  const listed = versions.find((v) => v.id === versionId)
  const version = useMemoryVersion(repoId, listed?.deleted ? null : versionId)
  // The API looks a version up by id within the repository, so an id from another file can come
  // back: treat it as a version that doesn't exist.
  const foreign = !listed && version.data !== undefined && version.data.path !== path
  const tombstone = listed?.deleted ?? version.data?.deleted ?? false
  const isCurrent = versionId === currentVersionId
  const canCompareCurrent = currentContent !== null && !isCurrent
  // A "vs current" link someone shared for a version that can't use it falls back to "vs previous".
  const mode: Compare | null = compare === 'current' && !canCompareCurrent ? 'previous' : compare

  const previous = mode === 'previous' && !tombstone ? previousVersion(versions, versionId, hasMore) : null
  const needsMore = previous?.kind === 'needs-more'
  const previousData = useMemoryVersion(repoId, previous?.kind === 'version' ? previous.version.id : null)

  useEffect(() => {
    if (needsMore && hasMore && !fetchingMore && !fetchMoreFailed) fetchNextPage()
  }, [needsMore, hasMore, fetchingMore, fetchMoreFailed, fetchNextPage])

  // Restore: the confirm modal remembers the live version it was opened against.
  const [confirm, setConfirm] = useState<{ expectedId: string | null } | null>(null)
  const [blocked, setBlocked] = useState<{ check: WriteCheck; expectedId: string | null } | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  // The version whose content was already current when restore was tried.
  const [unchangedFor, setUnchangedFor] = useState<string | null>(null)

  const shownVersion = listed?.version ?? version.data?.version ?? ''
  const content = version.data?.content ?? null
  const canRestore = canWrite && !tombstone && !isCurrent && content !== null

  async function restore(expectedId: string | null, force: boolean) {
    if (content === null) return
    setBusy(true)
    setError(null)
    try {
      // A deleted file has no version to expect: restoring creates it.
      const result = await checkThenPut(path, content, expectedId === null ? 'create' : 'update', expectedId, force)
      setConfirm(null)
      if (result.kind === 'blocked') {
        setBlocked({ check: result.check, expectedId })
        return
      }
      setBlocked(null)
      if (result.created) {
        const pages = qc.getQueryData<InfiniteData<MemoryHistoryPage>>(memoryKeys.versions(repoId, path))
        onRestored(pages?.pages[0]?.versions[0]?.id ?? null)
      } else {
        setUnchangedFor(versionId)
      }
    } catch (err) {
      setError(getLocalizedError(err, t, 'memories.restore.failed'))
    } finally {
      setBusy(false)
    }
  }

  const modeLink = (target: Compare | null, label: string, enabled = true) => {
    const on = mode === target
    const cls = `${SEGMENT} ${enabled ? (on ? SEGMENT_ON : SEGMENT_OFF) : SEGMENT_DISABLED}`
    return enabled ? (
      <Link key={String(target)} to={compareHref(target)} replace aria-current={on ? 'true' : undefined} className={cls}>
        {label}
      </Link>
    ) : (
      <span key={String(target)} aria-disabled="true" className={cls}>
        {label}
      </span>
    )
  }

  let body
  if (tombstone) {
    body = <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.version.deletedNoContent')}</p>
  } else if (version.error) {
    body = (
      <div role="alert" className="text-sm text-red-700 dark:text-red-400 space-y-2">
        <p>{getLocalizedError(version.error, t, 'memories.version.loadFailed')}</p>
        <Button size="sm" variant="secondary" onClick={() => void version.refetch()}>
          {t('repositories.code.retry')}
        </Button>
      </div>
    )
  } else if (content === null) {
    body = <Loading />
  } else if (mode === null) {
    body = <MemoryContentView key={versionId} content={content} path={path} />
  } else if (mode === 'current') {
    body = <MemoryDiffView key={`${versionId}:current`} oldText={content} newText={currentContent ?? ''} />
  } else if (previous?.kind === 'needs-more' || (previous?.kind === 'version' && previousData.isPending && !previousData.error)) {
    body = fetchMoreFailed ? (
      <p role="alert" className="text-sm text-red-700 dark:text-red-400">{t('memories.historyList.loadMoreFailed')}</p>
    ) : (
      <Loading />
    )
  } else if (previous?.kind === 'version' && previousData.error) {
    body = (
      <div role="alert" className="text-sm text-red-700 dark:text-red-400 space-y-2">
        <p>{getLocalizedError(previousData.error, t, 'memories.version.loadFailed')}</p>
        <Button size="sm" variant="secondary" onClick={() => void previousData.refetch()}>
          {t('repositories.code.retry')}
        </Button>
      </div>
    )
  } else if (previous?.kind === 'not-found') {
    body = <p role="status" className="text-sm text-gray-500 dark:text-gray-400">{t('memories.diff.previousNotFound')}</p>
  } else {
    const oldText = previous?.kind === 'version' ? (previousData.data?.content ?? '') : ''
    body = (
      <div className="space-y-2">
        {previous?.kind === 'empty' && (
          <p className="text-xs text-gray-500 dark:text-gray-400">
            {previous.reason === 'recreated' ? t('memories.diff.recreated') : t('memories.diff.first')}
          </p>
        )}
        <MemoryDiffView key={`${versionId}:previous`} oldText={oldText} newText={content} />
      </div>
    )
  }

  if (foreign) {
    return <p role="status" className="text-sm text-gray-500 dark:text-gray-400">{t('memories.version.notInFile')}</p>
  }

  return (
    <section aria-label={t('memories.version.label', { version: shownVersion })} className="space-y-3 min-w-0">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h4 className="text-sm font-semibold text-gray-900 dark:text-gray-100">
          v{shownVersion}
        </h4>
        {listed && (
          <span className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <MemoryAuthorBadge author={listed.author} />
            <MemoryTime iso={listed.created_at} />
          </span>
        )}
        {isCurrent && (
          <span className="text-xs font-medium text-gray-500 dark:text-gray-400">{t('memories.version.current')}</span>
        )}
        {canRestore && (
          <Button
            size="sm"
            variant="secondary"
            className="ml-auto"
            disabled={busy}
            onClick={() => {
              setError(null)
              setConfirm({ expectedId: currentVersionId })
            }}
          >
            {t('memories.restore.button')}
          </Button>
        )}
      </div>

      {!tombstone && (
        <div className="flex flex-wrap items-center gap-2">
          <div role="group" aria-label={t('memories.changes.label')} className="inline-flex rounded-md border border-gray-300 dark:border-gray-600 overflow-hidden">
            {modeLink(null, t('memories.content'))}
            {modeLink('previous', t('memories.changes.previous'))}
            {modeLink('current', t('memories.changes.current'), canCompareCurrent)}
          </div>
        </div>
      )}

      {unchangedFor === versionId && (
        <p role="status" className="text-sm text-gray-600 dark:text-gray-300">{t('memories.restore.alreadyCurrent')}</p>
      )}
      {error && !confirm && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-400">{error}</p>
      )}

      {body}

      <Modal open={confirm !== null} onClose={() => !busy && setConfirm(null)} title={t('memories.restore.title', { version: shownVersion })}>
        <div className="space-y-4">
          <p className="text-sm text-gray-700 dark:text-gray-300">
            {t('memories.restore.body', { version: shownVersion, path })}
          </p>
          {error && <p role="alert" className="text-sm text-red-700 dark:text-red-400">{error}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" disabled={busy} onClick={() => setConfirm(null)}>
              {t('common.cancel')}
            </Button>
            <Button disabled={busy} onClick={() => confirm && void restore(confirm.expectedId, false)}>
              {t('memories.restore.confirm')}
            </Button>
          </div>
        </div>
      </Modal>

      {blocked && (
        <ChangedSinceModal
          open
          check={blocked.check}
          onOverwrite={() => {
            const { expectedId } = blocked
            setBlocked(null)
            void restore(expectedId, true)
          }}
          onCancel={() => {
            const wasExists = blocked.check.kind === 'exists'
            setBlocked(null)
            // The file exists after all: refetch so the page shows it.
            if (wasExists) void qc.invalidateQueries({ queryKey: memoryKeys.all(repoId) })
          }}
        />
      )}
    </section>
  )
}
