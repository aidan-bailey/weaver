import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Input } from '@/components/ui/Input'
import { Spinner } from '@/components/ui/Spinner'
import { useDirtyGuard } from '@/hooks/useDirtyGuard'
import {
  useResetServerLogRetention,
  useServerLogRetention,
  useServerLogStats,
  useSetServerLogRetention,
} from '@/hooks/useServerLogs'
import { getLocalizedError } from '@/utils/apiError'
import { localTimeFormatter } from '@/utils/localTime'
import { formatLogBytes, parseRetentionDays, parseRetentionMB } from '@/utils/serverLogs'

/** How long the green check stays after a save. */
const SAVED_MS = 2000

/** What the admin has typed and not saved; a field that is absent shows the server's value. */
interface Draft {
  days?: string
  mb?: string
}

/**
 * A count already formatted for the interface language, for a `{{count}}` placeholder. i18next types `count`
 * as a number, but a string skips plural handling, which these keys don't have, and prints as it is.
 */
function formattedCount(n: number, language: string): number {
  return n.toLocaleString(language) as unknown as number
}

/** Whether a field's text is a different value than the server's (an unparsable text always is). */
function fieldChanged(text: string | undefined, parsed: number | null, serverValue: number): boolean {
  return text !== undefined && (parsed === null || parsed !== serverValue)
}

/** System Settings → Logs: how long and how much of the server log is kept, and what it holds now. */
export function LogRetentionCard() {
  const { t, i18n } = useTranslation()
  const { data: retention, isError: loadFailed, error: loadError } = useServerLogRetention()
  const { data: stats } = useServerLogStats()
  const save = useSetServerLogRetention()
  const reset = useResetServerLogRetention()
  const [draft, setDraft] = useState<Draft>({})
  const [saved, setSaved] = useState(false)
  const [error, setError] = useState('')
  const savedTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  useEffect(() => () => clearTimeout(savedTimer.current), [])

  const daysText = draft.days ?? (retention ? String(retention.max_age_days) : '')
  const mbText = draft.mb ?? (retention ? String(retention.max_size_mb) : '')
  const days = parseRetentionDays(daysText)
  const mb = parseRetentionMB(mbText)
  const dirty =
    retention !== undefined &&
    (fieldChanged(draft.days, days, retention.max_age_days) || fieldChanged(draft.mb, mb, retention.max_size_mb))
  const canSave = dirty && days !== null && mb !== null
  const busy = save.isPending || reset.isPending
  const { modal } = useDirtyGuard(dirty)

  function edit(patch: Draft) {
    setDraft((prev) => ({ ...prev, ...patch }))
    setSaved(false)
    setError('')
  }

  function showSaved() {
    setSaved(true)
    clearTimeout(savedTimer.current)
    savedTimer.current = setTimeout(() => setSaved(false), SAVED_MS)
  }

  async function handleSave() {
    if (!canSave) return
    setSaved(false)
    setError('')
    try {
      await save.mutateAsync({ max_age_days: days, max_size_mb: mb })
      setDraft({})
      showSaved()
    } catch (err) {
      setError(getLocalizedError(err, t, 'logs.retention.saveError'))
    }
  }

  async function handleReset() {
    setSaved(false)
    setError('')
    try {
      await reset.mutateAsync()
      setDraft({})
      showSaved()
    } catch (err) {
      setError(getLocalizedError(err, t, 'logs.retention.saveError'))
    }
  }

  const formatTime = localTimeFormatter(i18n.language)

  function body() {
    // A failed refetch keeps the form while there is data to show.
    if (loadFailed && !retention) {
      return (
        <p role="alert" className="text-sm text-red-600 dark:text-red-400">
          {getLocalizedError(loadError, t, 'logs.loadError')}
        </p>
      )
    }
    if (!retention) {
      return (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )
    }
    return (
      <>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <Input
            label={t('logs.retention.days')}
            type="text"
            inputMode="numeric"
            value={daysText}
            disabled={busy}
            onChange={(e) => edit({ days: e.target.value })}
            error={draft.days !== undefined && days === null ? t('logs.retention.daysRange') : undefined}
          />
          <Input
            label={t('logs.retention.mb')}
            type="text"
            inputMode="numeric"
            value={mbText}
            disabled={busy}
            onChange={(e) => edit({ mb: e.target.value })}
            error={draft.mb !== undefined && mb === null ? t('logs.retention.mbRange') : undefined}
          />
        </div>
        {stats && (
          <p className="text-sm text-gray-500 dark:text-gray-400">
            {t('logs.retention.now', { size: formatLogBytes(stats.total_bytes), count: formattedCount(stats.entries, i18n.language) })}
            {stats.oldest_at && <> · {t('logs.retention.oldest', { time: formatTime(stats.oldest_at) })}</>}
            {typeof stats.pending === 'number' && stats.pending > 0 && (
              <> · {t('logs.retention.pending', { count: formattedCount(stats.pending, i18n.language) })}</>
            )}
          </p>
        )}
        <div className="flex flex-wrap items-center gap-3">
          <Button type="button" onClick={handleSave} disabled={!canSave || busy}>
            {t('logs.retention.save')}
          </Button>
          <Button type="button" variant="secondary" onClick={handleReset} disabled={busy}>
            {t('logs.retention.reset')}
          </Button>
          {saved && (
            <span className="inline-flex items-center gap-1 text-sm text-green-600 dark:text-green-400">
              <Check className="h-4 w-4" aria-hidden="true" />
              <span className="sr-only">{t('logs.retention.saved')}</span>
            </span>
          )}
        </div>
        {error && (
          <p role="alert" className="text-sm text-red-600 dark:text-red-400">
            {error}
          </p>
        )}
      </>
    )
  }

  return (
    <section aria-label={t('logs.retention.title')} className="rounded-lg border border-gray-200 dark:border-gray-700 p-6 space-y-4">
      <h3 className="text-lg font-medium text-gray-900 dark:text-gray-100">{t('logs.retention.title')}</h3>
      {body()}
      {modal}
    </section>
  )
}
