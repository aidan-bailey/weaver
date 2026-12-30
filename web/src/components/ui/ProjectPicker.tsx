import { Fragment, useState, useRef, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import type { Project } from '@/api/projects'
import { ProjectKeyBadge } from '@/components/ui/ProjectKeyBadge'
import { NamespaceIcon } from '@/components/NamespaceIcon'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { groupByNamespace } from '@/utils/globalView'
import { projectOptionLabel } from '@/utils/projectSelection'

interface ProjectPickerProps {
  projects: Project[]
  /** The selected project's id: keys repeat across namespaces, ids do not. */
  value: string
  onChange: (projectId: string) => void
  disabled?: boolean
  /** Validation message; also turns the control's border red. */
  error?: string
}

export function ProjectPicker({ projects, value, onChange, disabled, error }: ProjectPickerProps) {
  const { t } = useTranslation()
  const { showSwitcher: showNamespaces, namespaces } = useNamespaceContext()
  const [open, setOpen] = useState(false)
  const [search, setSearch] = useState('')
  const ref = useRef<HTMLDivElement>(null)
  const inputRef = useRef<HTMLInputElement>(null)

  const selected = projects.find((p) => p.id === value)

  const namespaceName = (slug: string) => namespaces.find((ns) => ns.slug === slug)?.display_name || slug

  const filtered = projects.filter((p) => {
    if (!search) return true
    const q = search.toLowerCase()
    return (
      p.name.toLowerCase().includes(q) ||
      p.key.toLowerCase().includes(q) ||
      (p.namespace_slug ?? '').toLowerCase().includes(q) ||
      namespaceName(p.namespace_slug || 'default').toLowerCase().includes(q)
    )
  })
  const groups = groupByNamespace(filtered)
  // Headers only help when the list spans namespaces.
  const showHeaders = groups.length > 1

  // Close on click outside
  useEffect(() => {
    if (!open) return
    function handler(e: MouseEvent) {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false)
        setSearch('')
      }
    }
    document.addEventListener('mousedown', handler)
    return () => document.removeEventListener('mousedown', handler)
  }, [open])

  return (
    <div ref={ref} className="relative">
      <label className="block text-sm font-medium text-gray-700 dark:text-gray-300 mb-1">
        {t('workitems.form.project')} <span className="text-red-500">*</span>
      </label>
      <button
        type="button"
        className={`block w-full rounded-md border px-3 py-2 text-sm text-start shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500 focus:border-indigo-500 bg-white dark:bg-gray-800 ${
          error ? 'border-red-300' : 'border-gray-300 dark:border-gray-600'
        } ${disabled ? 'opacity-50 cursor-not-allowed' : ''}`}
        onClick={() => { if (disabled) return; setOpen(!open); setTimeout(() => inputRef.current?.focus(), 0) }}
        disabled={disabled}
      >
        {selected ? (
          <span className="flex items-center gap-2 text-gray-900 dark:text-gray-100">
            <ProjectKeyBadge size="icon">{selected.key}</ProjectKeyBadge>
            <span className="truncate">{selected.name}</span>
            {showNamespaces && selected.namespace_slug && (
              <span className="ml-auto flex items-center gap-1 text-[0.7rem] text-gray-400 dark:text-gray-500 shrink-0">
                <span>{selected.namespace_slug}</span>
                <NamespaceIcon icon={selected.namespace_icon ?? 'building2'} color={selected.namespace_color ?? 'slate'} className="h-3 w-3" />
              </span>
            )}
          </span>
        ) : (
          <span className="text-gray-400 dark:text-gray-500">{t('workitems.form.projectPlaceholder')}</span>
        )}
      </button>

      {open && (
        <div className="absolute z-20 mt-1 w-full bg-white dark:bg-gray-800 border border-gray-200 dark:border-gray-600 rounded-md shadow-lg">
          <div className="p-2">
            <input
              ref={inputRef}
              className="block w-full rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-700 dark:text-gray-100 px-2 py-1.5 text-sm focus:outline-none focus:ring-1 focus:ring-indigo-500"
              placeholder={t('workitems.form.projectSearchPlaceholder')}
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
          <ul className="max-h-48 overflow-auto">
            {groups.map((group) => (
              <Fragment key={group.slug}>
                {showHeaders && (
                  <li
                    role="presentation"
                    className="px-3 py-1 text-[0.7rem] font-semibold uppercase tracking-wide text-gray-400 dark:text-gray-500 bg-gray-50 dark:bg-gray-900/40"
                  >
                    {namespaceName(group.slug)}
                  </li>
                )}
                {group.rows.map((p) => (
                  <li key={p.id}>
                    <button
                      type="button"
                      aria-label={projectOptionLabel(p, namespaceName(group.slug))}
                      className={`w-full text-start flex items-center gap-2 px-3 py-2 text-sm hover:bg-gray-50 dark:hover:bg-gray-700 ${
                        p.id === value ? 'bg-indigo-50 dark:bg-indigo-900/30' : ''
                      }`}
                      onClick={() => { onChange(p.id); setOpen(false); setSearch('') }}
                    >
                      <ProjectKeyBadge size="icon">{p.key}</ProjectKeyBadge>
                      <span className="text-gray-900 dark:text-gray-100 font-medium truncate">{p.name}</span>
                    </button>
                  </li>
                ))}
              </Fragment>
            ))}
            {filtered.length === 0 && (
              <li className="px-3 py-2 text-sm text-gray-400 dark:text-gray-500">{t('workitems.form.noProjectsFound')}</li>
            )}
          </ul>
        </div>
      )}

      {error && <p className="mt-1 text-sm text-red-600 dark:text-red-400">{error}</p>}
    </div>
  )
}
