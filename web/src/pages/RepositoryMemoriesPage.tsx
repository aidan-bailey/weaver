import { useState, type MouseEvent } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { isAxiosError } from 'axios'
import { Check, PanelLeft } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { MemoryContentView } from '@/components/repositories/memories/MemoryContentView'
import { MemoryDeletedView } from '@/components/repositories/memories/MemoryDeletedView'
import { DeleteMemoryModal } from '@/components/repositories/memories/DeleteMemoryModal'
import { ChangedSinceModal } from '@/components/repositories/memories/ChangedSinceModal'
import { MemoryFactsPanel, RebuildFactsButton } from '@/components/repositories/memories/MemoryFactsPanel'
import { MemoryGraphView } from '@/components/repositories/memories/MemoryGraphView'
import { MemoryEmptyState } from '@/components/repositories/memories/MemoryEmptyState'
import { MemoryHistory, type HistoryNav } from '@/components/repositories/memories/MemoryHistory'
import { MemoryFileEdit } from '@/components/repositories/memories/MemoryFileEdit'
import { MemoryIndexPanel } from '@/components/repositories/memories/MemoryIndexPanel'
import { MemoryProposals } from '@/components/repositories/memories/MemoryProposals'
import { MemoryNewFile } from '@/components/repositories/memories/MemoryNewFile'
import { MemorySidebar } from '@/components/repositories/memories/MemorySidebar'
import { MemoryTime } from '@/components/repositories/memories/MemoryTime'
import { useAuth } from '@/contexts/AuthContext'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import { useFlash } from '@/hooks/useFlash'
import { useGuardedWrite } from '@/hooks/useGuardedWrite'
import { useMemoryList, useMemoryWrite } from '@/hooks/useMemories'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useProjectRepos } from '@/hooks/useRepositories'
import { getLocalizedError } from '@/utils/apiError'
import { toEditorText, toStoredText, usesCrlf } from '@/utils/memoryEol'
import { memoryListRefetchInterval } from '@/utils/memoryFacts'
import { NEW_MEMORY_TEMPLATE } from '@/utils/memoryFrontmatter'
import { graphFilterParams, readGraphFilters } from '@/utils/memoryGraph'
import { memoriesPath } from '@/utils/memoryUrls'
import { isSystemAdmin } from '@/utils/sidebarNav'
import type { MemoryDeletedFile, MemoryFactSource, MemoryFactsStatus, MemoryFile } from '@/utils/memoryTypes'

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

/** The file's path and latest version. */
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

/** What a write just did, shown for about 2 s under the file header. */
type NoteKind = 'restored' | 'saved' | 'unchanged' | 'accepted'
const NOTE_KEY: Record<NoteKind, string> = {
  restored: 'memories.restore.done',
  saved: 'memories.save.done',
  unchanged: 'memories.save.unchanged',
  accepted: 'memories.proposals.accepted',
}

/** The success check after a restore or save, with the reminder that Claude reads it from the next session. */
function WriteNote({ kind }: { kind: NoteKind }) {
  const { t } = useTranslation()
  return (
    <p role="status" className="flex items-center gap-1.5 text-sm text-gray-600 dark:text-gray-300">
      {kind !== 'unchanged' && <Check className="h-4 w-4 text-green-500" aria-hidden="true" />}
      {t(NOTE_KEY[kind])}
    </p>
  )
}

/** What the History tab and the panes' content views need from the page. */
interface PaneProps {
  repoId: string
  /** Whether the viewer may write; the edit, delete and restore controls gate on it. */
  canWrite: boolean
  /** The facts service's status; null when facts are off, which hides the facts panel. */
  facts: MemoryFactsStatus | null
  /** The address of a version in its file's history. */
  sourceHref: (src: MemoryFactSource) => string
  /** The address of the Proposals view. */
  proposalsHref: string
  /** The address of the Graph view filtered to one file. */
  graphHref: (path: string) => string
  historyActive: boolean
  contentHref: string
  historyHref: string
  nav: HistoryNav
  onRestored: () => void
}

