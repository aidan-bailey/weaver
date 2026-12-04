import type { MemoryVersionWithContent } from './memoryTypes'

export type WriteCheck =
  | { kind: 'ok' }
  | { kind: 'changed'; current: MemoryVersionWithContent }
  | { kind: 'gone' }
  | { kind: 'exists'; current: MemoryVersionWithContent }

/**
 * Decide whether a save may go ahead, given the file's freshly fetched head (null when the
 * file does not exist). An update needs the head to still be the version the editor opened;
 * a create needs the path to be free.
 */
export function decideWrite(
  intent: 'update' | 'create',
  expectedVersionId: string | null,
  fresh: MemoryVersionWithContent | null,
): WriteCheck {
  if (intent === 'create') return fresh ? { kind: 'exists', current: fresh } : { kind: 'ok' }
  if (!fresh) return { kind: 'gone' }
  if (fresh.id !== expectedVersionId) return { kind: 'changed', current: fresh }
  return { kind: 'ok' }
}
