import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { CopyButton } from '@/components/ui/CopyButton'

/** Weaver's git URL for a repository: a read-only field with a copy button, and how to sign in to it. */
export function CloneUrl({ url }: { url: string }) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)

  // CopyButton owns the copying and stops the click from bubbling, so listen on the way down.
  const onCopy = () => {
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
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
        <span onClickCapture={onCopy}>
          <CopyButton text={url} tooltip={t('repositories.cloneUrl.copy')} />
        </span>
        <span role="status" className="inline-flex items-center gap-1 text-xs text-green-600 dark:text-green-400">
          {copied && (
            <>
              <Check className="w-3.5 h-3.5" aria-hidden="true" />
              {t('repositories.cloneUrl.copied')}
            </>
          )}
        </span>
      </div>
      <p className="text-xs text-gray-500 dark:text-gray-400">{t('repositories.cloneUrl.hint')}</p>
    </div>
  )
}
