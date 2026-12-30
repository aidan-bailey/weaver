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

/** An estimate as the Properties panel writes and reads it: hours and minutes, never days ("36h", "1h 30m"). */
export function formatHoursMinutes(totalSeconds: number): string {
  const h = Math.floor(totalSeconds / 3600)
  const m = Math.floor((totalSeconds % 3600) / 60)
  if (h === 0) return `${m}m`
  if (m === 0) return `${h}h`
  return `${h}h ${m}m`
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
  if (fieldName === 'estimated_seconds' && /^\d+$/.test(value)) return formatHoursMinutes(Number(value))
  const prefix = translatedFields[fieldName]
  if (prefix) {
    return t(`${prefix}.${value}`, { defaultValue: value })
  }
  return value
}
