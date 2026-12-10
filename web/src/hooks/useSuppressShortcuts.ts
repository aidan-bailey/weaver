import { useEffect } from 'react'
import { useKeyboardShortcutContext } from '@/contexts/KeyboardShortcutContext'

/**
 * Turns the global keyboard shortcuts off while the calling component is mounted (and `active`),
 * as an open `Modal` does, for popovers that take keys of their own.
 */
export function useSuppressShortcuts(active = true) {
  const { incrementModalOpen, decrementModalOpen } = useKeyboardShortcutContext()
  useEffect(() => {
    if (!active) return
    incrementModalOpen()
    return decrementModalOpen
  }, [active, incrementModalOpen, decrementModalOpen])
}
