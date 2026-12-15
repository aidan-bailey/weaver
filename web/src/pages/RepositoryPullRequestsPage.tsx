import { useParams } from 'react-router-dom'
import { Spinner } from '@/components/ui/Spinner'
import { PullRequestList } from '@/components/pullRequests/PullRequestList'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoHeader } from '@/components/repositories/code/RepoHeader'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useProjectRepos } from '@/hooks/useRepositories'

/** One repository's pull requests, under the repository header's Pull requests tab. */
export function RepositoryPullRequestsPage() {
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

  return (
    <div className="space-y-4">
      <div className="sticky-page-header">
        <RepoHeader repo={repo} active="pull-requests" base={p(`/projects/${projectKey}/repositories/${repoId}`)} />
      </div>
      <PullRequestList projectKey={projectKey} repositoryId={repoId} />
    </div>
  )
}
