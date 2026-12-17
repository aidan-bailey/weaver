import { randomUUID } from 'crypto';
import type { APIRequestContext, Page, Response } from '@playwright/test';
import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

// Admin context — feature toggles require admin role
const test = base.extend({
  storageState: async ({}, use) => {
    const adminToken = getAdminToken();
    const state = {
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: adminToken }],
        },
      ],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

// A project under a fresh key: the key rule allows five characters, so a random key can still meet one an
// earlier run left, and the API's 409 for a taken key means try another.
async function createFreshProject(request: APIRequestContext, adminToken: string, name: string) {
  for (let attempt = 1; ; attempt++) {
    const key = 'F' + randomUUID().slice(0, 4).toUpperCase();
    try {
      return await api.createProject(request, adminToken, key, name);
    } catch (error) {
      if (attempt === 5 || !String(error).includes('(409)')) throw error;
    }
  }
}

// The stats timeline switch's save, armed before the click: the switch flips before the save returns, and a
// page left before it lands may never save or may load the old setting.
function statsTimelineSaved(page: Page): Promise<Response> {
  return page.waitForResponse(
    (r) => r.request().method() === 'PUT' && r.url().endsWith('/admin/settings/feature_stats_timeline'),
  );
}

async function attach(page: any, testInfo: any, name: string) {
  const screenshot = await page.screenshot();
  await testInfo.attach(name, { body: screenshot, contentType: 'image/png' });
}

test.describe('Feature Toggle — Activity Graph', () => {
  test.beforeEach(async ({ request }) => {
    // Reset to default (enabled) by deleting the setting
    const adminToken = getAdminToken();
    await api.setSystemSetting(request, adminToken, 'feature_stats_timeline', true);
  });

  test('features page displays activity graph toggle', async ({ page }, testInfo) => {
    await page.goto('/admin/features');
    await page.waitForLoadState('networkidle');

    await expect(page.getByRole('heading', { name: 'Features' })).toBeVisible();
    await expect(page.getByText('Activity Graph')).toBeVisible();

    await attach(page, testInfo, '01-features-page');
  });

  test('activity graph is visible on project overview when enabled', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();

    // Ensure feature is enabled
    await api.setSystemSetting(request, adminToken, 'feature_stats_timeline', true);

    // Create a project to visit its overview
    const project = await createFreshProject(request, adminToken, 'Feature Toggle Test');

    await page.goto(`/d/projects/${project.key}`);
    await page.waitForLoadState('networkidle');

    // The activity section heading should be visible
    await expect(page.getByText('Activity', { exact: false }).first()).toBeVisible();

    await attach(page, testInfo, '02-chart-visible');
  });

  test('activity graph is hidden on project overview when disabled', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();

    // Disable the feature
    await api.setSystemSetting(request, adminToken, 'feature_stats_timeline', false);

    // Create a project to visit its overview
    const project = await createFreshProject(request, adminToken, 'Feature Toggle Test 2');

    await page.goto(`/d/projects/${project.key}`);
    await page.waitForLoadState('networkidle');

    // The "About" section should be visible (page loaded) but Activity section should not
    await expect(page.getByText('About', { exact: false }).first()).toBeVisible();

    // The activity chart heading should not be present
    const activityHeading = page.locator('h2', { hasText: 'Activity' });
    await expect(activityHeading).not.toBeVisible();

    await attach(page, testInfo, '03-chart-hidden');

    // Re-enable for clean state
    await api.setSystemSetting(request, adminToken, 'feature_stats_timeline', true);
  });

  test('toggling feature on admin page updates project overview', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();

    // Create a project first
    const project = await createFreshProject(request, adminToken, 'Feature Toggle Test 3');

    // 1. Go to admin features page and disable via UI toggle
    await page.goto('/admin/features');
    await page.waitForLoadState('networkidle');

    const toggle = page.getByRole('switch').first();
    await expect(toggle).toBeVisible();

    // Toggle should be ON by default
    await expect(toggle).toHaveAttribute('aria-checked', 'true');

    // Click to disable
    const disabled = statsTimelineSaved(page);
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
    expect((await disabled).ok()).toBe(true);

    await attach(page, testInfo, '04-toggle-off');

    // 2. Navigate to project overview — chart should be hidden
    await page.goto(`/d/projects/${project.key}`);
    await page.waitForLoadState('networkidle');

    await expect(page.getByText('About', { exact: false }).first()).toBeVisible();
    const activityHeading = page.locator('h2', { hasText: 'Activity' });
    await expect(activityHeading).not.toBeVisible();

    await attach(page, testInfo, '05-chart-hidden-after-toggle');

    // 3. Go back to features page and re-enable
    await page.goto('/admin/features');
    await page.waitForLoadState('networkidle');

    const enabled = statsTimelineSaved(page);
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    expect((await enabled).ok()).toBe(true);

    // 4. Navigate back — chart should be visible again
    await page.goto(`/d/projects/${project.key}`);
    await page.waitForLoadState('networkidle');

    await expect(page.getByText('Activity', { exact: false }).first()).toBeVisible();

    await attach(page, testInfo, '06-chart-visible-after-re-enable');
  });
});

test.describe('Feature toggles: a refused save', () => {
  test('the switch snaps back and its card says why', async ({ page }) => {
    // The page reads a ready model provider and the waiting chats off, and the API refuses the switch with
    // its key, all at the network: no instance-wide setting changes.
    await page.route('**/api/v1/admin/settings/model_provider', (route) =>
      route.request().method() === 'GET'
        ? route.fulfill({ json: { data: { provider: 'anthropic', model: 'claude-e2e', base_url: '', api_key: '••••••••', key_unreadable: false } } })
        : route.fallback(),
    );
    await page.route('**/api/v1/settings/public', async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, data: { ...body.data, feature_assistant_waiting: false } } });
    });
    let release!: () => void;
    const released = new Promise<void>((resolve) => (release = resolve));
    await page.route('**/api/v1/admin/settings/feature_assistant_waiting', async (route) => {
      if (route.request().method() !== 'PUT') return route.fallback();
      await released;
      await route.fulfill({
        status: 400,
        json: { error: { code: 'BAD_REQUEST', message: 'feature_assistant_waiting needs a model provider', error_key: 'feature_assistant_waiting_needs_provider' } },
      });
    });

    await page.goto('/admin/features');
    const card = page.getByTestId('assistant-waiting-card');
    const toggle = card.getByRole('switch');
    await expect(toggle).toBeEnabled();
    await expect(toggle).toHaveAttribute('aria-checked', 'false');

    const put = page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/admin/settings/feature_assistant_waiting'));
    await toggle.click();
    expect((await put).postDataJSON()).toEqual({ value: true });
    // On while the save is out, then back off when it is refused.
    await expect(toggle).toHaveAttribute('aria-checked', 'true');
    release();
    await expect(card.getByTestId('feature-error-feature_assistant_waiting')).toHaveText(
      'Save a model provider key under Integrations before turning this on.',
    );
    await expect(toggle).toHaveAttribute('aria-checked', 'false');
  });
});
