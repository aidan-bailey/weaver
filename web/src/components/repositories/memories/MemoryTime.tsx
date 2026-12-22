import { Tooltip } from '@/components/ui/Tooltip'
import { formatRelativeTime } from '@/utils/duration'

/** A relative time ("2h ago") whose tooltip shows the absolute time in the user's timezone. The API sends UTC. */
export function MemoryTime({ iso }: { iso: string }) {
  return (
    <Tooltip content={new Date(iso).toLocaleString()} position="bottom">
      <span className="whitespace-nowrap">{formatRelativeTime(iso)}</span>
    </Tooltip>
  )
}
