import { test, expect } from '../../lib/fixtures';
import type { APIRequestContext, Page } from '@playwright/test';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';
import { openProjectSwitcher, switchProject } from '../../lib/palette';

/**
 * The sidebar's Project dropdown switches scope client-side (ADEVT-138): the
 * page stays, the filters that still apply carry over, and neither the document
 * nor the sidebar is replaced.
 */
test.describe('Scope switcher — project', () => {
  // Creates a second project owned by the same test user, so there is something
  // to switch to.
  async function createSecondProject(request: APIRequestContext, token: string) {
    for (let attempt = 0; attempt < 3; attempt++) {
      const suffix = randomUUID().slice(0, 4).toUpperCase();
      try {
        return await api.createProject(request, token, `F${suffix}`, `E2E Target ${suffix}`);
      } catch (err: any) {
        if (attempt === 2 || !err.message?.includes('already in use')) throw err;
      }
    }
    throw new Error('unreachable');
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

  async function pickAllProjects(page: Page) {
    const list = await openProjectSwitcher(page);
    await list.getByRole('button', { name: /all projects/i }).click();
  }

  test('switching project keeps the page without a reload or a sidebar remount', async ({ page, request, testUser, testProject }) => {
    const target = await createSecondProject(request, testUser.token);

    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await switchProject(page, target.key);

    await expect(page).toHaveURL(new RegExp(`/d/projects/${target.key}/items$`), { timeout: 5000 });
    await expectMarkers(page);
  });

  test('switching a project to All keeps the page and the sidebar', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/milestones`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await pickAllProjects(page);

    await expect(page).toHaveURL(/\/d\/milestones$/, { timeout: 5000 });
    await expectMarkers(page);
  });

  test('switching All to a project keeps the page and the sidebar', async ({ page, testProject }) => {
    await page.goto('/d/items');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await setMarkers(page);

    await switchProject(page, testProject.key);

    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items$`), { timeout: 5000 });
    await expectMarkers(page);
  });

  test('a project-only page switched to All lands on Items', async ({ page, testProject }) => {
    await page.goto(`/d/projects/${testProject.key}/queues`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await pickAllProjects(page);

    await expect(page).toHaveURL(/\/d\/items$/, { timeout: 5000 });
  });

  test('filters carry where they still apply', async ({ page, request, testUser, testProject }) => {
    const target = await createSecondProject(request, testUser.token);

    // All -> project: view and type still mean the same; a milestones ID is only
    // valid in the scope it came from.
    await page.goto('/d/items?view=board&type=task&milestones=m1');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await switchProject(page, testProject.key);

    await expect(page).toHaveURL(new RegExp(`/d/projects/${testProject.key}/items`), { timeout: 5000 });
    let params = new URL(page.url()).searchParams;
    expect(params.get('view')).toBe('board');
    expect(params.get('type')).toBe('task');
    expect(params.has('milestone')).toBe(false);
    expect(params.has('milestones')).toBe(false);

    // Project -> project: a milestone belongs to one project, so it doesn't carry.
    await page.goto(`/d/projects/${testProject.key}/items?view=board&type=task&milestone=m1`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await switchProject(page, target.key);

    await expect(page).toHaveURL(new RegExp(`/d/projects/${target.key}/items`), { timeout: 5000 });
    params = new URL(page.url()).searchParams;
    expect(params.get('view')).toBe('board');
    expect(params.get('type')).toBe('task');
    expect(params.has('milestone')).toBe(false);
    expect(params.has('milestones')).toBe(false);
  });

  test('a project picked on an unscoped page is the one `g o` opens', async ({
    page,
    request,
    testUser,
    testProject,
  }) => {
    const target = await createSecondProject(request, testUser.token);

    // The project page makes testProject the remembered one; the inbox has no
    // project of its own.
    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });
    await page.goto('/user/inbox');
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    await switchProject(page, target.key);

    // The sidebar's nav now lists the target's pages; `g o` has to agree.
    await expect(page.getByTestId('app-sidebar').locator(`a[href="/d/projects/${target.key}/items"]`)).toBeVisible({
      timeout: 5000,
    });
    await expect(page).toHaveURL(/\/user\/inbox$/);
    await page.keyboard.press('g');
    await page.keyboard.press('o');
    await expect(page).toHaveURL(new RegExp(`/d/projects/${target.key}/items$`), { timeout: 5000 });
  });

  test('the project search filters the list', async ({ page, request, testUser, testProject }) => {
    const target = await createSecondProject(request, testUser.token);

    await page.goto(`/d/projects/${testProject.key}/items`);
    await expect(page.getByTestId('app-sidebar')).toBeVisible({ timeout: 5000 });

    const list = await openProjectSwitcher(page);
    const rowA = list.getByRole('button', { name: new RegExp(testProject.key) });
    const rowB = list.getByRole('button', { name: new RegExp(target.key) });
    await expect(rowA).toBeVisible({ timeout: 3000 });
    await expect(rowB).toBeVisible({ timeout: 3000 });

    await list.getByRole('textbox', { name: /search projects/i }).fill(target.key);

    await expect(rowB).toBeVisible({ timeout: 3000 });
    await expect(rowA).not.toBeVisible({ timeout: 3000 });
  });

  test('a switch with an unsaved comment asks first', async ({ page, request, testUser, testProject }) => {
    const target = await createSecondProject(request, testUser.token);
    const item = await api.createWorkItem(request, testUser.token, testProject.key, {
      title: 'Scope switch unsaved comment',
      type: 'task',
    });
    const itemPath = `/d/projects/${testProject.key}/items/${item.item_number}`;

    await page.goto(itemPath);
    await expect(page.getByText('Scope switch unsaved comment')).toBeVisible({ timeout: 5000 });
    await page.getByPlaceholder(/Add a comment/).fill('A draft that must not be lost');

    await switchProject(page, target.key);

    const dialog = page.getByRole('dialog');
    await expect(dialog.getByRole('heading', { name: 'Unsaved comment', exact: true })).toBeVisible({ timeout: 5000 });
    await dialog.getByRole('button', { name: 'Keep editing' }).click();
    await expect(dialog).not.toBeVisible({ timeout: 3000 });
    await expect(page).toHaveURL(new RegExp(`${itemPath}$`));
    await expect(page.getByPlaceholder(/Add a comment/)).toHaveValue('A draft that must not be lost');

    await switchProject(page, target.key);
    await expect(dialog.getByRole('heading', { name: 'Unsaved comment', exact: true })).toBeVisible({ timeout: 5000 });
    await dialog.getByRole('button', { name: 'Discard' }).click();

    await expect(page).toHaveURL(new RegExp(`/d/projects/${target.key}/items$`), { timeout: 5000 });
  });
});
