import { Link, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { MemoryVersionDetail, type Compare } from '@/components/repositories/memories/MemoryVersionDetail'
import { useMemoryVersions } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import type { MemoryVersion } from '@/utils/memoryTypes'

/** Where the History tab is on the page: the selected version and compare mode, and how to link to them. */
export interface HistoryNav {
  selectedId: string | null
  compare: Compare | null
  /** The address of the History tab with version `v` selected (none for null) and a compare mode. */
  versionHref: (v: string | null, compare: Compare | null) => string
}

const MONO = 'font-mono text-[11px] text-gray-500 dark:text-gray-400 break-all'

function VersionRow({ version, selected, href }: { version: MemoryVersion; selected: boolean; href: string }) {
  const { t } = useTranslation()
  // Only a person's version can lose its user: curation and Claude have none by design.
  const who = version.user ? version.user.display_name : version.author === 'human' ? t('memories.deletedUser') : null
  return (
    <li>
      <Link
        to={href}
        aria-current={selected ? 'true' : undefined}
        className={`block rounded-md border px-3 py-2 space-y-1 focus:outline-none focus:ring-2 focus:ring-indigo-500 ${
          selected
            ? 'border-indigo-300 bg-indigo-50 dark:border-indigo-700 dark:bg-indigo-900/30'
            : 'border-gray-200 hover:bg-gray-50 dark:border-gray-700 dark:hover:bg-gray-800'
        }`}
      >
        <span className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm">
          <span className="font-medium text-gray-900 dark:text-gray-100">v{version.version}</span>
          {version.deleted && (
            <span className="rounded bg-red-100 px-1.5 py-0.5 text-xs font-medium text-red-700 dark:bg-red-900/40 dark:text-red-300">
              {t('memories.deletedAt')}
            </span>
          )}
          <MemoryAuthorBadge author={version.author} />
          {who && <span className="text-gray-700 dark:text-gray-300">{who}</span>}
          <span className="ms-auto text-xs text-gray-500 dark:text-gray-400">
            <MemoryTime iso={version.created_at} />
          </span>
        </span>
        {(version.agent || version.loom_workspace || version.loom_session) && (
          <span className="flex flex-wrap gap-x-3 gap-y-0.5">
            {version.agent && <span className={MONO}>{version.agent}</span>}
            {version.loom_workspace && <span className={MONO}>{version.loom_workspace}</span>}
            {version.loom_session && <span className={MONO}>{version.loom_session}</span>}
          </span>
        )}
      </Link>
    </li>
  )
}

/**
 * A file's History tab: the versions newest first (Load more fetches the next page), and the
 * selected one beside or below the list. `currentVersionId` and `currentContent` are the live
 * file's, null for a deleted file. `onRestored` runs after a restore made a new version, once
 * the new top row is selected. The component stays mounted while the history query errors and
 * shows the error with a retry in place.
 */
export function MemoryHistory({
  repoId,
  path,
  canWrite,
  currentVersionId,
  currentContent,
  nav,
  onRestored,
}: {
  repoId: string
  path: string
  canWrite: boolean
  currentVersionId: string | null
  currentContent: string | null
  nav: HistoryNav
  onRestored: () => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const history = useMemoryVersions(repoId, path, true)
  const versions = history.data?.pages.flatMap((p) => p.versions) ?? []
  const { selectedId, compare, versionHref } = nav

  let list
  if (history.error && versions.length === 0) {
    list = (
      <div role="alert" className="space-y-2 text-sm text-red-700 dark:text-red-400">
        <p>{getLocalizedError(history.error, t, 'memories.historyList.loadFailed')}</p>
        <Button size="sm" variant="secondary" onClick={() => void history.refetch()}>
          {t('repositories.code.retry')}
        </Button>
      </div>
    )
  } else if (history.isPending) {
    list = (
      <div className="flex items-center justify-center py-6">
        <Spinner />
      </div>
    )
  } else {
    list = (
      <>
        <ul aria-label={t('memories.historyList.label')} className="space-y-2">
          {versions.map((v) => (
            <VersionRow key={v.id} version={v} selected={v.id === selectedId} href={versionHref(v.id, compare)} />
          ))}
        </ul>
        {history.isFetchNextPageError && (
          <p role="alert" className="text-sm text-red-700 dark:text-red-400">{t('memories.historyList.loadMoreFailed')}</p>
        )}
        {history.hasNextPage && (
          <Button size="sm" variant="secondary" disabled={history.isFetchingNextPage} onClick={() => void history.fetchNextPage()}>
            {history.isFetchingNextPage && <Spinner size="sm" className="mr-1.5" />}
            {t('common.loadMore')}
          </Button>
        )}
      </>
    )
  }

  return (
    // By the pane's own width, and with a narrow list where the wide one would leave the version less than its
    // Content / Changes switch needs (a 1280px window with the sidebar open).
    <div className="flex flex-col @min-[36rem]:flex-row gap-4 items-start">
      <div className="w-full @min-[36rem]:w-52 @3xl:w-96 shrink-0 space-y-2">{list}</div>
      <div className="min-w-0 flex-1 w-full">
        {selectedId && !history.isPending && !(history.error && versions.length === 0) ? (
          <MemoryVersionDetail
            key={selectedId}
            repoId={repoId}
            path={path}
            versionId={selectedId}
            versions={versions}
            hasMore={history.hasNextPage}
            fetchNextPage={() => void history.fetchNextPage()}
            fetchingMore={history.isFetchingNextPage}
            fetchMoreFailed={history.isFetchNextPageError}
            canWrite={canWrite}
            currentVersionId={currentVersionId}
            currentContent={currentContent}
            compare={compare}
            compareHref={(c) => versionHref(selectedId, c)}
            onRestored={(newTopId) => {
              if (newTopId) navigate(versionHref(newTopId, null))
              onRestored()
            }}
          />
        ) : (
          !history.isPending && !history.error && (
            <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.historyList.select')}</p>
          )
        )}
      </div>
    </div>
  )
}
