import { useEffect, useRef, useState } from 'react'
import { createTransientNotice, type TransientNotice } from '@/utils/transientNotice'

/** How long a saved notice stays. */
const NOTICE_MS = 3000

/** A notice value that goes back to `empty` after three seconds; a new `show` restarts the count, and unmounting stops it. */
export function useTransientNotice<T>(empty: T): [value: T, show: (value: T) => void, reset: () => void] {
  const [value, setValue] = useState<T>(empty)
  const notice = useRef<TransientNotice<T> | null>(null)
  if (notice.current === null) notice.current = createTransientNotice(empty, NOTICE_MS, setValue)
  useEffect(() => {
    const current = notice.current
    return () => current?.dispose()
  }, [])
  return [value, notice.current.show, notice.current.reset]
}
