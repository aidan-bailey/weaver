import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { diffMemory, diffStats, type DiffLine } from '@/utils/memoryDiff'

const LINE_STYLE: Record<DiffLine['kind'], string> = {
  add: 'bg-green-50 text-green-900 dark:bg-green-900/20 dark:text-green-200',
  del: 'bg-red-50 text-red-900 dark:bg-red-900/20 dark:text-red-200',
  same: 'text-gray-700 dark:text-gray-300',
}
const SIGN: Record<DiffLine['kind'], string> = { add: '+', del: '-', same: ' ' }

function Line({ line }: { line: DiffLine }) {
  return (
    <div className={`flex ${LINE_STYLE[line.kind]}`}>
      <span aria-hidden="true" className="w-10 shrink-0 select-none px-1 text-right text-gray-400 dark:text-gray-500">{line.oldNo ?? ''}</span>
      <span aria-hidden="true" className="w-10 shrink-0 select-none px-1 text-right text-gray-400 dark:text-gray-500">{line.newNo ?? ''}</span>
      <span aria-hidden="true" className="w-4 shrink-0 select-none text-center">{SIGN[line.kind]}</span>
      <span className="min-w-0 flex-1 whitespace-pre-wrap break-words pr-2">{line.text}</span>
    </div>
  )
}

/**
 * A unified line diff from `oldText` to `newText`, with a +N -M summary. Long unchanged runs
 * are folded behind an "N unchanged lines" button that expands in place. The expanded state is
 * component state: give the view a `key` per comparison so it starts folded again.
 */
export function MemoryDiffView({ oldText, newText }: { oldText: string; newText: string }) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState<ReadonlySet<number>>(new Set())
  const blocks = diffMemory(oldText, newText)
  const { added, removed } = diffStats(blocks)

  if (blocks.length === 0) {
    return <p className="text-sm text-gray-500 dark:text-gray-400">{t('memories.diff.none')}</p>
  }

  return (
    <div className="space-y-2 min-w-0">
      <p className="text-xs font-medium text-gray-600 dark:text-gray-300">
        <span className="text-green-700 dark:text-green-400">+{added}</span>{' '}
        <span className="text-red-700 dark:text-red-400">{'−'}{removed}</span>
      </p>
      <div className="overflow-x-auto rounded-lg border border-gray-200 dark:border-gray-700 font-mono text-xs leading-5">
        {blocks.map((block, i) =>
          block.kind === 'lines' || expanded.has(i) ? (
            <div key={i}>
              {block.lines.map((line, j) => (
                <Line key={j} line={line} />
              ))}
            </div>
          ) : (
            <button
              key={i}
              type="button"
              onClick={() => setExpanded((prev) => new Set(prev).add(i))}
              className="block w-full bg-gray-50 px-3 py-1 text-center text-gray-500 hover:bg-gray-100 dark:bg-gray-800/60 dark:text-gray-400 dark:hover:bg-gray-800 focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500"
            >
              {t('memories.diff.unchanged', { count: block.lines.length })}
            </button>
          ),
        )}
      </div>
    </div>
  )
}
