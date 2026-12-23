import { BOARD_PAGE_CLASS } from '@/components/workitems/WorkItemBoard'

/**
 * The root of a page that shows a board, with a Load more button under it where the list has another page (`paged`).
 * With the button it fills the window as `BOARD_PAGE_CLASS` does, and is taller, so that the page scrolls, where a
 * short window has no room for the board's least height and the button: the columns would lie over the button and take
 * its clicks. Without the button that least height may use the page's bottom padding, so the page must not grow by it.
 */
export function boardPageClass(paged: boolean): string {
  return paged ? `${BOARD_PAGE_CLASS} lg:min-h-min` : BOARD_PAGE_CLASS
}

/** Around the board on such a page, as the root's direct child. It is never shorter than the board, a banner included. */
export const PAGED_BOARD_CLASS = 'lg:flex lg:grow lg:basis-0 lg:flex-col'
