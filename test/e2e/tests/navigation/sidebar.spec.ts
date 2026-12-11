import { test, expect } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

async function waitForPageReady(page: import('@playwright/test').Page) {
  await page.waitForLoadState('domcontentloaded');
  await expect(page.locator('nav.hidden.sm\\:block')).toBeVisible({ timeout: 15000 });
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 1000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

test.describe('Unified sidebar', () => {
  test('shows user items on project pages', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');
    await expect(sidebar).toBeVisible();

    // User section items should be visible
    await expect(sidebar.getByText('Inbox')).toBeVisible();
    await expect(sidebar.getByText('Feed')).toBeVisible();
    await expect(sidebar.getByText('Watchlist')).toBeVisible();

    // One scoped list: each page of the project is linked once.
    for (const name of ['Overview', 'Graph', 'Items', 'Milestones', 'Issues', 'Repositories', 'Queues', 'Workflows', 'Settings']) {
      await expect(sidebar.getByRole('link', { name, exact: true })).toHaveCount(1);
    }
    await expect(sidebar.getByRole('link', { name: 'Items', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/items`,
    );
  });

  test('shows project context with badge in sidebar and name in top bar', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');

    // Project key badge should be visible on the sidebar's Project dropdown trigger
    await expect(sidebar.getByTestId('project-switcher-badge')).toContainText(testProject.key);

    // Project name should be visible in the top bar, not sidebar
    const topBar = page.locator('nav').first();
    await expect(topBar.getByText(testProject.name)).toBeVisible();
  });

  test('Projects link navigates to project list with sidebar', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');

    // The Projects link: its name is "Projects <KEY>" inside a project (the key badge is part of the link) and
    // "Projects" under All. getByText('Projects') also matched the scope badge's "All projects".
    const projectsLink = sidebar.getByRole('link', { name: /^Projects\b/ });
    await projectsLink.click();
    await expect(page).toHaveURL(/\/d\/projects$/, { timeout: 5000 });

    // Sidebar should still be visible on the project list page
    await expect(sidebar).toBeVisible();
    await expect(sidebar.getByText('Inbox')).toBeVisible();
    await expect(projectsLink).toBeVisible();
  });

  test('the project list shows the All scope', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    // Navigate to project list
    const sidebar = page.locator('nav.hidden.sm\\:block');
    await sidebar.getByRole('link', { name: /^Projects\b/ }).click();
    await expect(page).toHaveURL(/\/d\/projects$/, { timeout: 5000 });

    // The project list is Project = All: no project badge, no project links
    await expect(sidebar).toBeVisible();
    await expect(sidebar.getByText('Inbox')).toBeVisible();
    await expect(sidebar.getByText(testProject.key)).toHaveCount(0);
    await expect(sidebar.locator(`a[href*="/projects/${testProject.key}"]`)).toHaveCount(0);
    await expect(sidebar.getByRole('link', { name: 'Items', exact: true })).toHaveAttribute('href', '/d/items');
    // A project-only page is listed greyed out, not linked.
    await expect(sidebar.getByRole('link', { name: 'Overview', exact: true })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
  });

  test('greyed-out entries under All are not links', async ({ page }) => {
    await page.goto('/d/items');
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');
    const names = ['Overview', 'Issues', 'Queues', 'Workflows', 'Settings'];

    for (const name of names) {
      const entry = sidebar.getByRole('link', { name, exact: true });
      await expect(entry).toHaveAttribute('aria-disabled', 'true');
      expect(await entry.getAttribute('href')).toBeNull();
      await entry.click({ force: true });
      await expect(page).toHaveURL(/\/d\/items$/);
    }

    // The hint is a tooltip: hidden until the entry is hovered. The opacity is
    // on the tooltip span, the hint span's parent (the hint's own is always 1).
    const tooltip = sidebar.getByText('Pick a project to open this page').first().locator('..');
    await expect(tooltip).toHaveCSS('opacity', '0');
    await sidebar.getByRole('link', { name: 'Overview', exact: true }).hover();
    await expect(tooltip).toHaveCSS('opacity', '1');

    // Collapsed, the entry keeps its name and stays disabled.
    await sidebar.getByRole('button', { name: /collapse/i }).click();
    const collapsed = sidebar.getByRole('link', { name: 'Overview', exact: true });
    await expect(collapsed).toHaveAttribute('aria-disabled', 'true');
    expect(await collapsed.getAttribute('href')).toBeNull();
  });

  test('switching projects updates sidebar and top bar', async ({ request, testUser, testProject, page }) => {
    // Create a second project
    const suffix = randomUUID().slice(0, 4).toUpperCase();
    const secondKey = `S${suffix}`;
    const secondName = `Second Project ${suffix}`;
    await api.createProject(request, testUser.token, secondKey, secondName);

    // Navigate to first project
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');
    const topBar = page.locator('nav').first();

    // Verify first project key in sidebar and name in top bar
    await expect(sidebar.getByTestId('project-switcher-badge')).toContainText(testProject.key);
    await expect(topBar.getByText(testProject.name)).toBeVisible();

    // Navigate to second project
    await page.goto(`/d/projects/${secondKey}/items`);

    // Verify sidebar and top bar now show second project
    await expect(sidebar.getByTestId('project-switcher-badge')).toContainText(secondKey, { timeout: 5000 });
    await expect(topBar.getByText(secondName)).toBeVisible({ timeout: 5000 });
  });

  test('sidebar remembers last project on user pages', async ({ page, testProject }) => {
    // Visit a project first to set the "last project"
    await page.goto(`/d/projects/${testProject.key}/items`);
    await waitForPageReady(page);

    // Navigate to user inbox
    const sidebar = page.locator('nav.hidden.sm\\:block');
    await sidebar.getByText('Inbox').click();
    await expect(page).toHaveURL(/\/user\/inbox/, { timeout: 5000 });

    // Sidebar should still show the project section from the last visited project
    await expect(sidebar.getByTestId('project-switcher-badge')).toContainText(testProject.key);
    await expect(sidebar.getByText('Overview')).toBeVisible();
    // The one Items link is the remembered project's.
    await expect(sidebar.getByRole('link', { name: 'Items', exact: true })).toHaveAttribute(
      'href',
      `/d/projects/${testProject.key}/items`,
    );
  });

  test('a deleted remembered project drops out of the sidebar on user pages', async ({
    request,
    testUser,
    page,
  }) => {
    const key = `D${randomUUID().slice(0, 4).toUpperCase()}`;
    await api.createProject(request, testUser.token, key, `Doomed ${key}`);

    await page.goto(`/d/projects/${key}/items`);
    await waitForPageReady(page);
    await api.deleteProject(request, testUser.token, key);

    await page.goto('/user/inbox');
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');
    await expect(sidebar.locator(`a[href*="/projects/${key}"]`)).toHaveCount(0);
    await expect(sidebar.getByRole('link', { name: 'Items', exact: true })).toHaveAttribute('href', '/d/items');
  });

  test('sidebar state shared between user and project pages', async ({ page, testProject }) => {
    // Start on user page, collapse sidebar
    await page.goto('/user/inbox');
    await waitForPageReady(page);

    const sidebar = page.locator('nav.hidden.sm\\:block');
    await expect(sidebar).toHaveClass(/w-48/);

    // Collapse
    await sidebar.getByRole('button', { name: /collapse/i }).click();
    await expect(sidebar).toHaveClass(/w-14/, { timeout: 3000 });

    // Navigate to project page — sidebar should still be collapsed
    await page.goto(`/d/projects/${testProject.key}/items`);
    const projectSidebar = page.locator('nav.hidden.sm\\:block');
    await expect(projectSidebar).toHaveClass(/w-14/, { timeout: 3000 });
  });
});
