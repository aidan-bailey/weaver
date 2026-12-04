import { useCallback, useEffect, useState, type ReactNode } from 'react'
import { DiscardChangesModal } from '@/components/repositories/memories/DiscardChangesModal'

/**
 * Asks before throwing away unsaved work. `guard(action)` runs `action` at once when nothing is
 * dirty; otherwise it holds it and shows the discard prompt, and Discard runs it. `modal` is the
 * prompt: render it once. While dirty it also registers a `beforeunload` listener, so closing or
 * reloading the tab asks too.
 *
 * It does not use React Router's `useBlocker`, which needs a data router; the app mounts a plain
 * `<BrowserRouter>`. So the caller routes its own navigation through `guard`. Navigation outside
 * the caller (app sidebar, command palette, browser back) is not guarded.
 */
export function useDirtyGuard(dirty: boolean): { guard: (action: () => void) => void; modal: ReactNode } {
  // `run` is wrapped so a function stored in state is not mistaken for an updater.
  const [held, setHeld] = useState<{ run: () => void } | null>(null)

  useEffect(() => {
    if (!dirty) return
    const onBeforeUnload = (e: BeforeUnloadEvent) => {
      e.preventDefault()
      // Older browsers show the prompt only when returnValue is set.
      e.returnValue = ''
    }
    window.addEventListener('beforeunload', onBeforeUnload)
    return () => window.removeEventListener('beforeunload', onBeforeUnload)
  }, [dirty])

  const guard = useCallback(
    (action: () => void) => {
      if (dirty) setHeld({ run: action })
      else action()
    },
    [dirty],
  )

  const modal = (
    <DiscardChangesModal
      open={held !== null}
      onKeep={() => setHeld(null)}
      onDiscard={() => {
        const next = held
        setHeld(null)
        next?.run()
      }}
    />
  )
  return { guard, modal }
}
