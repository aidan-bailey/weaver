import type { ReactElement } from 'react'
import { Check, X } from 'lucide-react'
import type { TranscriptItem } from '@/utils/assistantTranscript'

/** One line for a tool the assistant ran: what it did and whether it worked. */
export function ToolCard({ item }: { item: TranscriptItem }): ReactElement {
  const label = item.summary || item.tool || ''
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
