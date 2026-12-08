import { useState, type CSSProperties } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { AlertTriangle, Folder, FileText, ListChecks, Network, Sparkles } from 'lucide-react'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { Tooltip } from '@/components/ui/Tooltip'
import { backfillProgress } from '@/utils/memoryFacts'
import { splitMemory } from '@/utils/memoryFrontmatter'
import { memoriesPath } from '@/utils/memoryUrls'
import { buildMemoryTree } from '@/utils/memoryTree'
import { formatRelativeTime } from '@/utils/duration'
import type { MemoryList } from '@/utils/memoryTypes'

const ROW = 'flex items-center gap-1.5 rounded-md px-2 py-1 text-sm min-w-0'
const ROW_IDLE = 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
const ROW_ACTIVE = 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'

const TIP_WIDTH_PX = 256
const TIP_GAP_PX = 8

/**
 * Where a row's tooltip goes, in viewport coordinates. It is fixed-position, so it never adds to
 * the scrollable area of the list holding the row: beside the row when there is room, else under
 * it. A row in the lower half of the screen anchors the tooltip's bottom edge (to the row's bottom
 * beside it, to the row's top above it), so the tooltip grows upward and stays on screen.
 */
function tooltipStyle(rect: DOMRect): CSSProperties {
  const beside = window.innerWidth - rect.right - TIP_GAP_PX * 2 >= TIP_WIDTH_PX
  const left = beside
    ? rect.right + TIP_GAP_PX
    : Math.max(TIP_GAP_PX, Math.min(rect.left, window.innerWidth - TIP_WIDTH_PX - TIP_GAP_PX))
  const style: CSSProperties = { left, width: TIP_WIDTH_PX, maxWidth: `calc(100vw - ${TIP_GAP_PX * 2}px)` }
  if (rect.top > window.innerHeight / 2) style.bottom = window.innerHeight - (beside ? rect.bottom : rect.top - 4)
  else style.top = beside ? rect.top : rect.bottom + 4
  return style
}

/**
 * The memory file list: MEMORY.md pinned first, then the files by directory, with a Show deleted
 * checkbox. `currentPath` is '' for MEMORY.md, and `proposalsActive` or `graphActive` marks the
 * Proposals or Graph row (both shown when facts are on) in its place. `newFileHref` is set only
 * when the viewer can write and the page can create a file.
 */
