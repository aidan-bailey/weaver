import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { AgentEnvOwnerSwitch } from '@/components/agentEnv/AgentEnvOwnerSwitch'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import { useNamespaceRepos } from '@/hooks/useRepositories'

/**
 * Manages the agent environment variables of the default namespace and of its repositories, which have
 * no settings page of their own. The /admin route is limited to system admins.
 */
export function SystemAgentEnvPage() {
  const { t } = useTranslation()
  const { data: repos } = useNamespaceRepos('default')
  const [dirty, setDirty] = useState(false)
  const { guard, modal } = useDirtyGuard(dirty)

  const options = [
    {
      key: 'namespace',
      label: t('agentEnv.owner.defaultNamespace'),
      name: t('agentEnv.owner.defaultNamespace'),
      scopeRef: { scope: 'namespace', namespace: 'default' } as const,
    },
    ...(repos ?? []).map((repo) => ({
      key: `repository:${repo.id}`,
      label: repo.name,
      name: repo.name,
      scopeRef: { scope: 'repository', namespace: 'default', repositoryId: repo.id } as const,
    })),
  ]

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('admin.sidebar.agentEnv')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('agentEnv.admin.description')}</p>
      </div>
      <AgentEnvOwnerSwitch options={options} guard={guard} onDirtyChange={setDirty} />
      {modal}
    </div>
  )
}
