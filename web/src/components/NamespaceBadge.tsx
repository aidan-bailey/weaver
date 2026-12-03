import { NamespaceIcon } from '@/components/NamespaceIcon'

interface NamespaceBadgeProps {
  slug: string
  name: string
  icon: string
  color: string
  /** Omit for something with no display ID, such as a repository. */
  displayId?: string
}

/** Where something lives: the namespace's icon and name, then the item's display ID if it has one (`personal · ADEVT-14`). */
export function NamespaceBadge({ slug, name, icon, color, displayId }: NamespaceBadgeProps) {
  return (
    <span className="inline-flex items-center gap-1.5 min-w-0 max-w-full text-xs text-gray-600 dark:text-gray-400" data-namespace={slug}>
      <NamespaceIcon icon={icon} color={color} className="h-3.5 w-3.5 shrink-0" />
      <span className="truncate">{name}</span>
      {displayId && (
        <>
          <span aria-hidden="true">&middot;</span>
          <span className="font-mono font-bold shrink-0">{displayId}</span>
        </>
      )}
    </span>
  )
}
