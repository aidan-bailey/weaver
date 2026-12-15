import type { TFunction } from 'i18next'
import type { ProjectMember } from '@/api/projects'

/** Fields whose values are user UUIDs that should be resolved to display names */
const userFields = new Set(['assignee_id', 'reporter_id'])

/** Fields whose values should be translated via i18n */
const translatedFields: Record<string, string> = {
  status: 'workitems.statuses',
  priority: 'workitems.priorities',
  complexity: 'workitems.complexities',
  type: 'workitems.types',
  visibility: 'workitems.visibilities',
}

/**
 * The text an activity event shows for a field's old or new value. A value
 * with no translation (an old numeric complexity, say) shows as stored.
 */
export function resolveActivityValue(fieldName: string, value: string, members: ProjectMember[] | undefined, t: TFunction): string {
  if (userFields.has(fieldName) && members) {
    const member = members.find((m) => m.user_id === value)
    if (member) return member.display_name
  }
  const prefix = translatedFields[fieldName]
  if (prefix) {
    return t(`${prefix}.${value}`, { defaultValue: value })
  }
  return value
}
