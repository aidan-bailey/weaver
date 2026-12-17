import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { GlobalScope } from '@/api/global'
import { Tooltip } from '@/components/ui/Tooltip'
import { useLoomSettings } from '@/hooks/useAgentSession'
import { useAgentAccounts } from '@/hooks/useGlobal'
import { agentAccountLabel, usageStale } from '@/utils/agentSession'

/**
 * Each loom account's plan usage above the Agents list; nothing while loading, while the query is in error
 * (a 403 included; a failed refetch keeps its last data, which must not show) or with no accounts.
 */
export function AgentAccountBar({ scope }: { scope: GlobalScope }): ReactElement | null {
  const { t, i18n } = useTranslation()
  const { enabled } = useLoomSettings()
  const { data, dataUpdatedAt, isError } = useAgentAccounts(scope, enabled)
  if (isError || !data || data.accounts.length === 0) return null
  // The last successful fetch's time stands in for "now" (Date.now() in render is impure). It moves on with
  // every poll (30 s), and a failed poll hides the bar, so the bar never judges staleness by an old clock.
  const now = dataUpdatedAt
  return (
    <section aria-label={t('agents.accounts.label')} className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-600 dark:text-gray-300">
      {data.accounts.map((u) => {
        const stale = usageStale(u.at, data.usage_stale_after_s, now)
        const sampled = new Date(u.at)
        const asOf = Number.isNaN(sampled.getTime()) ? undefined : t('agents.accounts.at', { when: sampled.toLocaleString(i18n.language) })
        return (
          <Tooltip key={u.account} content={asOf} focusable>
            <span className={stale ? 'opacity-60' : undefined}>
              {agentAccountLabel({ name: u.account, isDefault: false, usage: u, stale }, t, now)}
            </span>
          </Tooltip>
        )
      })}
    </section>
  )
}
