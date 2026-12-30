import { useTranslation } from 'react-i18next'

/** The muted "· via <agent>" that follows an author's name on what an assistant agent wrote. */
export function ViaAgentMark({ name }: { name: string }) {
  const { t } = useTranslation()
  return (
    <>
      <span aria-hidden="true" className="text-xs text-gray-500 dark:text-gray-400 shrink-0">·</span>
      {' '}
      <span className="text-xs text-gray-500 dark:text-gray-400 min-w-0 break-words">{t('common.viaAgent', { name })}</span>
    </>
  )
}
