import type { ReactNode } from 'react'

interface RepoIconButtonProps {
  label: string
  onClick: () => void
  danger?: boolean
  disabled?: boolean
  children: ReactNode
}

export function RepoIconButton({ label, onClick, danger = false, disabled = false, children }: RepoIconButtonProps) {
  const tone = danger
    ? 'text-red-400 hover:text-red-600 hover:bg-red-50 dark:hover:text-red-300 dark:hover:bg-red-900/30'
    : 'text-gray-400 hover:text-gray-700 hover:bg-gray-100 dark:hover:text-gray-200 dark:hover:bg-gray-800'
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={label}
      className={`group/repobtn relative inline-flex items-center justify-center w-7 h-7 rounded-md transition-colors disabled:opacity-50 ${tone}`}
    >
      {children}
      {/* Not drawn on a touch screen, where a hidden label at the edge still widened the page. The shared Tooltip
          would open on a tap, over the dialog the button opens. */}
      <span className="hidden can-hover:block pointer-events-none absolute bottom-full left-1/2 -translate-x-1/2 mb-1.5 px-2 py-1 text-xs text-white bg-gray-900 dark:bg-gray-700 rounded whitespace-nowrap opacity-0 group-hover/repobtn:opacity-100 transition-opacity">
        {label}
      </span>
    </button>
  )
}
