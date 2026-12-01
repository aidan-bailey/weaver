import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

async function dismissWelcomeModal(page: import('@playwright/test').Page) {
  const welcomeHeading = page.getByRole('heading', { name: 'Welcome' });
  if (await welcomeHeading.isVisible({ timeout: 2000 }).catch(() => false)) {
    await page.keyboard.press('Escape');
    await expect(welcomeHeading).not.toBeVisible({ timeout: 3000 });
  }
}

/** A generic (non-GitHub) repository: stored as "unsupported", never synced. */
async function registerRepo(request: import('@playwright/test').APIRequestContext) {
  const suffix = randomUUID().slice(0, 8);
  return api.createNamespaceRepository(request, getAdminToken(), 'default', {
    url: `https://git.example.test/e2e/${suffix}`,
    name: `e2e-repo-${suffix}`,
  });
}

test.describe('Source repositories', () => {
  test('assign in Project Settings, link on an item, see it in Activity, filter by it', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      const linked = await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Touches the repo', type: 'task' });
      await api.createWorkItem(request, testUser.token, testProject.key, { title: 'Touches nothing', type: 'task' });

      // Project Settings → Repositories: assign from the catalog.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await dismissWelcomeModal(page);
      await page.getByLabel('Repository to assign', { exact: true }).selectOption({ label: repo.name });
      await page.getByRole('button', { name: 'Assign', exact: true }).click();
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible({ timeout: 10000 });

      // Work item → Repositories tab: link it.
      await page.goto(`/d/projects/${testProject.key}/items/${linked.item_number}`);
      await dismissWelcomeModal(page);
      await page.getByRole('button', { name: 'Repositories', exact: true }).click();
      await page.getByLabel('Repository to link', { exact: true }).selectOption({ label: repo.name });
      await page.getByRole('button', { name: 'Link', exact: true }).click();
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible({ timeout: 10000 });

      // Activity records the link.
      await page.getByRole('button', { name: 'Activity', exact: true }).click();
      await expect(page.getByText('linked repository')).toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('link', { name: repo.name })).toBeVisible();

      // List filter: only the linked item remains.
      await page.goto(`/d/projects/${testProject.key}/items`);
      const table = page.getByRole('table');
      await expect(table.getByText('Touches nothing')).toBeVisible({ timeout: 10000 });
      const filterBtn = page.getByRole('button', { name: /^Repository/ });
      await filterBtn.click();
      await page.getByRole('checkbox', { name: repo.name }).check();
      await filterBtn.click();
      await expect(table.getByText('Touches the repo')).toBeVisible({ timeout: 10000 });
      await expect(table.getByText('Touches nothing')).not.toBeVisible({ timeout: 5000 });
      // The filter is in the URL, so it survives a reload.
      await expect.poll(() => new URL(page.url()).searchParams.get('repositories')).toBe(repo.id);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('unassigning keeps existing links, which can still be removed', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      const item = await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Linked at creation', type: 'task', repository_ids: [repo.id],
      });

      // Unassign through the UI.
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await dismissWelcomeModal(page);
      await page.getByRole('button', { name: 'Unassign', exact: true }).click();
      await expect(page.getByText('No repositories are assigned to this project.')).toBeVisible({ timeout: 10000 });

      // The link remains, marked as unassigned, and can be removed.
      await page.goto(`/d/projects/${testProject.key}/items/${item.item_number}?tab=repositories`);
      await expect(page.getByText('Not assigned to this project')).toBeVisible({ timeout: 10000 });
      await page.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(page.getByText('No linked repositories.')).toBeVisible({ timeout: 10000 });
      expect(await api.listWorkItemRepositories(request, testUser.token, testProject.key, item.item_number)).toEqual([]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('the create modal links the chosen repositories', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);

      await page.setViewportSize({ width: 1440, height: 900 });
      await page.goto('/user/inbox');
      await page.waitForLoadState('networkidle');
      await page.getByRole('button', { name: 'New Item', exact: true }).click();
      const dialog = page.getByRole('dialog').first();
      await dialog.getByRole('button', { name: /Select project/ }).click();
      await page.getByRole('button', { name: new RegExp(testProject.key) }).first().click();
      await dialog.locator('select#type').selectOption('task');
      await dialog.locator('input#title').fill('Created with a repo');

      const reposBtn = dialog.getByRole('button', { name: /^Select repositories/ });
      await reposBtn.click();
      await page.getByRole('checkbox', { name: repo.name }).check();
      await reposBtn.click();
      await page.keyboard.press('ControlOrMeta+Enter');
      await expect(dialog).not.toBeVisible({ timeout: 10000 });

      const items = await api.listWorkItems(request, testUser.token, testProject.key);
      const created = items.data.find((i) => i.title === 'Created with a repo');
      expect(created).toBeTruthy();
      const links = await api.listWorkItemRepositories(request, testUser.token, testProject.key, created!.item_number);
      expect(links.map((l) => l.id)).toEqual([repo.id]);
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });

  test('shows repo tags on the work items list and board', async ({ page, request, testUser, testProject }) => {
    const repo = await registerRepo(request);
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await api.createWorkItem(request, testUser.token, testProject.key, {
        title: 'Tagged item', type: 'task', repository_ids: [repo.id],
      });

      await page.goto(`/d/projects/${testProject.key}/items`);
      await dismissWelcomeModal(page);
      const table = page.getByRole('table');
      await expect(table.getByText('Tagged item')).toBeVisible({ timeout: 10000 });
      await expect(table.getByText(repo.name)).toBeVisible({ timeout: 10000 });

      // Switch to board view and verify the repo tag is shown on the card.
      await page.getByRole('button', { name: 'Board', exact: true }).click();
      await expect(page.getByText('Tagged item')).toBeVisible({ timeout: 10000 });
      await expect(page.getByText(repo.name)).toBeVisible({ timeout: 10000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
