import { useState } from 'react'
import { Navigate, useLocation, useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { PanelLeft } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { FileView } from '@/components/repositories/code/FileView'
import { FolderListing } from '@/components/repositories/code/FolderListing'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoBreadcrumbs } from '@/components/repositories/code/RepoBreadcrumbs'
import { RefSwitcher } from '@/components/repositories/code/RefSwitcher'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { SendToGitHubButton } from '@/components/repositories/SendToGitHubButton'
import { RepoTreeSidebar } from '@/components/repositories/code/RepoTreeSidebar'
import { useProjectRepos } from '@/hooks/useRepositories'
import { useRepoFile, useRepoRefs, useRepoTree } from '@/hooks/useRepoCode'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getErrorKey } from '@/utils/apiError'
import { parseLineHash, parseViewerSplat, repoViewerPath, wrongModeTarget } from '@/utils/repoCode'
import type { ViewerMode } from '@/utils/repoCode'
import { shownBranch } from '@/utils/repoSend'

/**
 * Whether the address names the wrong kind of thing (a file in tree mode, a folder in blob mode), and so
 * where to redirect, with `pending` while the listing that decides it is still loading. `error` is the file
 * read's error in blob mode. Both modes share the tree query the page already holds for `path`.
 */
function useWrongModeRedirect(
  base: string,
  repoId: string,
  refParam: string | undefined,
  mode: ViewerMode,
  path: string,
  error: unknown,
  enabled: boolean,
): { to: string | null; pending: boolean } {
  const errorKey = getErrorKey(error)
  const blobMissing = mode === 'blob' && errorKey === 'path_not_found'
  const { data, isLoading } = useRepoTree(repoId, refParam, path, enabled && (mode === 'tree' || blobMissing))
  const target = data ? wrongModeTarget(mode, path, data.entries, errorKey) : null
  return {
    to: target ? repoViewerPath(base, target, path, refParam) : null,
    pending: blobMissing && isLoading,
  }
}

export function RepositoryPage() {
  const { t } = useTranslation()
  const { projectKey = '', repoId = '', '*': splat = '' } = useParams()
  const [searchParams] = useSearchParams()
  const location = useLocation()
  const navigate = useNavigate()
  const { p } = useNamespacePath()

  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  const parsed = parseViewerSplat(splat)
  const refParam = searchParams.get('ref') || undefined
  const line = parseLineHash(location.hash)

  const { data: repos, isLoading: reposLoading, error: reposError } = useProjectRepos(projectKey)
  const repo = repos?.find((r) => r.id === repoId)
  const mirror = repo?.mirror
  // The API serves code from any mirror that has synced once, including during a re-sync; the header badge shows the sync state.
  const readable = !!mirror && mirror.status !== 'none' && mirror.last_synced_at != null

  const mode = parsed?.mode ?? 'tree'
  const path = parsed?.path ?? ''
  const refs = useRepoRefs(repoId, readable)
  const tree = useRepoTree(repoId, refParam, path, readable && mode === 'tree')
  // FileView reads the same query; sharing its key gives the header the file's commit without a second request.
  const file = useRepoFile(repoId, refParam, path, readable && mode === 'blob')
  const redirect = useWrongModeRedirect(base, repoId, refParam, mode, path, file.error, readable)
  const [treeOpen, setTreeOpen] = useState(false)

  if (!parsed) return <Navigate to={repoViewerPath(base, 'tree', '', refParam)} replace />
  if (redirect.to) return <Navigate to={redirect.to} replace />

  if (reposLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }
  if (reposError) return <RepoCodeState error={reposError} />
  if (!repo) return <RepoCodeState />
  if (!readable) {
    return (
      <div className="space-y-4">
        <RepoHeader repo={repo} active="code" base={base} />
        <RepoCodeState mirror={mirror} />
      </div>
    )
  }

  const rootHref = repoViewerPath(base, 'tree', '', refParam)
  const defaultHref = repoViewerPath(base, parsed.mode, parsed.path)

  let body = null
  if (refs.data && refs.data.branches.length === 0) {
    body = <p className="text-sm text-gray-500 dark:text-gray-400">{t('repositories.code.emptyRepo')}</p>
  } else if (refs.error) {
    body = <RepoCodeState error={refs.error} onRetry={() => void refs.refetch()} />
  } else if (parsed.mode === 'tree') {
    if (tree.error) {
      body = <RepoCodeState error={tree.error} rootHref={rootHref} defaultHref={defaultHref} onRetry={() => void tree.refetch()} />
    } else if (tree.data) {
      body = <FolderListing tree={tree.data} repoId={repoId} base={base} refParam={refParam} />
    } else {
      body = (
        <div className="flex items-center justify-center py-12">
          <Spinner />
        </div>
      )
    }
  } else if (parsed.mode === 'blob') {
    body = <FileView repoId={repoId} base={base} refParam={refParam} path={parsed.path} line={line} settling={redirect.pending} />
  }

  const refList = refs.data
  const showTree = !(refs.data && refs.data.branches.length === 0) && !refs.error
  // Only a branch can be sent: never a tag or a commit.
  const sendBranch = refList && showTree ? shownBranch(refParam, refList) : null

  return (
    <div className="space-y-4">
      <RepoHeader repo={repo} commit={mode === 'tree' ? tree.data?.commit : file.data?.commit} active="code" base={base} />
      <div className="flex flex-wrap items-center gap-3 min-w-0">
        {refList && showTree && (
          <RefSwitcher
            refs={refList}
            currentRef={refParam ?? refList.default_branch}
            onSelect={(ref) => navigate(repoViewerPath(base, mode, path, ref === refList.default_branch ? undefined : ref))}
          />
        )}
        {sendBranch && <SendToGitHubButton repoId={repoId} branch={sendBranch} />}
        {showTree && (
          <Button
            size="sm"
            variant="secondary"
            className="md:hidden shrink-0"
            aria-expanded={treeOpen}
            onClick={() => setTreeOpen((v) => !v)}
          >
            <PanelLeft className="h-4 w-4 mr-1.5" aria-hidden="true" />
            {treeOpen ? t('repositories.code.hideTree') : t('repositories.code.showTree')}
          </Button>
        )}
        <RepoBreadcrumbs repoName={repo.name} base={base} refParam={refParam} path={path} />
      </div>
      <div className="flex flex-col md:flex-row gap-4 items-start">
        {showTree && (
          <aside
            className={`${treeOpen ? 'block' : 'hidden'} md:block w-full md:w-64 shrink-0 max-h-80 md:max-h-[calc(100dvh-12rem)] overflow-y-auto border border-gray-200 dark:border-gray-700 rounded-lg p-1`}
          >
            <RepoTreeSidebar repoId={repoId} base={base} refParam={refParam} currentPath={path} mode={mode} />
          </aside>
        )}
        <div className="min-w-0 flex-1 w-full">{body}</div>
      </div>
    </div>
  )
}