export function MemorySidebar({
  base,
  list,
  currentPath,
  proposalsActive,
  graphActive,
  showDeleted,
  onShowDeletedChange,
  newFileHref,
}: {
  base: string
  list: MemoryList | undefined
  currentPath: string
  proposalsActive: boolean
  graphActive: boolean
  showDeleted: boolean
  onShowDeletedChange: (show: boolean) => void
  newFileHref?: string
}) {
  const { t } = useTranslation()
  // The row whose tooltip is showing: hovered or focused, and where to put the tooltip.
  const [tip, setTip] = useState<{ path: string; style: CSSProperties } | null>(null)
  const rows = list ? buildMemoryTree(list.files, showDeleted ? list.deleted_files : []) : []
  const tipRow = tip ? rows.find((r) => r.kind === 'file' && r.path === tip.path) : undefined
  const tipFile = tipRow?.kind === 'file' ? tipRow : undefined
  const tipMeta = tipFile?.file ?? tipFile?.deletedFile
  const tipWhen = tipFile?.file ? tipFile.file.updated_at : tipFile?.deletedFile?.deleted_at
  const tipFront = tipFile?.file ? splitMemory(tipFile.file.content).frontmatter : null
  const tipDescription = tipFront?.status === 'ok' ? tipFront.description : ''
  const params: Record<string, string> = showDeleted ? { deleted: '1' } : {}
  const backfill = backfillProgress(list?.facts ?? null)
  const indexActive = currentPath === '' && !proposalsActive && !graphActive

  return (
    <nav aria-label={t('memories.sidebar.label')} className="space-y-1">
      <Link
        to={memoriesPath(base, '', params)}
        aria-current={indexActive ? 'page' : undefined}
        className={`${ROW} font-medium ${indexActive ? ROW_ACTIVE : ROW_IDLE}`}
      >
        <Sparkles className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="font-mono truncate">MEMORY.md</span>
        <span className="ml-auto shrink-0 rounded bg-gray-100 dark:bg-gray-700 px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide text-gray-500 dark:text-gray-300">
          {t('memories.generated')}
        </span>
      </Link>
      {list?.facts && (
        <Link
          to={memoriesPath(base, '', { ...params, proposals: '1' })}
          aria-current={currentPath === '' && proposalsActive ? 'page' : undefined}
          className={`${ROW} font-medium ${currentPath === '' && proposalsActive ? ROW_ACTIVE : ROW_IDLE}`}
        >
          <ListChecks className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span className="truncate">{t('memories.proposals.title')}</span>
          <span className="ml-auto shrink-0 rounded bg-gray-100 dark:bg-gray-700 px-1.5 py-0.5 text-[10px] font-medium text-gray-600 dark:text-gray-300">
            {list.open_proposals}
          </span>
        </Link>
      )}
      {list?.facts && (
        <Link
          to={memoriesPath(base, '', { ...params, graph: '1' })}
          aria-current={currentPath === '' && graphActive ? 'page' : undefined}
          className={`${ROW} font-medium ${currentPath === '' && graphActive ? ROW_ACTIVE : ROW_IDLE}`}
        >
          <Network className="h-4 w-4 shrink-0" aria-hidden="true" />
          <span className="truncate">{t('memories.graph.title')}</span>
        </Link>
      )}
      {backfill && (
        <p role="status" className="px-2 text-xs text-gray-500 dark:text-gray-400">
          {t('memories.facts.backfill', { done: backfill.done, total: backfill.total })}
        </p>
      )}
      <hr className="border-gray-200 dark:border-gray-700 my-1" />

      {rows.map((row) => {
        const indent = { paddingLeft: `${0.5 + row.depth * 0.75}rem` }
        if (row.kind === 'dir') {
          return (
            <div
              key={`d:${row.path}`}
              style={indent}
              className="flex items-center gap-1.5 py-1 pr-2 text-xs font-medium text-gray-500 dark:text-gray-400 min-w-0"
            >
              <Folder className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{row.name}</span>
            </div>
          )
        }
        const active = row.path === currentPath
        const front = row.file ? splitMemory(row.file.content).frontmatter : null
        const title = front?.status === 'ok' && front.name !== '' && front.name !== row.name ? front.name : null
        return (
          <div
            key={`f:${row.path}`}
            onMouseEnter={(e) => setTip({ path: row.path, style: tooltipStyle(e.currentTarget.getBoundingClientRect()) })}
            onFocus={(e) => setTip({ path: row.path, style: tooltipStyle(e.currentTarget.getBoundingClientRect()) })}
            onMouseLeave={() => setTip(null)}
            onBlur={() => setTip(null)}
          >
            <Link
              to={memoriesPath(base, row.path, params)}
              aria-current={active ? 'page' : undefined}
              style={indent}
              className={`flex items-start gap-1.5 rounded-md py-1 pr-2 text-sm min-w-0 ${active ? ROW_ACTIVE : ROW_IDLE}`}
            >
              <FileText className="h-4 w-4 mt-0.5 shrink-0" aria-hidden="true" />
              <span className="min-w-0 flex-1">
                <span className={`block truncate ${row.deleted ? 'line-through text-gray-400 dark:text-gray-500' : ''}`}>{row.name}</span>
                {title && <span className="block truncate text-xs text-gray-500 dark:text-gray-400">{title}</span>}
              </span>
              {row.file && row.file.invalid_facts > 0 && (
                <Tooltip content={t('memories.facts.invalidCount', { count: row.file.invalid_facts })} position="right">
                  <span className="shrink-0 mt-0.5">
                    <AlertTriangle className="h-4 w-4 text-amber-500" aria-hidden="true" />
                    <span className="sr-only">{t('memories.facts.invalidCount', { count: row.file.invalid_facts })}</span>
                  </span>
                </Tooltip>
              )}
              {row.deleted && (
                <span className="shrink-0 rounded bg-red-100 dark:bg-red-900/40 px-1.5 py-0.5 text-[10px] font-medium text-red-700 dark:text-red-300">
                  {t('memories.deleted')}
                </span>
              )}
            </Link>
          </div>
        )
      })}

      <div className="pt-2 space-y-2">
        {newFileHref && (
          <Link
            to={newFileHref}
            className="block w-full text-center font-medium rounded-md px-2.5 py-1.5 text-xs bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700 dark:focus:ring-offset-gray-900"
          >
            {t('memories.newFile')}
          </Link>
        )}
        <label className="flex items-center gap-2 px-2 text-xs text-gray-600 dark:text-gray-300 cursor-pointer">
          <input
            type="checkbox"
            checked={showDeleted}
            onChange={(e) => onShowDeletedChange(e.target.checked)}
            className="rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
          />
          {t('memories.showDeleted')}
        </label>
      </div>
      {tipRow && tipMeta && tipWhen && (
        <span
          role="tooltip"
          style={tip?.style}
          className="pointer-events-none fixed z-20 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded break-words"
        >
          {tipDescription && <span className="block">{tipDescription}</span>}
          <span className="flex flex-wrap items-center gap-x-1.5">
            <span>v{tipMeta.version}</span>
            <MemoryAuthorBadge author={tipMeta.author} />
            <span>{formatRelativeTime(tipWhen)}</span>
          </span>
          <span className="block text-gray-300">{new Date(tipWhen).toLocaleString()}</span>
        </span>
      )}
    </nav>
  )
}
