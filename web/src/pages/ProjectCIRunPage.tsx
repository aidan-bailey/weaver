import { useParams } from 'react-router-dom'
import { CIRunNotFound, CIRunView } from '@/components/ci/CIRunView'
import { parseCIRunRoute } from '@/utils/ciRuns'

/** One CI run, reached from the project's CI page. */
export function ProjectCIRunPage() {
  const { namespace = 'd', projectKey = '', repoId, runId } = useParams<{ namespace: string; projectKey: string; repoId: string; runId: string }>()
  const route = parseCIRunRoute(repoId, runId)
  const backTo = `/${namespace}/projects/${projectKey}/ci`
  if (!route) return <CIRunNotFound backTo={backTo} />
  return <CIRunView repoId={route.repoId} runId={route.runId} backTo={backTo} />
}
