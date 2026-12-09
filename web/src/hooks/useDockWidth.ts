import { useState } from 'react'
import { useSetPreference } from '@/hooks/usePreferences'
import { ASSISTANT_DEFAULT_WIDTH, clampAssistantWidth } from '@/utils/assistantWidth'

/**
 * The dock's width: `saved` is the width read from the preferences (the dock's own, or the old dock's,
 * carried over by `dockPrefs`), and a kept width goes to `prefKey`. The width follows the user like
 * the open state; while dragging, the local value leads so the dock tracks the pointer without waiting
 * on the API. `onResize` shows a width, `onCommit` keeps it, `onReset` keeps the default.
 */
export function useDockWidth(prefKey: string, saved: number | null): {
  width: number
  onResize: (w: number) => void
  onCommit: (w: number) => void
  onReset: () => void
} {
  const { mutate: savePref } = useSetPreference()
  const [localWidth, setLocalWidth] = useState<number | null>(null)
  const width = clampAssistantWidth(localWidth ?? saved ?? ASSISTANT_DEFAULT_WIDTH, window.innerWidth)
  const onCommit = (w: number) => {
    setLocalWidth(w)
    savePref({ key: prefKey, value: w })
  }
  return { width, onResize: setLocalWidth, onCommit, onReset: () => onCommit(ASSISTANT_DEFAULT_WIDTH) }
}
