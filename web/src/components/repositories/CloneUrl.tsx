import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { CopyButton } from '@/components/ui/CopyButton'

/** Weaver's git URL for a repository: a read-only field with a copy button, and how to sign in to it. */
export function CloneUrl({ url }: { url: string }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)

  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])

  // CopyButton draws the visible tick; this text is for screen readers, and only a copy that worked sets it.
  const onCopied = () => {
    setCopied(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setCopied(false), 2000)
  }

  return (
    <div className="space-y-1 min-w-0">
      <div className="flex items-center gap-1.5 min-w-0">
        <input
          type="text"
          readOnly
          value={url}
          aria-label={t('repositories.cloneUrl.label')}
          onFocus={(e) => e.currentTarget.select()}
          className="min-w-0 flex-1 rounded-md border border-gray-300 bg-gray-50 px-2 py-1 font-mono text-xs text-gray-700 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-200"
        />
        <CopyButton text={url} tooltip={t('repositories.cloneUrl.copy')} onCopied={onCopied} />
        <span role="status" className="sr-only">
          {copied && t('repositories.cloneUrl.copied')}
        </span>
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.cloneUrl.hint')}</p>
    </div>
  )
}
