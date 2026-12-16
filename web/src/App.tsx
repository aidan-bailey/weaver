import { Routes, Route, Navigate, useParams } from 'react-router-dom'
import { ProtectedRoute } from '@/components/ProtectedRoute'
import { AdminRoute } from '@/components/AdminRoute'
import { NamespaceGuard } from '@/components/NamespaceGuard'
import { AppShell } from '@/components/AppShell'
import { LoginPage } from '@/pages/LoginPage'
import { OAuthCallbackPage } from '@/pages/OAuthCallbackPage'
import { ChangePasswordPage } from '@/pages/ChangePasswordPage'
import { ProjectListPage } from '@/pages/ProjectListPage'
import { ProjectDetailPage } from '@/pages/ProjectDetailPage'
import { PreferencesPage } from '@/pages/PreferencesPage'
import { SystemSettingsPage } from '@/pages/SystemSettingsPage'
import { SystemGeneralPage } from '@/pages/SystemGeneralPage'
import { SystemWorkflowsPage } from '@/pages/SystemWorkflowsPage'
import { SystemWorkflowActionsPage } from '@/pages/SystemWorkflowActionsPage'
import { SystemIntegrationsPage } from '@/pages/SystemIntegrationsPage'
import { SystemAuthenticationPage } from '@/pages/SystemAuthenticationPage'
import { SystemFeaturesPage } from '@/pages/SystemFeaturesPage'
import { SystemAPIKeysPage } from '@/pages/SystemAPIKeysPage'
import { SystemAssistantSkillsPage } from '@/pages/SystemAssistantSkillsPage'
import { SystemAssistantAgentsPage } from '@/pages/SystemAssistantAgentsPage'
import { SystemAssistantAgentPage } from '@/pages/SystemAssistantAgentPage'
import { SystemLabelsPage } from '@/pages/SystemLabelsPage'
import { SystemAgentEnvPage } from '@/pages/SystemAgentEnvPage'
import { SystemLogsPage } from '@/pages/SystemLogsPage'
import { SystemDirectoryPage } from '@/pages/SystemDirectoryPage'
import { SystemRepositoriesPage } from '@/pages/SystemRepositoriesPage'
import { InviteAcceptPage } from '@/pages/InviteAcceptPage'
import { CliAuthorizePage } from '@/pages/CliAuthorizePage'
import { RegisterPage } from '@/pages/RegisterPage'
import { VerifyEmailPage } from '@/pages/VerifyEmailPage'
import { ForgotPasswordPage } from '@/pages/ForgotPasswordPage'
import { ResetPasswordPage } from '@/pages/ResetPasswordPage'
import UserPage from '@/pages/InboxPage'
import { GlobalItemsPage } from '@/pages/GlobalItemsPage'
import { GlobalGraphPage } from '@/pages/GlobalGraphPage'
import { GlobalMilestonesPage } from '@/pages/GlobalMilestonesPage'
import { GlobalRepositoriesPage } from '@/pages/GlobalRepositoriesPage'
import { GlobalAgentsPage } from '@/pages/GlobalAgentsPage'
import { GlobalCIPage } from '@/pages/GlobalCIPage'
import { GlobalCIRunPage } from '@/pages/GlobalCIRunPage'
import { AgentWorkspacePage } from '@/pages/AgentWorkspacePage'
import { UserLayout } from '@/components/UserLayout'
import { SidebarLayout } from '@/components/SidebarLayout'
import { NamespaceSettingsPage } from '@/pages/NamespaceSettingsPage'
import { Spinner } from '@/components/ui/Spinner'
import { useAuth } from '@/contexts/AuthContext'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useAllProjects } from '@/hooks/useProjects'
import { usePublicSettings } from '@/hooks/useSystemSettings'
import { useRememberedScope } from '@/hooks/useRememberedScope'
import { landingPath } from '@/utils/scope'

/**
 * Open the remembered scope (see `landingPath`): its namespace only if the
 * caller can open it (namespaces enabled and in their list), and its project
 * only once their project list shows it still exists there.
 */
function DefaultRedirect() {
  const { user, isLoading: authLoading } = useAuth()
  const remembered = useRememberedScope()
  const { namespaces, isLoading: namespacesLoading } = useNamespaceContext()
  const { data: publicSettings, isPending: settingsPending } = usePublicSettings()
  const checkNamespace = !!user && remembered.namespace !== 'default'
  const checkProject = !!user && remembered.projectKey !== null
  // A disabled query reports pending too, so only wait on one that runs.
  const { data: projects, isPending: projectsPending } = useAllProjects(checkProject)

  if (
    authLoading
    || (checkNamespace && (namespacesLoading || settingsPending))
    || (checkProject && projectsPending)
  ) {
    return (
      <div className="flex items-center justify-center min-h-dvh">
        <Spinner size="lg" />
      </div>
    )
  }

  // With namespaces off only Global opens; a failed list leaves Global too.
  const openable = checkNamespace
    ? (publicSettings?.namespaces_enabled === true ? namespaces.map((ns) => ns.slug) : [])
    : null
  const to = landingPath(remembered, checkProject ? (projects ?? null) : null, openable)
  return <Navigate to={to} state={{ autoRedirect: true }} replace />
}

