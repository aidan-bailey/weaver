import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

async function dismissWelcomeModal(page: import('@playwright/test').Page) {
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 2000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

test.describe('Mobile hamburger menu', () => {
  test('shows hamburger menu on preferences page', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto('/preferences');
    await dismissWelcomeModal(page);

    // Hamburger button should be visible
    const hamburger = page.getByRole('button', { name: /menu/i });
    await expect(hamburger).toBeVisible();

    // Click hamburger to open AppSidebar mobile dropdown
    await hamburger.click();

    // Mobile dropdown should show main navigation items
    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByText('Inbox')).toBeVisible();
    await expect(dropdown.getByText('Projects', { exact: true })).toBeVisible();
  });

  test('shows hamburger menu on system settings page', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto('/admin');
    await dismissWelcomeModal(page);

    // Hamburger button should be visible
    const hamburger = page.getByRole('button', { name: /menu/i });
    await expect(hamburger).toBeVisible();

    // Click hamburger to open AppSidebar mobile dropdown
    await hamburger.click();

    // Mobile dropdown should show main navigation items
    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByText('Inbox')).toBeVisible();
    await expect(dropdown.getByText('Projects', { exact: true })).toBeVisible();
  });

  test('hamburger menu navigates from preferences to inbox', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto('/preferences');
    await dismissWelcomeModal(page);

    // Open hamburger and navigate to inbox
    const hamburger = page.getByRole('button', { name: /menu/i });
    await hamburger.click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await dropdown.getByText('Inbox').click();

    await expect(page).toHaveURL(/\/user\/inbox/, { timeout: 5000 });
  });

  test('hamburger menu closes when clicking outside', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto('/preferences');
    await dismissWelcomeModal(page);

    // Open hamburger
    const hamburger = page.getByRole('button', { name: /menu/i });
    await hamburger.click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();

    // Click the backdrop (outside the nav menu)
    await dropdown.click({ position: { x: 10, y: 600 } });
    await expect(dropdown).not.toBeVisible();
  });

  test('shows hamburger menu on project pages', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);

    // Hamburger button should be visible on project pages too
    const hamburger = page.getByRole('button', { name: /menu/i });
    await expect(hamburger).toBeVisible();

    await hamburger.click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByText('Inbox')).toBeVisible();
    await expect(dropdown.getByText('Projects', { exact: true })).toBeVisible();
  });

  test('shows project context navigation items in hamburger menu', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);

    const hamburger = page.getByRole('button', { name: /menu/i });
    await hamburger.click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();

    // Project context items must appear in mobile menu (TF-215 bug fix)
    await expect(dropdown.getByText('Overview')).toBeVisible();
    // Items and Milestones are listed once, scoped to the project; the href pins the scope.
    await expect(dropdown.locator(`a[href$="/projects/${testProject.key}/items"]`)).toBeVisible();
    await expect(dropdown.getByText('Queues')).toBeVisible();
    await expect(dropdown.locator(`a[href$="/projects/${testProject.key}/milestones"]`)).toBeVisible();
    await expect(dropdown.getByText('Workflows')).toBeVisible();
    await expect(dropdown.getByText('Settings')).toBeVisible();
  });

  test('mobile hamburger project nav items navigate correctly', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);

    // Navigate to Overview via hamburger
    const hamburger = page.getByRole('button', { name: /menu/i });
    await hamburger.click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await dropdown.getByText('Overview').click();

    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/?$`), { timeout: 5000 });

    // Menu should close after navigation
    await expect(dropdown).not.toBeVisible();
  });

  test('greys out project-only pages in the hamburger menu under All', async ({ page }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto('/d/items');
    await dismissWelcomeModal(page);

    await page.getByRole('button', { name: /menu/i }).click();

    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByRole('link', { name: 'Overview', exact: true })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await expect(dropdown.locator('a[href="/d/items"]')).toBeVisible();
  });

  test('shows the scope dropdowns at the top of the hamburger menu', async ({ page, testProject }) => {
    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);

    await page.getByRole('button', { name: /menu/i }).click();

    // The hidden desktop sidebar holds the same trigger, so look inside the menu.
    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.getByTestId('project-switcher-badge')).toBeVisible();
  });

  test('switching project from the hamburger menu keeps the menu open and the page', async ({
    page,
    request,
    testUser,
    testProject,
  }) => {
    let target: { key: string } | undefined;
    for (let attempt = 0; attempt < 3 && !target; attempt++) {
      const suffix = randomUUID().slice(0, 4).toUpperCase();
      try {
        target = await api.createProject(request, testUser.token, `F${suffix}`, `E2E Target ${suffix}`);
      } catch (err: any) {
        if (attempt === 2 || !err.message?.includes('already in use')) throw err;
      }
    }
    if (!target) throw new Error('unreachable');

    await page.setViewportSize({ width: 375, height: 667 });
    await page.goto(`/d/projects/${testProject.key}/items`);
    await dismissWelcomeModal(page);

    await page.getByRole('button', { name: /menu/i }).click();
    const dropdown = page.locator('.fixed.inset-0.z-40');
    await expect(dropdown).toBeVisible();

    await dropdown.getByTestId('project-switcher-badge').click();
    const list = dropdown.getByTestId('scope-project-list');
    await list.getByRole('textbox', { name: /search projects/i }).fill(target.key);
    await list.getByRole('button', { name: new RegExp(target.key, 'i') }).click();

    await expect(page).toHaveURL(new RegExp(`/d/projects/${target.key}/items$`), { timeout: 5000 });
    // The menu stays open across the switch, now listing the new project's pages.
    await page.waitForLoadState('networkidle');
    await expect(dropdown).toBeVisible();
    await expect(dropdown.locator(`a[href$="/projects/${target.key}/items"]`)).toBeVisible();
  });
});
