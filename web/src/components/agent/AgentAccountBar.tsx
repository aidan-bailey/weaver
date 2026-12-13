import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { GlobalScope } from '@/api/global'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { useAgentAccounts } from '@/hooks/useGlobal'
import { agentAccountLabel, usageStale } from '@/utils/agentSession'

/** Each loom account's plan usage above the Agents list; nothing while loading, on an error (a 403 included) or with no accounts. */
export function AgentAccountBar({ scope }: { scope: GlobalScope }): ReactElement | null {
  const { t } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data, dataUpdatedAt } = useAgentAccounts(scope, enabled)
  if (!data || data.accounts.length === 0) return null
  // The fetch time stands in for "now" when judging a stale sample (Date.now() in render is impure).
  const now = dataUpdatedAt
  return (
    <section aria-label={t('agents.accounts.label')} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-600 dark:text-gray-300">
      {data.accounts.map((u) => {
        const stale = usageStale(u.at, data.usage_stale_after_s, now)
        return (
          <span key={u.account} className={stale ? 'opacity-60' : undefined}>
            {agentAccountLabel({ name: u.account, isDefault: false, usage: u, stale }, t, now)}
          </span>
        )
      })}
    </section>
  )
}
