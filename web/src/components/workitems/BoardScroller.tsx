import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { ChevronLeft, ChevronRight } from 'lucide-react'
import { columnScrollLeft, hiddenEnds, isRightToLeft } from '@/utils/sidewaysScroll'

const COLUMN_WIDTH = 304 // 288px (w-72) + 16px gap (gap-4 = 1rem)

const BUTTON_CLASS =
  'pointer-events-auto sticky top-1/2 -translate-y-1/2 flex items-center justify-center w-8 h-8 rounded-full bg-white/90 dark:bg-gray-800/90 border border-gray-200 dark:border-gray-600 shadow-md hover:bg-gray-100 dark:hover:bg-gray-700 text-gray-600 dark:text-gray-300 transition-colors'

interface BoardScrollerProps {
  /** How many columns the board has: the arrows are worked out again when it changes. */
  columnCount: number
  /** The columns, each `w-72`. */
  children: ReactNode
}

/**
 * A board's columns side by side, with an arrow at either end while columns are hidden there. The arrows go by
 * reading order, not by left and right, so a right-to-left board has its next column, and that arrow, on the left.
 * It must be a direct child of the board's root (`BOARD_ROOT_CLASS`), which it fills.
 */
export function BoardScroller({ columnCount, children }: BoardScrollerProps) {
  const { t } = useTranslation()
  const ref = useRef<HTMLDivElement>(null)
  const [hiddenBefore, setHiddenBefore] = useState(false)
  const [hiddenAfter, setHiddenAfter] = useState(false)

  const checkEnds = useCallback(() => {
    if (!ref.current) return
    const { before, after } = hiddenEnds(ref.current)
    setHiddenBefore(before)
    setHiddenAfter(after)
  }, [])

  useEffect(() => {
    const el = ref.current
    if (!el) return
    checkEnds()
    const sizes = new ResizeObserver(checkEnds)
    sizes.observe(el)
    return () => sizes.disconnect()
  }, [checkEnds, columnCount])

  /** To the start of the next or the previous column. */
  function scrollByColumn(step: 1 | -1) {
    const el = ref.current
    if (!el) return
    el.scrollTo({ left: columnScrollLeft(el.scrollLeft, step, COLUMN_WIDTH, isRightToLeft(el)), behavior: 'smooth' })
  }

  return (
    <>
      {hiddenBefore && (
        <div className="absolute start-0 top-0 bottom-0 z-20 pointer-events-none" style={{ width: 0 }}>
          <button type="button" aria-label={t('workitems.board.scrollLeft')} className={`${BUTTON_CLASS} ms-1`} onClick={() => scrollByColumn(-1)}>
            <ChevronLeft size={20} className="rtl:rotate-180" />
          </button>
        </div>
      )}
      {hiddenAfter && (
        <div className="absolute end-0 top-0 bottom-0 z-20 pointer-events-none" style={{ width: 0 }}>
          <button type="button" aria-label={t('workitems.board.scrollRight')} className={`${BUTTON_CLASS} -ms-9`} onClick={() => scrollByColumn(1)}>
            <ChevronRight size={20} className="rtl:rotate-180" />
          </button>
        </div>
      )}
      <div ref={ref} onScroll={checkEnds} className="overflow-x-auto pb-4 lg:min-h-80 lg:grow lg:basis-0">
        {/* At least as tall as the scrolling box, so a short column is a drop target all the way down. */}
        <div className="flex min-h-full gap-4">{children}</div>
      </div>
    </>
  )
}
