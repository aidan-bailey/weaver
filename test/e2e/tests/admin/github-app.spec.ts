import { test as base, expect } from '../../lib/fixtures';
import { getAdminToken } from '../../lib/fixtures';
import * as api from '../../lib/api';

const BASE_URL = process.env.BASE_URL || 'http://localhost:5173';
// The stub GitHub (test/e2e/stubs/github/server.mjs) has one installation on
// this organization, with repositories api, web and secret (private).
const OWNER = 'weaver-e2e';

// Installations and grants are instance-wide, so this spec lives under admin/.
const test = base.extend({
  storageState: async ({}, use) => {
    const state = {
      cookies: [],
      origins: [{ origin: BASE_URL, localStorage: [{ name: 'weaver_token', value: getAdminToken() }] }],
    };
    await use(state as any);
  },
});

test.describe.configure({ mode: 'serial' });

test.describe('GitHub App', () => {
  // Leave the default namespace as the other specs expect it.
  test.afterEach(async ({ request }) => {
    const token = getAdminToken();
    const repos = await api.listNamespaceRepositories(request, token, 'default');
    for (const repo of repos.filter((r) => r.url.startsWith(`https://github.com/${OWNER}/`))) {
      await api.deleteNamespaceRepository(request, token, 'default', repo.id);
    }
    const app = await api.getGitHubApp(request, token);
    for (const inst of app.installations) {
      for (const ns of inst.namespaces) {
        await api.revokeGitHubInstallation(request, token, inst.id, ns.slug);
      }
    }
  });

  test('admin grants an installation and adds a private repository from it', async ({ page }) => {
    // GitHub's Setup URL brings the admin back here; the page reconciles installations.
    await page.goto('/admin/integrations?github_app=installed');
    const card = page.getByRole('region', { name: 'GitHub App', exact: true });
    await expect(card.getByText(OWNER, { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(card.getByText('Active', { exact: true })).toBeVisible();
    await expect(
      page.getByText(
        'To copy the issues of private repositories, the App also needs the repository permission "Issues: Read-only"; to copy their CI runs, it needs "Actions: Read-only". To open and merge pull requests, it needs "Pull requests: Read and write" and "Contents: Read and write". After you add them on GitHub, each installation must accept the new permissions.',
      ),
    ).toBeVisible();
    await expect.poll(() => new URL(page.url()).searchParams.get('github_app')).toBeNull();

    await card.getByRole('combobox', { name: `Grant ${OWNER} to a namespace`, exact: true }).selectOption('default');
    await expect(card.getByRole('button', { name: /^Revoke from / })).toBeVisible({ timeout: 10000 });

    await page.goto('/admin/repositories');
    await page.getByRole('button', { name: 'Add from GitHub', exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog.getByText(`${OWNER}/api`, { exact: true })).toBeVisible({ timeout: 15000 });
    await expect(dialog.getByText(`${OWNER}/web`, { exact: true })).toBeVisible();
    await dialog.getByRole('checkbox', { name: new RegExp(`${OWNER}/secret`) }).check();
    await dialog.getByRole('button', { name: 'Add selected (1)', exact: true }).click();
    await expect(dialog).not.toBeVisible({ timeout: 10000 });

    const row = page.getByRole('listitem').filter({ has: page.getByRole('link', { name: `${OWNER}/secret`, exact: true }) });
    await expect(row.getByText('GitHub App', { exact: true })).toBeVisible();
    // The worker fetches it with an installation token minted by the stub;
    // the catalog polls while the repository is pending.
    await expect(row.getByText('Synced', { exact: true })).toBeVisible({ timeout: 30000 });
    await expect(row.getByText('7 stars', { exact: true })).toBeVisible();
    await expect(row.getByText('Private', { exact: true })).toBeVisible();
  });

  test('grants are admin-only, idempotent and revocable', async ({ request, testUser }) => {
    const token = getAdminToken();
    const app = await api.reconcileGitHubApp(request, token);
    expect(app.configured).toBe(true);
    const inst = app.installations.find((i) => i.account_login === OWNER);
    expect(inst, 'the stub installation').toBeTruthy();

    const forbidden = await request.put(`${BASE_URL}/api/v1/admin/github-app/installations/${inst!.id}/namespaces/default`, {
      headers: { Authorization: `Bearer ${testUser.token}` },
    });
    expect(forbidden.status()).toBe(403);

    await api.grantGitHubInstallation(request, token, inst!.id, 'default');
    await api.grantGitHubInstallation(request, token, inst!.id, 'default');
    expect((await api.listNamespaceGitHubInstallations(request, token, 'default')).map((i) => i.id)).toEqual([inst!.id]);

    await api.revokeGitHubInstallation(request, token, inst!.id, 'default');
    expect(await api.listNamespaceGitHubInstallations(request, token, 'default')).toEqual([]);
  });
});
