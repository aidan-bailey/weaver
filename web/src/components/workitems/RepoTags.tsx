import { FolderGit2 } from 'lucide-react'
import { Tooltip } from '@/components/ui/Tooltip'
import type { WorkItemRepoSummary } from '@/api/workitems'

interface RepoTagsProps {
  repositories?: WorkItemRepoSummary[]
  maxVisible?: number
  isCompleted?: boolean
  className?: string
  /** Below 20rem of the nearest `@container` a tag keeps only its icon. Each tag gets a tooltip with the repository's name. */
  collapsible?: boolean
}

export function RepoTags({ repositories, maxVisible, isCompleted = false, className = '', collapsible = false }: RepoTagsProps) {
  if (!repositories || repositories.length === 0) return null

  const visible = maxVisible != null && repositories.length > maxVisible
    ? repositories.slice(0, maxVisible)
    : repositories
  const hidden = maxVisible != null && repositories.length > maxVisible
    ? repositories.slice(maxVisible)
    : []

  return (
    <span className={`inline-flex items-center gap-1 ${isCompleted ? 'opacity-40' : ''} ${className}`}>
      {visible.map((repo) => {
        const tag = (
          <span
            key={repo.id}
            className={`inline-flex items-center gap-1 rounded-full bg-gray-100 dark:bg-gray-700 px-2 py-0.5 text-xs font-medium text-gray-700 dark:text-gray-300 max-w-[140px] ${collapsible ? '@max-[20rem]:px-1.5' : ''}`}
          >
            <FolderGit2 className="w-3 h-3 shrink-0 text-gray-500 dark:text-gray-400" aria-hidden="true" />
            <span className={`truncate ${collapsible ? '@max-[20rem]:sr-only' : ''}`}>{repo.name}</span>
          </span>
        )
        return collapsible ? <Tooltip key={repo.id} content={repo.name}>{tag}</Tooltip> : tag
      })}
      {hidden.length > 0 && (
        <Tooltip content={hidden.map((r) => r.name).join(', ')}>
          <span className="inline-flex items-center rounded-full bg-gray-100 dark:bg-gray-700 px-2 py-0.5 text-xs font-medium text-gray-600 dark:text-gray-300">
            +{hidden.length}
          </span>
        </Tooltip>
      )}
    </span>
  )
}
