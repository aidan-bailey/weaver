import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { ArrowUpRight } from 'lucide-react'
import { Tooltip } from '@/components/ui/Tooltip'

/**
 * The Open item link beside an Agents table row's title: the item's page with no query, so the dock follows the page
 * by its own rule. It is a sibling of the row's main link (a link in a link is invalid and would take the row's click)
 * and never shrinks, so the title is what truncates.
 */
export function AgentOpenItemLink({ to, displayId }: { to: string; displayId: string }) {
  const { t } = useTranslation()
  const label = t('assistant.openItem', { item: displayId })
  return (
    <Tooltip content={label} className="relative inline-flex shrink-0">
      <Link
        to={to}
        aria-label={label}
        data-testid="agent-row-open-item"
        className="-my-0.5 rounded-md p-1 text-gray-500 hover:bg-gray-100 dark:text-gray-400 dark:hover:bg-gray-800"
      >
        <ArrowUpRight className="h-4 w-4" aria-hidden />
      </Link>
    </Tooltip>
  )
}
