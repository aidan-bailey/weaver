import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ChevronRight, File, FileSymlink, Folder, FolderOpen, GitCommitHorizontal } from 'lucide-react'
import { Spinner } from '@/components/ui/Spinner'
import { useRepoTree } from '@/hooks/useRepoCode'
import { getLocalizedError } from '@/utils/apiError'
import { ancestorPaths, entryName, repoViewerPath, sortEntries } from '@/utils/repoCode'
import type { ViewerMode } from '@/utils/repoCode'

const ROW_CLASS = 'flex items-center gap-1 py-1 pr-2 text-sm min-w-0 rounded'
const ICON_CLASS = 'h-4 w-4 shrink-0 text-gray-400'
const NOTE_CLASS = 'py-1 pr-2 text-xs text-gray-500 dark:text-gray-400'
const INDENT_PX = 16
// A folder row's chevron button and gap; files and submodules pad by this much to line up with folder names.
const CHEVRON_PX = 22
const BASE_PAD_PX = 4

const indent = (depth: number) => ({ paddingLeft: BASE_PAD_PX + depth * INDENT_PX })

/** The folders that must be open to show an item: every ancestor, plus the folder itself when it is the one being viewed. */
function seedPaths(currentPath: string, mode: ViewerMode): string[] {
  return mode === 'tree' ? [...ancestorPaths(currentPath), currentPath] : ancestorPaths(currentPath)
}

/** A lazily loaded file tree: each open folder fetches its own listing, sharing the main pane's cache. */
export function RepoTreeSidebar({
  repoId,
  base,
  refParam,
  currentPath,
  mode,
}: {
  repoId: string
  base: string
  refParam: string | undefined
  currentPath: string
  mode: ViewerMode
}) {
  const { t } = useTranslation()
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(seedPaths(currentPath, mode)))

  // Navigating adds the new item's folders to what the user already opened; it never collapses any.
  const seedKey = `${refParam ?? ''}\0${mode}\0${currentPath}`
  const [lastSeedKey, setLastSeedKey] = useState(seedKey)
  if (lastSeedKey !== seedKey) {
    setLastSeedKey(seedKey)
    setExpanded((prev) => new Set([...prev, ...seedPaths(currentPath, mode)]))
  }

  const toggle = (path: string) =>
    setExpanded((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else next.add(path)
      return next
    })
  const expand = (path: string) => setExpanded((prev) => (prev.has(path) ? prev : new Set(prev).add(path)))

  return (
    <nav aria-label={t('repositories.code.fileTree')}>
      <TreeNode
        repoId={repoId}
        base={base}
        refParam={refParam}
        path=""
        depth={0}
        currentPath={currentPath}
        expanded={expanded}
        onToggle={toggle}
        onExpand={expand}
      />
    </nav>
  )
}

interface TreeNodeProps {
  repoId: string
  base: string
  refParam: string | undefined
  path: string
  depth: number
  currentPath: string
  expanded: Set<string>
  onToggle: (path: string) => void
  onExpand: (path: string) => void
}

/** The listing of one open folder; its subfolders render their own `TreeNode` when open. */
function TreeNode({ path, depth, ...ctx }: TreeNodeProps) {
  const { t } = useTranslation()
  const { repoId, base, refParam, currentPath, expanded, onToggle, onExpand } = ctx
  const { data, error, isLoading } = useRepoTree(repoId, refParam, path, true)

  if (isLoading) {
    return (
      <div role="status" className="flex items-center py-1" style={indent(depth)}>
        <Spinner size="sm" />
      </div>
    )
  }
  if (error) {
    return (
      <p role="alert" className={`${NOTE_CLASS} text-red-600 dark:text-red-400`} style={indent(depth)}>
        {getLocalizedError(error, t, 'repositories.code.loadFailed')}
      </p>
    )
  }
  if (!data) return null

  return (
    <>
      <ul>
        {sortEntries(data.entries).map((e) => {
          const name = entryName(e.path)
          const current = e.path === currentPath
          const rowClass = `${ROW_CLASS} ${current
            ? 'bg-indigo-50 text-indigo-700 font-medium dark:bg-indigo-900/30 dark:text-indigo-300'
            : 'text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-800'}`

          if (e.type === 'dir') {
            const open = expanded.has(e.path)
            return (
              <li key={e.path}>
                <div className={rowClass} style={indent(depth)}>
                  <button
                    type="button"
                    aria-label={name}
                    aria-expanded={open}
                    onClick={() => onToggle(e.path)}
                    className="shrink-0 p-1.5 -m-1 rounded text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
                  >
                    <ChevronRight className={`h-3.5 w-3.5 transition-transform ${open ? 'rotate-90' : ''}`} aria-hidden="true" />
                  </button>
                  <Link
                    to={repoViewerPath(base, 'tree', e.path, refParam)}
                    aria-current={current ? 'page' : undefined}
                    onClick={() => onExpand(e.path)}
                    className="flex items-center gap-1.5 min-w-0 flex-1"
                  >
                    {open ? <FolderOpen className={ICON_CLASS} aria-hidden="true" /> : <Folder className={ICON_CLASS} aria-hidden="true" />}
                    <span className="truncate">{name}</span>
                  </Link>
                </div>
                {open && <TreeNode path={e.path} depth={depth + 1} {...ctx} />}
              </li>
            )
          }

          const leafStyle = { paddingLeft: BASE_PAD_PX + depth * INDENT_PX + CHEVRON_PX }
          if (e.type === 'submodule') {
            return (
              <li key={e.path}>
                <div className={`${ROW_CLASS} text-gray-500 dark:text-gray-400`} style={leafStyle}>
                  <GitCommitHorizontal className={ICON_CLASS} aria-hidden="true" />
                  <span className="truncate">{name}</span>
                </div>
              </li>
            )
          }
          const Icon = e.type === 'symlink' ? FileSymlink : File
          return (
            <li key={e.path}>
              <Link
                to={repoViewerPath(base, 'blob', e.path, refParam)}
                aria-current={current ? 'page' : undefined}
                className={`${rowClass} gap-1.5`}
                style={leafStyle}
              >
                <Icon className={ICON_CLASS} aria-hidden="true" />
                <span className="truncate">{name}</span>
              </Link>
            </li>
          )
        })}
      </ul>
      {data.truncated && <p className={NOTE_CLASS} style={indent(depth)}>{t('repositories.code.treeTruncated')}</p>}
    </>
  )
}
