import { useTranslation } from 'react-i18next'
import { LogRetentionCard } from '@/components/logs/LogRetentionCard'
import { ServerLogsView } from '@/components/logs/ServerLogsView'

/** The server log across every namespace. The /admin route is limited to system admins. */
export function SystemLogsPage() {
  const { t } = useTranslation()

  return (
    <div className="space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('admin.sidebar.logs')}</h2>
      </div>
      <LogRetentionCard />
      <ServerLogsView scope={{ kind: 'system' }} showNamespaceFilter />
    </div>
  )
}
