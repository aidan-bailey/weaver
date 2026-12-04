import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { MemoryContentView } from '@/components/repositories/memories/MemoryContentView'
import { splitMemory } from '@/utils/memoryFrontmatter'
import { toStoredText } from '@/utils/memoryEol'
import { MEMORY_MAX_CONTENT_BYTES, utf8ByteLength } from '@/utils/memoryPath'

type Mode = 'edit' | 'preview'

const KIB = 1024

/**
 * A controlled editor for a memory file's raw text: a monospace textarea with an Edit | Preview
 * toggle, a live UTF-8 byte counter that turns red past the limit, and an amber warning when the
 * text opens a frontmatter block that can't be read (saving stays allowed). `path` is where
 * Preview resolves relative links from. `crlf` marks a file stored with CRLF line breaks, which
 * the textarea holds as LF: the counter measures the text as it will be stored.
 */
export function MemoryEditor({
  value,
  onChange,
  path,
  crlf = false,
  disabled = false,
}: {
  value: string
  onChange: (text: string) => void
  path: string
  crlf?: boolean
  disabled?: boolean
}) {
  const { t } = useTranslation()
  const [mode, setMode] = useState<Mode>('edit')
  const bytes = utf8ByteLength(toStoredText(value, crlf))
  const tooLarge = bytes > MEMORY_MAX_CONTENT_BYTES
  const malformed = splitMemory(value).frontmatter.status === 'malformed'
  const modes: Mode[] = ['edit', 'preview']

  return (
    <div className="space-y-2 min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span
          className={`text-xs ${tooLarge ? 'font-medium text-red-700 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'}`}
        >
          {t('memories.editor.size', { used: (bytes / KIB).toFixed(1), max: MEMORY_MAX_CONTENT_BYTES / KIB })}
        </span>
        <div role="group" aria-label={t('memories.editor.modeLabel')} className="inline-flex rounded-md border border-gray-300 dark:border-gray-600 overflow-hidden text-xs">
          {modes.map((m) => (
            <button
              key={m}
              type="button"
              aria-pressed={mode === m}
              onClick={() => setMode(m)}
              className={`px-2.5 py-1 font-medium focus:outline-none focus:ring-2 focus:ring-inset focus:ring-indigo-500 ${
                mode === m
                  ? 'bg-indigo-600 text-white'
                  : 'bg-white text-gray-700 hover:bg-gray-50 dark:bg-gray-800 dark:text-gray-200 dark:hover:bg-gray-700'
              }`}
            >
              {t(`memories.editor.${m}`)}
            </button>
          ))}
        </div>
      </div>

      {tooLarge && (
        <p role="alert" className="text-xs text-red-700 dark:text-red-400">
          {t('memories.editor.tooLarge', { max: MEMORY_MAX_CONTENT_BYTES / KIB })}
        </p>
      )}
      {malformed && (
        <p role="status" className="text-xs text-amber-700 dark:text-amber-400">
          {t('memories.editor.frontmatterMalformed')}
        </p>
      )}

      {mode === 'edit' ? (
        <textarea
          aria-label={t('memories.editor.label')}
          value={value}
          disabled={disabled}
          spellCheck={false}
          onChange={(e) => onChange(e.target.value)}
          className="block w-full min-h-[24rem] rounded-md border border-gray-300 dark:border-gray-600 bg-white dark:bg-gray-800 px-3 py-2 font-mono text-xs leading-5 text-gray-900 dark:text-gray-100 shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 disabled:opacity-50"
        />
      ) : (
        <MemoryContentView content={value} path={path} />
      )}
    </div>
  )
}
