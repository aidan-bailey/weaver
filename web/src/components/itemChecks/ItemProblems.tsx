import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import { AlertTriangle } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import type { ItemFinding } from '@/api/itemChecks'
import { useDismissFinding, useItemChecksOn, useItemFindings, useRestoreFinding } from '@/hooks/useItemChecks'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { getLocalizedError } from '@/utils/apiError'
import {
  failedChangeFor,
  findingKindKey,
  findingStatementKeys,
  problemsHeadingKey,
  splitFindings,
  type FindingChangeFailure,
} from '@/utils/itemChecks'

interface ItemProblemsProps {
  projectKey: string
  itemNumber: number
  readOnly: boolean
}

/**
 * The item page's Possible problems section: the open item check findings of
 * the item, with Dismiss, and the dismissed ones behind a toggle, with Restore.
 * Renders nothing while item checks is off, while loading, or with no findings.
 * Every piece of finding text is item text, drawn as plain text.
 */
export function ItemProblems({ projectKey, itemNumber, readOnly }: ItemProblemsProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const on = useItemChecksOn()
  const findings = useItemFindings(projectKey, itemNumber, on)
  const dismiss = useDismissFinding(projectKey, itemNumber)
  const restore = useRestoreFinding(projectKey, itemNumber)
  const [showDismissed, setShowDismissed] = useState(false)
  const [failure, setFailure] = useState<FindingChangeFailure | null>(null)
  // The findings' latest load time, for a failure that comes back after a refetch landed mid-request: dated by the
  // click's render, that refetch would hide it at once.
  const updatedAt = useRef(findings.dataUpdatedAt)
  useEffect(() => {
    updatedAt.current = findings.dataUpdatedAt
  }, [findings.dataUpdatedAt])

  if (!on) return null
  if (!findings.isError && (findings.isLoading || !findings.data || findings.data.length === 0)) return null

  const { open, dismissed } = splitFindings(findings.data ?? [])
  const busy = dismiss.isPending || restore.isPending

  // The failure shows under its finding's row until the findings are refetched or the toggle changes.
  async function change(findingId: string, run: () => Promise<void>) {
    setFailure(null)
    try {
      await run()
    } catch (error) {
      setFailure({ findingId, error, updatedAt: updatedAt.current })
    }
  }

  function renderRow(f: ItemFinding, isDismissed: boolean) {
    const [hereKey, thereKey] = findingStatementKeys(f.kind)
    const rowFailure = failedChangeFor(failure, f.id, findings.dataUpdatedAt)
    const statements: [string, string][] = [
      [hereKey, f.statement],
      [thereKey, f.other_statement],
    ]
    return (
      <li
        key={f.id}
        data-testid="item-problem"
        data-kind={f.kind}
        className={`px-3 py-2 text-sm space-y-1 ${isDismissed ? 'opacity-60' : ''}`}
      >
        <div className="flex items-center gap-2 flex-wrap">
          <AlertTriangle
            className={`h-4 w-4 shrink-0 ${f.confidence === 'high' ? 'text-amber-500' : 'text-gray-400 dark:text-gray-500'}`}
            aria-hidden="true"
          />
          <span className="text-gray-700 dark:text-gray-200">{t(findingKindKey(f.kind))}</span>
          {f.kind !== 'self_stale' && (
            <>
              <Link
                to={p(`/projects/${f.other.project_key}/items/${f.other.item_number}`)}
                className="group inline-flex items-center gap-2 min-w-0"
              >
                <span className="inline-flex items-center rounded-md px-2 py-0.5 text-xs font-bold transition-colors shrink-0 bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 group-hover:bg-indigo-200 dark:group-hover:bg-indigo-900/60">
                  {f.other.display_id}
                </span>
                <span className="truncate min-w-0 text-gray-700 dark:text-gray-300 group-hover:text-indigo-600 dark:group-hover:text-indigo-400">
                  {f.other.title}
                </span>
              </Link>
              <StatusBadge status={f.other.status} category={f.other.status_category} />
            </>
          )}
          {f.confidence === 'medium' && (
            <span className="text-xs rounded-md px-1.5 py-0.5 bg-gray-100 dark:bg-gray-700 text-gray-600 dark:text-gray-300">
              {t('itemChecks.problems.lessCertain')}
            </span>
          )}
          {!readOnly && (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="ms-auto"
              disabled={busy}
              data-testid={isDismissed ? 'item-problem-restore' : 'item-problem-dismiss'}
              onClick={() => change(f.id, () => (isDismissed ? restore : dismiss).mutateAsync(f.id))}
            >
              {t(isDismissed ? 'itemChecks.problems.restore' : 'itemChecks.problems.dismiss')}
            </Button>
          )}
        </div>
        {statements.map(([key, text]) =>
          text ? (
            <p key={key} className="text-xs text-gray-600 dark:text-gray-400 pl-6">
              {t('itemChecks.problems.quoted', { label: t(key), text })}
            </p>
          ) : null,
        )}
        {f.explanation && <p className="text-xs text-gray-600 dark:text-gray-400 pl-6">{f.explanation}</p>}
        {rowFailure && (
          <p role="alert" className="text-xs text-red-600 dark:text-red-400 pl-6">
            {getLocalizedError(rowFailure.error, t, 'itemChecks.problems.changeFailed')}
          </p>
        )}
      </li>
    )
  }

  return (
    <section
      data-testid="item-problems"
      className="rounded-lg border border-gray-200 dark:border-gray-700 bg-white dark:bg-gray-800/40"
    >
      <div className="px-3 py-2">
        <h2 className="text-sm font-medium text-gray-700 dark:text-gray-200">
          {t(problemsHeadingKey(open.length, dismissed.length), { n: open.length })}
        </h2>
        <p className="text-xs text-gray-500 dark:text-gray-400">{t('itemChecks.problems.source')}</p>
      </div>
      {findings.isError && (
        <p role="alert" className="px-3 pb-2 text-sm text-red-600 dark:text-red-400">
          {t('itemChecks.problems.loadFailed')}
        </p>
      )}
      {open.length > 0 && (
        <ul className="divide-y divide-gray-100 dark:divide-gray-700/60 border-t border-gray-100 dark:border-gray-700/60">
          {open.map((f) => renderRow(f, false))}
        </ul>
      )}
      {dismissed.length > 0 && (
        <div className="border-t border-gray-100 dark:border-gray-700/60">
          <button
            type="button"
            data-testid="item-problems-dismissed-toggle"
            aria-expanded={showDismissed}
            onClick={() => {
              setShowDismissed((v) => !v)
              setFailure(null)
            }}
            className="px-3 py-2 text-xs text-gray-500 dark:text-gray-400 hover:text-gray-700 dark:hover:text-gray-200"
          >
            {t('itemChecks.problems.dismissed', { count: dismissed.length })} ·{' '}
            {t(showDismissed ? 'itemChecks.problems.hide' : 'itemChecks.problems.show')}
          </button>
          {showDismissed && (
            <ul className="divide-y divide-gray-100 dark:divide-gray-700/60">{dismissed.map((f) => renderRow(f, true))}</ul>
          )}
        </div>
      )}
    </section>
  )
}
