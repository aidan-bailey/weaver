import { useMembers } from '@/hooks/useProjects'
import { useAuth } from '@/contexts/AuthContext'

/** The caller's rights in a project: may change items; may manage shared saved searches. */
export function useProjectRole(projectKey: string): { canEdit: boolean; canManageShared: boolean } {
  const { user } = useAuth()
  const { data: members } = useMembers(projectKey)

  const currentUserRole = members?.find((m) => m.user_id === user?.id)?.role ?? (user?.global_role === 'admin' ? 'owner' : null)
  const canEdit = user?.global_role === 'admin' || (currentUserRole != null && currentUserRole !== 'viewer')
  const canManageShared = currentUserRole === 'owner' || currentUserRole === 'admin' || user?.global_role === 'admin'
  return { canEdit, canManageShared }
}
