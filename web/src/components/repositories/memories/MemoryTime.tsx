import { formatRelativeTime } from '@/utils/duration'

/** A relative time ("2h ago") whose tooltip shows the absolute time in the user's timezone. The API sends UTC. */
export function MemoryTime({ iso }: { iso: string }) {
  return (
    <span className="relative group/time whitespace-nowrap">
      <span>{formatRelativeTime(iso)}</span>
      <span
        role="tooltip"
        className="pointer-events-none absolute left-0 top-full z-10 mt-1 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/time:opacity-100 transition-opacity"
      >
        {new Date(iso).toLocaleString()}
      </span>
    </span>
  )
}
