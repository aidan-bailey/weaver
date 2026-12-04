import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';
import type { Page } from '@playwright/test';

// These tests share the namespaces_enabled setting, so run serially.
base.describe.configure({ mode: 'serial' });

// Use admin context since namespace creation requires admin role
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

function uniqueSlug() {
  return `ns-sw-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
}

function uniqueKey() {
  return `P${randomUUID().slice(0, 4).toUpperCase()}`;
}

// A reload replaces `window`, and a sidebar remount replaces its element, so a
// property set on either disappears with it.
async function setMarkers(page: Page) {
  await page.evaluate(() => {
    (window as any).__scope = 1;
    (document.querySelector('[data-testid="app-sidebar"]') as any).__scope = 1;
  });
}

async function expectMarkers(page: Page) {
  expect(await page.evaluate(() => (window as any).__scope)).toBe(1);
  expect(
    await page.evaluate(() => (document.querySelector('[data-testid="app-sidebar"]') as any).__scope),
  ).toBe(1);
}

test.describe('Scope switcher — namespace', () => {
  let nsSlug: string;
  let nsName: string;
  let defaultProjectKey: string;
  let nsProjectKey: string;

  test.beforeAll(async ({ request }) => {
    const adminToken = getAdminToken();

    await api.enableNamespaces(request, adminToken);

    nsSlug = uniqueSlug();
    nsName = `Switch NS ${nsSlug}`;
    await api.createNamespace(request, adminToken, nsSlug, nsName);

    defaultProjectKey = uniqueKey();
    await api.createProject(request, adminToken, defaultProjectKey, `Default Project ${defaultProjectKey}`);

    nsProjectKey = uniqueKey();
    await api.createProject(request, adminToken, nsProjectKey, `NS Project ${nsProjectKey}`, nsSlug);

    // Dismiss welcome modal
    await api.setPreference(request, adminToken, 'welcome_dismissed', true);
  });

  test.afterAll(async ({ request }) => {
    const adminToken = getAdminToken();
    // Clean up — ignore errors if resources are already gone
    await api.deleteNamespace(request, adminToken, nsSlug).catch(() => {});
  });

  test("under Global, picking another namespace's project switches Namespace", async ({ page }) => {
    await page.goto('/d/items');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await page.getByTestId('project-switcher-badge').click();
    const list = page.getByTestId('scope-project-list');
    await expect(list.getByRole('textbox', { name: /search projects/i })).toBeVisible({ timeout: 5000 });

    // Both namespaces' projects are listed, the namespace's under its own heading.
    const defaultRow = list.getByRole('button', { name: new RegExp(defaultProjectKey) });
    const nsRow = list.getByRole('button', { name: new RegExp(nsProjectKey) });
    await expect(defaultRow).toBeVisible({ timeout: 5000 });
    await expect(nsRow).toBeVisible({ timeout: 5000 });
    await expect(list.getByText(nsName, { exact: true })).toBeVisible();

    await nsRow.click();

    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/projects/${nsProjectKey}/items$`), { timeout: 5000 });
    await expectMarkers(page);
    await expect(page.getByTestId('namespace-switcher')).toContainText(nsName);
  });

  test("switching from a namespace's Items to its project keeps the sidebar", async ({ page }) => {
    await page.goto(`/${nsSlug}/items`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await page.getByTestId('project-switcher-badge').click();
    const list = page.getByTestId('scope-project-list');
    await expect(list.getByRole('textbox', { name: /search projects/i })).toBeVisible({ timeout: 5000 });
    await list.getByRole('button', { name: new RegExp(nsProjectKey) }).click();

    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/projects/${nsProjectKey}/items$`), { timeout: 5000 });
    await expectMarkers(page);
  });

  test('picking a namespace keeps the page and resets Project to All', async ({ page }) => {
    await page.goto(`/d/projects/${defaultProjectKey}/milestones`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await page.getByTestId('namespace-switcher').click();
    const nsList = page.getByTestId('scope-namespace-list');
    await nsList.getByRole('button', { name: new RegExp(nsSlug) }).first().click();

    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/milestones$`), { timeout: 5000 });
    await expectMarkers(page);
    await expect(page.getByTestId('namespace-switcher')).toContainText(nsName);
    await expect(page.getByTestId('project-switcher-badge')).toContainText('All projects');

    // The new namespace's projects are listed at once, not after a refetch.
    await page.getByTestId('project-switcher-badge').click();
    const projectList = page.getByTestId('scope-project-list');
    await expect(projectList.getByRole('button', { name: new RegExp(nsProjectKey) })).toBeVisible({ timeout: 1000 });
  });

  test('status categories carry from Global to a namespace', async ({ page }) => {
    await page.goto('/d/items?status_category=todo');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await page.getByTestId('namespace-switcher').click();
    await page
      .getByTestId('scope-namespace-list')
      .getByRole('button', { name: new RegExp(nsSlug) })
      .first()
      .click();

    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/items\\?status_category=todo`), { timeout: 5000 });
  });

  test('create namespace and namespace settings open from the Namespace dropdown', async ({ page }) => {
    await page.goto('/d/items');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await page.getByTestId('namespace-switcher').click();
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: 'Create namespace' }).click();

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Create Namespace', exact: true })).toBeVisible({ timeout: 5000 });
    await page.keyboard.press('Escape');
    await expect(dialog).not.toBeVisible({ timeout: 3000 });
    await expect(page).toHaveURL(/\/d\/items$/);

    await page.getByTestId('namespace-switcher').click();
    const nsList = page.getByTestId('scope-namespace-list');
    await nsList
      .getByRole('button', { name: new RegExp(nsSlug) })
      .first()
      .getByRole('button', { name: 'Namespace settings' })
      .click();

    await expect(page).toHaveURL(new RegExp(`/${nsSlug}/settings$`), { timeout: 5000 });
  });
});
