import { useTranslation } from 'react-i18next'

const KNOWN = {
  claude: 'bg-indigo-100 text-indigo-700 dark:bg-indigo-900/40 dark:text-indigo-300',
  human: 'bg-emerald-100 text-emerald-700 dark:bg-emerald-900/40 dark:text-emerald-300',
  curation: 'bg-amber-100 text-amber-700 dark:bg-amber-900/40 dark:text-amber-300',
} as const

const NEUTRAL = 'bg-gray-100 text-gray-700 dark:bg-gray-700 dark:text-gray-300'

/**
 * Who wrote a version. The server sends the author as a plain string, so a value this client
 * doesn't know shows as a neutral badge with the raw value.
 */
export function MemoryAuthorBadge({ author }: { author: string }) {
  const { t } = useTranslation()
  const known = author === 'claude' || author === 'human' || author === 'curation'
  return (
    <span className={`inline-flex items-center rounded px-1.5 py-0.5 text-xs font-medium ${known ? KNOWN[author] : NEUTRAL}`}>
      {known ? t(`memories.author.${author}`) : author}
    </span>
  )
}
