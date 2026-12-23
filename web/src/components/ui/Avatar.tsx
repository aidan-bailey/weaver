import { createElement, useState } from 'react'
import { Tooltip } from './Tooltip'
import { agentIcon as agentIconFor } from '@/utils/agentIcons'

const sizeClasses = {
  xs: 'h-4.5 w-4.5 text-[0.6rem]',
  sm: 'h-6 w-6 text-xs',
  md: 'h-8 w-8 text-sm',
  lg: 'h-10 w-10 text-base',
  xl: 'h-28 w-28 text-3xl',
} as const

const iconSizeClasses: Record<keyof typeof sizeClasses, string> = {
  xs: 'h-3 w-3',
  sm: 'h-3.5 w-3.5',
  md: 'h-4 w-4',
  lg: 'h-5 w-5',
  xl: 'h-14 w-14',
}

interface AvatarProps {
  name: string
  avatarUrl?: string
  /** An agent's icon name: draws that icon in the circle, in place of the initials or the image. */
  agentIcon?: string
  size?: keyof typeof sizeClasses
}

function getInitials(name: string): string {
  return name
    .split(' ')
    .map((p) => p[0])
    .filter(Boolean)
    .slice(0, 2)
    .join('')
    .toUpperCase()
}

export function Avatar({ name, avatarUrl, agentIcon, size = 'md' }: AvatarProps) {
  const [imgError, setImgError] = useState(false)
  // createElement, not <Icon/>: the component is picked from a fixed map by name.
  const icon = agentIcon
    ? createElement(agentIconFor(agentIcon), { className: iconSizeClasses[size], 'aria-hidden': true })
    : null

  if (avatarUrl && !imgError && !icon) {
    return (
      <Tooltip content={name}>
        <img
          src={avatarUrl}
          alt={name}
          onError={() => setImgError(true)}
          className={`inline-flex rounded-full object-cover ${sizeClasses[size]}`}
        />
      </Tooltip>
    )
  }

  return (
    <Tooltip content={name}>
      <span
        className={`inline-flex items-center justify-center rounded-full bg-indigo-600 text-white font-medium ${sizeClasses[size]}`}
      >
        {icon ?? getInitials(name)}
      </span>
    </Tooltip>
  )
}
