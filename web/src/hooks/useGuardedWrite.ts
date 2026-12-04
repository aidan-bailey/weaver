import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { WriteResult } from '@/hooks/useMemories'
import { getLocalizedError } from '@/utils/apiError'
import type { WriteCheck } from '@/utils/memoryWriteCheck'

/**
 * The state of one guarded memory write: whether it is running, the message of the error that
 * stopped it, and the check that blocked it (for `ChangedSinceModal`). `attempt(op, onDone)` runs
 * `op` (a `checkThenPut` or `checkThenDelete` call): a blocked result is kept in `blocked`, an
 * error becomes `error` (translated, falling back to `failedKey`), and a done result calls
 * `onDone(created)`. To overwrite after a block, clear `blocked` and attempt again with `force`.
 */
export function useGuardedWrite(failedKey: string) {
  const { t } = useTranslation()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [blocked, setBlocked] = useState<WriteCheck | null>(null)

  async function attempt(op: () => Promise<WriteResult>, onDone: (created: boolean) => void) {
    setBusy(true)
    setError(null)
    try {
      const result = await op()
      if (result.kind === 'blocked') {
        setBlocked(result.check)
        return
      }
      setBlocked(null)
      onDone(result.created)
    } catch (err) {
      setError(getLocalizedError(err, t, failedKey))
    } finally {
      setBusy(false)
    }
  }

  return { busy, error, blocked, setBlocked, clearError: () => setError(null), attempt }
}
