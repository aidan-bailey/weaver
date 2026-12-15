import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { Maximize2 } from 'lucide-react'
import { useDockHalves } from '@/hooks/useDock'
import { AGENT_WORKSPACE_PATH } from '@/utils/agentWorkspace'

// Button's `secondary` variant at size `sm`, on a Link.
const LINK_CLASS =
  'inline-flex items-center justify-center gap-1.5 px-2.5 py-1.5 text-xs font-medium rounded-md focus:outline-none focus:ring-2 focus:ring-offset-2 dark:focus:ring-offset-gray-900 bg-white text-gray-700 border border-gray-300 hover:bg-gray-50 focus:ring-indigo-500 dark:bg-gray-800 dark:text-gray-200 dark:border-gray-600 dark:hover:bg-gray-700'

/** A link from the Agents table pages to the Agents workspace, shown where the dock has the user's agents or the assistant. */
export function AgentWorkspaceLink() {
  const { t } = useTranslation()
  const { agents, assistant } = useDockHalves()
  if (!agents && !assistant) return null
  return (
    <Link to={AGENT_WORKSPACE_PATH} className={LINK_CLASS}>
      <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
      {t('agentWorkspace.title')}
    </Link>
  )
}
