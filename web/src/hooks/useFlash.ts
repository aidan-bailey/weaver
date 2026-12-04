import { useCallback, useEffect, useRef, useState } from 'react'

/**
 * A value that clears itself `ms` after it is set: the state behind an inline success check.
 * The timer is cleared on unmount and on each new `flash`.
 */
export function useFlash<T>(ms = 2000): [T | null, (value: T) => void] {
  const [value, setValue] = useState<T | null>(null)
  const timer = useRef<number | undefined>(undefined)

  useEffect(() => () => window.clearTimeout(timer.current), [])

  const flash = useCallback(
    (next: T) => {
      window.clearTimeout(timer.current)
      setValue(next)
      timer.current = window.setTimeout(() => setValue(null), ms)
    },
    [ms],
  )

  return [value, flash]
}
