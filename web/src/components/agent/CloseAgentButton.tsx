import { useState, type ReactElement } from 'react'
import { useTranslation } from 'react-i18next'
import { CircleX } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { paneNamespace } from '@/utils/agentDock'
import { CloseAgentModal } from './CloseAgentModal'

interface CloseAgentIconProps {
  displayId: string
  onClick: () => void
  /** The wrapper's classes: where it sits, and whether it hides until hover. Defaults to `relative`, which the tooltip needs. */
  className?: string
}

/** The bare control: a CircleX icon button with the "Close session" tooltip, named for the item it closes. */
export function CloseAgentIcon({ displayId, onClick, className = 'relative' }: CloseAgentIconProps): ReactElement {
  const { t } = useTranslation()
  return (
    <span className={`group/closeagent inline-flex focus-within:opacity-100 ${className}`}>
      <button
        type="button"
        data-testid="close-agent"
        onClick={onClick}
        aria-label={t('agent.close.rowLabel', { item: displayId })}
        className="rounded p-1 text-gray-500 hover:bg-gray-200 hover:text-red-600 focus:outline-none focus:ring-2 focus:ring-indigo-500 dark:text-gray-400 dark:hover:bg-gray-700 dark:hover:text-red-400"
      >
        <CircleX className="h-3.5 w-3.5" aria-hidden />
      </button>
      <span
        aria-hidden
        className="pointer-events-none absolute bottom-full right-0 z-10 mb-1 whitespace-nowrap rounded bg-gray-900 px-2 py-1 text-xs text-white opacity-0 transition-opacity group-hover/closeagent:opacity-100 group-focus-within/closeagent:opacity-100 dark:bg-gray-700"
      >
        {t('agent.close.button')}
      </span>
    </span>
  )
}

interface CloseAgentButtonProps {
  projectKey: string
  itemNumber: number
  /** The item's real namespace slug; the button applies paneNamespace. */
  namespace: string
  displayId: string
  show: boolean
  variant: 'icon' | 'text'
  /** The text variant's label; defaults to agent.close.button. */
  label?: string
  className?: string
}

/**
 * The control with its own confirm: the button while `show`, the dialog while open whatever `show` says.
 * The request's refetch turns the session to closing, which flips `show` off and can re-render or remove the
 * row, so the dialog is not tied to the button: it stays, with a failure's error, until it is answered.
 */
export function CloseAgentButton({ projectKey, itemNumber, namespace, displayId, show, variant, label, className }: CloseAgentButtonProps): ReactElement | null {
  const { t } = useTranslation()
  const { activeNamespace } = useNamespaceContext()
  const [open, setOpen] = useState(false)
  if (!show && !open) return null
  return (
    <>
      {show &&
        (variant === 'icon' ? (
          <CloseAgentIcon displayId={displayId} onClick={() => setOpen(true)} className={className} />
        ) : (
          <Button
            type="button"
            variant="secondary"
            size="sm"
            data-testid="close-agent"
            className={`whitespace-nowrap ${className ?? ''}`}
            onClick={() => setOpen(true)}
          >
            {label ?? t('agent.close.button')}
          </Button>
        ))}
      {open && (
        <CloseAgentModal
          projectKey={projectKey}
          itemNumber={itemNumber}
          namespace={paneNamespace(namespace, activeNamespace?.slug)}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  )
}
