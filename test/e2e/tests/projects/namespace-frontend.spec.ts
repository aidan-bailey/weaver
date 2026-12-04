import { test as base, expect, test as userTest } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { openProjectSwitcher } from '../../lib/palette';

// Tests in this file share mutable global state (namespaces_enabled setting)
// so they must run serially to avoid race conditions.
base.describe.configure({ mode: 'serial' });

// Admin context — namespace management requires admin role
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

async function attach(page: any, testInfo: any, name: string) {
  const screenshot = await page.screenshot();
  await testInfo.attach(name, { body: screenshot, contentType: 'image/png' });
}

function uniqueSlug() {
  return `ns-fe-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 5)}`;
}

// The "enabling namespaces via admin features toggle" test lives in
// namespace-toggle.spec.ts to avoid racing with tests that need namespaces enabled.

test.describe('Namespace Frontend UI', () => {
  test.beforeEach(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.enableNamespaces(request, adminToken);
  });

  test('namespace switcher appears when user has multiple namespaces', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();

    // Create a second namespace so the switcher shows
    await api.createNamespace(request, adminToken, slug, 'Switcher Test NS');

    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // The sidebar's Namespace dropdown trigger should be visible
    const switcher = page.getByTestId('namespace-switcher');
    await expect(switcher).toBeVisible();

    await attach(page, testInfo, '01-switcher-visible');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('create namespace via modal from switcher dropdown', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();

    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // Open the namespace switcher dropdown
    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();

    // Click "Create namespace" in the dropdown
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: 'Create namespace' }).click();

    // Should see the create namespace modal
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();

    // Fill in the form
    const createSlug = uniqueSlug();
    await dialog.getByLabel('Display Name', { exact: false }).fill('Created via Modal');
    await dialog.getByLabel('Slug', { exact: false }).fill(createSlug);

    await attach(page, testInfo, '03-create-form-filled');

    // Submit and wait for navigation to the namespace settings page
    await dialog.getByRole('button', { name: /^create$/i }).click();
    await page.waitForURL(new RegExp(`/${createSlug}/settings`), { timeout: 15000 });
    await page.waitForLoadState('networkidle');

    // Verify the namespace was created via API
    const ns = await api.getNamespace(request, adminToken, createSlug);
    expect(ns.display_name).toBe('Created via Modal');

    await attach(page, testInfo, '04-after-create');

    // Cleanup
    await api.deleteNamespace(request, adminToken, createSlug);
  });

  test('sidebar shows namespace badge immediately after creation', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();

    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // Open the namespace switcher dropdown
    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();

    // Click "Create namespace" in the dropdown
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: 'Create namespace' }).click();

    // Fill in the form
    const createSlug = uniqueSlug();
    const nsName = 'Sidebar Badge NS';
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Display Name', { exact: false }).fill(nsName);
    await dialog.getByLabel('Slug', { exact: false }).fill(createSlug);

    // Submit
    await dialog.getByRole('button', { name: /^create$/i }).click();

    // Wait for navigation to the namespace settings page
    await page.waitForURL(new RegExp(`/${createSlug}/settings`));
    await page.waitForLoadState('networkidle');

    // The sidebar should show the new namespace name in the banner button
    const nsBanner = page.getByRole('button', { name: /switch namespace/i }).filter({ hasText: nsName });
    await expect(nsBanner).toBeVisible();

    await attach(page, testInfo, 'sidebar-badge-after-create');

    // Cleanup
    await api.deleteNamespace(request, adminToken, createSlug);
  });

  test('namespace settings page loads and allows rename', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();

    await api.createNamespace(request, adminToken, slug, 'Settings Test NS');

    await page.goto(`/${slug}/settings`);
    await page.waitForLoadState('networkidle');

    // Should see settings page heading
    await expect(page.getByRole('heading', { name: 'Namespace Settings' })).toBeVisible();

    await attach(page, testInfo, '05-settings-page');

    // Update display name
    const nameInput = page.getByLabel('Display Name', { exact: false });
    await expect(nameInput).toBeVisible();
    await nameInput.fill('Renamed NS');

    // Click save
    const saveBtn = page.getByRole('button', { name: /save/i }).first();
    await saveBtn.click();

    // Wait for save to complete
    await page.waitForTimeout(1000);
    await attach(page, testInfo, '06-after-rename');

    // Verify via API
    const ns = await api.getNamespace(request, adminToken, slug);
    expect(ns.display_name).toBe('Renamed NS');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('namespace settings shows members section', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();

    await api.createNamespace(request, adminToken, slug, 'Members Test NS');

    // Members section now lives in the Users tab (post TF-348 refactor)
    await page.goto(`/${slug}/settings?tab=users`);
    await page.waitForLoadState('networkidle');

    // Invite-by-email is the canonical Users-tab marker
    await expect(page.getByText('Invite by email', { exact: false })).toBeVisible();

    await attach(page, testInfo, '07-members-section');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('switching namespace clears active project from nav', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

    // Create a second namespace and a project in the default namespace
    await api.createNamespace(request, adminToken, slug, 'Switch Clear NS');
    const projKey = `SC${Date.now().toString(36).slice(-3).toUpperCase()}`;
    await api.createProject(request, adminToken, projKey, 'Switch Clear Project');

    // Navigate into the project so it becomes the active project in the nav
    await page.goto(`/d/projects/${projKey}/items`);
    await page.waitForLoadState('networkidle');

    // Verify we're on the project page
    expect(page.url()).toContain(`/d/projects/${projKey}`);
    // The project name should be visible in the sidebar's Project trigger (desktop)
    await expect(page.getByTestId('app-sidebar').getByText('Switch Clear Project')).toBeVisible();
    await attach(page, testInfo, '11-project-active');

    // Switch namespace via the Namespace dropdown
    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: /Switch Clear NS/ }).click();
    await page.waitForLoadState('networkidle');

    // The page is kept (Items) and Project resets to All, so the URL is the
    // namespace's items list, not a project detail page
    await expect(page).toHaveURL(new RegExp(`/${slug}/items$`));
    // The project name should no longer be in the sidebar's Project trigger
    await expect(page.getByTestId('project-switcher-badge')).toContainText('All projects');
    await expect(page.getByTestId('app-sidebar').getByText('Switch Clear Project')).not.toBeVisible();
    await attach(page, testInfo, '12-project-cleared');

    // Cleanup
    await request.delete(`${BASE_URL}/api/v1/default/projects/${projKey}`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    });
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('new project modal auto-selects the current namespace', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    const nsName = 'Auto Select NS';

    // Create a second namespace so the switcher and namespace picker appear
    await api.createNamespace(request, adminToken, slug, nsName);

    // Navigate to the default namespace project list
    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // Switch to the new namespace
    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: new RegExp(nsName) }).click();
    await expect(page).toHaveURL(new RegExp(`/${slug}/projects$`));

    // Open the New Project modal
    await page.getByRole('button', { name: /new project/i }).click();

    // The namespace selector button inside the modal should show the current namespace
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByText(nsName)).toBeVisible();
    await attach(page, testInfo, 'new-project-auto-select-ns');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('project transfer between namespaces via settings page', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    const nsName = 'Transfer Target NS';
    const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

    await api.createNamespace(request, adminToken, slug, nsName);

    // Create a project in the default namespace for transfer
    const xferKey = `XF${Date.now().toString(36).slice(-3).toUpperCase()}`;
    await api.createProject(request, adminToken, xferKey, 'Transfer Test Project');

    // Go to the project settings page
    await page.goto(`/d/projects/${xferKey}/settings`);
    await page.waitForLoadState('networkidle');

    await attach(page, testInfo, '08-project-settings');

    // Look for transfer/namespace section in danger zone
    const transferBtn = page.getByRole('button', { name: /transfer|move|migrate/i });

    if (await transferBtn.isVisible().catch(() => false)) {
      await transferBtn.click();
      await page.waitForTimeout(500);
      await attach(page, testInfo, '09-transfer-modal');

      // Type project key to confirm
      const confirmInput = page.getByRole('dialog').locator(`input[placeholder="${xferKey}"]`);
      await confirmInput.fill(xferKey);

      // Select target namespace from custom dropdown
      const nsDropdown = page.getByRole('dialog').getByRole('button', { name: /select a namespace/i });
      if (await nsDropdown.isVisible().catch(() => false)) {
        await nsDropdown.click();
        await page.waitForTimeout(300);
        // Click the namespace option in the portaled dropdown
        const nsOption = page.locator(`button:has-text("${nsName}")`).last();
        await nsOption.click();
      }

      // Confirm transfer
      const confirmBtn = page.getByRole('dialog').getByRole('button', { name: /transfer project/i });
      if (await confirmBtn.isVisible().catch(() => false)) {
        await confirmBtn.click();
        await page.waitForLoadState('networkidle');
        await attach(page, testInfo, '10-after-transfer');

        // Verify project moved via API
        const listRes = await request.get(`${BASE_URL}/api/v1/${slug}/projects`, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
        const listBody = await listRes.json();
        const found = listBody.data.find((p: any) => p.key === xferKey);
        expect(found).toBeDefined();
      }
    }

    // Cleanup: delete projects in namespace, then namespace
    const listRes = await request.get(`${BASE_URL}/api/v1/${slug}/projects`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    });
    if (listRes.ok()) {
      for (const p of (await listRes.json()).data) {
        await request.delete(`${BASE_URL}/api/v1/${slug}/projects/${p.key}`, {
          headers: { Authorization: `Bearer ${adminToken}` },
        });
      }
    }
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('namespace icon and color show in New Project modal namespace selector', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();

    // Create a namespace with a custom icon and color
    const ns = await api.createNamespace(request, adminToken, slug, 'Icon Test NS');
    await api.updateNamespace(request, adminToken, slug, { icon: 'rocket', color: 'green' });

    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // Open New Project modal
    await page.getByRole('button', { name: /new project/i }).click();
    const modal = page.getByRole('dialog');
    await expect(modal).toBeVisible();

    // The namespace selector button should show the NamespaceIcon (not a generic Globe/Building2)
    // The active namespace is default, which uses globe icon — click to open the picker
    const nsButton = modal.locator('button').filter({ hasText: /namespace/i }).first();
    // If namespace button isn't visible (single namespace), the selector field should be there
    const nsSelectorBtn = modal.locator('button[type="button"]').filter({ has: page.locator('.lucide') }).last();

    // Open the namespace picker
    await nsSelectorBtn.click();

    // A second modal with the namespace list should appear
    const pickerModal = page.getByRole('dialog').filter({ hasText: /select namespace/i });
    await expect(pickerModal).toBeVisible();

    // The custom namespace should show a rocket icon (lucide-rocket class)
    const nsRow = pickerModal.locator('button').filter({ hasText: 'Icon Test NS' });
    await expect(nsRow).toBeVisible();
    await expect(nsRow.locator('.lucide-rocket')).toBeVisible();

    await attach(page, testInfo, 'ns-icon-in-picker');

    // Select the custom namespace
    await nsRow.click();

    // The selector button in the form should now show the rocket icon too
    const selectedBtn = modal.locator('button[type="button"]').filter({ hasText: 'Icon Test NS' });
    await expect(selectedBtn.locator('.lucide-rocket')).toBeVisible();

    await attach(page, testInfo, 'ns-icon-in-selector');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('namespace dropdown caps its height, scrolls inside and keeps Create namespace reachable', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slugs = Array.from({ length: 6 }, () => uniqueSlug());
    for (const [i, slug] of slugs.entries()) {
      await api.createNamespace(request, adminToken, slug, `Height Cap NS ${i}`);
    }

    // A short viewport, so the sticky sidebar's dropdown can't fit its rows.
    const viewportHeight = 480;
    await page.setViewportSize({ width: 1280, height: viewportHeight });
    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    await page.getByTestId('namespace-switcher').click();
    const list = page.getByTestId('scope-namespace-list');
    await expect(list).toBeVisible();
    const scroller = list.locator('div.overflow-y-auto');
    await expect(scroller).toBeVisible();

    // The rows are capped at 40dvh and scroll inside the list.
    const metrics = await scroller.evaluate((el) => ({ client: el.clientHeight, scroll: el.scrollHeight }));
    expect(metrics.client).toBeLessThanOrEqual(viewportHeight * 0.4 + 1);
    expect(metrics.scroll).toBeGreaterThan(metrics.client);
    await attach(page, testInfo, 'namespace-list-capped');

    // Create namespace sits outside the scroller and stays on screen.
    const create = list.getByRole('button', { name: 'Create namespace' });
    await expect(create).toBeVisible();
    await expect(create).toBeInViewport({ ratio: 1 });
    expect(await scroller.getByRole('button', { name: 'Create namespace' }).count()).toBe(0);

    // The last row is reachable by scrolling the list.
    const lastRow = scroller.getByRole('button', { name: /Height Cap NS/ }).last();
    await lastRow.scrollIntoViewIfNeeded();
    await expect(lastRow).toBeInViewport({ ratio: 1 });

    // Cleanup
    for (const slug of slugs) {
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });

  test('namespace settings icon grid is properly spaced on mobile', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    await api.createNamespace(request, adminToken, slug, 'Mobile Icons NS');

    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/${slug}/settings`);
    await page.waitForLoadState('networkidle');

    await expect(page.getByRole('heading', { name: 'Namespace Settings' })).toBeVisible();
    await attach(page, testInfo, '01-mobile-settings');

    // The page should not have horizontal overflow
    const hasOverflow = await page.evaluate(() => {
      return document.documentElement.scrollWidth > document.documentElement.clientWidth;
    });
    expect(hasOverflow).toBe(false);

    // All 20 icon buttons should exist in the grid
    const iconBtns = page.locator('.grid button .lucide').locator('..');
    const btnCount = await iconBtns.count();
    expect(btnCount).toBe(20);

    // The icon grid scroll container should fit within the viewport
    const scrollContainer = page.locator('.grid').locator('..');
    const scrollBox = await scrollContainer.boundingBox();
    expect(scrollBox).not.toBeNull();
    expect(scrollBox!.x + scrollBox!.width).toBeLessThanOrEqual(375 + 2);

    // Verify the icons are in at most 3 rows by checking distinct Y positions
    const yPositions = new Set<number>();
    for (let i = 0; i < btnCount; i++) {
      const box = await iconBtns.nth(i).boundingBox();
      if (box) yPositions.add(Math.round(box.y));
    }
    expect(yPositions.size).toBeLessThanOrEqual(3);

    // Click an icon and verify the selected border doesn't cause page overflow
    await iconBtns.first().click();
    await page.waitForTimeout(200);
    const hasOverflowAfterSelect = await page.evaluate(() => {
      return document.documentElement.scrollWidth > document.documentElement.clientWidth;
    });
    expect(hasOverflowAfterSelect).toBe(false);

    await attach(page, testInfo, '02-mobile-icon-selected');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  test('project dropdown lists every namespace under Global and only its own under a namespace', async ({ page, request }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

    // Create a second namespace with a project (unique name to avoid collisions)
    await api.createNamespace(request, adminToken, slug, 'Toggle NS');
    const uid = Date.now().toString(36).slice(-3).toUpperCase();
    const projKey = `TN${uid}`;
    const projName = `ToggleNSProject ${uid}`;
    await api.createProject(request, adminToken, projKey, projName, slug);

    // A default-namespace project too, so Global lists rows from both namespaces.
    const defProjKey = `TD${uid}`;
    const defProjName = `ToggleDefaultProject ${uid}`;
    await api.createProject(request, adminToken, defProjKey, defProjName);

    // Navigate fresh to pick up the new project
    await page.goto(`/d/projects/${defProjKey}`);
    await page.waitForLoadState('networkidle');

    // Under Global the dropdown lists every namespace's projects, and there is no toggle
    const list = await openProjectSwitcher(page);
    await expect(list.getByText(projName)).toBeVisible();
    await expect(list.getByText(defProjName)).toBeVisible();
    await expect(list.getByText('Toggle NS', { exact: true })).toBeVisible();
    await expect(page.getByTestId('all-namespaces-toggle')).toHaveCount(0);
    await attach(page, testInfo, '01-global-lists-all-namespaces');

    // Pick the namespace: its dropdown lists only its own projects
    await page.keyboard.press('Escape');
    await page.getByTestId('namespace-switcher').click();
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: /Toggle NS/ }).click();
    await expect(page).toHaveURL(new RegExp(`/${slug}/`));

    const nsList = await openProjectSwitcher(page);
    await expect(nsList.getByText(projName)).toBeVisible();
    await expect(nsList.getByText(defProjName)).not.toBeVisible();
    await attach(page, testInfo, '02-namespace-lists-its-own');

    // Cleanup (best effort — namespace may have residual state from retries)
    await request.delete(`${BASE_URL}/api/v1/${slug}/projects/${projKey}`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    }).catch(() => {});
    await request.delete(`${BASE_URL}/api/v1/default/projects/${defProjKey}`, {
      headers: { Authorization: `Bearer ${adminToken}` },
    }).catch(() => {});
    await api.deleteNamespace(request, adminToken, slug).catch(() => {});
  });
});

// --- Regular (non-admin) user namespace tests ---

userTest.describe('Namespace Switcher for Regular Users', () => {
  userTest.beforeEach(async ({ request }) => {
    const adminToken = getAdminToken();
    await api.enableNamespaces(request, adminToken);
  });

  userTest('created namespace appears in switcher for regular user', async ({ page, request, testUser }, testInfo) => {
    const adminToken = getAdminToken();
    const slug = uniqueSlug();
    const nsName = 'Regular User NS';

    // Create a namespace via API as the regular user
    const ns = await api.createNamespace(request, testUser.token, slug, nsName);
    expect(ns.slug).toBe(slug);

    // Verify the namespace appears in the list API for this user
    const namespaces = await api.listNamespaces(request, testUser.token);
    const found = namespaces.find(n => n.slug === slug);
    expect(found).toBeDefined();
    expect(found!.display_name).toBe(nsName);

    // Navigate to the app and verify the namespace appears in the switcher UI
    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();
    await expect(page.getByTestId('scope-namespace-list').getByText(nsName)).toBeVisible();

    await attach(page, testInfo, 'regular-user-ns-in-switcher');

    // Cleanup
    await api.deleteNamespace(request, adminToken, slug);
  });

  userTest('namespace created via UI modal appears in switcher for regular user', async ({ page, request, testUser }, testInfo) => {
    const adminToken = getAdminToken();

    await page.goto('/d/projects');
    await page.waitForLoadState('networkidle');

    // Open the namespace switcher dropdown
    const switcher = page.getByTestId('namespace-switcher');
    await switcher.click();

    // Click "Create namespace"
    await page.getByTestId('scope-namespace-list').getByRole('button', { name: 'Create namespace' }).click();

    // Fill in the form
    const createSlug = uniqueSlug();
    const nsName = 'UI Created NS';
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await dialog.getByLabel('Display Name', { exact: false }).fill(nsName);
    await dialog.getByLabel('Slug', { exact: false }).fill(createSlug);

    // Submit
    await dialog.getByRole('button', { name: /^create$/i }).click();

    // Wait for navigation to the namespace settings page
    await page.waitForURL(new RegExp(`/${createSlug}/settings`));
    await page.waitForLoadState('networkidle');

    // Now open the switcher and verify the new namespace appears in the dropdown
    const switcherAfter = page.getByTestId('namespace-switcher');
    await switcherAfter.click();
    const dropdown = page.getByTestId('scope-namespace-list');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByText(nsName)).toBeVisible();

    await attach(page, testInfo, 'regular-user-ui-ns-in-switcher');

    // Verify via API that the list endpoint returns the namespace
    const namespaces = await api.listNamespaces(request, testUser.token);
    const found = namespaces.find(n => n.slug === createSlug);
    expect(found).toBeDefined();

    // Cleanup
    await api.deleteNamespace(request, adminToken, createSlug);
  });
});
