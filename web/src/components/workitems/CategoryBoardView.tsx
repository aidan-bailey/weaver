import type { MouseEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { NamespaceBadge } from '@/components/NamespaceBadge'
import { PriorityBadge } from './PriorityBadge'
import { StatusBadge } from './StatusBadge'
import type { GlobalWorkItem } from '@/api/global'
import { categoryStatus } from '@/utils/globalItemsParams'
import { STATUS_CATEGORIES, groupByCategory, itemPath, type StatusCategory } from '@/utils/globalView'
import { isPlainLeftClick } from '@/utils/middleClick'

interface CategoryBoardViewProps {
  items: GlobalWorkItem[]
  /** Called for an unmodified left click; a middle or modified click follows the card's link. */
  onItemClick: (item: GlobalWorkItem) => void
}

const categoryDot: Record<StatusCategory, string> = {
  todo: 'bg-gray-400',
  in_progress: 'bg-blue-400',
  done: 'bg-green-400',
  cancelled: 'bg-red-400',
}

/** Items across projects in four columns, one per workflow category. Read-only: statuses differ per workflow, so a card can't be dropped on a category. */
export function CategoryBoardView({ items, onItemClick }: CategoryBoardViewProps) {
  const { t } = useTranslation()
  const byCategory = groupByCategory(items)

  return (
    <div className="flex gap-4 overflow-x-auto pb-4">
      {STATUS_CATEGORIES.map((category) => {
        const column = byCategory[category]
        const headingId = `board-column-${category}`
        const closed = category === 'done' || category === 'cancelled'
        return (
          <section key={category} aria-labelledby={headingId} className="min-w-[280px] w-72 shrink-0 p-2">
            <div className="flex items-center gap-2 mb-3 px-1">
              <span className={`w-2.5 h-2.5 rounded-full ${categoryDot[category]}`} aria-hidden="true" />
              <h3 id={headingId} className="text-sm font-medium text-gray-700 dark:text-gray-300">{t(`global.categories.${category}`)}</h3>
              <span className="text-xs text-gray-400 dark:text-gray-500">{column.length}</span>
            </div>
            <ul className="space-y-2">
              {column.map((item) => {
                const href = itemPath(item.namespace_slug, item.project_key, item.item_number)
                return (
                  <li key={item.id}>
                    <a
                      href={href}
                      onClick={(e: MouseEvent<HTMLAnchorElement>) => {
                        if (!isPlainLeftClick(e)) return
                        e.preventDefault()
                        onItemClick(item)
                      }}
                      className="block bg-white dark:bg-gray-800 rounded-lg border border-gray-200 dark:border-gray-700 p-3 shadow-sm hover:shadow-md"
                    >
                      <NamespaceBadge
                        slug={item.namespace_slug}
                        name={item.namespace_name}
                        icon={item.namespace_icon}
                        color={item.namespace_color}
                        displayId={item.display_id}
                      />
                      <p className={`mt-1 text-sm font-medium line-clamp-2 ${closed ? 'line-through text-gray-400 dark:text-gray-500' : 'text-gray-900 dark:text-gray-100'}`}>{item.title}</p>
                      <div className="mt-2 flex items-center gap-1.5 flex-wrap">
                        <StatusBadge status={item.status} statuses={categoryStatus(item.status, item.status_category)} />
                        <PriorityBadge priority={item.priority} />
                      </div>
                    </a>
                  </li>
                )
              })}
            </ul>
          </section>
        )
      })}
    </div>
  )
}
