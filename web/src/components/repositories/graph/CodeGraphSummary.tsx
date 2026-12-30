import { useTranslation } from 'react-i18next'
import type { CodeGraphOutline } from '@/api/codeGraph'
import { counted, leavesOutGroups } from '@/utils/codeGraph'

/** Seven characters of a commit, as the repository's other pages show one. */
const short = (commit: string) => commit.slice(0, 7)

/**
 * What the graph holds, what it was built from, and what is missing. `drawing` says, beside a
 * drawing of all groups, how many of them it leaves out and whether it leaves out links.
 */
export function CodeGraphSummary({
  outline,
  drawing,
}: {
  outline: CodeGraphOutline
  drawing: { smallGroups: number; weakerLinks: boolean } | null
}) {
  const { t, i18n } = useTranslation()
  const { counts, last_error: failure } = outline
  const number = (count: number) => counted(count, i18n.language)
  const nodes = counts.files + counts.functions + counts.definitions
  const missing = outline.files - outline.files_read
  const cut = leavesOutGroups(outline)

  // As for any other error: the reader's language, else what the API says.
  const failureKey = failure && `errors.${failure.error_key}`
  const translated = failureKey && t(failureKey)
  const failureText = translated === failureKey ? failure?.message : translated

  return (
    <div className="space-y-1 text-sm text-gray-500 dark:text-gray-400">
      {nodes > 0 && (
        <p role="status" className="text-gray-600 dark:text-gray-300">
          {t('codeGraph.summary', {
            nodes: t('codeGraph.nodeCount', number(nodes)),
            groups: t('codeGraph.groupCount', number(counts.groups)),
            files: t('codeGraph.fileCount', number(outline.files_read)),
            commit: short(outline.commit),
            time: new Date(outline.built_at).toLocaleString(i18n.language, { dateStyle: 'medium', timeStyle: 'short' }),
          })}
        </p>
      )}
      {drawing && (drawing.smallGroups > 0 || drawing.weakerLinks || cut) && (
        <p>
          {[
            cut && t('codeGraph.truncatedGroups', number(outline.groups.length)),
            drawing.smallGroups > 0 && t('codeGraph.smallGroups', number(drawing.smallGroups)),
            drawing.weakerLinks && t('codeGraph.strongest'),
          ]
            .filter(Boolean)
            .join(' ')}
        </p>
      )}
      <p>
        {t('codeGraph.leftOut')}
        {missing > 0 && ` ${t('codeGraph.missingFiles', number(missing))}`}
      </p>
      {outline.behind && (
        <p role="status" className="text-amber-700 dark:text-amber-400">
          {failure
            ? `${t('codeGraph.behindFailed', { head: short(outline.head_commit) })} ${failureText}`
            : t('codeGraph.behind', { head: short(outline.head_commit) })}
        </p>
      )}
    </div>
  )
}
