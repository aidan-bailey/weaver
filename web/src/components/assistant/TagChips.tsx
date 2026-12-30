import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { AssistantTagResult } from '@/api/assistantTypes'

const CHIP_CLASS = 'inline-flex max-w-full items-center gap-1 rounded-full bg-gray-100 px-2 py-0.5 text-xs text-gray-700 dark:bg-gray-800 dark:text-gray-300'

/** The tags the next message will carry: read-only, since deleting the `@label` from the text removes one. */
export function TagChips({ tags }: { tags: AssistantTagResult[] }): ReactElement | null {
  const { t } = useTranslation()
  if (tags.length === 0) return null
  return (
    <ul className="flex flex-wrap gap-1" aria-label={t('assistant.tags.chips')}>
      {tags.map((tag) => (
        <li key={tag.label} className={CHIP_CLASS} data-testid="assistant-tag-chip">
          <span className="shrink-0 font-mono">{tag.label}</span>
          {tag.title !== '' && <span className="truncate text-gray-500 dark:text-gray-400">{tag.title}</span>}
        </li>
      ))}
    </ul>
  )
}
