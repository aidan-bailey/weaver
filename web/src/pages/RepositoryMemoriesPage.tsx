import { useState } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { PanelLeft } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { MemoryContentView } from '@/components/repositories/memories/MemoryContentView'
import { MemoryEmptyState } from '@/components/repositories/memories/MemoryEmptyState'
import { MemoryIndexPanel } from '@/components/repositories/memories/MemoryIndexPanel'
import { MemorySidebar } from '@/components/repositories/memories/MemorySidebar'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { useMemoryList } from '@/hooks/useMemories'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useProjectRepos } from '@/hooks/useRepositories'
import { memoriesPath } from '@/utils/memoryUrls'
import type { MemoryDeletedFile, MemoryFile } from '@/utils/memoryTypes'

const LINK_CLASS = 'text-sm font-medium text-indigo-600 hover:text-indigo-500 dark:text-indigo-400 dark:hover:text-indigo-300'

/** Content | History, as links so the tab is part of the address. */
function TabBar({ contentHref, historyHref, historyActive }: { contentHref: string; historyHref: string; historyActive: boolean }) {
  const { t } = useTranslation()
  const tab = (active: boolean) =>
    `px-3 py-1.5 text-sm font-medium border-b-2 -mb-px ${
      active
        ? 'border-indigo-600 text-indigo-700 dark:border-indigo-400 dark:text-indigo-300'
        : 'border-transparent text-gray-600 hover:text-gray-900 dark:text-gray-300 dark:hover:text-gray-100'
    }`
  return (
    <div className="flex items-center border-b border-gray-200 dark:border-gray-700">
      <Link to={contentHref} aria-current={historyActive ? undefined : 'page'} className={tab(!historyActive)}>
        {t('memories.content')}
      </Link>
      <Link to={historyHref} aria-current={historyActive ? 'page' : undefined} className={tab(historyActive)}>
        {t('memories.history')}
      </Link>
    </div>
  )
}

function FileHeader({ path, version, author, iso }: { path: string; version: number; author: string; iso: string }) {
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 min-w-0">
      <h3 className="font-mono text-sm font-semibold text-gray-900 dark:text-gray-100 break-all">{path}</h3>
      <span className="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
        <span>v{version}</span>
        <MemoryAuthorBadge author={author} />
        <MemoryTime iso={iso} />
      </span>
    </div>
  )
}

/** The pane for a file that exists: header, tab bar, then the Content view or (until it is built) History. */
function LiveFilePane({
  file,
  historyActive,
  contentHref,
  historyHref,
}: {
  file: MemoryFile
  /** Whether the viewer may write; the edit, delete and restore controls gate on it. */
  canWrite: boolean
  historyActive: boolean
  contentHref: string
  historyHref: string
}) {
  const { t } = useTranslation()
  const dir = file.path.includes('/') ? file.path.slice(0, file.path.lastIndexOf('/')) : ''
  return (
    <div className="space-y-4 min-w-0">
      <FileHeader path={file.path} version={file.version} author={file.author} iso={file.updated_at} />
      <TabBar contentHref={contentHref} historyHref={historyHref} historyActive={historyActive} />
      {historyActive ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.historyPending')}</p>
      ) : (
        // A flex row with one child: room beside the file for the facts ADEVT-88 adds.
        <div className="flex gap-4 items-start">
          <div className="min-w-0 flex-1">
            <MemoryContentView key={file.version_id} content={file.content} dir={dir} />
          </div>
        </div>
      )}
    </div>
  )
}

/** The pane for a file whose latest version is a deletion; the last live content and Restore come with History. */
function DeletedFilePane({
  file,
  historyActive,
  contentHref,
  historyHref,
}: {
  file: MemoryDeletedFile
  /** Whether the viewer may write; the edit, delete and restore controls gate on it. */
  canWrite: boolean
  historyActive: boolean
  contentHref: string
  historyHref: string
}) {
  const { t } = useTranslation()
  return (
    <div className="space-y-4 min-w-0">
      <FileHeader path={file.path} version={file.version} author={file.author} iso={file.deleted_at} />
      <TabBar contentHref={contentHref} historyHref={historyHref} historyActive={historyActive} />
      {historyActive ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.historyPending')}</p>
      ) : (
        <div className="flex items-center gap-2 rounded-lg border border-red-200 dark:border-red-800 bg-red-50 dark:bg-red-900/20 p-3 text-sm text-red-800 dark:text-red-300">
          <span>{t('memories.deletedAt')}</span>
          <MemoryTime iso={file.deleted_at} />
        </div>
      )}
    </div>
  )
}

