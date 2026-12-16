import { useParams } from 'react-router-dom'
import { CIRunNotFound, CIRunView } from '@/components/ci/CIRunView'
import { parseCIRunRoute } from '@/utils/ciRuns'

/** One CI run, reached from a namespace's or Global's CI page. */
export function GlobalCIRunPage() {
  const { namespace = 'd', repoId, runId } = useParams<{ namespace: string; repoId: string; runId: string }>()
  const route = parseCIRunRoute(repoId, runId)
  const backTo = `/${namespace}/ci`
  if (!route) return <CIRunNotFound backTo={backTo} />
  return <CIRunView repoId={route.repoId} runId={route.runId} backTo={backTo} />
}
