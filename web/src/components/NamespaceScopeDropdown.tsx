import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Plus, Settings } from 'lucide-react'
import { useNamespaceContext } from '@/contexts/NamespaceContext'
import { useNavigationGuard } from '@/contexts/NavigationGuardContext'
import { useScope } from '@/hooks/useScope'
import { toUrlSegment } from '@/utils/namespaceUrl'
import { NamespaceIcon } from '@/components/NamespaceIcon'
import { CreateNamespaceModal } from '@/components/CreateNamespaceModal'

const DEFAULT_NAMESPACE = 'default'

const ROW_CLASS = 'w-full text-left px-3 py-2 text-sm flex items-center gap-2.5'
const CURRENT_ROW_CLASS = 'bg-indigo-50 dark:bg-indigo-900/30 text-indigo-700 dark:text-indigo-300'
const OTHER_ROW_CLASS = 'text-gray-700 dark:text-gray-300 hover:bg-gray-100 dark:hover:bg-gray-700'

/**
 * The Namespace half of the sidebar's scope switcher: the scope's namespace on
 * the trigger, and a list of Global and every other namespace to switch to.
 * Picking one lands on that namespace with Project reset to All.
 */
export function NamespaceScopeDropdown({ showLabels }: { showLabels: boolean }) {
  const { t } = useTranslation()
  const { scope, setScope } = useScope()
  const { namespaces, setActiveNamespace } = useNamespaceContext()
  const { guardedNavigate } = useNavigationGuard()
  const [open, setOpen] = useState(false)
  const [createOpen, setCreateOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)

  // Close on a click outside or Escape while the list is open.
  useEffect(() => {
    if (!open) return
    const onMouseDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false)
    }
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return
      setOpen(false)
      triggerRef.current?.focus()
    }
    document.addEventListener('mousedown', onMouseDown)
    document.addEventListener('keydown', onKeyDown)
    return () => {
      document.removeEventListener('mousedown', onMouseDown)
      document.removeEventListener('keydown', onKeyDown)
    }
  }, [open])

  const current = namespaces.find((ns) => ns.slug === scope.namespace)
  const isGlobal = scope.namespace === DEFAULT_NAMESPACE
  const triggerIcon = isGlobal ? 'globe' : (current?.icon ?? 'building2')
  const triggerColor = isGlobal ? 'slate' : (current?.color ?? 'slate')
  const triggerName = isGlobal ? t('scope.global') : (current?.display_name ?? scope.namespace)

  function pick(slug: string) {
    setOpen(false)
    setScope({ namespace: slug, projectKey: null })
  }

  return (
    <>
      <div className="relative mb-1" ref={ref}>
        <button
          ref={triggerRef}
          type="button"
          data-testid="namespace-switcher"
          onClick={() => setOpen(!open)}
          aria-label={t('namespaces.switchNamespace')}
          aria-expanded={open}
          className={`group/ns w-full flex items-center gap-2.5 rounded-md text-sm font-semibold transition-colors ${
            showLabels ? 'px-3 py-2' : 'justify-center py-2'
          } text-gray-900 dark:text-gray-100 hover:bg-gray-100 dark:hover:bg-gray-800`}
        >
          <NamespaceIcon icon={triggerIcon} color={triggerColor} className="h-5 w-5 shrink-0" />
          {showLabels && <span className="flex-1 truncate text-left">{triggerName}</span>}
          {!showLabels && !open && (
            <span className="pointer-events-none absolute left-full ml-2 rounded bg-gray-900 px-2 py-1 text-xs whitespace-nowrap text-white opacity-0 transition-opacity group-hover/ns:opacity-100 dark:bg-gray-700 z-50">
              {triggerName}
            </span>
          )}
        </button>
        {open && (
          <div
            data-testid="scope-namespace-list"
            className={`absolute z-50 w-64 max-w-[calc(100vw-2rem)] bg-white/95 dark:bg-gray-800/95 sm:bg-white/40 sm:dark:bg-gray-800/40 backdrop-blur-sm rounded-md shadow-lg border border-gray-200 dark:border-gray-600 py-1 ${
              showLabels ? 'left-0 top-full mt-1' : 'left-full top-0 ml-2'
            }`}
          >
            <div className="px-3 py-1.5 text-xs font-medium text-gray-400 dark:text-gray-500 uppercase tracking-wider">
              {t('namespaces.title')}
            </div>
            {/* The sidebar is sticky, so the page can't scroll the
                dropdown's end into view: the list scrolls instead,
                keeping Create namespace on screen. */}
            <div className="max-h-[40dvh] overflow-y-auto">
              <button
                type="button"
                onClick={() => pick(DEFAULT_NAMESPACE)}
                className={`${ROW_CLASS} ${isGlobal ? CURRENT_ROW_CLASS : OTHER_ROW_CLASS}`}
              >
                <NamespaceIcon icon="globe" color="slate" className="h-4 w-4 shrink-0" />
                <div className="min-w-0 flex-1 font-medium truncate">{t('scope.global')}</div>
                {isGlobal && (
                  <span className="text-xs text-indigo-600 dark:text-indigo-400 shrink-0">{t('common.current')}</span>
                )}
              </button>
              {namespaces
                .filter((ns) => !ns.is_default)
                .map((ns) => {
                  const isCurrent = ns.slug === scope.namespace
                  return (
                    <button
                      type="button"
                      key={ns.slug}
                      onClick={() => pick(ns.slug)}
                      className={`${ROW_CLASS} ${isCurrent ? CURRENT_ROW_CLASS : OTHER_ROW_CLASS}`}
                    >
                      <NamespaceIcon icon={ns.icon} color={ns.color} className="h-4 w-4 shrink-0" />
                      <div className="min-w-0 flex-1">
                        <div className="font-medium truncate">{ns.display_name}</div>
                        <div className="text-xs text-gray-400 dark:text-gray-500">{ns.slug}</div>
                      </div>
                      {isCurrent && (
                        <span className="text-xs text-indigo-600 dark:text-indigo-400 shrink-0">{t('common.current')}</span>
                      )}
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation()
                          setOpen(false)
                          guardedNavigate(`/${toUrlSegment(ns.slug)}/settings`)
                        }}
                        className="p-1 rounded text-gray-400 hover:text-gray-600 dark:hover:text-gray-300 shrink-0"
                        aria-label={t('namespaces.settings')}
                      >
                        <Settings className="h-3.5 w-3.5" />
                      </button>
                    </button>
                  )
                })}
            </div>
            <div className="border-t border-gray-100 dark:border-gray-700 mt-1 pt-1">
              <button
                type="button"
                onClick={() => {
                  setOpen(false)
                  setCreateOpen(true)
                }}
                className="w-full text-left px-3 py-2 text-sm text-gray-500 dark:text-gray-400 hover:bg-gray-100 dark:hover:bg-gray-700 flex items-center gap-2.5"
              >
                <Plus className="h-4 w-4" />
                {t('namespaces.createNew')}
              </button>
            </div>
          </div>
        )}
      </div>
      <CreateNamespaceModal
        open={createOpen}
        onClose={() => setCreateOpen(false)}
        onCreated={(ns) => {
          setCreateOpen(false)
          setActiveNamespace(ns.slug)
          guardedNavigate(`/${toUrlSegment(ns.slug)}/settings`)
        }}
      />
    </>
  )
}
