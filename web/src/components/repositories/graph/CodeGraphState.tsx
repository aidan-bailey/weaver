import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { RepoCodeState } from '@/components/repositories/code/RepoCodeState'
import { getErrorKey, getLocalizedError, isClientError } from '@/utils/apiError'
import { isCodeGraphFailure } from '@/utils/codeGraph'

function Panel({ children }: { children: ReactNode }) {
  return (
    <div
      role="status"
      className="flex flex-col items-center gap-3 border border-dashed border-gray-300 dark:border-gray-600 rounded-lg p-8 text-center text-sm text-gray-600 dark:text-gray-300"
    >
      {children}
    </div>
  )
}

/** An answer that didn't come, with a way to ask again. */
export function LoadError({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const { t } = useTranslation()
  return (
    <div role="alert" className="flex flex-wrap items-center gap-2 text-sm text-red-700 dark:text-red-400">
      <span>{getLocalizedError(error, t, 'codeGraph.loadFailed')}</span>
      <Button size="sm" variant="secondary" onClick={onRetry}>
        {t('codeGraph.retry')}
      </Button>
    </div>
  )
}

/** Why there is no code graph to show: `error` is what the API answered instead. */
export function CodeGraphState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const { t } = useTranslation()
  const key = getErrorKey(error)
  const message = getLocalizedError(error, t, 'codeGraph.loadFailed')

  if (key === 'code_graph_off') return <Panel><p>{message}</p></Panel>
  if (key === 'code_graph_not_ready') {
    return (
      <Panel>
        <Spinner />
        <p>{t('codeGraph.building')}</p>
      </Panel>
    )
  }
  if (isCodeGraphFailure(key)) {
    return (
      <Panel>
        <p>{message}</p>
        <p>{t('codeGraph.retries')}</p>
      </Panel>
    )
  }
  // The request names no branch, so this is a repository without a single commit.
  if (key === 'ref_not_found') return <Panel><p>{t('codeGraph.empty')}</p></Panel>
  // A lost connection or a failing server; nothing asks again by itself.
  if (key === undefined && !isClientError(error)) return <LoadError error={error} onRetry={onRetry} />
  return <RepoCodeState error={error} onRetry={onRetry} />
}
