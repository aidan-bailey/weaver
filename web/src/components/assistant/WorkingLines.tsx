import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { ShieldQuestion } from 'lucide-react'
import type { AssistantRunningTool } from '@/api/assistantTypes'
import { Spinner } from '@/components/ui/Spinner'

interface WorkingLinesProps {
  tools: AssistantRunningTool[]
  approvalWaits: boolean
  /** The reply's text is streaming, which shows by itself that it works. */
  replying: boolean
  /** The agent's name when it is not the Assistant. */
  agentName?: string
}

const LINE = 'flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400'

/** What the assistant does while a turn runs, under the transcript: the approval it waits for, else each running tool, else that it works. */
export function WorkingLines({ tools, approvalWaits, replying, agentName }: WorkingLinesProps): ReactElement | null {
  const { t } = useTranslation()
  // The tool an approval gates is announced as started too, and nothing says which one it is, so no tool line shows.
  if (approvalWaits) {
    return (
      <div className={LINE} data-testid="assistant-waits-approval">
        <ShieldQuestion className="h-4 w-4 shrink-0" aria-hidden />
        {t('assistant.waitsApproval')}
      </div>
    )
  }
  if (tools.length > 0) {
    return (
      <div className="space-y-1">
        {tools.map((tool) => (
          <div key={tool.tool_use_id} className={LINE} data-testid="assistant-running-tool">
            <Spinner size="sm" className="shrink-0" />
            <span className="truncate font-mono">{tool.summary || tool.tool}</span>
          </div>
        ))}
      </div>
    )
  }
  if (replying) return null
  return (
    <div className={LINE} data-testid="assistant-working">
      <Spinner size="sm" />
      {agentName === undefined ? t('assistant.thinking') : t('assistant.agentThinking', { agent: agentName })}
    </div>
  )
}
