import type { ReactElement } from 'react'
import { Check, X } from 'lucide-react'
import { bareToolName } from '@/utils/assistantRefresh'
import type { TranscriptItem } from '@/utils/assistantTranscript'

interface ToolCardProps {
  item: TranscriptItem
  /** Opens the screen a `show_screen` line names, by its title. Unset, that line is plain text like any other. */
  onOpenScreen?: (title: string) => void
}

/** One line for a tool the assistant ran: what it did and whether it worked. A `show_screen` line opens its screen. */
export function ToolCard({ item, onOpenScreen }: ToolCardProps): ReactElement {
  const label = item.summary || item.tool || ''
  const title = item.summary
  if (onOpenScreen && !item.isError && item.tool && bareToolName(item.tool) === 'show_screen' && title) {
    return (
      <button
        type="button"
        onClick={() => onOpenScreen(title)}
        className="flex w-full items-center gap-1.5 text-left text-xs text-gray-500 hover:text-indigo-600 hover:underline dark:text-gray-400 dark:hover:text-indigo-400"
        data-testid="assistant-tool"
      >
        <Check className="h-3.5 w-3.5 shrink-0" aria-hidden />
        <span className="truncate font-mono">{label}</span>
      </button>
    )
  }
  return (
    <div
      className={`flex items-center gap-1.5 text-xs ${item.isError ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'}`}
      data-testid="assistant-tool"
    >
      {item.isError ? <X className="h-3.5 w-3.5 shrink-0" aria-hidden /> : <Check className="h-3.5 w-3.5 shrink-0" aria-hidden />}
      <span className="truncate font-mono">{label}</span>
    </div>
  )
}
