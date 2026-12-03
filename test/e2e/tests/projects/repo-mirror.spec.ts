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

// The E2E worker's /etc/gitconfig rewrites https://github.com/ to the GitHub
// stub, which serves one fixture repository (branches main and feature) for
// every weaver-e2e/<name>; a unique name keeps parallel runs apart.
test.describe('Repository mirror', () => {
  test('a project-linked repository is mirrored', async ({ page, request, testUser, testProject }) => {
    const name = `mirror-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);

      await page.goto(`/d/projects/${testProject.key}/settings?tab=repositories`);
      await dismissWelcomeModal(page);
      await expect(page.getByRole('link', { name })).toBeVisible({ timeout: 10000 });

      // The worker claims the mirror within a poll (2 s in E2E) and fetches it;
      // the page polls while the mirror is pending or syncing.
      const badge = page.getByText('Mirrored', { exact: true });
      await expect(badge).toBeVisible({ timeout: 30000 });
      await expect(page.locator('[title]', { has: badge })).toHaveAttribute(
        'title',
        /^main @ [0-9a-f]{7} · 2 branches · /,
      );
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
