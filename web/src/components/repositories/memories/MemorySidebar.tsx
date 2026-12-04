import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Folder, FileText, Sparkles } from 'lucide-react'
import { MemoryAuthorBadge } from '@/components/repositories/memories/MemoryAuthorBadge'
import { splitMemory } from '@/utils/memoryFrontmatter'
import { memoriesPath } from '@/utils/memoryUrls'
import { buildMemoryTree } from '@/utils/memoryTree'
import { formatRelativeTime } from '@/utils/duration'
import type { MemoryList } from '@/utils/memoryTypes'

const ROW = 'flex items-center gap-1.5 rounded-md px-2 py-1 text-sm min-w-0'
const ROW_IDLE = 'text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-gray-800'
const ROW_ACTIVE = 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'

/**
 * The memory file list: MEMORY.md pinned first, then the files by directory, with a Show deleted
 * checkbox. `currentPath` is '' for MEMORY.md. `newFileHref` is set only when the viewer can write
 * and the page can create a file.
 */
export function MemorySidebar({
  base,
  list,
  currentPath,
  showDeleted,
  onShowDeletedChange,
  newFileHref,
}: {
  base: string
  list: MemoryList | undefined
  currentPath: string
  showDeleted: boolean
  onShowDeletedChange: (show: boolean) => void
  newFileHref?: string
}) {
  const { t } = useTranslation()
  const rows = list ? buildMemoryTree(list.files, showDeleted ? list.deleted_files : []) : []
  const params: Record<string, string> = showDeleted ? { deleted: '1' } : {}

  return (
    <nav aria-label={t('memories.sidebar.label')} className="space-y-1">
      <Link
        to={memoriesPath(base, '', params)}
        aria-current={currentPath === '' ? 'page' : undefined}
        className={`${ROW} font-medium ${currentPath === '' ? ROW_ACTIVE : ROW_IDLE}`}
      >
        <Sparkles className="h-4 w-4 shrink-0" aria-hidden="true" />
        <span className="font-mono truncate">MEMORY.md</span>
        <span className="ml-auto shrink-0 rounded bg-gray-100 dark:bg-gray-700 px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide text-gray-500 dark:text-gray-300">
          {t('memories.generated')}
        </span>
      </Link>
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
        const description = front?.status === 'ok' ? front.description : ''
        const meta = row.file ?? row.deletedFile
        const when = row.file ? row.file.updated_at : row.deletedFile?.deleted_at
        return (
          <div key={`f:${row.path}`} className="relative group/row">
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
              {row.deleted && (
                <span className="shrink-0 rounded bg-red-100 dark:bg-red-900/40 px-1.5 py-0.5 text-[10px] font-medium text-red-700 dark:text-red-300">
                  {t('memories.deleted')}
                </span>
              )}
            </Link>
            {meta && when && (
              <span
                role="tooltip"
                className="pointer-events-none absolute left-2 right-2 top-full z-10 mt-0.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded opacity-0 group-hover/row:opacity-100 group-focus-within/row:opacity-100 transition-opacity break-words"
              >
                {description && <span className="block">{description}</span>}
                <span className="flex flex-wrap items-center gap-x-1.5">
                  <span>v{meta.version}</span>
                  <MemoryAuthorBadge author={meta.author} />
                  <span>{formatRelativeTime(when)}</span>
                </span>
                <span className="block text-gray-300">{new Date(when).toLocaleString()}</span>
              </span>
            )}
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
    </nav>
  )
}
