import { useEffect, useRef } from 'react'
import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import type { PickerEntry } from '@/utils/assistantSkills'

interface SkillPickerProps {
  /** Shared entries first, then personal: the order the arrow keys walk. */
  entries: PickerEntry[]
  /** Index into `entries` of the highlighted row. */
  active: number
  onPick: (entry: PickerEntry) => void
}

/** The list of skills a `/` at the start of the message offers. */
export function SkillPicker({ entries, active, onPick }: SkillPickerProps): ReactElement {
  const { t } = useTranslation()
  const activeRef = useRef<HTMLDivElement | null>(null)

  useEffect(() => {
    activeRef.current?.scrollIntoView?.({ block: 'nearest' })
  }, [active, entries])

  const groups: { key: PickerEntry['group']; label: string }[] = [
    { key: 'shared', label: t('assistant.skills.shared') },
    { key: 'personal', label: t('assistant.skills.personal') },
  ]

  return (
    <div
      role="listbox"
      aria-label={t('assistant.skills.picker')}
      className="absolute bottom-full left-0 right-0 z-10 mb-1 max-h-56 overflow-y-auto rounded-md border border-gray-200 bg-white py-1 shadow-lg dark:border-gray-700 dark:bg-gray-800"
    >
      {entries.length === 0 && <p className="px-3 py-2 text-sm text-gray-500 dark:text-gray-400">{t('assistant.skills.none')}</p>}
      {groups.map(({ key, label }) => {
        const rows = entries.map((entry, index) => ({ entry, index })).filter(({ entry }) => entry.group === key)
        if (rows.length === 0) return null
        return (
          <div key={key} role="group" aria-label={label}>
            <div className="px-3 pb-0.5 pt-1.5 text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-gray-400" aria-hidden>
              {label}
            </div>
            {rows.map(({ entry, index }) => (
              <div
                key={entry.command}
                ref={index === active ? activeRef : undefined}
                role="option"
                aria-selected={index === active}
                data-testid="assistant-skill-option"
                // The textarea keeps focus: a click must not blur it before the pick.
                onMouseDown={(e) => {
                  e.preventDefault()
                  onPick(entry)
                }}
                className={`flex cursor-pointer items-baseline gap-2 px-3 py-1.5 text-sm ${
                  index === active ? 'bg-indigo-50 dark:bg-indigo-900/30' : 'hover:bg-gray-50 dark:hover:bg-gray-700/50'
                }`}
              >
                <span className="shrink-0 font-mono text-gray-900 dark:text-gray-100">{entry.command}</span>
                {entry.group === 'shared' && (
                  <span className="shrink-0 rounded bg-gray-100 px-1.5 text-xs text-gray-600 dark:bg-gray-700 dark:text-gray-300">
                    {t(`assistantSkills.scope.${entry.scope}`)}
                  </span>
                )}
                <span className="min-w-0 truncate text-gray-500 dark:text-gray-400">{entry.description}</span>
              </div>
            ))}
          </div>
        )
      })}
    </div>
  )
}
