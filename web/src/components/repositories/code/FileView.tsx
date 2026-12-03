import { useEffect, useMemo, useState } from 'react'
import { useLocation, useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { CopyButton } from '@/components/ui/CopyButton'
import { Spinner } from '@/components/ui/Spinner'
import { CodeLines } from '@/components/repositories/code/CodeLines'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { RepoMarkdown } from '@/components/repositories/code/RepoMarkdown'
import { useRepoFile } from '@/hooks/useRepoCode'
import { HIGHLIGHT_MAX_BYTES, HIGHLIGHT_MAX_LINES, highlightTokens, languageForPath } from '@/utils/highlight'
import { entryName, isMarkdownPath, parentPath, repoViewerPath } from '@/utils/repoCode'
import { formatFileSize } from '@/utils/fileSize'

const NOTE_CLASS = 'px-4 py-2 text-xs border-b'
const TOGGLE_CLASS = 'px-2.5 py-1 text-xs font-medium'

/** One file: a header, then its highlighted lines, its markdown preview, or a note on why it can't be shown. */
export function FileView({
  repoId,
  base,
  refParam,
  path,
  line,
  onError,
}: {
  repoId: string
  base: string
  refParam: string | undefined
  path: string
  line: number | null
  /** Called with the file read's error, and with null once there is none, for the wrong-mode redirect. */
  onError?: (err: unknown) => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const location = useLocation()
  const { data: file, error, refetch } = useRepoFile(repoId, refParam, path, true)
  const [previewChoice, setPreviewChoice] = useState<{ path: string; preview: boolean } | null>(null)

  useEffect(() => {
    onError?.(error)
    return () => onError?.(null)
  }, [error, onError])

  const content = file?.content
  const lines = useMemo(
    () => (content === undefined ? [] : highlightTokens(content, languageForPath(path))),
    [content, path],
  )

  if (error) {
    return (
      <RepoCodeState
        error={error}
        rootHref={repoViewerPath(base, 'tree', '', refParam)}
        defaultHref={base}
        onRetry={() => void refetch()}
      />
    )
  }
  if (!file) {
    return (
      <div className="flex items-center justify-center py-12">
        <Spinner />
      </div>
    )
  }

  const markdown = isMarkdownPath(path) && !file.binary && content !== undefined
  // The reader's choice holds for this file only; with no choice, a line anchor means Code and otherwise Preview.
  const preview = markdown && (previewChoice?.path === path ? previewChoice.preview : line === null)
  const plainLarge = lines.length > HIGHLIGHT_MAX_LINES || (content?.length ?? 0) > HIGHLIGHT_MAX_BYTES

  const toggle = (value: boolean, label: string) => (
    <button
      type="button"
      aria-pressed={preview === value}
      className={`${TOGGLE_CLASS} ${
        preview === value
          ? 'bg-gray-100 text-gray-900 dark:bg-gray-700 dark:text-gray-100'
          : 'text-gray-600 hover:bg-gray-50 dark:text-gray-400 dark:hover:bg-gray-800'
      }`}
      onClick={() => setPreviewChoice({ path, preview: value })}
    >
      {label}
    </button>
  )

  let body
  if (file.binary) {
    body = <p className="p-4 text-sm text-gray-500 dark:text-gray-400">{t('repositories.code.binary')} ({formatFileSize(file.size)})</p>
  } else if (file.total_lines === 0) {
    body = <p className="p-4 text-sm text-gray-500 dark:text-gray-400">{t('repositories.code.emptyFile')}</p>
  } else if (preview && content !== undefined) {
    body = (
      <div className="p-4">
        <RepoMarkdown content={content} dir={parentPath(path)} base={base} refParam={refParam} />
      </div>
    )
  } else {
    body = (
      <div className="py-2">
        <CodeLines
          lines={lines}
          startLine={file.start_line || 1}
          selectedLine={line}
          onSelectLine={(n) => navigate({ search: location.search, hash: `L${n}` }, { replace: true })}
        />
      </div>
    )
  }

  return (
    <div className="border border-gray-200 dark:border-gray-700 rounded-lg overflow-hidden">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2 border-b border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800/60 text-sm">
        <span className="font-medium text-gray-900 dark:text-gray-100 break-all">{entryName(path)}</span>
        {!file.binary && (
          <span className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.code.lines', { count: file.total_lines })}</span>
        )}
        <span className="text-xs text-gray-500 dark:text-gray-400">{formatFileSize(file.size)}</span>
        <span className="flex-1" />
        {markdown && (
          <div className="inline-flex rounded-md border border-gray-200 dark:border-gray-700 overflow-hidden divide-x divide-gray-200 dark:divide-gray-700">
            {toggle(true, t('repositories.code.preview'))}
            {toggle(false, t('repositories.code.code'))}
          </div>
        )}
        {!file.binary && content !== undefined && <CopyButton text={content} tooltip={t('repositories.code.copy')} />}
      </div>
      {file.truncated && (
        <p className={`${NOTE_CLASS} bg-yellow-50 text-yellow-800 border-yellow-200 dark:bg-yellow-900/20 dark:text-yellow-200 dark:border-yellow-800`}>
          {t('repositories.code.truncated', { start: file.start_line, end: file.end_line, total: file.total_lines })}
        </p>
      )}
      {plainLarge && !preview && !file.binary && (
        <p className={`${NOTE_CLASS} bg-gray-50 text-gray-600 border-gray-200 dark:bg-gray-800/60 dark:text-gray-400 dark:border-gray-700`}>
          {t('repositories.code.plainLarge')}
        </p>
      )}
      {body}
    </div>
  )
}
