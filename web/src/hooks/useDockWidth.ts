import { useState } from 'react'
import { usePreference, useSetPreference } from '@/hooks/usePreferences'
import { ASSISTANT_DEFAULT_WIDTH, clampAssistantWidth } from '@/utils/assistantWidth'

/**
 * A right-hand dock's width, kept in the user's preference `prefKey`. The width follows the user like
 * the open state; while dragging, the local value leads so the dock tracks the pointer without waiting
 * on the API. `onResize` shows a width, `onCommit` keeps it, `onReset` keeps the default.
 */
export function useDockWidth(prefKey: string): {
  width: number
  onResize: (w: number) => void
  onCommit: (w: number) => void
  onReset: () => void
} {
  const { data: widthPref } = usePreference<number>(prefKey)
  const { mutate: savePref } = useSetPreference()
  const [localWidth, setLocalWidth] = useState<number | null>(null)
  const width = clampAssistantWidth(localWidth ?? widthPref ?? ASSISTANT_DEFAULT_WIDTH, window.innerWidth)
  const onCommit = (w: number) => {
    setLocalWidth(w)
    savePref({ key: prefKey, value: w })
  }
  return { width, onResize: setLocalWidth, onCommit, onReset: () => onCommit(ASSISTANT_DEFAULT_WIDTH) }
}
