import { useQueryClient } from '@tanstack/react-query'
import { CornerDownRight, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Link } from 'react-router-dom'
import type { ParentSummary } from '@/api/workitems'
import type { WorkflowStatus } from '@/api/workflows'
import { Tooltip } from '@/components/ui/Tooltip'
import { StatusBadge } from '@/components/workitems/StatusBadge'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import { useUpdateWorkItem } from '@/hooks/useWorkItems'
import { getLocalizedError } from '@/utils/apiError'
import { middleClickProps, openInNewWindow } from '@/utils/middleClick'

interface ParentBreadcrumbProps {
  parent: ParentSummary
  projectKey: string
  itemNumber: number
  readOnly?: boolean
}

export function ParentBreadcrumb({ parent, projectKey, itemNumber, readOnly = false }: ParentBreadcrumbProps) {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const qc = useQueryClient()
  const updateMutation = useUpdateWorkItem(projectKey)

  const parentPath = p(`/projects/${parent.project_key}/items/${parent.item_number}`)
  const syntheticStatuses: WorkflowStatus[] = [
    {
      id: parent.status,
      name: parent.status,
      display_name: parent.status,
      category: (parent.status_category as WorkflowStatus['category']) || 'todo',
      position: 0,
      color: null,
    },
  ]

  function handleUnlink() {
    updateMutation.mutate(
      { itemNumber, input: { parent_id: null } },
      {
        onSuccess: () => {
          qc.invalidateQueries({ queryKey: ['projects', projectKey, 'items', itemNumber, 'events'] })
          qc.invalidateQueries({ queryKey: ['projects', parent.project_key, 'items', parent.item_number] })
          qc.invalidateQueries({ queryKey: ['projects', parent.project_key, 'items', parent.item_number, 'sub-items'] })
        },
      },
    )
  }

  return (
    <div className="mb-1.5">
      <nav aria-label={t('subItems.parentBreadcrumb')} className="group/parent inline-flex items-center gap-1.5 max-w-full min-w-0">
        <Link
          to={parentPath}
          {...middleClickProps(() => openInNewWindow(parentPath))}
          className="inline-flex items-center gap-1.5 min-w-0 rounded px-1.5 py-0.5 -mx-1.5 text-xs text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-800 hover:text-gray-800 dark:hover:text-gray-200 transition-colors"
        >
          <CornerDownRight className="h-3.5 w-3.5 shrink-0 text-gray-400 dark:text-gray-500" />
          <span className="font-mono font-semibold text-indigo-600 dark:text-indigo-400 shrink-0">
            {parent.display_id}
          </span>
          <span className="text-gray-400 dark:text-gray-500 shrink-0" aria-hidden="true">&middot;</span>
          <span className="truncate">{parent.title}</span>
        </Link>
        <span className="shrink-0 inline-flex">
          <StatusBadge status={parent.status} statuses={syntheticStatuses} />
        </span>
        {!readOnly && (
          <Tooltip content={t('subItems.unlinkTooltip')}>
            <button
              type="button"
              onClick={handleUnlink}
              disabled={updateMutation.isPending}
              aria-label={t('subItems.unlink')}
              className="inline-flex items-center justify-center w-5 h-5 rounded text-gray-400 hover:text-red-600 hover:bg-red-50 dark:text-gray-500 dark:hover:text-red-400 dark:hover:bg-red-900/30 transition-opacity can-hover:opacity-0 group-hover/parent:opacity-100 focus:opacity-100 disabled:opacity-50 shrink-0"
            >
              <X className="h-3.5 w-3.5" />
            </button>
          </Tooltip>
        )}
      </nav>
      {updateMutation.isError && (
        <p className="mt-1 text-xs text-red-600 dark:text-red-400">
          {getLocalizedError(updateMutation.error, t, 'workitems.detail.updateError')}
        </p>
      )}
    </div>
  )
}
