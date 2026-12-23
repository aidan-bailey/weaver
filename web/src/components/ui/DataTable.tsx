import { useEffect, useRef, useCallback, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { middleClickProps } from '@/utils/middleClick'

// The classes that hide a column, for its cells and for its `<col>`, which is `table-column`, not `table-cell`. Whole
// literals: Tailwind generates only classes it finds spelled out, so one built from parts is never emitted. The part of
// a key after the slash is the table's own width, read by a container query.
const HIDDEN_BELOW = {
  xl: { cell: 'hidden xl:table-cell', col: 'hidden xl:table-column' },
  'xl/46rem': { cell: 'hidden xl:@min-[46rem]:table-cell', col: 'hidden xl:@min-[46rem]:table-column' },
  'xl/52rem': { cell: 'hidden xl:@min-[52rem]:table-cell', col: 'hidden xl:@min-[52rem]:table-column' },
  '2xl': { cell: 'hidden 2xl:table-cell', col: 'hidden 2xl:table-column' },
  '2xl/59rem': { cell: 'hidden 2xl:@min-[59rem]:table-cell', col: 'hidden 2xl:@min-[59rem]:table-column' },
  '2xl/70rem': { cell: 'hidden 2xl:@min-[70rem]:table-cell', col: 'hidden 2xl:@min-[70rem]:table-column' },
} as const

export interface Column<T> {
  key: string
  header: string
  render: (row: T) => ReactNode
  className?: string
  width?: string
  sortKey?: string
  resizable?: boolean
  /** Hide this column on mobile (below sm breakpoint) */
  hiddenOnMobile?: boolean
  /**
   * Hide this column below the given breakpoint; wins over hiddenOnMobile. With a width after the slash, hide it above
   * the breakpoint too while the table is narrower than that, which the dock, the sidebar or a large font size makes it.
   */
  hiddenBelow?: keyof typeof HIDDEN_BELOW
}

interface DataTableProps<T> {
  columns: Column<T>[]
  data: T[]
  onRowClick?: (row: T) => void
  onRowMiddleClick?: (row: T) => void
  emptyMessage?: string
  sortBy?: string
  sortOrder?: 'asc' | 'desc'
  onSort?: (sortKey: string) => void
  activeRowIndex?: number
  resizable?: boolean
  columnWidths?: Record<string, number>
  onColumnResize?: (key: string, width: number) => void
  onColumnResetWidth?: (key: string) => void
  /** Show column headers on all screen sizes (default: hidden on mobile) */
  alwaysShowHeader?: boolean
}

const MIN_COL_WIDTH = 40

function SortIndicator({ active, direction }: { active: boolean; direction?: 'asc' | 'desc' }) {
  if (!active) {
    return (
      <svg className="w-3 h-3 shrink-0 text-gray-300 dark:text-gray-600" viewBox="0 0 10 14" fill="currentColor">
        <path d="M5 0L9 5H1L5 0Z" />
        <path d="M5 14L1 9H9L5 14Z" />
      </svg>
    )
  }
  if (direction === 'asc') {
    return (
      <svg className="w-3 h-3 shrink-0 text-indigo-600 dark:text-indigo-400" viewBox="0 0 10 7" fill="currentColor">
        <path d="M5 0L10 7H0L5 0Z" />
      </svg>
    )
  }
  return (
    <svg className="w-3 h-3 shrink-0 text-indigo-600 dark:text-indigo-400" viewBox="0 0 10 7" fill="currentColor">
      <path d="M5 7L0 0H10L5 7Z" />
    </svg>
  )
}

export function DataTable<T>({
  columns, data, onRowClick, onRowMiddleClick, emptyMessage,
  sortBy, sortOrder, onSort, activeRowIndex,
  resizable, columnWidths, onColumnResize, onColumnResetWidth,
  alwaysShowHeader,
}: DataTableProps<T>) {
  const { t } = useTranslation()
  const resolvedEmptyMessage = emptyMessage ?? t('common.noData')
  const activeRowRef = useRef<HTMLTableRowElement>(null)
  const resizingRef = useRef<{ key: string; startX: number; startWidth: number } | null>(null)
  const onResizeRef = useRef(onColumnResize)
  onResizeRef.current = onColumnResize

  useEffect(() => {
    if (activeRowIndex != null && activeRowIndex >= 0) {
      activeRowRef.current?.scrollIntoView({ block: 'nearest' })
    }
  }, [activeRowIndex])

  const handleResizeMove = useRef((e: MouseEvent) => {
    if (!resizingRef.current) return
    const { key, startX, startWidth } = resizingRef.current
    const diff = e.clientX - startX
    const newWidth = Math.max(MIN_COL_WIDTH, startWidth + diff)
    onResizeRef.current?.(key, newWidth)
  }).current

  const handleResizeEnd = useRef(() => {
    resizingRef.current = null
    document.removeEventListener('mousemove', handleResizeMove)
    document.removeEventListener('mouseup', handleResizeEnd)
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    // Swallow the click event that follows mouseup to prevent sort from firing
    document.addEventListener('click', suppressClick, true)
  }).current

  const suppressClick = useRef((e: MouseEvent) => {
    e.stopPropagation()
    e.preventDefault()
    document.removeEventListener('click', suppressClick, true)
  }).current

  useEffect(() => {
    return () => {
      document.removeEventListener('mousemove', handleResizeMove)
      document.removeEventListener('mouseup', handleResizeEnd)
      document.removeEventListener('click', suppressClick, true)
    }
  }, [handleResizeMove, handleResizeEnd, suppressClick])

  const handleResizeStart = useCallback((e: React.MouseEvent, colKey: string) => {
    e.preventDefault()
    e.stopPropagation()
    const th = (e.target as HTMLElement).closest('th')
    if (!th) return
    const startWidth = th.getBoundingClientRect().width
    resizingRef.current = { key: colKey, startX: e.clientX, startWidth }
    document.addEventListener('mousemove', handleResizeMove)
    document.addEventListener('mouseup', handleResizeEnd)
    document.body.style.cursor = 'col-resize'
    document.body.style.userSelect = 'none'
  }, [handleResizeMove, handleResizeEnd])

  function mobileHideClass(col: Column<T>): string {
    if (col.hiddenBelow) return HIDDEN_BELOW[col.hiddenBelow].cell
    return col.hiddenOnMobile ? 'hidden sm:table-cell' : ''
  }

  function colHideClass(col: Column<T>): string {
    if (col.hiddenBelow) return HIDDEN_BELOW[col.hiddenBelow].col
    return col.hiddenOnMobile ? 'hidden sm:table-column' : ''
  }

  function getColStyle(col: Column<T>): React.CSSProperties | undefined {
    if (columnWidths?.[col.key]) return { width: columnWidths[col.key] }
    if (col.width) return { width: col.width }
    return undefined
  }

  function isColResizable(col: Column<T>): boolean {
    return !!resizable && col.resizable !== false
  }

  return (
    <div className={`overflow-hidden ${columns.some((col) => col.hiddenBelow?.includes('/')) ? '@container' : ''}`}>
      <table className="w-full table-fixed sm:divide-y sm:divide-gray-200 sm:dark:divide-gray-700 sm:border-b sm:border-gray-200 sm:dark:border-gray-700">
        <colgroup>
          {columns.map((col) => (
            <col
              key={col.key}
              className={`${columnWidths?.[col.key] ? '' : (col.className ?? '')} ${colHideClass(col)}`}
              style={getColStyle(col)}
            />
          ))}
        </colgroup>
        <thead className={`${alwaysShowHeader ? '' : 'hidden sm:table-header-group'} bg-gray-50 dark:bg-gray-800 group/thead`}>
          <tr>
            {columns.map((col) => {
              const isSortable = !!col.sortKey && !!onSort
              const isActive = col.sortKey === sortBy
              const colResizable = isColResizable(col)
              return (
                <th
                  key={col.key}
                  style={getColStyle(col)}
                  className={`px-3 sm:px-6 py-3 text-left rtl:text-right text-xs font-medium text-gray-500 dark:text-gray-400 uppercase tracking-wider whitespace-nowrap ${columnWidths?.[col.key] ? '' : (col.className ?? '')} ${isSortable ? '[&&]:!pe-0 cursor-pointer select-none hover:text-gray-700 dark:hover:text-gray-200' : ''} ${colResizable ? 'relative' : ''} ${mobileHideClass(col)}`}
                  onClick={isSortable ? () => onSort!(col.sortKey!) : undefined}
                >
                  {/* A sortable header gives its end padding to the label, whatever a column's class says of it (`[&&]`
                      outweighs that class). The label shortens before the arrow leaves the cell, or wraps in a column
                      whose class lets it (so no `truncate`, which would forbid that). */}
                  <span className="inline-flex max-w-full items-center gap-1">
                    {isSortable ? <span className="overflow-hidden text-ellipsis">{col.header}</span> : col.header}
                    {isSortable && <SortIndicator active={isActive} direction={isActive ? sortOrder : undefined} />}
                  </span>
                  {colResizable && (
                    <div
                      className="absolute right-0.5 top-0 bottom-0 w-1.5 cursor-col-resize opacity-0 group-hover/thead:opacity-100 bg-indigo-300/40 hover:!bg-indigo-400/60 active:!bg-indigo-500/60 dark:bg-indigo-500/30 dark:hover:!bg-indigo-400/50 dark:active:!bg-indigo-500/50 transition-opacity z-10"
                      onMouseDown={(e) => handleResizeStart(e, col.key)}
                      onDoubleClick={(e) => {
                        e.stopPropagation()
                        onColumnResetWidth?.(col.key)
                      }}
                    />
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody className="bg-white dark:bg-gray-900 sm:divide-y sm:divide-gray-200 sm:dark:divide-gray-700">
          {data.length === 0 ? (
            <tr>
              <td colSpan={columns.length} className="px-6 py-12 text-center text-sm text-gray-500 dark:text-gray-400">
                {resolvedEmptyMessage}
              </td>
            </tr>
          ) : (
            data.map((row, i) => {
              const isActive = activeRowIndex === i
              return (
              <tr
                key={i}
                ref={isActive ? activeRowRef : undefined}
                data-active={isActive}
                onClick={() => onRowClick?.(row)}
                {...middleClickProps(onRowMiddleClick ? () => onRowMiddleClick(row) : undefined)}
                className={`group ${onRowClick ? 'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800' : ''} ${isActive ? 'ring-2 ring-inset ring-indigo-500 bg-indigo-50/50 dark:bg-indigo-900/20' : ''}`}
              >
                {columns.map((col) => (
                  <td key={col.key} className={`px-3 sm:px-6 py-4 whitespace-nowrap text-sm overflow-hidden ${columnWidths?.[col.key] ? '' : (col.className ?? '')} ${mobileHideClass(col)}`}>
                    {col.render(row)}
                  </td>
                ))}
              </tr>
              )
            })
          )}
        </tbody>
      </table>
    </div>
  )
}