/** The editing state and actions the page owns, so its links can ask before discarding a draft. */
interface EditProps {
  /** The draft of this file while it is being edited; null otherwise. */
  draft: { text: string; startedVersionId: string; crlf: boolean } | null
  onStart: () => void
  onChange: (text: string) => void
  onCancel: () => void
  /** `created` is false when the text was unchanged. */
  onSaved: (created: boolean) => void
  onDeleted: () => void
}

/** The pane for a file that exists: header, tab bar, then the Content view or History. */
function LiveFilePane({ file, repoId, canWrite, facts, sourceHref, proposalsHref, graphHref, historyActive, contentHref, historyHref, nav, onRestored, note, edit }: PaneProps & { file: MemoryFile; note: NoteKind | null; edit: EditProps }) {
  const { t } = useTranslation()
  const { checkThenDelete } = useMemoryWrite(repoId)
  const del = useGuardedWrite('memories.delete.failed')
  // The version the delete confirmation was opened against.
  const [confirm, setConfirm] = useState<{ expectedId: string } | null>(null)

  const runDelete = (expectedId: string, force: boolean) =>
    void del.attempt(async () => {
      const result = await checkThenDelete(file.path, expectedId, force)
      // Already deleted by someone else: the goal is met.
      if (result.kind === 'blocked' && result.check.kind === 'gone') return { kind: 'done' as const, created: false }
      return result
    }, () => {
      setConfirm(null)
      edit.onDeleted()
    })

  return (
    <div className="@container space-y-4 min-w-0">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <FileHeader path={file.path} version={file.version} author={file.author} iso={file.updated_at} />
        {canWrite && !edit.draft && (
          <div className="flex gap-2 shrink-0">
            <Button size="sm" variant="secondary" onClick={edit.onStart}>
              {t('common.edit')}
            </Button>
            <Button
              size="sm"
              variant="secondary"
              className="text-red-600 dark:text-red-400"
              onClick={() => {
                del.clearError()
                setConfirm({ expectedId: file.version_id })
              }}
            >
              {t('common.delete')}
            </Button>
          </div>
        )}
      </div>
      {note && <WriteNote kind={note} />}
      <TabBar contentHref={contentHref} historyHref={historyHref} historyActive={historyActive} />
      {historyActive ? (
        <MemoryHistory
          repoId={repoId}
          path={file.path}
          canWrite={canWrite}
          currentVersionId={file.version_id}
          currentContent={file.content}
          nav={nav}
          onRestored={onRestored}
        />
      ) : (
        // The file, with its facts beside it when the pane has room for both, and below it otherwise. The pane's own
        // width decides, since the app's sidebar, the file list and the dock all take from it.
        <div className="flex flex-col @3xl:flex-row gap-4 items-start">
          <div className="w-full min-w-0 flex-1">
            {edit.draft ? (
              <MemoryFileEdit
                repoId={repoId}
                path={file.path}
                startedVersionId={edit.draft.startedVersionId}
                draft={edit.draft.text}
                crlf={edit.draft.crlf}
                canWrite={canWrite}
                onDraftChange={edit.onChange}
                onSaved={edit.onSaved}
                onCancel={edit.onCancel}
              />
            ) : (
              <MemoryContentView key={file.version_id} content={file.content} path={file.path} />
            )}
          </div>
          {facts && <MemoryFactsPanel repoId={repoId} path={file.path} status={facts} canWrite={canWrite} sourceHref={sourceHref} proposalsHref={proposalsHref} graphHref={graphHref(file.path)} />}
        </div>
      )}
      <DeleteMemoryModal
        open={confirm !== null && del.blocked === null}
        path={file.path}
        busy={del.busy}
        error={del.error}
        onConfirm={() => confirm && runDelete(confirm.expectedId, false)}
        onClose={() => setConfirm(null)}
      />
      {del.blocked && (
        <ChangedSinceModal
          open
          action="delete"
          check={del.blocked}
          onOverwrite={() => {
            del.setBlocked(null)
            if (confirm) runDelete(confirm.expectedId, true)
          }}
          onCancel={() => {
            del.setBlocked(null)
            setConfirm(null)
          }}
        />
      )}
    </div>
  )
}

