import { useCallback, useSyncExternalStore } from 'react'

/** Tailwind's `sm` breakpoint (v4 defaults: 40rem). Keep it in step with the `sm:` classes it stands beside. */
export const SM_MEDIA_QUERY = '(min-width: 40rem)'

/** Tailwind's `lg` breakpoint (v4 defaults: 64rem). Keep it in step with the `lg:` classes it stands beside. */
export const LG_MEDIA_QUERY = '(min-width: 64rem)'

/** Tailwind's `xl` breakpoint (v4 defaults: 80rem). Keep it in step with the `xl:` classes it stands beside. */
export const XL_MEDIA_QUERY = '(min-width: 80rem)'

/** A device with a mouse and keyboard: the rule the command palette's footer hints and the search fields' "/" hint follow. */
export const FINE_HOVER_MEDIA_QUERY = '(hover: hover) and (pointer: fine)'

/** Whether the media query matches now; re-renders when that changes. The first render already has the right value. */
export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (onChange: () => void) => {
      const list = window.matchMedia(query)
      list.addEventListener('change', onChange)
      return () => list.removeEventListener('change', onChange)
    },
    [query],
  )
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches)
}