/** Legacy /portal URLs redirect to AppShell support view */
function PortalRedirect() {
  const { namespace, projectKey } = useParams<{ namespace: string; projectKey: string }>()
  return <Navigate to={`/${namespace}/projects/${projectKey}/support`} replace />
}

export default function App() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route path="/auth/:provider/callback" element={<OAuthCallbackPage />} />
      <Route path="/change-password" element={<ChangePasswordPage />} />
      <Route path="/invite/:code" element={<InviteAcceptPage />} />
      <Route path="/auth/cli/authorize" element={<CliAuthorizePage />} />
      <Route path="/register" element={<RegisterPage />} />
      <Route path="/verify-email" element={<VerifyEmailPage />} />
      <Route path="/forgot-password" element={<ForgotPasswordPage />} />
      <Route path="/reset-password" element={<ResetPasswordPage />} />
      <Route element={<ProtectedRoute />}>
        <Route element={<AppShell />}>
          <Route path="/:namespace" element={<NamespaceGuard />}>
            <Route element={<SidebarLayout />}>
              <Route path="projects" element={<ProjectListPage />} />
              <Route path="projects/:projectKey/*" element={<ProjectDetailPage />} />
              <Route path="items" element={<GlobalItemsPage />} />
              <Route path="graph" element={<GlobalGraphPage />} />
              <Route path="milestones" element={<GlobalMilestonesPage />} />
              <Route path="repositories" element={<GlobalRepositoriesPage />} />
              <Route path="agents" element={<GlobalAgentsPage />} />
              <Route path="ci" element={<GlobalCIPage />} />
              <Route path="ci/:repoId/:runId" element={<GlobalCIRunPage />} />
              <Route path="settings" element={<NamespaceSettingsPage />} />
            </Route>
          </Route>
          {/* Declared here, not in /user/*, so /user/agents outranks /:namespace/agents */}
          <Route path="/user/agents/*" element={<UserLayout><AgentWorkspacePage /></UserLayout>} />
          <Route path="/user/*" element={<UserPage />} />
          <Route path="/preferences/*" element={<PreferencesPage />} />
          {/* Declared here, not in a splat route, so /admin/repositories outranks /:namespace/repositories */}
          <Route path="/admin" element={<AdminRoute><SystemSettingsPage /></AdminRoute>}>
            <Route index element={<Navigate to="general" replace />} />
            <Route path="general" element={<SystemGeneralPage />} />
            <Route path="directory" element={<SystemDirectoryPage />} />
            {/* Backward-compat redirects from the previous routes */}
            <Route path="users" element={<Navigate to="/admin/directory?tab=users" replace />} />
            <Route path="project-overview" element={<Navigate to="/admin/directory?tab=projects" replace />} />
            <Route path="workflows" element={<SystemWorkflowsPage />} />
            <Route path="workflows/:workflowId/actions" element={<SystemWorkflowActionsPage />} />
            <Route path="integrations" element={<SystemIntegrationsPage />} />
            <Route path="repositories" element={<SystemRepositoriesPage />} />
            <Route path="authentication" element={<SystemAuthenticationPage />} />
            <Route path="features" element={<SystemFeaturesPage />} />
            <Route path="api-keys" element={<SystemAPIKeysPage />} />
            <Route path="labels" element={<SystemLabelsPage />} />
            <Route path="agent-env" element={<SystemAgentEnvPage />} />
            <Route path="assistant-skills" element={<SystemAssistantSkillsPage />} />
            <Route path="assistant-agents" element={<SystemAssistantAgentsPage />} />
            <Route path="assistant-agents/new" element={<SystemAssistantAgentPage />} />
            <Route path="assistant-agents/:agentKey" element={<SystemAssistantAgentPage />} />
            <Route path="logs" element={<SystemLogsPage />} />
          </Route>
        </Route>
        {/* Legacy /portal URLs redirect to AppShell support view */}
        <Route path="/portal/:namespace/projects/:projectKey/*" element={<PortalRedirect />} />
      </Route>
      <Route path="*" element={<DefaultRedirect />} />
    </Routes>
  )
}