/** The pane for a file whose latest version is a deletion: the last live content, and History. */
function DeletedFilePane({ file, repoId, canWrite, historyActive, contentHref, historyHref, nav, onRestored }: PaneProps & { file: MemoryDeletedFile }) {
  return (
    <div className="@container space-y-4 min-w-0">
      <FileHeader path={file.path} version={file.version} author={file.author} iso={file.deleted_at} />
      <TabBar contentHref={contentHref} historyHref={historyHref} historyActive={historyActive} />
      {historyActive ? (
        <MemoryHistory
          repoId={repoId}
          path={file.path}
          canWrite={canWrite}
          currentVersionId={null}
          currentContent={null}
          nav={nav}
          onRestored={onRestored}
        />
      ) : (
        <MemoryDeletedView repoId={repoId} file={file} canWrite={canWrite} onRestored={onRestored} />
      )}
    </div>
  )
}

/**
 * The unsaved text of the file being edited, or of the new file being written. An edit's `text`
 * is LF (what a textarea reports); `crlf` records that `baseline`, the stored text, uses CRLF, so
 * the text leaving the editor gets its line endings back.
 */
type Draft =
  | { mode: 'edit'; path: string; startedVersionId: string; baseline: string; crlf: boolean; text: string }
  | { mode: 'new'; path: string; text: string }

