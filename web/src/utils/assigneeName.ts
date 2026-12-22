import type { User } from '@/api/auth'
import type { ProjectMember } from '@/api/projects'

/**
 * The assignee an item's card names. `members` can lack the assignee (a list over several projects, or
 * someone who has left the project), and the item itself carries only an ID: then the signed-in user goes
 * by their own name and anyone else by "Someone else", never by "Unassigned".
 */
export function assigneeName(
  assigneeId: string | null | undefined,
  members: Pick<ProjectMember, 'user_id' | 'display_name'>[] | undefined,
  user: Pick<User, 'id' | 'display_name'> | null | undefined,
  t: (key: string) => string,
): string {
  if (!assigneeId) return t('userPicker.unassigned')
  const member = members?.find((m) => m.user_id === assigneeId)
  if (member) return member.display_name
  return user && user.id === assigneeId ? user.display_name : t('global.items.assigneeOther')
}
