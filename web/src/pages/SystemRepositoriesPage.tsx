import { useTranslation } from 'react-i18next'
import { RepositoryCatalog } from '@/components/repositories/RepositoryCatalog'

/**
 * Manages the default namespace's repository catalog. The default namespace
 * has no reachable Namespace Settings page, and installs with namespaces
 * turned off use only the default namespace, so its catalog lives here.
 * The /admin route is limited to system admins, whom the API lets manage
 * every namespace.
 */
export function SystemRepositoriesPage() {
  const { t } = useTranslation()
  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <h2 className="sticky-page-header [--page-header-gap:1.5rem] text-xl font-semibold text-gray-900 dark:text-gray-100">{t('repositories.title')}</h2>
      <RepositoryCatalog slug="default" canManage description={t('repositories.systemDescription')} />
    </div>
  )
}