export function RepositoryMemoriesPage() {
  const { t } = useTranslation()
  const { projectKey = '', repoId = '', '*': path = '' } = useParams()
  const [searchParams, setSearchParams] = useSearchParams()
  const { p } = useNamespacePath()
  const [filesOpen, setFilesOpen] = useState(false)

  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  const showDeleted = searchParams.get('deleted') === '1'
  const historyActive = searchParams.get('tab') === 'history'

  const { data: repos, isLoading: reposLoading, error: reposError } = useProjectRepos(projectKey)
  const repo = repos?.find((r) => r.id === repoId)
  const list = useMemoryList(repoId, showDeleted)
  // Write controls gate on this; false until the list says otherwise.
  const canWrite = list.data?.can_write ?? false

  if (reposLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }
  if (reposError) return <RepoCodeState error={reposError} />
  if (!repo) return <RepoCodeState />
  if (isAxiosError(list.error) && list.error.response?.status === 404) return <RepoCodeState />

  const setShowDeleted = (show: boolean) => {
    const next = new URLSearchParams(searchParams)
    if (show) next.set('deleted', '1')
    else next.delete('deleted')
    setSearchParams(next, { replace: true })
  }

  const keep: Record<string, string> = showDeleted ? { deleted: '1' } : {}
  const rootHref = memoriesPath(base, '', keep)
  const live = list.data?.files.find((f) => f.path === path)
  const deletedFile = showDeleted ? list.data?.deleted_files?.find((f) => f.path === path) : undefined
  const contentHref = memoriesPath(base, path, keep)
  const historyHref = memoriesPath(base, path, { ...keep, tab: 'history' })

  let body
  if (list.error) {
    body = <RepoCodeState error={list.error} onRetry={() => void list.refetch()} />
  } else if (!list.data) {
    body = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (path === '') {
    body = (
      <div className="space-y-6">
        {list.data.files.length === 0 && <MemoryEmptyState />}
        <MemoryIndexPanel index={list.data.index} truncated={list.data.index_truncated} />
      </div>
    )
  } else if (live) {
    body = <LiveFilePane file={live} canWrite={canWrite} historyActive={historyActive} contentHref={contentHref} historyHref={historyHref} />
  } else if (deletedFile) {
    body = <DeletedFilePane file={deletedFile} canWrite={canWrite} historyActive={historyActive} contentHref={contentHref} historyHref={historyHref} />
  } else {
    body = (
      <div
        role="status"
        className="flex flex-col items-center gap-3 border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-8 text-center text-sm text-gray-600 dark:text-gray-300"
      >
        <p>{t('memories.fileNotFound')}</p>
        <Link to={rootHref} className={LINK_CLASS}>{t('memories.backToMemories')}</Link>
      </div>
    )
  }

  return (
    <div className="space-y-4">
      <div className="space-y-1">
        <RepoHeader repo={repo} active="memories" base={base} />
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.nextSession')}</p>
      </div>
      <Button
        size="sm"
        variant="secondary"
        className="md:hidden shrink-0"
        aria-expanded={filesOpen}
        onClick={() => setFilesOpen((v) => !v)}
      >
        <PanelLeft className="h-4 w-4 mr-1.5" aria-hidden="true" />
        {filesOpen ? t('repositories.code.hideTree') : t('repositories.code.showTree')}
      </Button>
      <div className="flex flex-col md:flex-row gap-4 items-start">
        <aside
          className={`${filesOpen ? 'block' : 'hidden'} md:block w-full md:w-64 shrink-0 max-h-80 md:max-h-[calc(100vh-12rem)] overflow-y-auto border border-gray-200 dark:border-gray-700 rounded-lg p-1`}
        >
          <MemorySidebar
            base={base}
            list={list.data}
            currentPath={path}
            showDeleted={showDeleted}
            onShowDeletedChange={setShowDeleted}
          />
        </aside>
        <div className="min-w-0 flex-1 w-full">{body}</div>
      </div>
    </div>
  )
}
