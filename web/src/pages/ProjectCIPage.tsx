import { useMemo } from 'react'
import { useParams } from 'react-router-dom'
import { CIRunsView } from '@/components/ci/CIRunsView'
import { useAuth } from '@/contexts/AuthContext'
import { useMembers } from '@/hooks/useProjects'
import { fromUrlSegment } from '@/utils/namespaceUrl'

/** The project's CI page: the CI of the GitHub repositories the project uses. */
export function ProjectCIPage() {
  const { namespace = 'd', projectKey = '' } = useParams<{ namespace: string; projectKey: string }>()
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey)
  const scope = useMemo(() => ({ project: [`${fromUrlSegment(namespace)}/${projectKey}`] }), [namespace, projectKey])
  const projectBase = `/${namespace}/projects/${projectKey}`

  const role = members?.find((m) => m.user_id === user?.id)?.role
  const canManage = role === 'owner' || role === 'admin' || user?.global_role === 'admin'

  return (
    <CIRunsView
      scope={scope}
      basePath={`${projectBase}/ci`}
      showNamespace={false}
      canManageHref={canManage ? `${projectBase}/settings?tab=repositories` : null}
    />
  )
}
