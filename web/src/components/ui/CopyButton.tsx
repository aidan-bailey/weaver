import { useState, useCallback, useEffect, useRef } from 'react'
import { useTranslation } from 'react-i18next'

interface CopyButtonProps {
  text: string
  className?: string
  tooltip?: string
  /** Called after the text reached the clipboard; not called when the copy failed. */
  onCopied?: () => void
}

export function CopyButton({ text, className = '', tooltip, onCopied }: CopyButtonProps) {
  const { t } = useTranslation()
  const [copied, setCopied] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  // A pending reset must not fire into an unmounted button.
  useEffect(() => () => clearTimeout(timer.current), [])

  const markCopied = useCallback(() => {
    setCopied(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => setCopied(false), 2000)
    onCopied?.()
  }, [onCopied])

  const handleCopy = useCallback(async (e: React.MouseEvent) => {
    e.stopPropagation()
    try {
      await navigator.clipboard.writeText(text)
      markCopied()
    } catch {
      // fallback
      const ta = document.createElement('textarea')
      ta.value = text
      ta.style.position = 'fixed'
      ta.style.opacity = '0'
      document.body.appendChild(ta)
      ta.select()
      const ok = document.execCommand('copy')
      document.body.removeChild(ta)
      if (ok) markCopied()
    }
  }, [text, markCopied])

  return (
    <button
      type="button"
      className={`group/copy relative inline-flex items-center justify-center w-7 h-7 rounded-md text-gray-400 hover:text-gray-600 hover:bg-gray-100 dark:text-gray-500 dark:hover:text-gray-300 dark:hover:bg-gray-700 transition-colors ${className}`}
      onClick={handleCopy}
      aria-label={tooltip ?? t('common.copyToClipboard')}
    >
      {copied ? (
        <svg className="w-4 h-4 text-green-500" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
          <path strokeLinecap="round" strokeLinejoin="round" d="M3.5 8.5l3 3 6-7" />
        </svg>
      ) : (
        <svg className="w-4 h-4" fill="none" viewBox="0 0 16 16" stroke="currentColor" strokeWidth="1.5">
          <rect x="5.5" y="5.5" width="7" height="9" rx="1.5" />
          <path d="M3.5 11.5v-8a1.5 1.5 0 011.5-1.5h5" />
        </svg>
      )}
      <span className="pointer-events-none absolute z-30 bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/copy:opacity-100 transition-opacity">
        {copied ? t('common.copied') : (tooltip ?? t('common.copyToClipboard'))}
      </span>
    </button>
  )
}
