import { BOARD_PAGE_CLASS } from '@/components/workitems/WorkItemBoard'

/**
 * The root of a page that shows a board with a Load more button under it. It fills the window as `BOARD_PAGE_CLASS`
 * does, and is taller, so that the page scrolls, where a short window has no room for the board's least height and the
 * button: the columns would lie over the button and take its clicks.
 */
export const PAGED_BOARD_PAGE_CLASS = `${BOARD_PAGE_CLASS} lg:min-h-min`

/** Around the board on such a page, as the root's direct child. Its 20rem are the least height of the board's columns. */
export const PAGED_BOARD_CLASS = 'lg:flex lg:min-h-80 lg:grow lg:basis-0 lg:flex-col'
