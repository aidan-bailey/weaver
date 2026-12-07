import { useTranslation } from 'react-i18next'
import { AssistantSkillsManager } from '@/components/assistantSkills/AssistantSkillsManager'

/**
 * A system admin's personal assistant skills, run as /me:name. PreferencesPage
 * routes only system admins here, since the assistant is not open to anyone
 * else.
 */
export function AssistantSkillsPreferencesPage() {
  const { t } = useTranslation()
  return (
    <div>
      <div className="sticky-page-header [--page-header-gap:0.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">
          {t('preferences.sidebar.assistantSkills')}
        </h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {t('assistantSkills.userDescription')}
        </p>
      </div>
      <div className="mt-6">
        <AssistantSkillsManager scopeRef={{ scope: 'user' }} canManage />
      </div>
    </div>
  )
}
