import type { CSSProperties } from 'react'

/**
 * The classes of a right-hand dock's `<aside>`, shared by the assistant and the Agents dock: a
 * column at lg and up, an overlay below. Its width comes from `--dock-w` (see `dockWidthStyle`).
 */
export const DOCK_ASIDE_CLASS =
  'fixed bottom-0 right-0 top-(--app-header-h) z-40 flex w-full flex-col pb-(--safe-bottom) pr-(--safe-right) border-l border-gray-200 bg-white shadow-xl sm:w-(--dock-w) sm:max-w-[max(60vw,420px)] dark:border-gray-700 dark:bg-gray-900 lg:sticky lg:top-(--app-header-h) lg:z-auto lg:h-[calc(100dvh-var(--app-header-h))] lg:shrink-0 lg:self-start lg:shadow-none'

/** The inline style that sets a dock's width. */
export function dockWidthStyle(width: number): CSSProperties {
  return { '--dock-w': `${width}px` } as CSSProperties
}
