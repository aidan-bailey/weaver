import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Select } from '@/components/ui/Select'
import type { LabelScopeRef } from '@/api/labelTypes'
import { LabelManager } from './LabelManager'

export interface LabelManagerOption {
  key: string
  label: string
  scopeRef: LabelScopeRef
  /** The owner's name for the heading ("Labels in {name}"), when `label` is a generic word like "Namespace". */
  name?: string
}

interface LabelManagerSwitchProps {
  options: LabelManagerOption[]
  canManage: boolean
}

/** Up to this many options show as a row of buttons; more as a select. */
const MAX_SEGMENTS = 5

/** The label manager of one owner at a time, chosen from `options`. Each switch starts the manager afresh. */
export function LabelManagerSwitch({ options, canManage }: LabelManagerSwitchProps) {
  const { t } = useTranslation()
  const [selectedKey, setSelectedKey] = useState(options[0]?.key)
  const selected = options.find((o) => o.key === selectedKey) ?? options[0]
  if (!selected) return null

  function title(option: LabelManagerOption): string {
    const ref = option.scopeRef
    switch (ref.scope) {
      case 'global':
        return t('labels.manager.titleGlobal')
      case 'namespace':
        return t('labels.manager.titleNamespace', { name: option.name ?? option.label })
      case 'project':
        return t('labels.manager.titleProject', { name: option.name ?? option.label })
      case 'repository':
        return t('labels.manager.titleRepository', { name: option.name ?? option.label })
    }
  }

  return (
    <div className="space-y-4">
      {options.length > 1 &&
        (options.length <= MAX_SEGMENTS ? (
          <div role="group" aria-label={t('labels.manager.owner')} className="flex flex-wrap gap-2">
            {options.map((option) => (
              <button
                key={option.key}
                type="button"
                aria-pressed={option.key === selected.key}
                onClick={() => setSelectedKey(option.key)}
                className={`rounded-md border px-3 py-1.5 text-sm font-medium focus:outline-none focus:ring-2 focus:ring-indigo-500 ${
                  option.key === selected.key
                    ? 'border-indigo-600 bg-indigo-50 text-indigo-700 dark:border-indigo-400 dark:bg-indigo-950/40 dark:text-indigo-300'
                    : 'border-gray-300 text-gray-700 hover:bg-gray-50 dark:border-gray-600 dark:text-gray-300 dark:hover:bg-gray-700'
                }`}
              >
                {option.label}
              </button>
            ))}
          </div>
        ) : (
          <Select
            id="label-manager-owner"
            label={t('labels.manager.owner')}
            value={selected.key}
            onChange={(e) => setSelectedKey(e.target.value)}
          >
            {options.map((option) => (
              <option key={option.key} value={option.key}>
                {option.label}
              </option>
            ))}
          </Select>
        ))}
      <LabelManager key={selected.key} scopeRef={selected.scopeRef} canManage={canManage} title={title(selected)} />
    </div>
  )
}
