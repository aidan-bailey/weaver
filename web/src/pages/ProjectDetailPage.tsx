import { useParams, Routes, Route, Navigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useProject } from '@/hooks/useProjects'
import { useAuth } from '@/contexts/AuthContext'
import { Spinner } from '@/components/ui/Spinner'
import { WorkItemListPage } from './WorkItemListPage'
import { ProjectGraphPage } from './ProjectGraphPage'
import { WorkItemDetailPage } from './WorkItemDetailPage'
import { ProjectSettingsPage } from './ProjectSettingsPage'
import { ProjectOverviewPage } from './ProjectOverviewPage'
import { ProjectWorkflowsPage } from './ProjectWorkflowsPage'
import { MilestonesPage } from './MilestonesPage'
import { MilestoneDashboardPage } from './MilestoneDashboardPage'
import { RepositoryPage } from '@/pages/RepositoryPage'
import { RepositoryMemoriesPage } from '@/pages/RepositoryMemoriesPage'
import { ProjectRepositoriesPage } from './ProjectRepositoriesPage'
import { GitHubIssuesPage } from './GitHubIssuesPage'
import { GitHubIssuePage } from './GitHubIssuePage'
import { PullRequestPage } from './PullRequestPage'
import { PullRequestsPage } from './PullRequestsPage'
import { ProjectCIPage } from './ProjectCIPage'
import { ProjectCIRunPage } from './ProjectCIRunPage'
import { RepositoryPullRequestsPage } from './RepositoryPullRequestsPage'
import { RepositoryCodeGraphPage } from './RepositoryCodeGraphPage'
import { ProjectAgentsPage } from './ProjectAgentsPage'
import { QueuesPage } from './QueuesPage'
import { QueueSettingsPage } from './QueueSettingsPage'
import { TeamDetailPage } from './TeamDetailPage'
import { QueueWorkItemsPage } from './QueueWorkItemsPage'
import { PortalTicketListPage } from './PortalTicketListPage'
import { PortalTicketDetailPage } from './PortalTicketDetailPage'

export function ProjectDetailPage() {
  const { t } = useTranslation()
  const { namespace, projectKey } = useParams<{ namespace: string; projectKey: string }>()
  const { user } = useAuth()

  // Determine if the user is a customer in this project
  const isCustomerProject = user?.global_role !== 'admin'
    && (user?.portal_projects ?? []).some((p) => p.project_key === projectKey)

  // Skip the regular project API call for customer projects (ExcludeCustomer middleware blocks it)
  const { data: project, isLoading, error } = useProject(isCustomerProject ? '' : (projectKey ?? ''))

  if (isCustomerProject) {
    // Absolute path used for the catch-all: a relative `to="support"` inside
    // a splat route gets appended to the current pathname, causing infinite
    // "/support/support/support…" loops if the user lands on a non-matching
    // URL (e.g. a stale `/items/:num` link from a search result). The
    // namespace param is read from the URL (not context) so the redirect
    // always stays in the same namespace the user is viewing.
    const supportHome = `/${namespace ?? 'd'}/projects/${projectKey}/support`
    return (
      <Routes key={`${namespace ?? 'd'}/${projectKey}`}>
        <Route index element={<Navigate to={supportHome} replace />} />
        <Route path="support" element={<PortalTicketListPage />} />
        <Route path="support/:itemNumber" element={<PortalTicketDetailPage />} />
        <Route path="*" element={<Navigate to={supportHome} replace />} />
      </Routes>
    )
  }

  if (isLoading) {
    return (
      <div className="flex items-center justify-center py-24">
        <Spinner size="lg" />
      </div>
    )
  }

  if (error || !project) {
    return <p className="text-red-600">{t('projects.notFound')}</p>
  }

  // The key (the URL's namespace and project key, unique together) makes a
  // project-to-project switch remount the page, so WorkItemListPage reads the
  // params the switch carried.
  return (
    <Routes key={`${namespace ?? 'd'}/${projectKey}`}>
      <Route index element={<ProjectOverviewPage />} />
      <Route path="items" element={<WorkItemListPage />} />
      <Route path="graph" element={<ProjectGraphPage />} />
      <Route path="items/:itemNumber" element={<WorkItemDetailPage />} />
      <Route path="queues" element={<QueuesPage />} />
      <Route path="queues/:queueId" element={<QueueSettingsPage />} />
      <Route path="queues/:queueId/items" element={<QueueWorkItemsPage />} />
      <Route path="teams" element={<Navigate to="../settings?tab=teams" replace />} />
      <Route path="teams/:teamId" element={<TeamDetailPage />} />
      <Route path="milestones" element={<MilestonesPage />} />
      <Route path="milestones/:milestoneId" element={<MilestoneDashboardPage />} />
      <Route path="issues" element={<GitHubIssuesPage />} />
      <Route path="issues/:repoId/:number" element={<GitHubIssuePage />} />
      <Route path="pull-requests" element={<PullRequestsPage />} />
      <Route path="pull-requests/:repoId/:number" element={<PullRequestPage />} />
      <Route path="ci" element={<ProjectCIPage />} />
      <Route path="ci/:repoId/:runId" element={<ProjectCIRunPage />} />
      <Route path="repositories" element={<ProjectRepositoriesPage />} />
      <Route path="repositories/:repoId/pull-requests" element={<RepositoryPullRequestsPage />} />
      <Route path="repositories/:repoId/graph" element={<RepositoryCodeGraphPage />} />
      <Route path="repositories/:repoId/memories/*" element={<RepositoryMemoriesPage />} />
      <Route path="repositories/:repoId/*" element={<RepositoryPage />} />
      <Route path="agents" element={<ProjectAgentsPage />} />
      <Route path="workflows" element={<ProjectWorkflowsPage />} />
      <Route path="settings" element={<ProjectSettingsPage />} />
    </Routes>
  )
}
