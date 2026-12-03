import { Navigate, useParams, useSearchParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Spinner } from '@/components/ui/Spinner'
import { FolderListing } from '@/components/repositories/code/FolderListing'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { useProjectRepos } from '@/hooks/useRepositories'
import { useRepoRefs, useRepoTree } from '@/hooks/useRepoCode'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { parseViewerSplat, repoViewerPath } from '@/utils/repoCode'

export function RepositoryPage() {
  const { t } = useTranslation()
  const { projectKey = '', repoId = '', '*': splat = '' } = useParams()
  const [searchParams] = useSearchParams()
  const { p } = useNamespacePath()

  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  const parsed = parseViewerSplat(splat)
  const refParam = searchParams.get('ref') || undefined

  const { data: repos, isLoading: reposLoading, error: reposError } = useProjectRepos(projectKey)
  const repo = repos?.find((r) => r.id === repoId)
  const mirror = repo?.mirror
  const readable = mirror?.status === 'ok' || (mirror?.status === 'error' && mirror.last_synced_at != null)

  const mode = parsed?.mode ?? 'tree'
  const path = parsed?.path ?? ''
  const refs = useRepoRefs(repoId, readable)
  const tree = useRepoTree(repoId, refParam, path, readable && mode === 'tree')

  if (!parsed) return <Navigate to={base} replace />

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
        <RepoHeader repo={repo} />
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
  }

  return (
    <div className="space-y-4">
      <RepoHeader repo={repo} commit={tree.data?.commit} />
      {body}
    </div>
  )
}
