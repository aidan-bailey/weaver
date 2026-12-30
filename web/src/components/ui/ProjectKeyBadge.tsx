const sizeClasses = {
  default: 'inline-flex shrink-0 text-sm px-2.5 py-0.5 min-w-[4.5rem]',
  nav: 'inline-flex shrink-0 text-sm px-2.5 py-1',
  // The phone's top bar has no room to spare, so there a long key ends in an ellipsis.
  'nav-mobile': 'block min-w-0 truncate text-sm px-1.5 py-1',
  icon: 'inline-flex shrink-0 text-xs leading-none px-1.5 py-0.5',
} as const

interface ProjectKeyBadgeProps {
  children: React.ReactNode
  size?: keyof typeof sizeClasses
}

export function ProjectKeyBadge({ children, size = 'default' }: ProjectKeyBadgeProps) {
  return (
    <span className={`items-center justify-center rounded-md bg-indigo-100 dark:bg-indigo-900/40 text-indigo-700 dark:text-indigo-300 font-bold ${sizeClasses[size]}`}>
      {children}
    </span>
  )
}
