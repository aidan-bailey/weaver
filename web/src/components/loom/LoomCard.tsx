import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { Badge } from '@/components/ui/Badge'
import { Spinner } from '@/components/ui/Spinner'
import { useLoomStatus } from '@/hooks/useAgentSession'
import { getLocalizedError } from '@/utils/apiError'

/** System Settings → Integrations: whether loom is configured and reachable, and the agent user. */
export function LoomCard(): ReactElement {
  const { t } = useTranslation()
  const { data: st, isLoading, error } = useLoomStatus()
  return (
    <section className="rounded-lg border border-gray-200 dark:border-gray-700 p-6 space-y-3" aria-labelledby="loom-title">
      <div>
        <h3 id="loom-title" className="text-base font-semibold text-gray-900 dark:text-gray-100">{t('loom.title')}</h3>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('loom.description')}</p>
      </div>
      {isLoading ? (
        <Spinner />
      ) : error ? (
        <p className="text-sm text-red-600 dark:text-red-400">{getLocalizedError(error, t, 'loom.loadFailed')}</p>
      ) : !st?.configured ? (
        <p className="text-sm text-gray-500 dark:text-gray-400">{t('loom.notConfigured')}</p>
      ) : (
        <dl className="grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-4 gap-y-2 text-sm">
          <dt className="text-gray-500 dark:text-gray-400">{t('loom.title')}</dt>
          <dd className="flex flex-wrap items-center gap-x-2 gap-y-1">
            {st.reachable ? <Badge color="green">{t('loom.reachable')}</Badge> : <Badge color="red">{t('loom.unreachable')}</Badge>}
            {st.error && <span className="text-xs text-gray-500 dark:text-gray-400">{t(`errors.${st.error}`)}</span>}
          </dd>
          <dt className="text-gray-500 dark:text-gray-400">{t('loom.agentUser')}</dt>
          <dd className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="min-w-0 wrap-anywhere font-mono text-xs text-gray-700 dark:text-gray-300">{st.agent_user.email}</span>
            {!st.agent_user.found ? (
              <Badge color="red">{t('loom.agentUserMissing')}</Badge>
            ) : st.agent_user.active ? (
              <Badge color="green">{t('loom.agentUserActive')}</Badge>
            ) : (
              <Badge color="yellow">{t('loom.agentUserInactive')}</Badge>
            )}
          </dd>
        </dl>
      )}
    </section>
  )
}
