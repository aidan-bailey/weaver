import { getErrorKey } from '@/utils/apiError'

/** What the "This device" section of Preferences → Notifications shows. */
export type PushSectionState = 'needs_install' | 'unsupported' | 'blocked' | 'off' | 'on'

/** What the browser says about push on this device; `readPushEnv` reads it. */
export interface PushEnv {
  hasServiceWorker: boolean
  hasPushManager: boolean
  hasNotification: boolean
  /** Running as an installed app (a Home Screen app on iOS). */
  standalone: boolean
  appleMobile: boolean
  /** `null` when the browser has no `Notification`. */
  permission: 'default' | 'granted' | 'denied' | null
  /** The service worker's registration holds a push subscription. */
  subscribed: boolean
}

/**
 * Picks the section's state. An iPhone or iPad shows push only inside the installed Home
 * Screen app, so anything Apple-mobile outside it is told to install, whatever the page
 * exposes: installing is harmless, and a tap that cannot work is not.
 */
export function pushSectionState(env: PushEnv): PushSectionState {
  if (env.appleMobile && !env.standalone) return 'needs_install'
  if (!env.hasServiceWorker || !env.hasPushManager || !env.hasNotification) return 'unsupported'
  if (env.permission === 'denied') return 'blocked'
  if (env.permission === 'granted' && env.subscribed) return 'on'
  return 'off'
}

/** True for an iPhone, an iPod, an iPad, and an iPad that asks for desktop sites (it calls itself a Mac with a touch screen). */
export function isAppleMobile(userAgent: string, platform: string, maxTouchPoints: number): boolean {
  if (/iPhone|iPad|iPod/.test(userAgent)) return true
  return platform === 'MacIntel' && maxTouchPoints > 1
}

/** Decodes a base64url string (the server's VAPID public key) to the bytes `pushManager.subscribe` wants. */
export function applicationServerKey(publicKey: string): Uint8Array<ArrayBuffer> {
  const b64 = publicKey.replace(/-/g, '+').replace(/_/g, '/')
  const padded = b64 + '='.repeat((4 - (b64.length % 4)) % 4)
  const raw = atob(padded)
  const bytes = new Uint8Array(new ArrayBuffer(raw.length))
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i)
  return bytes
}

/** Whether a subscription's `options.applicationServerKey` is the server's current public key. */
export function sameServerKey(current: ArrayBuffer | null, publicKey: string): boolean {
  if (!current) return false
  const have = new Uint8Array(current)
  const want = applicationServerKey(publicKey)
  if (have.length !== want.length) return false
  for (let i = 0; i < have.length; i++) {
    if (have[i] !== want[i]) return false
  }
  return true
}

/** Whether the API said this device is not subscribed any more (a test answered gone, or the row is missing). */
export function isPushGoneError(err: unknown): boolean {
  const key = getErrorKey(err)
  return key === 'push_subscription_gone' || key === 'push_subscription_not_found'
}
