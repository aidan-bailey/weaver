import { Link, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowLeft } from 'lucide-react'
import { AssistantAgentEditor } from '@/components/assistantAgents/AssistantAgentEditor'
import { Spinner } from '@/components/ui/Spinner'
import { useAssistantStatus } from '@/hooks/useAssistant'
import { useAdminAssistantAgent, useAssistantAgentOptions } from '@/hooks/useAssistantAgentAdmin'
import { getLocalizedError } from '@/utils/apiError'
import { isServerRouteKey } from '@/utils/assistantAgents'
import { effectiveModelSettings } from '@/utils/assistantModel'

/**
 * Admin › Assistant agents › one agent: the form at /admin/assistant-agents/new
 * and /admin/assistant-agents/:agentKey. It loads what the form needs, then
 * renders the editor keyed by the agent, so the editor's draft starts from
 * what loaded. It stays mounted while a query is in error.
 */
export function SystemAssistantAgentPage() {
  const { t } = useTranslation()
  const { agentKey } = useParams<{ agentKey: string }>()
  const options = useAssistantAgentOptions()
  // /admin/assistant-agents/options is the options route, not an agent: don't load it as one.
  const unknownKey = agentKey !== undefined && isServerRouteKey(agentKey)
  const agent = useAdminAssistantAgent(unknownKey ? undefined : agentKey)
  // The agents' default model and effort, as the Features card shows them.
  const { data: status } = useAssistantStatus(true)
  const defaults = status ? effectiveModelSettings(status) : undefined

  const loading = !unknownKey && (options.isLoading || (agentKey !== undefined && agent.isLoading))
  // A refetch that fails (a window focus while the API is away) keeps the data it had: show the
  // error only when nothing loaded, or the editor unmounts and drops the draft without asking.
  const optionsError = options.data ? null : options.error
  const agentError = agentKey !== undefined && !agent.data ? agent.error : null
  const error = optionsError ?? agentError
  const message = unknownKey ? t('errors.assistant_agent_unknown') : getLocalizedError(error, t, 'assistantAgents.form.loadFailed')

  if (loading) {
    return (
      <div className="flex justify-center py-12">
        <Spinner />
      </div>
    )
  }
  if (unknownKey || error || !options.data || (agentKey !== undefined && !agent.data)) {
    return (
      <div className="max-w-3xl mx-auto space-y-4">
        <Link
          to="/admin/assistant-agents"
          className="inline-flex items-center gap-1 text-sm text-gray-500 hover:text-gray-700 dark:text-gray-400 dark:hover:text-gray-200"
        >
          <ArrowLeft className="h-4 w-4" aria-hidden="true" />
          {t('admin.sidebar.assistantAgents')}
        </Link>
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {message}
        </p>
      </div>
    )
  }
  return (
    <AssistantAgentEditor
      key={agentKey ?? 'new'}
      agent={agentKey !== undefined ? agent.data! : null}
      options={options.data}
      defaultModel={defaults?.model || undefined}
      defaultEffort={defaults?.effort || undefined}
    />
  )
}
