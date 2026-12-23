import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus, Trash2 } from 'lucide-react'
import { Badge } from '@/components/ui/Badge'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Select } from '@/components/ui/Select'
import type { WorkflowStatus } from '@/api/workflows'
import { CATEGORY_COLORS, statusText } from '@/utils/workflowStatus'
import {
  STATUS_CATEGORIES,
  addStatus,
  checkNewStatus,
  nameFromDisplayName,
  removeStatus,
  renameStatus,
  shownNewStatusError,
  togglePoolStatus,
  type DraftError,
  type StatusCategory,
  type StatusDraft,
  type TransitionDraft,
  type WorkflowDraft,
} from '@/utils/workflowStatusDraft'

/**
 * The status part of both workflow editors: the pool to pick from, the
 * selected statuses (rename, remove) and a form for a status no workflow has.
 */
export function WorkflowStatusesEditor({
  statuses,
  transitions,
  pool,
  opened,
  onChange,
}: {
  statuses: StatusDraft[]
  transitions: TransitionDraft[]
  /** The statuses to pick from; undefined while they load or when loading failed. */
  pool: readonly WorkflowStatus[] | undefined
  /** The workflow's statuses when the editor opened. */
  opened: readonly { name: string; category: StatusCategory }[]
  onChange: (next: WorkflowDraft) => void
}) {
  const { t } = useTranslation()
  const draft: WorkflowDraft = { statuses, transitions }
  const ordered = [...statuses].sort((a, b) => a.position - b.position)

  const [newDisplayName, setNewDisplayName] = useState('')
  const [newName, setNewName] = useState('')
  const [newCategory, setNewCategory] = useState<StatusCategory>('todo')
  const [nameEdited, setNameEdited] = useState(false)
  const [newError, setNewError] = useState<DraftError | null>(null)
  const shownError = shownNewStatusError(newError, pool)

  function changeDisplayName(value: string) {
    setNewDisplayName(value)
    if (!nameEdited) setNewName(nameFromDisplayName(value))
    setNewError(null)
  }

  function changeName(value: string) {
    setNewName(value)
    setNameEdited(true)
    setNewError(null)
  }

  function change(next: WorkflowDraft) {
    setNewError(null)
    onChange(next)
  }

  function add() {
    const input = { name: newName, display_name: newDisplayName, category: newCategory }
    const error = checkNewStatus(input, statuses, pool, opened)
    if (error) {
      setNewError(error)
      return
    }
    onChange(addStatus(draft, input))
    setNewDisplayName('')
    setNewName('')
    setNewCategory('todo')
    setNameEdited(false)
    setNewError(null)
  }

  return (
    <div>
      <div className="flex flex-wrap gap-2">
        {(pool ?? []).map((status) => {
          const isSelected = statuses.some((s) => s.name === status.name)
          return (
            <button
              key={status.name}
              type="button"
              aria-pressed={isSelected}
              onClick={() => change(togglePoolStatus(draft, status))}
              className={`inline-flex items-center gap-1 rounded-full px-3 py-1 text-xs font-medium border transition-colors ${
                isSelected
                  ? 'bg-indigo-50 border-indigo-300 text-indigo-700 dark:bg-indigo-900/30 dark:border-indigo-600 dark:text-indigo-300'
                  : 'bg-white border-gray-300 text-gray-600 hover:bg-gray-50 dark:bg-gray-800 dark:border-gray-600 dark:text-gray-400 dark:hover:bg-gray-700'
              }`}
            >
              {isSelected && <span className="text-indigo-500">&#10003;</span>}
              {statusText(t, status.name, status.display_name)}
              <span className="text-[10px] opacity-60">({t(`global.categories.${status.category}`)})</span>
            </button>
          )
        })}
      </div>

      {ordered.length > 0 && (
        <div className="mt-3">
          <p className="text-xs text-gray-500 dark:text-gray-400 mb-1">{t('workflows.statusOrder')}</p>
          {/* One grid for every row (subgrid), so the columns line up whatever the label lengths. */}
          <ol className="grid grid-cols-[1.25rem_minmax(0,1fr)_auto_1.75rem] items-center gap-x-2 gap-y-1.5 sm:grid-cols-[1.25rem_minmax(0,1fr)_minmax(0,9rem)_auto_1.75rem]">
            {ordered.map((s, idx) => (
              <li key={s.name} className="col-span-full grid grid-cols-subgrid items-center">
                <span className="text-right text-xs text-gray-500 dark:text-gray-400">{idx + 1}.</span>
                <input
                  type="text"
                  aria-label={t('workflows.statusDisplayNameFor', { name: s.name })}
                  value={s.display_name}
                  onChange={(e) => change(renameStatus(draft, s.name, e.target.value))}
                  className="min-w-0 rounded-md border border-gray-300 dark:border-gray-600 dark:bg-gray-800 dark:text-gray-100 px-2 py-1.5 text-xs shadow-sm focus:outline-none focus:ring-2 focus:ring-indigo-500"
                />
                <code className="hidden break-all text-[11px] text-gray-500 dark:text-gray-400 sm:block">{s.name}</code>
                <span className="justify-self-start">
                  <Badge color={CATEGORY_COLORS[s.category] ?? 'gray'}>{t(`global.categories.${s.category}`)}</Badge>
                </span>
                <button
                  type="button"
                  aria-label={t('workflows.removeStatus', { name: s.name })}
                  className="text-gray-400 hover:text-red-500 p-1"
                  onClick={() => change(removeStatus(draft, s.name))}
                >
                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                </button>
              </li>
            ))}
          </ol>
        </div>
      )}

      <div className="mt-4 rounded-md border border-dashed border-gray-300 dark:border-gray-600 p-3">
        <p className="text-xs font-medium text-gray-700 dark:text-gray-300 mb-2">{t('workflows.newStatus.title')}</p>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto_auto] sm:items-end">
          <Input
            id="new-status-display-name"
            label={t('workflows.newStatus.displayName')}
            value={newDisplayName}
            onChange={(e) => changeDisplayName(e.target.value)}
            placeholder={t('workflows.newStatus.displayNamePlaceholder')}
          />
          <Input
            id="new-status-name"
            label={t('workflows.newStatus.name')}
            value={newName}
            onChange={(e) => changeName(e.target.value)}
            className="font-mono"
          />
          <Select
            id="new-status-category"
            label={t('workflows.newStatus.category')}
            value={newCategory}
            onChange={(e) => {
              setNewCategory(e.target.value as StatusCategory)
              setNewError(null)
            }}
          >
            {STATUS_CATEGORIES.map((c) => (
              <option key={c} value={c}>{t(`global.categories.${c}`)}</option>
            ))}
          </Select>
          <Button variant="secondary" onClick={add}>
            <Plus className="h-3.5 w-3.5 mr-1" aria-hidden="true" />
            {t('workflows.newStatus.add')}
          </Button>
        </div>
        {shownError && (
          <p className="mt-2 text-sm text-red-600 dark:text-red-400">{t(shownError.key, shownError.params)}</p>
        )}
      </div>
    </div>
  )
}
