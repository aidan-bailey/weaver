import { describe, expect, it } from 'vitest'
import { AxiosError, type AxiosResponse } from 'axios'
import {
  applicationServerKey,
  isAppleMobile,
  isPushGoneError,
  pushSectionState,
  sameServerKey,
  type PushEnv,
  type PushSectionState,
} from './push'

const base: PushEnv = {
  hasServiceWorker: true,
  hasPushManager: true,
  hasNotification: true,
  standalone: false,
  appleMobile: false,
  permission: 'default',
  subscribed: false,
}

describe('pushSectionState', () => {
  it.each<[string, Partial<PushEnv>, PushSectionState]>([
    ['an iPhone in a browser tab', { appleMobile: true, hasPushManager: false }, 'needs_install'],
    ['an iPhone in a browser tab that shows a PushManager', { appleMobile: true }, 'needs_install'],
    ['an iPhone, installed', { appleMobile: true, standalone: true }, 'off'],
    ['an iPhone, installed, on an iOS without push', { appleMobile: true, standalone: true, hasPushManager: false }, 'unsupported'],
    ['no service worker', { hasServiceWorker: false }, 'unsupported'],
    ['no PushManager on a desktop', { hasPushManager: false }, 'unsupported'],
    ['no Notification', { hasNotification: false, permission: null }, 'unsupported'],
    ['denied', { permission: 'denied', subscribed: true }, 'blocked'],
    ['granted, no subscription', { permission: 'granted' }, 'off'],
    ['a subscription without permission', { subscribed: true }, 'off'],
    ['granted and subscribed', { permission: 'granted', subscribed: true }, 'on'],
  ])('%s', (_name, over, want) => {
    expect(pushSectionState({ ...base, ...over })).toBe(want)
  })
})

describe('isAppleMobile', () => {
  it('reads iPhones, iPads and desktop-mode iPads as Apple mobile', () => {
    const iphone = 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 Version/17.5 Mobile/15E148 Safari/604.1'
    const mac = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 Version/17.5 Safari/605.1.15'
    const android = 'Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 Chrome/126.0 Mobile Safari/537.36'
    expect(isAppleMobile(iphone, 'iPhone', 5)).toBe(true)
    expect(isAppleMobile(mac, 'MacIntel', 5)).toBe(true)
    expect(isAppleMobile(mac, 'MacIntel', 0)).toBe(false)
    expect(isAppleMobile(android, 'Linux armv81', 5)).toBe(false)
  })
})

describe('applicationServerKey', () => {
  it('converts a base64url key to bytes', () => {
    expect(Array.from(applicationServerKey('BP__-w'))).toEqual([4, 255, 255, 251])
    const real = 'BEl62iUYgUivxIkv69yViEuiBIa-ib37ARXoP7hGVWhsr6OzHPkN_8Yn7xAnrnwTr9uvSTT-fhjWSOZ0zPP2yTU'
    expect(real).toHaveLength(87)
    const bytes = applicationServerKey(real)
    expect(bytes).toHaveLength(65)
    expect(bytes[0]).toBe(4)
  })
})

describe('sameServerKey', () => {
  const key = 'BP__-w'
  const buf = (bytes: number[]) => new Uint8Array(bytes).buffer as ArrayBuffer

  it('compares the browser\'s key with the server\'s', () => {
    expect(sameServerKey(buf([4, 255, 255, 251]), key)).toBe(true)
    expect(sameServerKey(buf([4, 255, 255, 250]), key)).toBe(false)
    expect(sameServerKey(buf([4, 255, 255]), key)).toBe(false)
    expect(sameServerKey(null, key)).toBe(false)
  })
})

describe('isPushGoneError', () => {
  function apiError(errorKey: string, status: number): AxiosError {
    const response = { status, data: { error: { error_key: errorKey } } } as AxiosResponse
    return new AxiosError('failed', undefined, undefined, undefined, response)
  }

  it('reads both "not subscribed" answers as gone', () => {
    expect(isPushGoneError(apiError('push_subscription_gone', 404))).toBe(true)
    expect(isPushGoneError(apiError('push_subscription_not_found', 404))).toBe(true)
    expect(isPushGoneError(apiError('push_send_failed', 503))).toBe(false)
    expect(isPushGoneError(apiError('push_send_unreachable', 503))).toBe(false)
    expect(isPushGoneError(new Error('push_subscription_gone'))).toBe(false)
    expect(isPushGoneError(null)).toBe(false)
  })
})
