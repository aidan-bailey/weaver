import type { ComponentType } from 'react'
import { ScrollableRow } from '@/components/ui/ScrollableRow'

interface Tab {
  key: string
  label: string
  icon?: ComponentType<{ className?: string }>
}

interface TabsProps {
  tabs: Tab[]
  activeTab: string
  onTabChange: (key: string) => void
}

export function Tabs({ tabs, activeTab, onTabChange }: TabsProps) {
  // A count that loads late widens its tab and pushes the ones after it along, so the labels bring the open tab
  // back into view too.
  const reveal = [activeTab, ...tabs.map((tab) => tab.label)].join('\n')
  return (
    <ScrollableRow
      className="border-b border-gray-200 dark:border-gray-700"
      // The tabs hang 1px over the border: without overflow-y-hidden that pixel would scroll.
      contentClassName="!gap-0 overflow-y-hidden"
      gradientFrom="from-gray-50 dark:from-gray-900"
      revealCurrentOn={reveal}
    >
      {tabs.map((tab) => {
        const isActive = tab.key === activeTab
        const Icon = tab.icon
        return (
          <button
            key={tab.key}
            aria-current={isActive ? 'page' : undefined}
            onClick={() => onTabChange(tab.key)}
            className={`px-4 py-2 text-sm font-medium transition-colors -mb-px inline-flex items-center gap-1.5 shrink-0 whitespace-nowrap ${
              isActive
                ? 'text-indigo-600 dark:text-indigo-400 border-b-2 border-indigo-600 dark:border-indigo-400 font-semibold'
                : 'text-gray-500 dark:text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 border-b-2 border-transparent'
            }`}
          >
            {Icon && <Icon className="h-3.5 w-3.5" />}
            {tab.label}
          </button>
        )
      })}
    </ScrollableRow>
  )
}
