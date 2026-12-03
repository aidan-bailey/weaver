import { useMemo } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CornerLeftUp, File, FileSymlink, Folder, GitCommitHorizontal } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Spinner } from '@/components/ui/Spinner'
import { CodeLines } from '@/components/repositories/code/CodeLines'
import { RepoMarkdown } from '@/components/repositories/code/RepoMarkdown'
import type { RepoTree, RepoTreeEntry } from '@/api/repoCode'
import { useRepoFile } from '@/hooks/useRepoCode'
import { highlightTokens } from '@/utils/highlight'
import { entryName, findReadme, isMarkdownPath, parentPath, repoViewerPath, sortEntries } from '@/utils/repoCode'
import { getLocalizedError } from '@/utils/apiError'
import { formatFileSize } from '@/utils/fileSize'

const ROW_CLASS = 'flex items-center gap-2 px-3 py-2 text-sm min-w-0'
const LINK_ROW_CLASS = `${ROW_CLASS} text-gray-900 dark:text-gray-100 hover:bg-gray-50 dark:hover:bg-gray-800/60`
const ICON_CLASS = 'h-4 w-4 shrink-0 text-gray-400'

/** The README below a folder's listing. A failure to load it shows inside the panel and leaves the listing alone. */
function ReadmePanel({
  readme,
  dir,
  repoId,
  base,
  refParam,
}: {
  readme: RepoTreeEntry
  dir: string
  repoId: string
  base: string
  refParam: string | undefined
}) {
  const { t } = useTranslation()
  const { data: file, error } = useRepoFile(repoId, refParam, readme.path, true)
  const content = file?.binary ? undefined : file?.content
  const markdown = isMarkdownPath(readme.path)
  const lines = useMemo(
    () => (content === undefined || markdown ? [] : highlightTokens(content, null)),
    [content, markdown],
  )

  let body = null
  if (error) {
    body = <p className="p-4 text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'repositories.code.loadFailed')}</p>
  } else if (content !== undefined) {
    body = markdown ? (
      <div className="p-4">
        <RepoMarkdown content={content} dir={dir} base={base} refParam={refParam} />
      </div>
    ) : (
      <div className="py-2">
        <CodeLines lines={lines} startLine={file?.start_line || 1} selectedLine={null} />
      </div>
    )
  } else if (!file) {
    body = <div className="flex justify-center py-6"><Spinner /></div>
  }

  return (
    <div className="mt-4 border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
      <h2 className="px-4 py-2 text-sm font-medium text-gray-900 dark:text-gray-100 border-b border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800/60">
        <Link to={repoViewerPath(base, 'blob', readme.path, refParam)} className="hover:underline">{entryName(readme.path)}</Link>
      </h2>
      {body}
    </div>
  )
}

/** The entries of one folder: a `..` row, then directories, then files, then the folder's README. */
export function FolderListing({
  tree,
  repoId,
  base,
  refParam,
}: {
  tree: RepoTree
  repoId: string
  base: string
  refParam: string | undefined
}) {
  const { t } = useTranslation()
  const entries = sortEntries(tree.entries)
  const readme = findReadme(tree.entries)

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
      {readme && <ReadmePanel readme={readme} dir={tree.path} repoId={repoId} base={base} refParam={refParam} />}
    </div>
  )
}
