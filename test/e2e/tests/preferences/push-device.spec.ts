import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createLoggedInUser } from '../../lib/loom';
import type { APIRequestContext, Page } from '@playwright/test';
import { randomUUID } from 'crypto';

// "This device" on Preferences → Notifications (ADEVT-1568). The stack's origin is not a secure
// context, so the real navigator.serviceWorker is absent: the browser's push APIs are stubbed.
// The real POST /user/push/test is never reached: it would post to the stored fake endpoint at Apple.
const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
const IPHONE_UA =
  'Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.5 Mobile/15E148 Safari/604.1';

interface PushStub {
  /** The permission before anything is asked. */
  permission: 'default' | 'granted' | 'denied';
  /** The browser already holds a subscription. */
  subscribed?: boolean;
}

/**
 * Defines navigator.serviceWorker (register, ready, getRegistration), PushManager and Notification
 * with a fake subscription whose endpoint is returned. Permission and the subscription live in
 * localStorage, so a reload sees the same device. Like a real browser, subscribe() refuses without
 * permission, without userVisibleOnly or without a key, and when a subscription already exists.
 */
async function stubPush(page: Page, stub: PushStub): Promise<string> {
  const id = randomUUID();
  await page.addInitScript(
    ({ id, permission, subscribed }) => {
      const store = window.localStorage;
      if (store.getItem('e2e_push_id') === null) {
        store.setItem('e2e_push_id', id);
        store.setItem('e2e_push_permission', permission);
        if (subscribed) store.setItem('e2e_push_subscribed', '1');
      }
      const b64url = (bytes: Uint8Array) =>
        btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
      const p256dh = new Uint8Array(65).fill(7);
      p256dh[0] = 4;
      const auth = new Uint8Array(16).fill(9);

      const makeSubscription = () => {
        const keyJSON = store.getItem('e2e_push_key');
        return {
          endpoint: 'https://web.push.apple.com/e2e-' + store.getItem('e2e_push_id'),
          options: { applicationServerKey: keyJSON ? new Uint8Array(JSON.parse(keyJSON)).buffer : null },
          toJSON: () => ({ endpoint: 'https://web.push.apple.com/e2e-' + store.getItem('e2e_push_id'), expirationTime: null, keys: { p256dh: b64url(p256dh), auth: b64url(auth) } }),
          unsubscribe: async () => {
            store.removeItem('e2e_push_subscribed');
            store.removeItem('e2e_push_key');
            return true;
          },
        };
      };
      const pushManager = {
        getSubscription: async () => (store.getItem('e2e_push_subscribed') ? makeSubscription() : null),
        subscribe: async (opts: { userVisibleOnly?: boolean; applicationServerKey?: ArrayBufferView | null }) => {
          if (store.getItem('e2e_push_permission') !== 'granted') throw new DOMException('Permission denied', 'NotAllowedError');
          if (opts?.userVisibleOnly !== true) throw new DOMException('userVisibleOnly must be true', 'NotAllowedError');
          if (!opts.applicationServerKey || opts.applicationServerKey.byteLength !== 65) throw new DOMException('bad key', 'InvalidAccessError');
          if (store.getItem('e2e_push_subscribed')) throw new DOMException('A subscription with another key exists', 'InvalidStateError');
          store.setItem('e2e_push_subscribed', '1');
          const key = new Uint8Array(opts.applicationServerKey.buffer, opts.applicationServerKey.byteOffset, opts.applicationServerKey.byteLength);
          store.setItem('e2e_push_key', JSON.stringify(Array.from(key)));
          return makeSubscription();
        },
      };
      const registration = { pushManager };
      Object.defineProperty(navigator, 'serviceWorker', {
        configurable: true,
        value: {
          register: async () => registration,
          getRegistration: async () => registration,
          ready: Promise.resolve(registration),
        },
      });
      (window as any).PushManager = function PushManager() {};
      const FakeNotification: any = function Notification() {};
      Object.defineProperty(FakeNotification, 'permission', { get: () => store.getItem('e2e_push_permission') });
      FakeNotification.requestPermission = async () => {
        if (store.getItem('e2e_push_permission') === 'default') store.setItem('e2e_push_permission', 'granted');
        return store.getItem('e2e_push_permission');
      };
      (window as any).Notification = FakeNotification;
    },
    { id, permission: stub.permission, subscribed: !!stub.subscribed },
  );
  return `https://web.push.apple.com/e2e-${id}`;
}

