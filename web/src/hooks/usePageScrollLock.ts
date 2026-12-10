import { useEffect } from 'react'
import { lockPageScroll } from '@/utils/scrollLock'

/** Holds the page behind an overlay still while `active`; see `lockPageScroll`. */
export function usePageScrollLock(active: boolean): void {
  useEffect(() => {
    if (!active) return
    return lockPageScroll()
  }, [active])
}
