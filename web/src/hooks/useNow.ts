import { useEffect, useState } from 'react'

/**
 * useNow: the time in milliseconds, read once on mount and again every `tickMs`. A render must not read the
 * clock itself (the `react-hooks/purity` lint), so a list that shows how long a row has waited reads it here
 * and passes it on.
 */
export function useNow(tickMs: number): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), tickMs)
    return () => clearInterval(timer)
  }, [tickMs])
  return now
}
