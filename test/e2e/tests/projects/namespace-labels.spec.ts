import { test as base, expect, getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

base.describe.configure({ mode: 'serial' });

// The namespace's owner is the admin, who manages its labels and its project's.
const test = base.extend({
  storageState: async ({}, use) => {
    await use({
      cookies: [],
      origins: [
        {
          origin: process.env.BASE_URL || 'http://localhost:5173',
          localStorage: [{ name: 'weaver_token', value: getAdminToken() }],
        },
      ],
    } as any);
  },
});

function uniqueSuffix() {
  return `${Date.now().toString(36)}${Math.random().toString(36).slice(2, 5)}`;
}

/** Creates a label in the open manager through its New label dialog. */
async function createInManager(page: import('@playwright/test').Page, name: string) {
  await page.getByRole('button', { name: 'New label', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill(name);
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  return dialog;
}

test.describe('Labels in a namespace', () => {
  test.beforeEach(async ({ request }) => {
    await api.enableNamespaces(request, getAdminToken());
  });

  test('a namespace and its repository get labels; a project cannot reuse the namespace label name and lists it as inherited', async ({ page, request }) => {
    const adminToken = getAdminToken();
    const suffix = uniqueSuffix();
    const slug = `ns-labels-${suffix}`;
    const projectKey = `L${suffix.slice(-4).toUpperCase()}`;
    const nsLabel = `shared-${suffix}`;
    await api.createNamespace(request, adminToken, slug, 'Labels NS');
    try {
      const repo = await api.createNamespaceRepository(request, adminToken, slug, {
        url: `https://git.example.test/labels/${suffix}`,
        name: `repo-${suffix}`,
      });

      // Namespace settings → Labels: a namespace label.
      await page.goto(`/${slug}/settings?tab=labels`);
      await expect(page.getByRole('heading', { name: 'Labels in Labels NS', exact: true })).toBeVisible({ timeout: 10000 });
      const created = await createInManager(page, nsLabel);
      await expect(created).not.toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('listitem').filter({ hasText: nsLabel })).toBeVisible();

      // Switch to the repository: the manager starts afresh and its label is a repository label.
      await page.getByRole('button', { name: repo.name, exact: true }).click();
      await expect(page.getByRole('heading', { name: `Labels on ${repo.name}`, exact: true })).toBeVisible();
      await expect(page.getByText('No labels yet.')).toBeVisible();
      const repoDialog = await createInManager(page, 'api');
      await expect(repoDialog).not.toBeVisible({ timeout: 10000 });
      await expect(page.getByRole('listitem').filter({ hasText: `${repo.name} · api` })).toBeVisible();

      // A project in the namespace: its settings cannot take the namespace label's name.
      await api.createProject(request, adminToken, projectKey, 'Labels NS Project', slug);
      await page.goto(`/${slug}/projects/${projectKey}/settings?tab=labels`);
      await expect(page.getByRole('heading', { name: `Labels in ${projectKey}`, exact: true })).toBeVisible({ timeout: 10000 });
      const clash = await createInManager(page, nsLabel);
      await expect(clash.getByRole('alert')).toContainText(`is already a label in namespace ${slug}`, { timeout: 10000 });
      await clash.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(clash).not.toBeVisible();

      // The namespace label is listed as available here, under the inherited heading.
      await expect(page.getByRole('heading', { name: 'Also available here (managed elsewhere)', exact: true })).toBeVisible();
      const inherited = page.getByRole('list', { name: 'Also available here (managed elsewhere)' });
      await expect(inherited.getByRole('listitem').filter({ hasText: nsLabel })).toBeVisible();
      await expect(inherited.getByRole('listitem').filter({ hasText: nsLabel })).toContainText(`Namespace · ${slug}`);
    } finally {
      await api.deleteProject(request, adminToken, projectKey, slug).catch(() => {});
      await api.deleteNamespace(request, adminToken, slug).catch(() => {});
    }
  });
});
