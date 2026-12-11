import { randomUUID } from 'crypto';
import { test, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { createWorkspaceRepo } from '../../lib/loom';

test.describe('Agent home repository', () => {
  test('the home repository is set, cleared, and cleared by an unassign', async ({ page, request, testUser, testProject }) => {
    const adminToken = getAdminToken();
    const repo = await createWorkspaceRepo(request, testUser, testProject);
    // A second assigned repository keeps the select on the page once the first is unassigned.
    const other = await createWorkspaceRepo(request, testUser, testProject);
    // A catalog repository the project never gets: the API refuses it as a home.
    const suffix = randomUUID().slice(0, 8);
    const unassigned = await api.createNamespaceRepository(request, adminToken, 'default', {
      url: `https://git.example.test/e2e/unassigned-${suffix}`,
      name: `unassigned-repo-${suffix}`,
    });
    try {
      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      const home = page.getByLabel('Home repository', { exact: true });
      await expect(home).toBeVisible({ timeout: 10000 });
      await expect(home).toHaveValue('');

      // Pick the repository: the choice is saved, and it is still selected after a reload.
      const saved = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await home.selectOption({ label: repo.name });
      expect((await saved).status()).toBe(200);
      await expect(home).toHaveValue(repo.id);
      await page.reload();
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue(repo.id, { timeout: 10000 });

      // None clears it.
      const cleared = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await page.getByLabel('Home repository', { exact: true }).selectOption({ label: 'None' });
      expect((await cleared).status()).toBe(200);
      await page.reload();
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue('', { timeout: 10000 });

      // Set it again, then unassign the repository: the select shows None without a reload.
      const again = page.waitForResponse((r) => r.url().endsWith(`/projects/${testProject.key}/home-repository`) && r.request().method() === 'PUT');
      await page.getByLabel('Home repository', { exact: true }).selectOption({ label: repo.name });
      expect((await again).status()).toBe(200);
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue(repo.id);
      const row = page.getByRole('listitem').filter({ hasText: repo.name });
      await row.getByRole('button', { name: 'Unassign', exact: true }).click();
      await expect(row).toHaveCount(0, { timeout: 10000 });
      await expect(page.getByLabel('Home repository', { exact: true })).toHaveValue('', { timeout: 10000 });
      await expect(page.getByLabel('Home repository', { exact: true }).locator('option')).toHaveText(['None', other.name]);

      // A repository the project does not have can't be its home.
      const refused = await api.setProjectHomeRepository(request, testUser.token, testProject.key, unassigned.id);
      expect(refused).toEqual({ status: 422, errorKey: 'project_home_repo_not_assigned' });
    } finally {
      await api.deleteNamespaceRepository(request, adminToken, 'default', unassigned.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', repo.id);
      await api.deleteNamespaceRepository(request, adminToken, 'default', other.id);
    }
  });
});
