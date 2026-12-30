import { useCallback, useEffect, useRef, useState, type JSX } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { listBlockers } from '@/api/workitems'
import { Button } from '@/components/ui/Button'
import { Modal } from '@/components/ui/Modal'
import { Spinner } from '@/components/ui/Spinner'
import { namespacedKey } from '@/utils/namespacedKey'

interface ConfirmOptions {
  projectKey: string
  itemNumber: number
  /** The item's namespace when it isn't the active one. */
  namespace?: string
  /** Set for a bulk change: how many of the selected items are blocked. */
  count?: number
}

/**
 * Asks before a blocked item moves into an in-progress status. `confirm`
 * resolves true on Continue and false on Cancel or dismiss; render `dialog`
 * once in the component that calls it. A component drawn in a dialog of its own
 * renders `inline` in place of its content instead: one Escape closes every
 * dialog that is open.
 */
export function useStartBlockedConfirm(): {
  confirm: (opts: ConfirmOptions) => Promise<boolean>
  dialog: JSX.Element | null
  inline: JSX.Element | null
} {
  const { t } = useTranslation()
  const [pending, setPending] = useState<ConfirmOptions | null>(null)
  const resolveRef = useRef<((ok: boolean) => void) | null>(null)

  const confirm = useCallback((opts: ConfirmOptions) => {
    resolveRef.current?.(false)
    setPending(opts)
    return new Promise<boolean>((resolve) => {
      resolveRef.current = resolve
    })
  }, [])

  const finish = useCallback((ok: boolean) => {
    resolveRef.current?.(ok)
    resolveRef.current = null
    setPending(null)
  }, [])

  // A caller that unmounts mid-question gets a Cancel.
  useEffect(() => () => resolveRef.current?.(false), [])

  const single = pending != null && pending.count == null
  const { data: blockers, isLoading } = useQuery({
    queryKey: namespacedKey(['work-item-blockers', pending?.projectKey, pending?.itemNumber], pending?.namespace),
    queryFn: () => listBlockers(pending!.projectKey, pending!.itemNumber, pending!.namespace),
    enabled: single,
    staleTime: 0,
  })

  const question = pending && (
    <>
      <div className="space-y-3 text-sm text-gray-600 dark:text-gray-300" data-testid="start-blocked-confirm">
        {pending.count != null ? (
          <p>{t('workitems.startBlocked.bulkBody', { count: pending.count })}</p>
        ) : (
          <>
            <p>{t('workitems.startBlocked.body')}</p>
            {isLoading ? (
              <Spinner size="sm" />
            ) : (
              <ul className="space-y-1">
                {(blockers?.blockers ?? []).map((b) => (
                  <li key={b.display_id} className="flex gap-2 min-w-0">
                    <span className="font-mono font-medium text-indigo-600 dark:text-indigo-400 shrink-0">{b.display_id}</span>
                    <span className="truncate">{b.title}</span>
                  </li>
                ))}
                {(blockers?.hidden_blockers ?? 0) > 0 && (
                  <li className="text-gray-500 dark:text-gray-400">
                    {t('workitems.startBlocked.hidden', { count: blockers!.hidden_blockers })}
                  </li>
                )}
              </ul>
            )}
          </>
        )}
      </div>
      <div className="mt-4 flex justify-end gap-3">
        <Button variant="secondary" onClick={() => finish(false)}>
          {t('common.cancel')}
        </Button>
        <Button onClick={() => finish(true)}>{t('workitems.startBlocked.continue')}</Button>
      </div>
    </>
  )

  return {
    confirm,
    dialog: question && (
      <Modal open onClose={() => finish(false)} title={t('workitems.startBlocked.title')}>
        {question}
      </Modal>
    ),
    inline: question && (
      <section aria-label={t('workitems.startBlocked.title')}>
        <h3 className="mb-3 text-sm font-semibold text-gray-900 dark:text-gray-100">{t('workitems.startBlocked.title')}</h3>
        {question}
      </section>
    ),
  }
}
