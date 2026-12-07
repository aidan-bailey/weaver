import { useTranslation } from 'react-i18next'
import { AssistantSkillsManager } from '@/components/assistantSkills/AssistantSkillsManager'

/**
 * Manages the global assistant skills, which every user's assistant offers.
 * The /admin route is limited to system admins, who may manage them. It shows
 * whether or not the assistant is enabled, so skills can be set up first.
 */
export function SystemAssistantSkillsPage() {
  const { t } = useTranslation()
  return (
    <div className="max-w-3xl mx-auto space-y-6">
      <div className="sticky-page-header [--page-header-gap:1.5rem]">
        <h2 className="text-xl font-semibold text-gray-900 dark:text-gray-100">{t('admin.sidebar.assistantSkills')}</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{t('assistantSkills.globalDescription')}</p>
      </div>
      <AssistantSkillsManager scopeRef={{ scope: 'global' }} canManage />
    </div>
  )
}
