import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';
import { randomUUID } from 'crypto';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';

type APIRequestContext = import('@playwright/test').APIRequestContext;
type Page = import('@playwright/test').Page;

async function mirrorStatus(request: APIRequestContext, id: string): Promise<string> {
  const res = await request.get(`${BASE_URL}/api/v1/namespaces/default/repositories`, {
    headers: { Authorization: `Bearer ${getAdminToken()}` },
  });
  const body = await res.json();
  return body.data.find((r: { id: string }) => r.id === id).mirror.status;
}

// Each test gets a repository assigned to its own project, mirrored from the
// GitHub stub's git fixture (see repo-code.spec.ts): branches main and feature
// (the empty first commit), tag v1; README.md, src/hello.go and docs/guide.md
// only on main. The fixture waits for the mirror to be readable and deletes the
// repository afterwards.
const test = base.extend<{ repo: { id: string; name: string } }>({
  repo: async ({ request, testUser, testProject }, use) => {
    const name = `viewer-${randomUUID().slice(0, 8)}`;
    const repo = await api.createNamespaceRepository(request, getAdminToken(), 'default', {
      url: `weaver-e2e/${name}`,
      name,
    });
    try {
      await api.assignProjectRepository(request, testUser.token, testProject.key, repo.id);
      await expect.poll(() => mirrorStatus(request, repo.id), { timeout: 30000 }).toBe('ok');
      await use({ id: repo.id, name });
    } finally {
      await api.deleteNamespaceRepository(request, getAdminToken(), 'default', repo.id);
    }
  },
});

// A link in the main pane, not in the sidebar's file tree, which lists the same names.
function paneLink(page: Page, name: string) {
  return page.locator('a:not(nav a)').filter({ has: page.getByText(name, { exact: true }) });
}

test.describe('Repository viewer', () => {
  test('opens from the Repositories list', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories`);
    await page.getByRole('link', { name: repo.name, exact: true }).click();

    await expect(page).toHaveURL(new RegExp(`/repositories/${repo.id}$`));
    await expect(page.getByRole('heading', { name: repo.name })).toBeVisible();
    await expect(page.getByText('mirrored by Weaver')).toBeVisible();
    await expect(paneLink(page, 'src')).toBeVisible();
    await expect(paneLink(page, 'docs')).toBeVisible();
  });

  test('README link to a folder opens the folder', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}`);
    await page.getByRole('link', { name: 'the source' }).click();

    await expect(page).toHaveURL(/\/tree\/src$/);
    await expect(paneLink(page, 'hello.go')).toBeVisible();
  });

  test('highlighted file with line anchors', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}`);

    const tree = page.getByRole('navigation', { name: 'Files' });
    await tree.getByRole('button', { name: 'src', exact: true }).click();
    await tree.getByRole('link', { name: 'hello.go' }).click();

    await expect(page).toHaveURL(/\/blob\/src\/hello\.go$/);
    await expect(page.locator('.hljs-keyword', { hasText: 'package' })).toBeVisible();
    await expect(page.getByText('3 lines')).toBeVisible();

    await page.getByRole('button', { name: '3', exact: true }).click();
    await expect(page).toHaveURL(/#L3$/);
    await expect(page.locator('#L3')).toHaveAttribute('aria-selected', 'true');

    await page.reload();
    await expect(page.locator('#L3')).toHaveAttribute('aria-selected', 'true');
  });

  test('switches branch and tag', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}`);
    await expect(paneLink(page, 'src')).toBeVisible();
    const switcher = page.getByRole('button', { name: 'Switch branch or tag' });
    const list = page.getByRole('listbox');

    await switcher.click();
    await list.getByRole('button', { name: 'feature' }).click();
    await expect(page).toHaveURL(/\?ref=feature$/);
    await expect(page.getByText('This folder is empty')).toBeVisible();

    await switcher.click();
    await page.getByRole('tab', { name: 'Tags' }).click();
    await list.getByRole('button', { name: 'v1' }).click();
    await expect(page).toHaveURL(/\?ref=v1$/);
    await expect(page.getByText('This folder is empty')).toBeVisible();

    await switcher.click();
    await page.getByRole('tab', { name: 'Branches' }).click();
    await list.getByRole('button', { name: 'main' }).click();
    await expect(page).not.toHaveURL(/ref=/);
    await expect(paneLink(page, 'src')).toBeVisible();
  });

  test('missing path on a ref', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/blob/src/hello.go?ref=feature`);

    await expect(page.getByText('That path was not found in this branch or tag')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Go to the repository root' })).toHaveAttribute('href', /ref=feature/);
  });

  test('markdown preview and code', async ({ page, testProject, repo }) => {
    await page.goto(`/d/projects/${testProject.key}/repositories/${repo.id}/blob/docs/guide.md`);
    await expect(page.getByRole('heading', { level: 1, name: 'Guide' })).toBeVisible();

    await page.getByRole('button', { name: 'Code', exact: true }).click();
    await expect(page.getByRole('table')).toContainText('# Guide');
  });
});