/** A browser without push: no service worker, no PushManager (Notification stays, as on a desktop Safari). */
async function noPush(page: Page) {
  await page.addInitScript(() => {
    delete (Navigator.prototype as any).serviceWorker;
    delete (window as any).PushManager;
  });
}

async function removeDevice(request: APIRequestContext, token: string, endpoint: string) {
  await request.delete(`${BASE_URL}/api/v1/user/push/subscriptions`, {
    headers: { Authorization: `Bearer ${token}` },
    params: { endpoint },
  });
}

const section = (page: Page) => page.getByTestId('push-device-section');
const isStore = (method: string) => (r: { url(): string; request(): { method(): string } }) =>
  new URL(r.url()).pathname === '/api/v1/user/push/subscriptions' && r.request().method() === method;

test.describe('This device (Web Push)', () => {
  // The endpoint of the device a test stored, removed after it so the worker never holds a made-up Apple endpoint.
  let stored: string | null = null;

  test.beforeEach(() => {
    stored = null;
  });

  test.afterEach(async ({ request, testUser }) => {
    if (stored) await removeDevice(request, testUser.token, stored);
  });

  test('a browser without push says so', async ({ page }) => {
    await noPush(page);
    await page.goto('/preferences/notifications');
    await expect(section(page).getByText("This browser can't show notifications.")).toBeVisible();
    await expect(page.getByRole('button', { name: 'Turn on notifications' })).toHaveCount(0);
  });

  test('an iPhone in a tab is told to install', async ({ browser, testUser }) => {
    const context = await browser.newContext({
      userAgent: IPHONE_UA,
      storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: testUser.token }] }] },
    });
    try {
      const page = await context.newPage();
      await noPush(page);
      await page.goto('/preferences/notifications');
      await expect(section(page).getByText(/notifications need the Home Screen app/)).toBeVisible();
      await expect(section(page).getByText(/tap Share, then Add to Home Screen/)).toBeVisible();
      await expect(page.getByRole('button', { name: 'Turn on notifications' })).toHaveCount(0);
    } finally {
      await context.close();
    }
  });

  test('blocked notifications say so', async ({ page }) => {
    await stubPush(page, { permission: 'denied' });
    await page.goto('/preferences/notifications');
    await expect(section(page).getByText("Notifications are blocked for Weaver in this device's settings.")).toBeVisible();
    await expect(page.getByRole('button', { name: 'Turn on notifications' })).toHaveCount(0);
  });

  test('turning on stores the device, a reload keeps it, turning off removes it', async ({ page }) => {
    stored = await stubPush(page, { permission: 'default' });
    await page.goto('/preferences/notifications');

    // "This device" comes before the "Email" heading.
    const device = page.getByRole('heading', { name: 'This device', exact: true });
    const email = page.getByRole('heading', { name: 'Email', exact: true });
    await expect(device).toBeVisible();
    await expect(email).toBeVisible();
    const deviceBox = await device.boundingBox();
    const emailBox = await email.boundingBox();
    expect(deviceBox!.y).toBeLessThan(emailBox!.y);

    // The button waits for the server's public key, then stores the device.
    const turnOn = page.getByRole('button', { name: 'Turn on notifications' });
    await expect(turnOn).toBeEnabled();
    const stores = page.waitForResponse(isStore('POST'));
    await turnOn.click();
    expect((await stores).status()).toBe(204);
    await expect(section(page).getByText('Notifications are on for this device.')).toBeVisible();

    // A reload keeps it on, and the app stores the subscription again.
    const restores = page.waitForResponse(isStore('POST'));
    await page.reload();
    expect((await restores).status()).toBe(204);
    await expect(section(page).getByText('Notifications are on for this device.')).toBeVisible();

    // Turning off removes it on the server, then here.
    const deletes = page.waitForResponse(isStore('DELETE'));
    await page.getByRole('button', { name: 'Turn off', exact: true }).click();
    const deleted = await deletes;
    expect(deleted.status()).toBe(204);
    expect(new URL(deleted.url()).searchParams.get('endpoint')).toBe(stored);
    await expect(page.getByRole('button', { name: 'Turn on notifications' })).toBeVisible();
    await expect(section(page).getByText('Notifications are on for this device.')).toHaveCount(0);
  });

  test('a test reports what the push service said', async ({ page }) => {
    stored = await stubPush(page, { permission: 'granted', subscribed: true });
    // The real route would post to the fake Apple endpoint: it is always answered here.
    const sent: string[] = [];
    let answer: 'delivered' | 'gone' = 'delivered';
    await page.route('**/api/v1/user/push/test', async (route) => {
      sent.push(route.request().postData() ?? '');
      if (answer === 'delivered') {
        await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ data: { delivered: true } }) });
      } else {
        await route.fulfill({
          status: 404,
          contentType: 'application/json',
          body: JSON.stringify({ error: { code: 'not_found', error_key: 'push_subscription_gone', message: 'gone', params: {} } }),
        });
      }
    });

    const restores = page.waitForResponse(isStore('POST'));
    await page.goto('/preferences/notifications');
    expect((await restores).status()).toBe(204);
    await expect(section(page).getByText('Notifications are on for this device.')).toBeVisible();

    // Delivered: an inline "Sent", for this device's endpoint only.
    const sendTest = page.getByRole('button', { name: 'Send a test' });
    await sendTest.click();
    await expect(section(page).getByText('Sent', { exact: true })).toBeVisible();
    expect(JSON.parse(sent[0])).toEqual({ endpoint: stored });
    await expect(section(page).getByText('Sent', { exact: true })).toHaveCount(0, { timeout: 5000 });

    // Gone: the section drops the local subscription and offers Turn on again.
    answer = 'gone';
    await sendTest.click();
    await expect(page.getByRole('button', { name: 'Turn on notifications' })).toBeVisible();
    await expect(section(page).getByText("This device isn't subscribed any more. Turn notifications on again.")).toBeVisible();
    await expect(page.getByRole('button', { name: 'Send a test' })).toHaveCount(0);
    expect(sent).toHaveLength(2);
  });

  // Whose device it is (ADEVT-1568): the browser's subscription belongs to whoever is signed in. The
  // Preferences section restores it too, so these tests open other pages.
  test('signing in anywhere stores the device the browser holds', async ({ page }) => {
    stored = await stubPush(page, { permission: 'granted', subscribed: true });
    const restores = page.waitForResponse(isStore('POST'));
    await page.goto('/d/projects');
    const restored = await restores;
    expect(restored.status()).toBe(204);
    expect(JSON.parse(restored.request().postData() ?? '{}').endpoint).toBe(stored);
  });

  test('signing out removes the device, then shows the login page', async ({ page, testUser }) => {
    stored = await stubPush(page, { permission: 'granted', subscribed: true });
    const restores = page.waitForResponse(isStore('POST'));
    await page.goto('/d/projects');
    await restores;

    const deletes = page.waitForResponse(isStore('DELETE'));
    // The user menu in the top bar (the first nav).
    await page.locator('nav').first().getByRole('button', { name: testUser.displayName }).click();
    await page.getByRole('button', { name: 'Sign out' }).click();
    const deleted = await deletes;
    expect(deleted.status()).toBe(204);
    expect(new URL(deleted.url()).searchParams.get('endpoint')).toBe(stored);
    await expect(page).toHaveURL(/\/login/, { timeout: 10000 });
  });

  test('a customer-only user has no device section', async ({ browser, request, testUser, testProject }) => {
    const customer = await createLoggedInUser(request, getAdminToken(), `e2e-customer-${randomUUID().slice(0, 8)}@test.local`, 'E2E Customer');
    try {
      await api.addMember(request, testUser.token, testProject.key, customer.id, 'customer');
      const context = await browser.newContext({
        storageState: { cookies: [], origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: customer.token }] }] },
      });
      try {
        const page = await context.newPage();
        await stubPush(page, { permission: 'granted', subscribed: true });
        await page.goto('/preferences/notifications');
        // The page is drawn (its Email block shows) and has no "This device" section, so the absence is real.
        await expect(page.getByRole('heading', { name: 'Email', exact: true })).toBeVisible({ timeout: 15000 });
        await expect(section(page)).toHaveCount(0);
        await expect(page.getByRole('heading', { name: 'This device', exact: true })).toHaveCount(0);
      } finally {
        await context.close();
      }
    } finally {
      await api.deactivateUser(request, getAdminToken(), customer.id).catch(() => {});
    }
  });
});
