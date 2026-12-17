import type { ReactElement } from 'react'
import type { AgentSession } from '@/api/agentSessions'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAgentCanManage } from '@/hooks/useAgentCanManage'
import { paneNamespace } from '@/utils/agentDock'
import { canCloseAgent } from '@/utils/agentSession'
import { CloseAgentButton } from './CloseAgentButton'

interface AgentRowCloseProps {
  session: AgentSession
  projectKey: string
  itemNumber: number
  /** The item's real namespace slug. */
  namespace: string
  displayId: string
}

/**
 * The Close session button of an Agents table's row. The table's rows carry no permission, so it reads the
 * viewer's role in the row's project (through paneNamespace, which the global table's other namespaces need).
 */
export function AgentRowClose({ session, projectKey, itemNumber, namespace, displayId }: AgentRowCloseProps): ReactElement | null {
  const { activeNamespace } = useNamespaceContext()
  const { canManage } = useAgentCanManage(projectKey, paneNamespace(namespace, activeNamespace?.slug))
  return (
    <CloseAgentButton
      projectKey={projectKey}
      itemNumber={itemNumber}
      namespace={namespace}
      displayId={displayId}
      show={canCloseAgent(session, canManage)}
      variant="text"
    />
  )
}
