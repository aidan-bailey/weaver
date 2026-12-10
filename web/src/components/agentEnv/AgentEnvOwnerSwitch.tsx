import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Select } from '@/components/ui/Select'
import type { AgentEnvScopeRef } from '@/api/agentEnvTypes'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import { AgentEnvManager } from './AgentEnvManager'

export interface AgentEnvOwnerOption {
  key: string
  /** The switch's text: a generic word like "Namespace", or a repository's name. */
  label: string
  /** The owner's name for the heading ("Variables of {name}"). */
  name: string
  scopeRef: AgentEnvScopeRef
}

/** Up to this many options show as a row of buttons; more as a select. */
const MAX_SEGMENTS = 5

/**
 * The variable manager of one owner at a time, chosen from `options`. Each switch starts the manager
 * afresh, and asks first while a repository's defaults checklist holds unsaved changes.
 */
export function AgentEnvOwnerSwitch({ options }: { options: AgentEnvOwnerOption[] }) {
  const { t } = useTranslation()
  const [selectedKey, setSelectedKey] = useState(options[0]?.key)
  const [dirty, setDirty] = useState(false)
  const { guard, modal } = useDirtyGuard(dirty)
  const selected = options.find((o) => o.key === selectedKey) ?? options[0]
  if (!selected) return null

  function select(key: string) {
    if (key === selected?.key) return
    guard(() => {
      setDirty(false)
      setSelectedKey(key)
    })
  }

  return (
    <div className="space-y-4">
      {options.length > 1 &&
        (options.length <= MAX_SEGMENTS ? (
          <div role="group" aria-label={t('agentEnv.owner.switch')} className="flex flex-wrap gap-2">
            {options.map((option) => (
              <button
                key={option.key}
                type="button"
                aria-pressed={option.key === selected.key}
                onClick={() => select(option.key)}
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
            id="agent-env-owner"
            label={t('agentEnv.owner.switch')}
            value={selected.key}
            onChange={(e) => select(e.target.value)}
          >
            {options.map((option) => (
              <option key={option.key} value={option.key}>
                {option.label}
              </option>
            ))}
          </Select>
        ))}
      <AgentEnvManager
        key={selected.key}
        scopeRef={selected.scopeRef}
        title={t('agentEnv.manager.title', { name: selected.name })}
        name={selected.name}
        onDirtyChange={setDirty}
      />
      {modal}
    </div>
  )
}
