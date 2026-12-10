import { useTranslation } from 'react-i18next'
import { LabelManagerSwitch } from '@/components/labels/LabelManagerSwitch'
import { useNamespaceRepos } from '@/hooks/useRepositories'

/**
 * Manages the global labels, and, because the default namespace has no settings page of its own,
 * the labels of the default namespace and of its repositories. The /admin route is limited to
 * system admins.
 */
export function SystemLabelsPage() {
  const { t } = useTranslation()
  const { data: repos } = useNamespaceRepos('default')

  const options = [
    { key: 'global', label: t('labels.manager.ownerGlobal'), scopeRef: { scope: 'global' } as const },
    {
      key: 'namespace',
      label: t('labels.manager.ownerDefaultNamespace'),
      scopeRef: { scope: 'namespace', namespace: 'default' } as const,
    },
    ...(repos ?? []).map((repo) => ({
      key: `repository:${repo.id}`,
      label: repo.name,
      scopeRef: { scope: 'repository', namespace: 'default', repositoryId: repo.id } as const,
    })),
  ]

  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('admin.sidebar.labels')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('labels.manager.globalDescription')}</p>
      </div>
      <LabelManagerSwitch options={options} canManage />
    </div>
  )
}
