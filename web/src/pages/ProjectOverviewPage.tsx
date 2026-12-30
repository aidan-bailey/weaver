import { NavLink, useNavigate, useParams } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useNamespacePath } from '@/hooks/useNamespacePath'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import {
  LayoutDashboard,
  ClipboardList,
  Inbox,
  Target,
  Route,
  Settings,
} from 'lucide-react'
import { useAuth } from '@/contexts/AuthContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useProject, useMembers, useTypeWorkflows } from '@/hooks/useProjects'
import { useWorkItems } from '@/hooks/useWorkItems'
import { useProjectWorkflows } from '@/hooks/useWorkflows'
import { openStatusNames } from '@/utils/projectItemsParams'
import { pickDefaultWorkflow } from '@/utils/workflowSettings'
import { Avatar } from '@/components/ui/Avatar'
import { UserName } from '@/components/ui/UserName'
import { Spinner } from '@/components/ui/Spinner'
import { StatsTimelineChart } from '@/components/stats/StatsTimelineChart'

/** The item types each card counts. */
const cardTypes = {
  task: ['task'],
  ticket: ['ticket'],
  bug: ['bug'],
  other: ['feedback', 'epic'],
  total: ['task', 'ticket', 'bug', 'feedback', 'epic'],
}

/**
 * Gives the statuses in which an item of a type is open. The type's workflow decides, which may be the project's own and
 * may close items in a status that another leaves open; an item left in a status that workflow lacks goes by the others.
 * None until the workflows load, or when they can't.
 */
function useOpenStatuses(projectKey: string, defaultWorkflowId?: string) {
  const { data: workflows, isLoading: workflowsLoading } = useProjectWorkflows(projectKey)
  const { data: typeWorkflows, isLoading: typesLoading } = useTypeWorkflows(projectKey)
  const isLoading = workflowsLoading || typesLoading

  function openStatuses(type: string): string[] {
    if (isLoading || !workflows) return []
    const id = typeWorkflows?.find((m) => m.work_item_type === type)?.workflow_id
      ?? defaultWorkflowId
      ?? pickDefaultWorkflow(workflows)?.id
    const own = workflows.find((w) => w.id === id)?.statuses ?? []
    const known = new Set(own.map((s) => s.name))
    return openStatusNames([...own, ...workflows.flatMap((w) => w.statuses.filter((s) => !known.has(s.name)))]) ?? []
  }
  return { openStatuses, isLoading }
}

/** How many items of a type are in one of these statuses: the list's own total, since it answers with 100 rows at most. */
function useOpenCount(projectKey: string, type: string, status: string[]) {
  const { data, isLoading } = useWorkItems(projectKey, { limit: 1, status, type: [type] }, undefined, status.length > 0)
  return { count: data?.meta.total, isLoading }
}

