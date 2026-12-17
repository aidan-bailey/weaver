import type { ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { MUTED } from '@/components/ui/styles'

interface SkipWrapUpOptionProps {
  checked: boolean
  onChange: (v: boolean) => void
  disabled?: boolean
}

/** The close dialog's "Skip the wrap-up" tick: the agent is not asked to record its rulings, and the hint says what that costs. */
export function SkipWrapUpOption({ checked, onChange, disabled }: SkipWrapUpOptionProps): ReactElement {
  const { t } = useTranslation()
  return (
    <div className="space-y-1">
      <label className="flex items-center gap-2 text-sm text-gray-900 dark:text-gray-100">
        <input
          type="checkbox"
          data-testid="skip-wrap-up"
          checked={checked}
          disabled={disabled}
          onChange={(e) => onChange(e.target.checked)}
          className="h-4 w-4 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500 dark:border-gray-600 dark:bg-gray-800"
        />
        {t('agent.close.skipOption')}
      </label>
      <p className={`pl-6 text-xs ${MUTED}`}>{t('agent.close.skipOptionHint')}</p>
    </div>
  )
}
