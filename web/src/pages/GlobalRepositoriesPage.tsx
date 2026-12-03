import { useTranslation } from 'react-i18next'

export function GlobalRepositoriesPage() {
  const { t } = useTranslation()
  return (
    <div className="p-6">
      <h1 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('global.repositories.title')}</h1>
    </div>
  )
}