export function ProjectOverviewPage() {
  const { t } = useTranslation()
  const { p } = useNamespacePath()
  const { projectKey } = useParams<{ projectKey: string }>()
  const navigate = useNavigate()
  const { user } = useAuth()
  const { guardRef, guardedNavigate } = useNavigationGuard()
  const { data: project } = useProject(projectKey ?? '')
  const { data: members, totalCount: membersTotalCount, isLoading: membersLoading } = useMembers(projectKey ?? '')
  const { openStatuses, isLoading: statusesLoading } = useOpenStatuses(projectKey ?? '', project?.default_workflow_id)

  const panels = [
    { key: 'task', label: t('projects.overview.tasks'), color: 'text-blue-700 dark:text-blue-400', iconBg: 'bg-blue-100 dark:bg-blue-900/30' },
    { key: 'ticket', label: t('projects.overview.tickets'), color: 'text-indigo-700 dark:text-indigo-300', iconBg: 'bg-indigo-100 dark:bg-indigo-900/30' },
    { key: 'bug', label: t('projects.overview.bugs'), color: 'text-red-700 dark:text-red-400', iconBg: 'bg-red-100 dark:bg-red-900/30' },
    { key: 'other', label: t('projects.overview.other'), color: 'text-yellow-700 dark:text-yellow-400', iconBg: 'bg-yellow-100 dark:bg-yellow-900/30' },
    { key: 'total', label: t('projects.overview.total'), color: 'text-gray-900 dark:text-gray-100', iconBg: 'bg-gray-200 dark:bg-gray-600' },
  ] as const

  const counts: Record<string, ReturnType<typeof useOpenCount>> = {
    task: useOpenCount(projectKey ?? '', 'task', openStatuses('task')),
    ticket: useOpenCount(projectKey ?? '', 'ticket', openStatuses('ticket')),
    bug: useOpenCount(projectKey ?? '', 'bug', openStatuses('bug')),
    feedback: useOpenCount(projectKey ?? '', 'feedback', openStatuses('feedback')),
    epic: useOpenCount(projectKey ?? '', 'epic', openStatuses('epic')),
  }

  function cardCount(types: string[]) {
    return types.reduce<number | undefined>((sum, type) => {
      const { count } = counts[type]
      return sum === undefined || count === undefined ? undefined : sum + count
    }, 0)
  }

  function navigateToItems(types: string[]) {
    const params = new URLSearchParams()
    const status = [...new Set(types.flatMap(openStatuses))]
    if (status.length) params.set('status', status.join(','))
    params.set('type', types.join(','))
    navigate(p(`/projects/${projectKey}/items?${params.toString()}`))
  }

  const loading = statusesLoading || Object.values(counts).some((c) => c.isLoading)

  const base = p(`/projects/${projectKey}`)
  const navItems = [
    { to: '', label: t('sidebar.overview'), icon: LayoutDashboard, end: true },
    { to: 'items', label: t('sidebar.items'), icon: ClipboardList, end: false },
    { to: 'queues', label: t('sidebar.queues'), icon: Inbox, end: false },
    { to: 'milestones', label: t('sidebar.milestones'), icon: Target, end: false },
    { to: 'workflows', label: t('sidebar.workflows'), icon: Route, end: false },
    { to: 'settings', label: t('sidebar.settings'), icon: Settings, end: false },
  ]

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      {/* Phone: the project's pages as a grid of icons. Three to a row, so a label never wraps or runs off the screen. */}
      <nav className="grid grid-cols-3 gap-1 sm:hidden">
        {navItems.map((item) => (
          <NavLink
            key={item.to}
            to={`${base}/${item.to}`}
            end={item.end}
            onClick={(e) => {
              if (guardRef.current?.()) {
                e.preventDefault()
                guardedNavigate(`${base}/${item.to}`)
              }
            }}
            className={({ isActive }) =>
              `flex min-w-0 flex-col items-center gap-1 rounded-md px-1 py-2.5 text-xs font-medium transition-colors ${
                isActive
                  ? 'bg-indigo-50 text-indigo-700 dark:bg-indigo-900/30 dark:text-indigo-300'
                  : 'text-gray-500 hover:bg-gray-50 dark:text-gray-400 dark:hover:bg-gray-800'
              }`
            }
          >
            <item.icon className="h-5 w-5 shrink-0" />
            <span className="max-w-full truncate">{item.label}</span>
          </NavLink>
        ))}
      </nav>

      <div>
        <h2 className="text-sm font-medium text-gray-500 dark:text-gray-400 uppercase tracking-wide mb-3">
          {t('projects.overview.openWorkItems')}
        </h2>
        {loading ? (
          <div className="flex items-center justify-center py-8">
            <Spinner />
          </div>
        ) : (
          <div className="grid grid-cols-3 sm:grid-cols-5 gap-3">
            {panels.map((panel) => (
              <button
                key={panel.key}
                onClick={() => navigateToItems(cardTypes[panel.key])}
                className="rounded-lg border border-gray-200 dark:border-gray-700 p-3 text-start hover:border-indigo-300 dark:hover:border-indigo-600 hover:shadow-md transition-all cursor-pointer"
              >
                <div className="flex items-center gap-1.5 mb-1">
                  <span className={`inline-block h-2 w-2 rounded-full ${panel.iconBg}`} />
                  <span className="text-xs font-medium text-gray-600 dark:text-gray-400">
                    {panel.label}
                  </span>
                </div>
                <p className={`text-2xl font-bold ${panel.color}`}>{cardCount(cardTypes[panel.key]) ?? '–'}</p>
              </button>
            ))}
          </div>
        )}
      </div>

      <StatsTimelineChart projectKey={projectKey ?? ''} />

      <div>
        <h2 className="text-sm font-medium text-gray-500 dark:text-gray-400 uppercase tracking-wide mb-3">
          {t('projects.overview.about')}
        </h2>
        <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-5">
          {project?.description ? (
            <div className="prose prose-sm dark:prose-invert max-w-none text-gray-700 dark:text-gray-300 break-words">
              <Markdown remarkPlugins={[remarkGfm]}>{project.description}</Markdown>
            </div>
          ) : (
            <p className="text-sm text-gray-400 dark:text-gray-500 italic">{t('projects.overview.noDescription')}</p>
          )}
        </div>
      </div>

      <div>
        <h2 className="text-sm font-medium text-gray-500 dark:text-gray-400 uppercase tracking-wide mb-3">
          {t('projects.overview.members')}
        </h2>
        <div className="rounded-lg border border-gray-200 dark:border-gray-700 p-4">
          {membersLoading ? (
            <Spinner />
          ) : !members || members.length === 0 ? (
            <p className="text-sm text-gray-400 dark:text-gray-500">{t('projects.overview.noMembers')}</p>
          ) : (
            <div className="flex flex-wrap gap-3 items-center">
              {members.map((member) => (
                <div key={member.user_id} className="flex min-w-0 max-w-full items-center gap-2">
                  <Avatar name={member.display_name} avatarUrl={member.avatar_url} agentIcon={member.agent_icon} size="sm" />
                  <div className="min-w-0">
                    <p className="text-sm font-medium text-gray-900 dark:text-gray-100 truncate">
                      <UserName name={member.display_name} user={member} />
                      {member.user_id === user?.id && <span className="ml-1 text-xs text-gray-400">({t('common.you')})</span>}
                    </p>
                    <p className="text-xs text-gray-500 dark:text-gray-400">{t(`projects.settings.roles.${member.role}`)}</p>
                  </div>
                </div>
              ))}
              {membersTotalCount != null && membersTotalCount > members.length && (
                <span className="text-sm text-gray-500 dark:text-gray-400">
                  {t('projects.settings.hiddenMembers', { count: membersTotalCount - members.length })}
                </span>
              )}
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
