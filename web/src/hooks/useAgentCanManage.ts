import { useAuth } from '@/contexts/AuthContext'
import { useMembers } from '@/hooks/useProjects'
import { agentRoleCanManage } from '@/utils/agentDock'

/**
 * Whether the user may manage the project's agents (answer, reply, land), and whether their role is known yet.
 * The API answers and sends for the same roles.
 */
export function useAgentCanManage(projectKey: string, namespace?: string): { canManage: boolean; roleKnown: boolean } {
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey, namespace)
  const globalAdmin = user?.global_role === 'admin'
  const myRole = members?.find((m) => m.user_id === user?.id)?.role ?? (globalAdmin ? 'owner' : null)
  const canManage = agentRoleCanManage(myRole, globalAdmin)
  // Until the members load, the user's role is unknown: the asks and reply box show disabled, so a
  // member never sees the read-only line flash.
  const roleKnown = globalAdmin || members !== undefined
  return { canManage, roleKnown }
}
