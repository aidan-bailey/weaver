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

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type MirrorState = { status: string; last_attempt_at: string | null };

async function mirrorOf(request: import('@playwright/test').APIRequestContext, id: string): Promise<MirrorState> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  const body = await res.json();
  return body.data.find((r: { id: string }) => r.id === id).mirror;
}

// The E2E worker's /etc/gitconfig rewrites https://github.com/ and
// https://git.weaver-e2e.test/ to the GitHub stub, which serves one fixture
// repository (branches main and feature) for every weaver-e2e/<name>; a
// unique name keeps parallel runs apart.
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

// The catalog's Sync button needs a namespace admin.
const adminTest = test.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    } as any);
  },
});

adminTest.describe('Repository mirror sync', () => {
  adminTest('Sync on a mirrored generic repository queues a mirror sync', async ({ page, request, testUser, testProject }) => {
    const name = `weaver-e2e/generic-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `https://git.weaver-e2e.test/${name}`,
    });
    try {
      expect(repo.provider).toBe('generic');
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(async () => (await mirrorOf(request, repo.id)).status, { timeout: 30000 }).toBe('ok');
      const before = (await mirrorOf(request, repo.id)).last_attempt_at!;

      await page.goto('/admin/repositories');
      await dismissWelcomeModal(page);
      const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name, exact: true }) });
      await expect(row.getByText('Mirrored', { exact: true })).toBeVisible({ timeout: 10000 });
      await row.getByRole('button', { name: 'Sync mirror', exact: true }).click();

      // The worker picks the requested sync up within a poll and records a new attempt.
      await expect
        .poll(async () => {
          const m = await mirrorOf(request, repo.id);
          return m.status === 'ok' && Date.parse(m.last_attempt_at!) > Date.parse(before);
        }, { timeout: 30000 })
        .toBe(true);
      await expect(row.getByText('Mirrored', { exact: true })).toBeVisible({ timeout: 10000 });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  });
});
