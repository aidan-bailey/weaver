import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Check } from 'lucide-react'
import { Button } from '@/components/ui/Button'
import { Spinner } from '@/components/ui/Spinner'
import { sendPushTest } from '@/api/push'
import { usePushConfig } from '@/hooks/usePush'
import { isPushGoneError, pushSectionState, type PushEnv } from '@/utils/push'
import { currentPushEndpoint, readPushEnv, restorePushSubscription, turnOffPush, turnOnPush } from '@/utils/pushDevice'
import { getLocalizedError } from '@/utils/apiError'

const FAILED_KEY = 'preferences.notifications.device.failed'

/** "This device" at the top of Preferences → Notifications: turn Web Push on for this browser, test it, turn it off. */
export function PushDeviceSection() {
  const { t } = useTranslation()
  const config = usePushConfig()
  const [env, setEnv] = useState<PushEnv | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [savedId, setSavedId] = useState<string | null>(null)

  const refresh = useCallback(async () => {
    setEnv(await readPushEnv())
  }, [])

  // Read the device once. When it is on, store the subscription again (heals a row the server
  // lost); when that fails, show Off so the tap that follows stores it for real.
  useEffect(() => {
    let cancelled = false
    void (async () => {
      const read = await readPushEnv()
      if (cancelled) return
      setEnv(read)
      if (pushSectionState(read) !== 'on') return
      if (!(await restorePushSubscription()) && !cancelled) setEnv({ ...read, subscribed: false })
    })()
    return () => {
      cancelled = true
    }
  }, [])

  // The tap handler starts turnOnPush before it does anything else: iOS shows the permission
  // prompt only while the call is still inside the tap.
  function handleTurnOn() {
    if (!config.data) return
    const turningOn = turnOnPush(config.data.public_key)
    setBusy(true)
    setError(null)
    turningOn
      .catch((err) => setError(getLocalizedError(err, t, FAILED_KEY)))
      .then(refresh)
      .catch(() => {})
      .finally(() => setBusy(false))
  }

  async function handleTurnOff() {
    setBusy(true)
    setError(null)
    try {
      await turnOffPush()
      await refresh()
    } catch (err) {
      setError(getLocalizedError(err, t, FAILED_KEY))
    } finally {
      setBusy(false)
    }
  }

  async function handleTest() {
    setBusy(true)
    setError(null)
    try {
      const endpoint = await currentPushEndpoint()
      if (!endpoint) {
        await refresh()
        return
      }
      await sendPushTest(endpoint)
      setSavedId('test')
      setTimeout(() => setSavedId(null), 2000)
    } catch (err) {
      setError(getLocalizedError(err, t, FAILED_KEY))
      if (isPushGoneError(err)) {
        // The server no longer holds this device: drop the local subscription too and show Off.
        await turnOffPush().catch(() => {})
        await refresh().catch(() => {})
      }
    } finally {
      setBusy(false)
    }
  }

  const state = env ? pushSectionState(env) : null

  return (
    <section className="mt-6" data-testid="push-device-section">
      <h2 className="text-base font-semibold text-gray-900 dark:text-gray-100">
        {t('preferences.notifications.device.title')}
      </h2>

      {state === null && (
        <div className="flex justify-center py-4">
          <Spinner />
        </div>
      )}

      {state === 'needs_install' && <Line text={t('preferences.notifications.device.needsInstall')} />}
      {state === 'unsupported' && <Line text={t('preferences.notifications.device.unsupported')} />}
      {state === 'blocked' && <Line text={t('preferences.notifications.device.blocked')} />}

      {state === 'off' && (
        <>
          <Line text={t('preferences.notifications.device.description')} />
          <div className="mt-3">
            <Button onClick={handleTurnOn} disabled={!config.data || busy}>
              {t('preferences.notifications.device.turnOn')}
            </Button>
          </div>
          {config.isError && <ErrorLine text={getLocalizedError(config.error, t, FAILED_KEY)} />}
        </>
      )}

      {state === 'on' && (
        <>
          <p className="mt-1 flex items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
            <Check className="h-4 w-4 text-green-500" />
            {t('preferences.notifications.device.on')}
          </p>
          <div className="mt-3 flex items-center gap-3">
            <Button variant="secondary" onClick={handleTest} disabled={busy}>
              {t('preferences.notifications.device.sendTest')}
            </Button>
            {savedId === 'test' && (
              <span className="flex items-center gap-1 text-sm text-green-600 dark:text-green-400">
                <Check className="h-4 w-4 text-green-500" />
                {t('preferences.notifications.device.testSent')}
              </span>
            )}
            <Button variant="secondary" onClick={handleTurnOff} disabled={busy}>
              {t('preferences.notifications.device.turnOff')}
            </Button>
          </div>
        </>
      )}

      {error && <ErrorLine text={error} />}
    </section>
  )
}

function Line({ text }: { text: string }) {
  return <p className="mt-1 text-sm text-gray-500 dark:text-gray-400">{text}</p>
}

function ErrorLine({ text }: { text: string }) {
  return (
    <p role="alert" className="mt-2 text-sm text-red-600 dark:text-red-400">
      {text}
    </p>
  )
}
