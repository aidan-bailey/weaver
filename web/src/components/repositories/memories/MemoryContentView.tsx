import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { RepoMarkdown } from '@/components/repositories/code/RepoMarkdown'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { splitMemory } from '@/utils/memoryFrontmatter'
import { resolveMemoryLink } from '@/utils/memoryLinks'
import { memoriesPath } from '@/utils/memoryUrls'

type Mode = 'rendered' | 'raw'

/**
 * A memory version's content, read-only: the frontmatter as a definition list, then the body
 * rendered as markdown or raw. A file with no readable frontmatter has no list, and Raw shows
 * everything. The mode is component state: it lasts as long as the view stays mounted.
 *
 * `path` is the memory file's path. A relative link to another memory file opens it in the
 * Memories view; any other relative link opens in the repository's code viewer.
 */
export function MemoryContentView({
  content,
  defaultMode = 'rendered',
  path = '',
}: {
  content: string
  defaultMode?: Mode
  path?: string
}) {
  const { t } = useTranslation()
  const { projectKey = '', repoId = '' } = useParams()
  const { p } = useNamespacePath()
  const [mode, setMode] = useState<Mode>(defaultMode)
  const { frontmatter, body } = splitMemory(content)
  const base = p(`/projects/${projectKey}/repositories/${repoId}`)
  const dir = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : ''
  const resolveLink = (href: string) => {
    const target = resolveMemoryLink(path, href)
    return target === null ? null : memoriesPath(base, target)
  }

  const modes: Mode[] = ['rendered', 'raw']

  return (
    <div className="space-y-3 min-w-0">
      {frontmatter.status === 'ok' && frontmatter.fields.length > 0 && (
        <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1 text-sm rounded-lg bg-gray-50 dark:bg-gray-800/60 border border-gray-200 dark:border-gray-700 p-3">
          {frontmatter.fields.map((f, i) => (
            <div key={`${f.key}-${i}`} className="contents">
              <dt className="font-medium text-gray-500 dark:text-gray-400">{f.key}</dt>
              <dd className="text-gray-900 dark:text-gray-100 whitespace-pre-wrap break-words m-0">{f.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {frontmatter.status === 'none' && (
        <p className="text-xs text-gray-500 dark:text-gray-400">{t('memories.frontmatter.none')}</p>
      )}
      {frontmatter.status === 'malformed' && (
        <p className="text-xs text-amber-700 dark:text-amber-400">{t('memories.frontmatter.malformed')}</p>
      )}

      <div className="flex items-center justify-end">
        <div role="group" aria-label={t('memories.mode.label')} className="inline-flex rounded-md border border-gray-300 dark:border-gray-600 overflow-hidden text-xs">
          {modes.map((m) => (
            <button
              key={m}
              type="button"
              aria-pressed={mode === m}
              onClick={() => setMode(m)}
              className={`px-2.5 py-1 font-medium focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500 ${
                mode === m
                  ? 'bg-indigo-600 text-white'
                  : 'bg-white text-gray-700 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700'
              }`}
            >
              {t(`memories.mode.${m}`)}
            </button>
          ))}
        </div>
      </div>

      {mode === 'rendered' ? (
        <RepoMarkdown content={body} dir={dir} base={base} refParam={undefined} resolveLink={resolveLink} />
      ) : (
        <pre className="text-xs font-mono whitespace-pre-wrap break-words rounded-lg border border-gray-200 dark:border-gray-700 bg-gray-50 dark:bg-gray-800/60 p-3 text-gray-800 dark:text-gray-200">
          {content}
        </pre>
      )}
    </div>
  )
}
