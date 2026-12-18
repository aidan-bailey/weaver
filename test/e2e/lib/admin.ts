import type { Page } from '@playwright/test';
import { test as base, getAdminToken } from './fixtures';

/**
 * The fixtures' test, signed in as the setup admin from `getAdminToken()` rather than the
 * per-test user: the page starts with the admin's token in local storage.
 */
export const adminTest = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    };
    await use(state as any);
  },
});

/**
 * Closes the Welcome modal if it shows, ticking "Don't show this again" so it stays closed for the
 * rest of the admin's session. The modal opens on a fresh admin's first page, so it may or may not
 * be there.
 */
export async function dismissWelcomeModal(page: Page): Promise<void> {
  const heading = page.getByRole('heading', { name: 'Welcome' });
  if (await heading.isVisible({ timeout: 1000 }).catch(() => false)) {
    const checkbox = page.getByRole('checkbox', { name: "Don't show this again" });
    if (await checkbox.isVisible({ timeout: 500 }).catch(() => false)) {
      await checkbox.check();
    }
    await page.keyboard.press('Escape');
    await heading.waitFor({ state: 'hidden', timeout: 2000 }).catch(() => {});
  }
}