export function RepositoryMemoriesPage() {
  const { t } = useTranslation()
  const { projectKey = '', repoId = '', '*': path = '' } = useParams()
  const [searchParams, setSearchParams] = useSearchParams()
  const { p } = useNamespacePath()
  const { user } = useAuth()
  const [filesOpen, setFilesOpen] = useState(false)
  // The write just done, and the path whose pane shows its note.
  const [flash, flashNote] = useFlash<{ path: string; kind: NoteKind }>()
  const navigate = useNavigate()
  const [draft, setDraft] = useState<Draft | null>(null)

  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  const showDeleted = searchParams.get('deleted') === '1'
  const historyActive = searchParams.get('tab') === 'history'
  const proposalsActive = searchParams.get('proposals') === '1'
  const graphActive = searchParams.get('graph') === '1'

  const { data: repos, isLoading: reposLoading, error: reposError } = useProjectRepos(projectKey)
  const repo = repos?.find((r) => r.id === repoId)
  const list = useMemoryList(repoId, showDeleted)
  // Write controls gate on this; false until the list says otherwise.
  const canWrite = list.data?.can_write ?? false
  const live = list.data?.files.find((f) => f.path === path)

  // A draft starts when `edit=1` (on a live file) or `new=1` opens for someone who can write, and
  // lasts as long as the address stays on it: a refetch that drops the file or `can_write` must not
  // throw the text away, so the save can show its error or offer to re-create the file. Set during
  // render, so the first frame of the editor already holds the text.
  const urlEdit = !historyActive && path !== '' && searchParams.get('edit') === '1'
  const urlNew = path === '' && searchParams.get('new') === '1'
  const keepsDraft = (urlEdit && draft?.mode === 'edit' && draft.path === path) || (urlNew && draft?.mode === 'new')
  if (!keepsDraft) {
    if (urlEdit && canWrite && live) {
      const crlf = usesCrlf(live.content)
      setDraft({ mode: 'edit', path, startedVersionId: live.version_id, baseline: live.content, crlf, text: toEditorText(live.content, crlf) })
    } else if (urlNew && canWrite) {
      setDraft({ mode: 'new', path: '', text: NEW_MEMORY_TEMPLATE })
    } else if (draft) {
      setDraft(null)
    }
  }
  const dirty =
    draft !== null && (draft.mode === 'edit' ? toStoredText(draft.text, draft.crlf) !== draft.baseline : draft.path !== '' || draft.text !== NEW_MEMORY_TEMPLATE)
  const { guard, modal: discardModal } = useDirtyGuard(dirty)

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

  // The toggle keeps `edit` and `new` in the address, so a draft survives it and nothing is guarded.
  const setShowDeleted = (show: boolean) => {
    const next = new URLSearchParams(searchParams)
    if (show) next.set('deleted', '1')
    else next.delete('deleted')
    setSearchParams(next, { replace: true })
  }

  // With unsaved text, a click on any link of the page (sidebar, tabs, header, New file) asks first.
  const guardLinkClick = (e: MouseEvent) => {
    if (!dirty || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const a = (e.target as Element).closest?.('a[href]') as HTMLAnchorElement | null
    if (!a || a.target === '_blank' || a.hasAttribute('download') || a.origin !== window.location.origin) return
    e.preventDefault()
    guard(() => navigate(a.pathname + a.search + a.hash))
  }

  const keep: Record<string, string> = showDeleted ? { deleted: '1' } : {}
  const rootHref = memoriesPath(base, '', keep)
  const deletedFile = showDeleted ? list.data?.deleted_files?.find((f) => f.path === path) : undefined
  const contentHref = memoriesPath(base, path, keep)
  const historyHref = memoriesPath(base, path, { ...keep, tab: 'history' })
  const compareParam = searchParams.get('compare')
  const nav: HistoryNav = {
    selectedId: searchParams.get('v'),
    compare: compareParam === 'previous' || compareParam === 'current' ? compareParam : null,
    versionHref: (v, compare) =>
      memoriesPath(base, path, { ...keep, tab: 'history', v: v ?? '', compare: v && compare ? compare : '' }),
  }
  const fileHref = (p: string) => memoriesPath(base, p, keep)
  const newFileHref = canWrite ? memoriesPath(base, '', { ...keep, new: '1' }) : undefined
  const afterWrite = (to: string, kind: NoteKind) => {
    flashNote({ path: to, kind })
    navigate(fileHref(to))
  }
  const edit: EditProps = {
    draft: urlEdit && draft?.mode === 'edit' && draft.path === path ? draft : null,
    onStart: () => navigate(memoriesPath(base, path, { ...keep, edit: '1' })),
    onChange: (text) => setDraft((d) => (d?.mode === 'edit' ? { ...d, text } : d)),
    onCancel: () => guard(() => navigate(contentHref)),
    onSaved: (created) => afterWrite(path, created ? 'saved' : 'unchanged'),
    onDeleted: () => navigate(rootHref),
  }
  const sourceHref = (src: MemoryFactSource) =>
    memoriesPath(base, src.path, { ...keep, tab: 'history', v: src.version_id })
  const proposalsHref = memoriesPath(base, '', { ...keep, proposals: '1' })
  const graphHref = (p: string) =>
    memoriesPath(base, '', { ...keep, ...graphFilterParams({ file: p, showInvalid: true, showOlder: false }) })
  const pane = {
    repoId,
    canWrite,
    facts: list.data?.facts ?? null,
    sourceHref,
    proposalsHref,
    graphHref,
    historyActive,
    contentHref,
    historyHref,
    nav,
    onRestored: () => flashNote({ path, kind: 'restored' }),
  }

  let body
  if (list.error && !list.data) {
    body = <RepoCodeState error={list.error} onRetry={() => void list.refetch()} />
  } else if (!list.data) {
    body = (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  } else if (path === '' && draft?.mode === 'new') {
    body = (
      <MemoryNewFile
        repoId={repoId}
        livePaths={list.data.files.map((f) => f.path)}
        path={draft.path}
        text={draft.text}
        canWrite={canWrite}
        onPathChange={(p) => setDraft((d) => (d?.mode === 'new' ? { ...d, path: p } : d))}
        onTextChange={(text) => setDraft((d) => (d?.mode === 'new' ? { ...d, text } : d))}
        fileHref={fileHref}
        onCreated={(created, made) => afterWrite(created, made ? 'saved' : 'unchanged')}
        onOpenExisting={(p) => guard(() => navigate(fileHref(p)))}
        onCancel={() => guard(() => navigate(rootHref))}
      />
    )
  } else if (path === '' && proposalsActive && list.data.facts) {
    body = (
      <MemoryProposals
        repoId={repoId}
        canWrite={canWrite}
        onAccepted={({ versions }) => {
          // Land on the first file written, at the version the accept made, with the check shown.
          const first = versions[0]
          if (!first) return
          flashNote({ path: first.path, kind: 'accepted' })
          navigate(sourceHref(first))
        }}
      />
    )
  } else if (path === '' && graphActive && list.data.facts) {
    body = (
      <MemoryGraphView
        repoId={repoId}
        files={list.data.files}
        polling={memoryListRefetchInterval(list.data) !== false}
        filters={readGraphFilters(searchParams, list.data.files.map((f) => f.path))}
        onFiltersChange={(f) => setSearchParams(new URLSearchParams({ ...keep, ...graphFilterParams(f) }), { replace: true })}
        sourceHref={sourceHref}
      />
    )
  } else if (path === '') {
    body = (
      <div className="space-y-6">
        {list.data.files.length === 0 && <MemoryEmptyState newFileHref={newFileHref} />}
        {list.data.facts && isSystemAdmin(user) && <RebuildFactsButton repoId={repoId} />}
        <MemoryIndexPanel index={list.data.index} truncated={list.data.index_truncated} indexSource={list.data.index_source} />
      </div>
    )
  } else if (!live && edit.draft) {
    // The file went away while it was being edited: keep the editor, and say so.
    body = (
      <div className="space-y-4 min-w-0">
        <h3 className="font-mono text-sm font-semibold text-gray-900 dark:text-gray-100 break-all">{path}</h3>
        <p role="status" className="text-sm text-amber-700 dark:text-amber-400">{t('memories.edit.gone')}</p>
        <MemoryFileEdit
          repoId={repoId}
          path={path}
          startedVersionId={edit.draft.startedVersionId}
          draft={edit.draft.text}
          crlf={edit.draft.crlf}
          canWrite={canWrite}
          onDraftChange={edit.onChange}
          onSaved={edit.onSaved}
          onCancel={edit.onCancel}
        />
      </div>
    )
  } else if (live) {
    body = <LiveFilePane file={live} {...pane} note={flash?.path === path ? flash.kind : null} edit={edit} />
  } else if (deletedFile) {
    body = <DeletedFilePane file={deletedFile} {...pane} />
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
    <div className="space-y-4" onClickCapture={guardLinkClick}>
      {discardModal}
      <div className="space-y-1">
        <RepoHeader repo={repo} active="memories" base={base} />
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.nextSession')}</p>
        {list.data && !canWrite && <p className="text-xs text-gray-500 dark:text-gray-400">{t('memories.readOnly')}</p>}
      </div>
      <Button
        size="sm"
        variant="secondary"
        className="lg:hidden shrink-0"
        aria-expanded={filesOpen}
        onClick={() => setFilesOpen((v) => !v)}
      >
        <PanelLeft className="h-4 w-4 mr-1.5" aria-hidden="true" />
        {filesOpen ? t('repositories.code.hideTree') : t('repositories.code.showTree')}
      </Button>
      <div className="flex flex-col lg:flex-row gap-4 items-start">
        <aside
          className={`${filesOpen ? 'block' : 'hidden'} lg:block w-full lg:w-64 shrink-0 max-h-80 lg:max-h-[calc(100dvh-12rem)] overflow-y-auto border border-gray-200 dark:border-gray-700 rounded-lg p-1`}
        >
          <MemorySidebar
            base={base}
            list={list.data}
            currentPath={path}
            proposalsActive={proposalsActive && !!list.data?.facts}
            graphActive={graphActive && !!list.data?.facts}
            showDeleted={showDeleted}
            onShowDeletedChange={setShowDeleted}
            newFileHref={newFileHref}
          />
        </aside>
        <div className="min-w-0 flex-1 w-full space-y-4">
          {list.isError && list.data && (
            <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-red-700 dark:text-red-400">
              <span>{getLocalizedError(list.error, t, 'memories.list.refreshFailed')}</span>
              <Button size="sm" variant="secondary" onClick={() => void list.refetch()}>
                {t('repositories.code.retry')}
              </Button>
            </div>
          )}
          {body}
        </div>
      </div>
    </div>
  )
}
