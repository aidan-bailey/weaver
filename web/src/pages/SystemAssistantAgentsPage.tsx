import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ChevronRight, type LucideIcon } from 'lucide-react'
import type { AssistantAgentSummary } from '@/api/assistantAgents'
import { Badge } from '@/components/ui/Badge'
import { buttonClass } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { useAdminAssistantAgents } from '@/hooks/useAssistantAgentAdmin'
import { agentIcon } from '@/utils/agentIcons'
import { getLocalizedError } from '@/utils/apiError'
import { placeKeys, ruleLabelKeys } from '@/utils/assistantAgents'

/**
 * Admin › Agents: every agent, the chats' and the loom sessions', the built-in
 * Assistant first. The /admin route is limited to system admins, who manage
 * them; each row opens the agent's form.
 */
export function SystemAssistantAgentsPage() {
  const { t } = useTranslation()
  const { data: agents, isLoading, error } = useAdminAssistantAgents()

  return (
    <div className="max-w-4xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem] flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('admin.sidebar.assistantAgents')}</h2>
          <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('assistantAgents.description')}</p>
        </div>
        <Link to="/admin/assistant-agents/new" className={`${buttonClass()} shrink-0`}>
          {t('assistantAgents.new')}
        </Link>
      </div>
      {isLoading ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : error ? (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(error, t, 'assistantAgents.list.loadFailed')}
        </p>
      ) : (
        <ul
          aria-label={t('admin.sidebar.assistantAgents')}
          className="@container divide-y divide-gray-200 rounded-lg border border-gray-200 dark:divide-gray-700 dark:border-gray-700"
        >
          {(agents ?? []).map((agent) => (
            <li key={agent.key}>
              <AgentRow agent={agent} Icon={agentIcon(agent.icon)} />
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function AgentRow({ agent, Icon }: { agent: AssistantAgentSummary; Icon: LucideIcon }) {
  const { t } = useTranslation()
  const session = agent.place === 'session'
  const rule = ruleLabelKeys(agent.unattended_rule)
  const fallback = t('assistantAgents.list.default')
  const modelLine = agent.model || agent.effort ? `${agent.model || fallback} · ${agent.effort || fallback}` : fallback

  return (
    <Link
      to={`/admin/assistant-agents/${encodeURIComponent(agent.key)}`}
      className="flex items-center gap-4 px-4 py-3 hover:bg-gray-50 dark:hover:bg-gray-800/60"
    >
      <Icon className="h-5 w-5 shrink-0 text-indigo-600 dark:text-indigo-400" aria-hidden="true" />
      <div className="min-w-0 flex-1">
        {/* A name too long to share its line with the badges sends them under it, both together. */}
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
          <span className="max-w-full truncate font-medium text-gray-900 dark:text-gray-100">{agent.name}</span>
          <span className="flex shrink-0 gap-2 whitespace-nowrap">
            {agent.builtin && <Badge color="indigo">{t('assistantAgents.builtin')}</Badge>}
            <Badge color="gray">{t(placeKeys(agent.place ?? 'chat').label)}</Badge>
          </span>
        </div>
        <p className="truncate text-sm text-gray-500 dark:text-gray-400">{agent.description}</p>
      </div>
      <div className="hidden shrink-0 text-right text-xs text-gray-500 dark:text-gray-400 @xl:block">
        <p>
          <span className="font-mono">{agent.tool_set}</span>
          {!session && <> · {rule ? t(rule.label) : agent.unattended_rule}</>}
        </p>
        <p className="font-mono">{modelLine}</p>
      </div>
      <ChevronRight className="h-4 w-4 shrink-0 text-gray-400" aria-hidden="true" />
    </Link>
  )
}
