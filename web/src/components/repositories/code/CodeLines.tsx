import { useEffect, useRef } from 'react'
import type { HlToken } from '@/utils/highlight'

/**
 * A file's lines as a table of line numbers and highlighted code. Every file character is rendered as React
 * text, never as markup. Long lines scroll sideways inside the container.
 */
export function CodeLines({
  lines,
  startLine,
  selectedLine,
  onSelectLine,
}: {
  lines: HlToken[][]
  /** The file line number of the first row in `lines`. */
  startLine: number
  selectedLine: number | null
  onSelectLine?: (n: number) => void
}) {
  const selectedRef = useRef<HTMLTableRowElement>(null)
  // A line the user just clicked is already on screen; scrolling it to the middle would jump the page.
  const clickedLine = useRef<number | null>(null)

  useEffect(() => {
    if (selectedLine === null) return
    if (clickedLine.current === selectedLine) {
      clickedLine.current = null
      return
    }
    selectedRef.current?.scrollIntoView({ block: 'center' })
  }, [lines, selectedLine])

  return (
    <div className="overflow-x-auto">
      <table className="w-full border-collapse font-mono text-xs leading-5 text-gray-900 dark:text-gray-100">
        <tbody>
          {lines.map((tokens, i) => {
            const n = startLine + i
            const selected = n === selectedLine
            return (
              <tr
                key={n}
                id={`L${n}`}
                ref={selected ? selectedRef : undefined}
                aria-selected={selected ? true : undefined}
                className={selected ? 'bg-yellow-100 dark:bg-yellow-900/30' : undefined}
              >
                <td className="w-px whitespace-nowrap select-none text-right align-top pl-3 pr-4">
                  <button
                    type="button"
                    className="font-mono text-gray-400 dark:text-gray-500 hover:text-gray-700 dark:hover:text-gray-300"
                    onClick={
                      onSelectLine
                        ? () => {
                            clickedLine.current = n
                            onSelectLine(n)
                          }
                        : undefined
                    }
                  >
                    {n}
                  </button>
                </td>
                <td className="whitespace-pre pr-4">
                  {tokens.length === 0
                    ? ' '
                    : tokens.map((tok, j) =>
                        tok.className === '' ? tok.text : <span key={j} className={tok.className}>{tok.text}</span>,
                      )}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
