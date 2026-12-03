import { NamespaceIcon } from '@/components/NamespaceIcon'

interface NamespaceBadgeProps {
  slug: string
  name: string
  icon: string
  color: string
  displayId: string
}

/** Where an item lives: the namespace's icon and name, then the item's display ID (`personal · ADEVT-14`). */
export function NamespaceBadge({ slug, name, icon, color, displayId }: NamespaceBadgeProps) {
  return (
    <span className="inline-flex items-center gap-1.5 min-w-0 text-xs text-gray-600 dark:text-gray-400" data-namespace={slug}>
      <NamespaceIcon icon={icon} color={color} className="h-3.5 w-3.5 shrink-0" />
      <span className="truncate">{name}</span>
      <span aria-hidden="true">&middot;</span>
      <span className="font-mono font-bold shrink-0">{displayId}</span>
    </span>
  )
}
