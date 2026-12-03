import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CornerLeftUp, File, FileSymlink, Folder, GitCommitHorizontal } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import type { RepoTree } from '@/api/repoCode'
import { entryName, parentPath, repoViewerPath, sortEntries } from '@/utils/repoCode'
import { formatFileSize } from '@/utils/fileSize'

const ROW_CLASS = 'flex items-center gap-2 px-3 py-2 text-sm min-w-0'
const LINK_ROW_CLASS = `${ROW_CLASS} text-gray-900 dark:text-gray-100 hover:bg-gray-50 dark:hover:bg-gray-800/60`
const ICON_CLASS = 'h-4 w-4 shrink-0 text-gray-400'

/** The entries of one folder: a `..` row, then directories, then files. */
export function FolderListing({
  tree,
  base,
  refParam,
}: {
  tree: RepoTree
  /** Not used yet; the README below the listing reads its file with it. */
  repoId: string
  base: string
  refParam: string | undefined
}) {
  const { t } = useTranslation()
  const entries = sortEntries(tree.entries)

  return (
    <div>
      <ul className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700 overflow-hidden">
        {tree.path !== '' && (
          <li>
            <Link to={repoViewerPath(base, 'tree', parentPath(tree.path), refParam)} className={LINK_ROW_CLASS} aria-label={t('repositories.code.parentDir')}>
              <CornerLeftUp className={ICON_CLASS} aria-hidden="true" />
              <span aria-hidden="true">..</span>
            </Link>
          </li>
        )}
        {entries.length === 0 && (
          <li className={`${ROW_CLASS} text-gray-500 dark:text-gray-400`}>{t('repositories.code.emptyFolder')}</li>
        )}
        {entries.map((e) => {
          const name = entryName(e.path)
          if (e.type === 'submodule') {
            return (
              <li key={e.path} className={`${ROW_CLASS} text-gray-600 dark:text-gray-300`}>
                <GitCommitHorizontal className={ICON_CLASS} aria-hidden="true" />
                <span className="truncate">{name}</span>
                <Badge>{t('repositories.code.submodule')}</Badge>
              </li>
            )
          }
          const isDir = e.type === 'dir'
          const Icon = isDir ? Folder : e.type === 'symlink' ? FileSymlink : File
          return (
            <li key={e.path}>
              <Link to={repoViewerPath(base, isDir ? 'tree' : 'blob', e.path, refParam)} className={LINK_ROW_CLASS}>
                <Icon className={ICON_CLASS} aria-hidden="true" />
                <span className="truncate flex-1">{name}</span>
                {!isDir && e.size != null && (
                  <span className="shrink-0 text-xs text-gray-500 dark:text-gray-400">{formatFileSize(e.size)}</span>
                )}
              </Link>
            </li>
          )
        })}
      </ul>
      {tree.truncated && (
        <p className="mt-2 text-xs text-gray-500 dark:text-gray-400">{t('repositories.code.treeTruncated')}</p>
      )}
    </div>
  )
}
