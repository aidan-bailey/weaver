interface ChangeCountsProps {
  added: number
  removed: number
  className?: string
}

/**
 * A change's size as `+N −N` (U+2212), each count only while above 0, with a plain space between them; nothing at
 * zero. The colours are `MemoryDiffView`'s summary's. Its text is its accessible name, so a tab that holds it reads
 * "Changes +3 −1".
 */
export function ChangeCounts({ added, removed, className }: ChangeCountsProps) {
  if (added <= 0 && removed <= 0) return null
  return (
    <span className={className}>
      {added > 0 && <span className="text-green-700 dark:text-green-400">+{added}</span>}
      {added > 0 && removed > 0 && ' '}
      {removed > 0 && <span className="text-red-700 dark:text-red-400">{'−'}{removed}</span>}
    </span>
  )
}
