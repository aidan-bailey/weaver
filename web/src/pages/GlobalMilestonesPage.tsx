import { useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useGlobalMilestones } from '@/hooks/useGlobal'
import { useGlobalScope } from '@/hooks/useGlobalScope'
import { GlobalPageBody, GlobalPageHeader } from '@/components/GlobalPage'
import { MilestoneDueDate, MilestoneProgress } from '@/components/milestones/MilestoneProgress'
import { NamespaceIcon } from '@/components/NamespaceIcon'
import { groupByNamespace, projectPath } from '@/utils/globalView'

type MilestoneStatus = 'open' | 'closed'

export function GlobalMilestonesPage() {
  const { t } = useTranslation()
  const { isGlobal, scope, scopeLabel, selected, setSelected, namespaces } = useGlobalScope()
  const [status, setStatus] = useState<MilestoneStatus>('open')

  const query = useGlobalMilestones(scope, status)
  const milestones = useMemo(() => query.data?.pages.flatMap((page) => page.data) ?? [], [query.data])
  const groups = useMemo(() => groupByNamespace(milestones), [milestones])

  const statusButton = (value: MilestoneStatus, label: string, rounded: string) => {
    const active = status === value
    return (
      <button
        type="button"
        aria-pressed={active}
        className={`px-3 py-2 text-sm font-medium ${rounded} ${
          active ? 'bg-indigo-50 text-indigo-700 border-indigo-300 dark:bg-indigo-900/30 dark:text-indigo-300 dark:border-indigo-700' : 'bg-white text-gray-700 border-gray-300 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-300 dark:border-gray-600 dark:hover:bg-gray-700'
        }`}
        onClick={() => setStatus(value)}
      >
        {label}
      </button>
    )
  }

  return (
    <div className="space-y-4 p-6">
      <GlobalPageHeader
        title={t('global.milestones.title')}
        scopeLabel={scopeLabel}
        isGlobal={isGlobal}
        namespaces={namespaces}
        selected={selected}
        onSelectedChange={setSelected}
      >
        <div className="grid grid-cols-2 rounded-md shadow-sm shrink-0">
          {statusButton('open', t('milestones.statusOpen'), 'rounded-l-md border')}
          {statusButton('closed', t('milestones.statusClosed'), 'rounded-r-md border-t border-r border-b')}
        </div>
      </GlobalPageHeader>

      <GlobalPageBody
        isLoading={query.isLoading}
        error={query.error}
        errorKey="global.milestones.loadError"
        isEmpty={milestones.length === 0}
        emptyMessage={t('milestones.noMilestones')}
        hasNextPage={query.hasNextPage}
        isFetchingNextPage={query.isFetchingNextPage}
        onLoadMore={() => void query.fetchNextPage()}
      >
        <div className="space-y-6">
          {groups.map((group) => (
            <section key={group.slug} data-namespace={group.slug}>
              {isGlobal && (
                <h2 className="mb-2 flex items-center gap-2 text-sm font-medium text-gray-500 dark:text-gray-400">
                  <NamespaceIcon icon={group.rows[0].namespace_icon} color={group.rows[0].namespace_color} className="h-4 w-4 shrink-0" />
                  {group.rows[0].namespace_name}
                </h2>
              )}
              <ul className="border border-gray-200 dark:border-gray-700 rounded-lg divide-y divide-gray-200 dark:divide-gray-700">
                {group.rows.map((m) => (
                  <li key={m.id}>
                    <Link
                      to={`${projectPath(m.namespace_slug, m.project_key)}/milestones/${m.id}`}
                      className="block p-4 group hover:bg-gray-50 dark:hover:bg-gray-800/50 transition-colors"
                    >
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="text-lg font-semibold text-gray-900 dark:text-gray-100 group-hover:text-indigo-600 dark:group-hover:text-indigo-400">
                          {m.name}
                        </span>
                        <span className="text-xs text-gray-500 dark:text-gray-400">{m.project_name}</span>
                        {m.due_date && <MilestoneDueDate dueDate={m.due_date} isClosed={m.status === 'closed'} />}
                      </div>
                      <div className="mt-3">
                        <MilestoneProgress closed={m.closed_count} total={m.total_count} />
                      </div>
                    </Link>
                  </li>
                ))}
              </ul>
            </section>
          ))}
        </div>
      </GlobalPageBody>
    </div>
  )
}
