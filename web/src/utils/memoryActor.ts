import type { TFunction } from 'i18next'
import type { MemoryUser } from './memoryTypes'

/**
 * Who made a version, as a name for a sentence: the user's display name, else the author
 * ("Claude", "Weaver curation"). A person whose account is gone is "a deleted user". An
 * author this client doesn't know shows as the raw value.
 */
export function actorName(v: { author: string; user: MemoryUser | null }, t: TFunction): string {
  if (v.user) return v.user.display_name
  if (v.author === 'claude') return t('memories.actor.claude')
  if (v.author === 'curation') return t('memories.actor.curation')
  if (v.author === 'human') return t('memories.deletedUser')
  return v.author
}
