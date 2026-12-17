import { deletePushSubscription, storePushSubscription } from '@/api/push'
import { applicationServerKey, isAppleMobile, sameServerKey, type PushEnv } from '@/utils/push'

/** Registers the notification-only service worker (`web/public/sw.js`). A browser without service workers, or a refused registration, leaves the app as it was. */
export function registerServiceWorker(): void {
  if (typeof navigator === 'undefined' || !navigator.serviceWorker) return
  navigator.serviceWorker.register('/sw.js').catch(() => {})
}

/** How long a tap waits for the service worker to become ready before it reports a failure. */
const READY_TIMEOUT_MS = 10_000

/** The registration of the service worker, or undefined when the browser has none (or no service workers). */
async function currentRegistration(): Promise<ServiceWorkerRegistration | undefined> {
  if (typeof navigator === 'undefined' || !navigator.serviceWorker) return undefined
  try {
    return await navigator.serviceWorker.getRegistration()
  } catch {
    return undefined
  }
}

async function currentSubscription(): Promise<PushSubscription | null> {
  try {
    const reg = await currentRegistration()
    return (await reg?.pushManager?.getSubscription()) ?? null
  } catch {
    return null
  }
}

/** The active service worker's registration; rejects when it does not become ready in time (a failed registration never does). */
async function readyRegistration(): Promise<ServiceWorkerRegistration> {
  let timer: ReturnType<typeof setTimeout> | undefined
  const timeout = new Promise<never>((_, reject) => {
    timer = setTimeout(() => reject(new Error('The service worker did not become ready')), READY_TIMEOUT_MS)
  })
  try {
    return await Promise.race([navigator.serviceWorker.ready, timeout])
  } finally {
    clearTimeout(timer)
  }
}

/** Reads what this browser can do about push, and whether it holds a subscription. */
export async function readPushEnv(): Promise<PushEnv> {
  const hasNotification = typeof window !== 'undefined' && 'Notification' in window
  const standalone =
    window.matchMedia('(display-mode: standalone)').matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true
  return {
    hasServiceWorker: !!navigator.serviceWorker,
    hasPushManager: 'PushManager' in window,
    hasNotification,
    standalone,
    appleMobile: isAppleMobile(navigator.userAgent, navigator.platform, navigator.maxTouchPoints),
    permission: hasNotification ? Notification.permission : null,
    subscribed: (await currentSubscription()) !== null,
  }
}

/**
 * Asks for permission, subscribes this device and stores the subscription. Resolves without
 * subscribing when the user does not grant permission; the caller reads the state again.
 *
 * `Notification.requestPermission()` is called before anything else can yield: iOS shows the
 * prompt only while the call is still inside the tap that started it.
 */
export async function turnOnPush(publicKey: string): Promise<void> {
  const asked = Notification.requestPermission()
  if ((await asked) !== 'granted') return

  const reg = await readyRegistration()
  const options = { userVisibleOnly: true, applicationServerKey: applicationServerKey(publicKey) }

  let sub = await reg.pushManager.getSubscription()
  if (sub && !sameServerKey(sub.options.applicationServerKey, publicKey)) {
    // Made with another server key (the database was restored, say): the push service would refuse it.
    await sub.unsubscribe()
    sub = null
  }
  if (!sub) {
    try {
      sub = await reg.pushManager.subscribe(options)
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'InvalidStateError')) throw err
      // A subscription with another key is still there: drop it and subscribe once more.
      await (await reg.pushManager.getSubscription())?.unsubscribe()
      sub = await reg.pushManager.subscribe(options)
    }
  }

  try {
    await storePushSubscription(sub.toJSON())
  } catch (err) {
    // Keep the browser and the server agreeing: nothing stored there, nothing subscribed here.
    await sub.unsubscribe().catch(() => {})
    throw err
  }
}

/** Removes this device's subscription from the server (a failure is ignored), then from the browser. */
export async function turnOffPush(): Promise<void> {
  const sub = await currentSubscription()
  if (!sub) return
  await deletePushSubscription(sub.endpoint).catch(() => {})
  await sub.unsubscribe().catch(() => {})
}

/**
 * Stores the browser's existing subscription for the signed-in user again, when permission is
 * granted: it moves a device to whoever is signed in and heals a row the server lost.
 * True when a subscription was stored; false when there was nothing to store or it failed.
 */
export async function restorePushSubscription(): Promise<boolean> {
  if (typeof window === 'undefined' || !('Notification' in window) || Notification.permission !== 'granted') return false
  const sub = await currentSubscription()
  if (!sub) return false
  try {
    await storePushSubscription(sub.toJSON())
    return true
  } catch {
    return false
  }
}

/** The endpoint of this device's push subscription, or null when it holds none. The server knows the device by it. */
export async function currentPushEndpoint(): Promise<string | null> {
  return (await currentSubscription())?.endpoint ?? null
}
