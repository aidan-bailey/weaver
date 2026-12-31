import { useParams } from 'react-router-dom'
import { Spinner } from '@/components/ui/Spinner'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { CodeGraphView } from '@/components/repositories/graph/CodeGraphView'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useProjectRepos } from '@/hooks/useRepositories'
import { trackStickyHeaderHeight } from '@/utils/stickyHeader'

/** One repository's code graph, under the repository header's Code graph tab. */
export function RepositoryCodeGraphPage() {
  const { projectKey = '', repoId = '' } = useParams()
  const { p } = useNamespacePath()
  const { data: repos, isLoading, error } = useProjectRepos(projectKey)
  const repo = repos?.find((r) => r.id === repoId)

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }
  if (error) return <RepoCodeState error={error} />
  if (!repo) return <RepoCodeState />

  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  // As on the Code page: a mirror that has synced once can be read, also while it syncs again.
  const readable = !!repo.mirror && repo.mirror.status !== 'none' && repo.mirror.last_synced_at != null

  return (
    <div className="space-y-4">
      <div ref={trackStickyHeaderHeight} className="sticky-page-header">
        <RepoHeader repo={repo} active="graph" base={base} />
      </div>
      <div className="below-sticky-header">
        {readable ? <CodeGraphView key={repoId} repoId={repoId} base={base} /> : <RepoCodeState mirror={repo.mirror} />}
      </div>
    </div>
  )
}
