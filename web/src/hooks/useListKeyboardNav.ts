import { useState, type Dispatch, type SetStateAction } from 'react'
import { useKeyboardShortcut } from '@/hooks/useKeyboardShortcut'

interface ListKeyboardNavOptions {
  /** Number of rows in the list. */
  count: number
  /** Whether the list is the visible view (false on the board). */
  enabled: boolean
  /** Called with the active row's index on Enter or `o`. */
  onOpen: (index: number) => void
}

/**
 * Keyboard navigation for a list: ArrowDown/`j` and ArrowUp/`k` move the active
 * row, Enter/`o` opens it and Escape clears it. Returns the active index (-1 for
 * none) and its setter, so a page can add its own keys (`x`, `#`) on top.
 */
export function useListKeyboardNav({ count, enabled, onOpen }: ListKeyboardNavOptions): [number, Dispatch<SetStateAction<number>>] {
  const [activeRow, setActiveRow] = useState(-1)

  useKeyboardShortcut([{ key: 'ArrowDown' }, { key: 'j' }], () => setActiveRow((prev) => Math.min(prev + 1, count - 1)), enabled)
  useKeyboardShortcut([{ key: 'ArrowUp' }, { key: 'k' }], () => setActiveRow((prev) => Math.max(prev - 1, 0)), enabled)
  useKeyboardShortcut([{ key: 'Enter' }, { key: 'o' }], () => {
    if (activeRow >= 0 && activeRow < count) onOpen(activeRow)
  }, activeRow >= 0)
  useKeyboardShortcut({ key: 'Escape' }, () => setActiveRow(-1), activeRow >= 0)

  return [activeRow, setActiveRow]
}
