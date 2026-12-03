import { Building2 } from 'lucide-react'
import { ICON_MAP, getColorClasses } from '@/utils/namespaceIcons'

interface NamespaceIconProps {
  icon: string
  color?: string
  className?: string
}

export function NamespaceIcon({ icon, color = 'slate', className = 'h-4 w-4' }: NamespaceIconProps) {
  const IconComponent = ICON_MAP[icon] ?? Building2
  const colorClass = getColorClasses(color).text
  return <IconComponent className={`${className} ${colorClass}`} />
}
